package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/launchschedule"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const validLaunch = `{"id":"48255e9b-206e-4dd7-98ce-ee7573f65fdd","name":"Example","net":"2026-12-25T02:15:30Z"}`
const validPage = `{"count":1,"results":[` + validLaunch + `]}`

type recordingWriter struct {
	input *s3.PutObjectInput
	err   error
}

func (w *recordingWriter) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	w.input = input
	return nil, w.err
}

func testCollector(t *testing.T, upstream http.HandlerFunc, writer *recordingWriter) collector {
	t.Helper()
	server := httptest.NewTLSServer(upstream)
	t.Cleanup(server.Close)
	client := newHTTPClient()
	client.Transport = server.Client().Transport
	return collector{
		http: client, apiURL: server.URL, s3: writer, bucket: "test-bucket", key: "upcoming-launches.json",
		now: func() time.Time {
			return time.Date(2026, time.December, 24, 19, 5, 22, 123, time.FixedZone("CST", -6*60*60))
		},
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func respond(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func TestCollectWritesContractSnapshotFromOneRequest(t *testing.T) {
	fixture := readFile(t, "testdata/launches.json")
	writer := new(recordingWriter)
	var requests atomic.Int32
	c := testCollector(t, func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		if req.Method != http.MethodGet || req.URL.RequestURI() != "/launches/upcoming/?format=json&limit=25&mode=normal&hide_recent_previous=true" {
			t.Errorf("unexpected upstream request: %s %s", req.Method, req.URL.RequestURI())
		}
		if req.Header.Get("Accept") != "application/json" || !strings.HasPrefix(req.Header.Get("User-Agent"), "SpaceBits/") {
			t.Error("missing Launch Library request headers")
		}
		_, _ = w.Write(fixture)
	}, writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("made %d requests, want 1", got)
	}
	if writer.input == nil || aws.ToString(writer.input.Bucket) != c.bucket || aws.ToString(writer.input.Key) != c.key ||
		aws.ToString(writer.input.ContentType) != "application/json" {
		t.Fatalf("unexpected S3 write: %#v", writer.input)
	}
	got, err := io.ReadAll(writer.input.Body)
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, readFile(t, "testdata/snapshot.json")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("snapshot = %s; want %s", got, want.String())
	}
}

func TestCollectPreservesPriorSnapshotOnBadUpstream(t *testing.T) {
	for _, tc := range []struct {
		name     string
		upstream http.HandlerFunc
	}{
		{"throttled", respond(http.StatusTooManyRequests, validPage)},
		{"server error", respond(http.StatusInternalServerError, validPage)},
		{"redirect", func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/elsewhere" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, req, "/elsewhere", http.StatusFound)
		}},
		{"malformed", respond(http.StatusOK, validPage[:len(validPage)-2])},
		{"wrong results type", respond(http.StatusOK, `{"count":0,"results":{}}`)},
		{"null results", respond(http.StatusOK, `{"count":0,"results":null}`)},
		{"missing results", respond(http.StatusOK, `{"count":0}`)},
		{"missing count", respond(http.StatusOK, `{"results":[]}`)},
		{"inconsistent count", respond(http.StatusOK, `{"count":1,"results":[]}`)},
		{"no usable records", respond(http.StatusOK, `{"count":2,"results":[{},null]}`)},
		{"duplicate records", respond(http.StatusOK, `{"count":2,"results":[`+validLaunch+","+validLaunch+`]}`)},
		{"oversized response", respond(http.StatusOK, validPage+strings.Repeat(" ", snapshot.MaxBytes))},
		{"oversized snapshot", respond(http.StatusOK, strings.Replace(validPage, "Example", strings.Repeat("&", snapshot.MaxBytes/6+1), 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := new(recordingWriter)
			c := testCollector(t, tc.upstream, writer)
			if err := c.collect(t.Context()); err == nil || writer.input != nil {
				t.Fatalf("collect returned %v and attempted write %v", err, writer.input != nil)
			}
		})
	}
}

func TestCollectPropagatesTimeoutAndS3Failure(t *testing.T) {
	writeErr := errors.New("write failed")
	writer := &recordingWriter{err: writeErr}
	c := testCollector(t, respond(http.StatusOK, validPage), writer)
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := c.collect(expired); !errors.Is(err, context.DeadlineExceeded) || writer.input != nil {
		t.Fatalf("expired deadline returned %v and attempted write %v", err, writer.input != nil)
	}
	if err := c.collect(t.Context()); !errors.Is(err, writeErr) || writer.input == nil {
		t.Fatalf("collect returned %v and attempted write %v", err, writer.input != nil)
	}
}

func TestDecodeScheduleKeepsSoonestLaunches(t *testing.T) {
	var results []string
	for i := launchschedule.MaxLaunches + 2; i >= 1; i-- {
		results = append(results, fmt.Sprintf(`{"id":"00000000-0000-4000-8000-%012d","name":"Launch","net":"2027-01-%02dT00:00:00Z"}`, i, (i+1)/2))
	}
	results = append(results, `{"id":42,"name":"Malformed","net":"2027-01-01T00:00:00Z"}`)
	input := fmt.Sprintf(`{"count":%d,"results":[%s]}`, len(results), strings.Join(results, ","))
	got, err := decodeSchedule([]byte(input), time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != launchschedule.MaxLaunches || !strings.HasSuffix(got[0].ID, "0001") ||
		!strings.HasSuffix(got[1].ID, "0002") || !strings.HasSuffix(got[24].ID, "0025") {
		t.Fatalf("unexpected launch ordering: %+v", got)
	}
}

func TestDecodeScheduleAllowsEmptyPageAndExcludesLaunchedStatuses(t *testing.T) {
	var results []string
	for _, status := range []int{3, 4, 6, 7, 9} {
		results = append(results, fmt.Sprintf(`{"id":"00000000-0000-4000-8000-%012d","name":"Launch","net":"2027-01-01T00:00:00Z","status":{"id":%d}}`, status, status))
	}
	for _, input := range []string{
		`{"count":0,"results":[]}`,
		`{"count":5,"results":[` + strings.Join(results, ",") + `]}`,
	} {
		got, err := decodeSchedule([]byte(input), time.Now())
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("decodeSchedule(%s) = %v, %v; want empty launches array", input, got, err)
		}
	}
}

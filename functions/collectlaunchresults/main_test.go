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
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/launchresults"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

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
		http:   client,
		apiURL: server.URL,
		s3:     writer,
		bucket: "test-bucket",
		key:    "launch-results.json",
		now: func() time.Time {
			return time.Date(2026, time.December, 24, 19, 5, 22, 123, time.FixedZone("CST", -6*60*60))
		},
	}
}

func respondWith(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}
}

func written(t *testing.T, writer *recordingWriter) launchresults.Snapshot {
	t.Helper()
	if writer.input == nil {
		t.Fatal("no snapshot was written")
	}
	var got launchresults.Snapshot
	if err := json.NewDecoder(writer.input.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func compactFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}
	return compact.String()
}

func TestCollectWritesContractSnapshotFromOneRequest(t *testing.T) {
	fixture, err := os.ReadFile("testdata/launches.json")
	if err != nil {
		t.Fatal(err)
	}
	writer := new(recordingWriter)
	requests := 0
	c := testCollector(t, func(w http.ResponseWriter, req *http.Request) {
		requests++
		if req.Method != http.MethodGet || req.URL.RequestURI() != "/launches/previous/?format=json&limit=20&mode=normal" {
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
	if requests != 1 {
		t.Fatalf("made %d requests, want 1", requests)
	}
	if writer.input == nil || aws.ToString(writer.input.Bucket) != c.bucket || aws.ToString(writer.input.Key) != c.key ||
		aws.ToString(writer.input.ContentType) != "application/json" {
		t.Fatalf("unexpected S3 write: %#v", writer.input)
	}
	got, err := io.ReadAll(writer.input.Body)
	if err != nil {
		t.Fatal(err)
	}
	if want := compactFile(t, "testdata/snapshot.json"); string(got) != want {
		t.Fatalf("snapshot = %s; want %s", got, want)
	}
}

func TestOutcomeMapsStatusIDs(t *testing.T) {
	want := map[int]launchresults.Outcome{
		3: launchresults.Success, 9: launchresults.Success,
		4: launchresults.Failure, 7: launchresults.PartialFailure, 6: launchresults.InFlight,
		0: launchresults.Unconfirmed, 1: launchresults.Unconfirmed, 2: launchresults.Unconfirmed,
		5: launchresults.Unconfirmed, 8: launchresults.Unconfirmed, 10: launchresults.Unconfirmed,
	}
	for id, expected := range want {
		if got := outcome(id); got != expected {
			t.Errorf("outcome(%d) = %q; want %q", id, got, expected)
		}
	}
}

func TestCollectToleratesOddRecords(t *testing.T) {
	const net = `"net":"2026-12-24T11:30:00Z"`
	writer := new(recordingWriter)
	c := testCollector(t, respondWith(`{"results":[
		{"id":"minimal","name":"Required fields only",`+net+`},
		{"id":"wrong-types","name":"Unexpected shapes",`+net+`,"status":"Success","failreason":7,
		 "launch_service_provider":[],"rocket":{"configuration":"Falcon"},
		 "mission":{"name":"Kept","orbit":"LEO","description":"  "},"pad":{"name":"Kept pad","location":"Florida"}},
		{"id":"abbrev","name":"Orbit abbreviation",`+net+`,"status":{"id":"3"},"mission":{"orbit":{"abbrev":"LEO"}}},
		{"id":"","name":"No id",`+net+`},
		{"id":"no-name",`+net+`},
		{"id":"no-net","name":"No net","net":null},
		{"id":"bad-net","name":"Bad net","net":"tomorrow"},
		{"id":"zero-net","name":"Zero net","net":"0001-01-01T00:00:00Z"},
		{"id":12,"name":"Numeric id",`+net+`},
		null, "text"
	]}`), writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := written(t, writer).Launches
	if len(got) != 3 {
		t.Fatalf("expected three usable launches, got %+v", got)
	}
	for _, launch := range got {
		if launch.Outcome != launchresults.Unconfirmed || launch.Provider != nil || launch.Vehicle != nil ||
			launch.Location != nil || launch.MissionDescription != nil || launch.FailureReason != nil {
			t.Errorf("unexpected optional values: %+v", launch)
		}
	}
	if got[0].ID != "minimal" || got[0].Mission != nil || got[0].Pad != nil || got[0].Orbit != nil {
		t.Errorf("unexpected minimal launch: %+v", got[0])
	}
	if aws.ToString(got[1].Mission) != "Kept" || aws.ToString(got[1].Pad) != "Kept pad" || got[1].Orbit != nil {
		t.Errorf("lost usable values beside unexpected shapes: %+v", got[1])
	}
	if aws.ToString(got[2].Orbit) != "LEO" {
		t.Errorf("expected the orbit abbreviation: %+v", got[2])
	}
}

func TestCollectKeepsTwentyNewestLaunches(t *testing.T) {
	var results []string
	for day := 1; day <= 22; day++ {
		results = append(results, fmt.Sprintf(`{"id":"%d","name":"Launch","net":"2026-11-%02dT00:00:00Z"}`, day, day))
	}
	writer := new(recordingWriter)
	c := testCollector(t, respondWith(`{"results":[`+strings.Join(results, ",")+`]}`), writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := written(t, writer).Launches
	if len(got) != launchresults.MaxLaunches || got[0].ID != "22" || got[19].ID != "3" {
		t.Fatalf("unexpected launches: %+v", got)
	}
}

func TestCollectPreservesPriorSnapshotOnBadUpstream(t *testing.T) {
	const valid = `{"results":[{"id":"a","name":"Launch","net":"2026-12-24T11:30:00Z"}]}`
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, valid)
		}
	}
	for _, tc := range []struct {
		name     string
		upstream http.HandlerFunc
	}{
		{"throttled", status(http.StatusTooManyRequests)},
		{"server error", status(http.StatusInternalServerError)},
		{"redirect", func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/elsewhere" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, req, "/elsewhere", http.StatusFound)
		}},
		{"malformed", respondWith(`{`)},
		{"truncated", respondWith(valid[:len(valid)-2])},
		{"not an object", respondWith(`[]`)},
		{"no results field", respondWith(`{"detail":"Request was throttled."}`)},
		{"wrong results type", respondWith(`{"results":{}}`)},
		{"null results", respondWith(`{"results":null}`)},
		{"empty results", respondWith(`{"results":[]}`)},
		{"no usable records", respondWith(`{"results":[{"id":"a","name":"Launch"}]}`)},
		{"oversized response", respondWith(valid + strings.Repeat(" ", snapshot.MaxBytes))},
		// Go's JSON encoder escapes ampersands into six bytes each.
		{"oversized snapshot", respondWith(strings.Replace(valid, "Launch", strings.Repeat("&", snapshot.MaxBytes/6+1), 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := new(recordingWriter)
			c := testCollector(t, tc.upstream, writer)
			if err := c.collect(t.Context()); err == nil || writer.input != nil {
				t.Fatalf("bad upstream returned %v and attempted write %v", err, writer.input != nil)
			}
		})
	}
}

func TestCollectPropagatesTimeoutAndS3Failure(t *testing.T) {
	const valid = `{"results":[{"id":"a","name":"Launch","net":"2026-12-24T11:30:00Z"}]}`
	writeErr := errors.New("write failed")
	writer := &recordingWriter{err: writeErr}
	c := testCollector(t, respondWith(valid), writer)

	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	if err := c.collect(ctx); !errors.Is(err, context.DeadlineExceeded) || writer.input != nil {
		t.Fatalf("expired deadline returned %v and attempted write %v", err, writer.input != nil)
	}
	if err := c.collect(t.Context()); !errors.Is(err, writeErr) || writer.input == nil {
		t.Fatalf("collect returned %v and attempted write %v", err, writer.input != nil)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/people"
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
	return collector{
		http:   server.Client(),
		apiURL: server.URL,
		s3:     writer,
		bucket: "test-bucket",
		key:    "people_in_space.json",
		now: func() time.Time {
			return time.Date(2026, time.December, 24, 19, 5, 22, 0, time.FixedZone("CST", -6*60*60))
		},
	}
}

func rosterServer(t *testing.T, overrides map[string]string) http.HandlerFunc {
	t.Helper()
	payloads := make(map[string]string, 2)
	for path, file := range map[string]string{astronautsPath: "astronauts.json", expeditionsPath: "expeditions.json"} {
		body, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		payloads[path] = string(body)
	}
	for path, payload := range overrides {
		payloads[path] = payload
	}
	return func(w http.ResponseWriter, req *http.Request) {
		payload, ok := payloads[req.URL.RequestURI()]
		if !ok || req.Method != http.MethodGet {
			t.Errorf("unexpected upstream request: %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Header.Get("Accept") != "application/json" || !strings.HasPrefix(req.Header.Get("User-Agent"), "SpaceBits/") {
			t.Error("missing Launch Library request headers")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}
}

func TestCollectWritesCompleteLegacySnapshot(t *testing.T) {
	writer := new(recordingWriter)
	c := testCollector(t, rosterServer(t, nil), writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if writer.input == nil || aws.ToString(writer.input.Bucket) != c.bucket || aws.ToString(writer.input.Key) != c.key ||
		aws.ToString(writer.input.ContentType) != "application/json" {
		t.Fatalf("unexpected S3 write: %#v", writer.input)
	}
	var snapshot people.Snapshot
	if err := json.NewDecoder(writer.input.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.UpdateTime != "2026-12-25 01:05:22 +0000" || len(snapshot.People) != 10 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	counts := make(map[string]int)
	for _, person := range snapshot.People {
		counts[person.Craft]++
		if person.Name == "Zhu Yangzhu" && person.Craft != "Tiangong" {
			t.Errorf("expected Zhu Yangzhu assigned to Tiangong: %+v", person)
		}
	}
	if counts["ISS"] != 7 || counts["Tiangong"] != 3 {
		t.Fatalf("unexpected station counts: %v", counts)
	}
}

func TestCollectKeepsAstronautsWithoutAnActiveExpedition(t *testing.T) {
	writer := new(recordingWriter)
	roster := `{"count":3,"next":null,"results":[
		{"id":582,"name":"Jessica Watkins","in_space":true},
		{"id":764,"name":"Zhu Yangzhu","in_space":true},
		{"id":999,"name":"Test Astronaut","in_space":true}
	]}`
	c := testCollector(t, rosterServer(t, map[string]string{astronautsPath: roster}), writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	var snapshot people.Snapshot
	if err := json.NewDecoder(writer.input.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.People) != 3 || snapshot.People[2].Craft != "Unknown" {
		t.Fatalf("unexpected people: %+v", snapshot.People)
	}
}

func TestCollectPreservesPriorSnapshotOnBadUpstream(t *testing.T) {
	for _, tc := range []struct{ name, path, payload string }{
		{"malformed response", astronautsPath, `{`},
		{"incomplete response", astronautsPath, `{"count":2,"results":[{"id":582,"name":"Jessica Watkins","in_space":true}]}`},
		{"paginated response", astronautsPath, `{"count":1,"next":"https://example.com","results":[{"id":582,"name":"Jessica Watkins","in_space":true}]}`},
		{"empty response", astronautsPath, `{"count":0,"results":[]}`},
		{"invalid astronaut", astronautsPath, `{"count":1,"results":[{"id":582,"name":"Jessica Watkins","in_space":false}]}`},
		{"missing active station", expeditionsPath, `{"count":1,"results":[{"spacestation":{"name":"International Space Station"},"crew":[{"astronaut":{"id":582}}]}]}`},
		{"conflicting stations", expeditionsPath, `{"count":2,"results":[
			{"spacestation":{"name":"International Space Station"},"crew":[{"astronaut":{"id":582}}]},
			{"spacestation":{"name":"Tiangong space station"},"crew":[{"astronaut":{"id":582}}]}
		]}`},
		{"oversized response", astronautsPath, strings.Repeat(" ", snapshot.MaxBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := new(recordingWriter)
			c := testCollector(t, rosterServer(t, map[string]string{tc.path: tc.payload}), writer)
			if err := c.collect(t.Context()); err == nil || writer.input != nil {
				t.Fatalf("bad upstream returned %v and attempted write %v", err, writer.input != nil)
			}
		})
	}
}

func TestCollectRejectsOversizedEncodedSnapshot(t *testing.T) {
	writer := new(recordingWriter)
	// Go's JSON encoder escapes ampersands into six bytes each.
	name := strings.Repeat("&", snapshot.MaxBytes/6+1)
	roster := `{"count":2,"next":null,"results":[
		{"id":582,"name":"` + name + `","in_space":true},
		{"id":764,"name":"Zhu Yangzhu","in_space":true}
	]}`
	c := testCollector(t, rosterServer(t, map[string]string{astronautsPath: roster}), writer)
	if err := c.collect(t.Context()); err == nil || !strings.Contains(err.Error(), "people snapshot exceeds size limit") || writer.input != nil {
		t.Fatalf("oversized snapshot returned %v and attempted write %v", err, writer.input != nil)
	}
}

func TestCollectPropagatesHTTPFailureAndTimeout(t *testing.T) {
	writer := new(recordingWriter)
	respond := rosterServer(t, nil)
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() == expeditionsPath {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		respond(w, r)
	}, writer)
	if err := c.collect(t.Context()); err == nil || !strings.Contains(err.Error(), "429") || writer.input != nil {
		t.Fatalf("throttled upstream returned %v and attempted write %v", err, writer.input != nil)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	if err := c.collect(ctx); !errors.Is(err, context.DeadlineExceeded) || writer.input != nil {
		t.Fatalf("expired deadline returned %v and attempted write %v", err, writer.input != nil)
	}
}

func TestCollectPropagatesS3Failure(t *testing.T) {
	writeErr := errors.New("write failed")
	writer := &recordingWriter{err: writeErr}
	c := testCollector(t, rosterServer(t, nil), writer)
	if err := c.collect(t.Context()); !errors.Is(err, writeErr) || writer.input == nil {
		t.Fatalf("collect returned %v and attempted write %v", err, writer.input != nil)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

type recordingWriter struct {
	input *s3.PutObjectInput
	body  []byte
	err   error
}

func (w *recordingWriter) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	w.input = input
	body, err := io.ReadAll(input.Body)
	if err != nil {
		return nil, err
	}
	w.body = body
	return &s3.PutObjectOutput{}, w.err
}

func TestCollectNormalizesSnapshotWithoutLosingData(t *testing.T) {
	source := readFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.Header.Get("Accept") != "application/json" {
			t.Error("expected a GET request for JSON")
		}
		_, _ = w.Write(source)
	}))
	defer server.Close()

	writer := &recordingWriter{}
	c := collector{http: server.Client(), s3: writer, url: server.URL, bucket: "shared-bucket", key: "launches.json"}
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(writer.input.Bucket) != "shared-bucket" || aws.ToString(writer.input.Key) != "launches.json" || aws.ToString(writer.input.ContentType) != "application/json" {
		t.Errorf("not stored at the expected bucket/key as JSON: %#v", writer.input)
	}

	// Compare the entire output. Only the fields forced by the
	// reader's required types and integer weather format may change.
	want := decodeJSON(t, source)
	launches := want["result"].([]any)
	first := launches[0].(map[string]any)
	first["mission_description"] = ""
	first["weather_temp"] = float64(19)
	first["weather_wind_mph"] = float64(5)
	location := first["pad"].(map[string]any)["location"].(map[string]any)
	location["state"] = ""
	location["statename"] = ""
	vehicleLocation := first["vehicle"].(map[string]any)["pad"].(map[string]any)["location"].(map[string]any)
	vehicleLocation["state"] = ""
	vehicleLocation["statename"] = "Test State"
	delete(vehicleLocation, "state_name")
	second := launches[1].(map[string]any)
	second["weather_temp"] = float64(0)

	got := decodeJSON(t, writer.body)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot contract mismatch\ngot: %s\nwant: %#v", writer.body, want)
	}
}

func TestCollectDoesNotWriteInvalidSnapshot(t *testing.T) {
	source := string(readFixture(t))
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"upstream error", http.StatusTooManyRequests, source},
		{"oversized response", http.StatusOK, strings.Repeat(" ", snapshot.MaxBytes+1)},
		{"non-json", http.StatusOK, "<html>Not available</html>"},
		{"truncated json", http.StatusOK, source[:len(source)/2]},
		{"null result", http.StatusOK, `{"valid_auth":false,"count":0,"limit":5,"total":0,"last_page":0,"result":null}`},
		{"count mismatch", http.StatusOK, strings.Replace(source, `"count": 2`, `"count": 0`, 1)},
		{"null launch", http.StatusOK, `{"valid_auth":false,"count":1,"limit":5,"total":1,"last_page":1,"result":[null]}`},
		{"broken nested record", http.StatusOK, strings.Replace(source, `"company_id": 118`, `"company_id": null`, 1)},
		{"nonfinite weather", http.StatusOK, strings.Replace(source, `"19.40"`, `"NaN"`, 1)},
		{"overflowing weather", http.StatusOK, strings.Replace(source, `"19.40"`, strconv.FormatInt(1<<31, 10), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			writer := &recordingWriter{}
			c := collector{http: server.Client(), s3: writer, url: server.URL, bucket: "shared-bucket", key: "launches.json"}
			if err := c.collect(t.Context()); err == nil {
				t.Fatal("expected collection to fail")
			}
			if writer.input != nil {
				t.Fatal("invalid snapshot reached S3")
			}
		})
	}
}

func TestCollectPublishesValidEmptyResultAndReturnsWriteErrors(t *testing.T) {
	source := `{"valid_auth":false,"count":0,"limit":5,"total":0,"last_page":0,"result":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, source)
	}))
	defer server.Close()

	writer := &recordingWriter{err: errors.New("S3 failure")}
	c := collector{http: server.Client(), s3: writer, url: server.URL, bucket: "shared-bucket", key: "launches.json"}
	if err := c.collect(t.Context()); !errors.Is(err, writer.err) {
		t.Fatalf("expected a write failure, got %v", err)
	}
	if !reflect.DeepEqual(decodeJSON(t, writer.body), decodeJSON(t, []byte(source))) {
		t.Errorf("valid empty array was not preserved: %s", writer.body)
	}
}

func TestCollectRejectsOversizedEncodedSnapshot(t *testing.T) {
	// JSON marshaling escapes each raw '<' as six bytes.
	source := `{"valid_auth":false,"count":0,"limit":5,"total":0,"last_page":0,"result":[],"description":"` +
		strings.Repeat("<", snapshot.MaxBytes/5) + `"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, source)
	}))
	defer server.Close()

	writer := &recordingWriter{}
	c := collector{http: server.Client(), s3: writer, url: server.URL, bucket: "shared-bucket", key: "launches.json"}
	if err := c.collect(t.Context()); err == nil || err.Error() != "encoded launch snapshot exceeds size limit" {
		t.Fatalf("expected encoded size rejection, got %v", err)
	}
	if writer.input != nil {
		t.Fatal("oversized encoded snapshot reached S3")
	}
}

func TestFetchLaunchesHonorsRequestCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := fetchLaunches(ctx, server.Client(), server.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected a request timeout, got %v", err)
	}
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	fixture, err := os.ReadFile("testdata/launches.json")
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func decodeJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

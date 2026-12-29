package feedreader

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

type getObjectFunc func(context.Context, *s3.GetObjectInput) (*s3.GetObjectOutput, error)

func (get getObjectFunc) GetObject(ctx context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return get(ctx, input)
}

type snapshotBody struct {
	io.Reader
	closed bool
}

func (b *snapshotBody) Close() error {
	b.closed = true
	return nil
}

func TestServeReturnsTransformedSnapshotWithCORS(t *testing.T) {
	const snapshot = `{"people":[]}`
	const response = `{"people":[],"update_time":"2026-12-24 00:00:00 +0000"}`
	for _, allowHeaders := range []string{"", "*", "Content-Type,Authorization,"} {
		t.Run("headers="+allowHeaders, func(t *testing.T) {
			body := &snapshotBody{Reader: strings.NewReader(snapshot)}
			handler := reader{
				client: getObjectFunc(func(ctx context.Context, input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > readTimeout {
						t.Fatal("S3 read must use a bounded context")
					}
					if *input.Bucket != "test-bucket" || *input.Key != "people.json" {
						t.Fatalf("unexpected S3 object: %s/%s", *input.Bucket, *input.Key)
					}
					return &s3.GetObjectOutput{Body: body}, nil
				}),
				bucket: "test-bucket", key: "people.json", allowHeaders: allowHeaders,
				maxAge: DefaultMaxAge,
				transform: ignoreLastModified(func(data []byte) ([]byte, error) {
					if string(data) != snapshot {
						t.Fatalf("unexpected snapshot: %s", data)
					}
					return []byte(response), nil
				}),
			}
			got := handler.serve(context.Background())
			if got.StatusCode != http.StatusOK || got.Body != response ||
				got.Headers["Access-Control-Allow-Origin"] != "*" ||
				got.Headers["Access-Control-Allow-Methods"] != "GET" ||
				got.Headers["Content-Type"] != "application/json" ||
				got.Headers["Cache-Control"] != "public, max-age=300" {
				t.Fatalf("unexpected response: %+v", got)
			}
			header, exists := got.Headers["Access-Control-Allow-Headers"]
			if header != allowHeaders || exists != (allowHeaders != "") {
				t.Fatalf("unexpected optional CORS header: %+v", got.Headers)
			}
			if !body.closed {
				t.Fatal("successful read left the S3 body open")
			}
		})
	}
}

func TestServeUsesTheFeedMaxAge(t *testing.T) {
	handler := reader{
		client: getObjectFunc(func(context.Context, *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}),
		maxAge:    time.Minute,
		transform: ignoreLastModified(func(data []byte) ([]byte, error) { return data, nil }),
	}
	got := handler.serve(t.Context())
	if got.Headers["Cache-Control"] != "public, max-age=60" {
		t.Fatalf("unexpected cache header: %+v", got.Headers)
	}
}

func TestServePassesTheObjectLastModifiedToTheTransform(t *testing.T) {
	written := time.Date(2026, 12, 29, 16, 30, 12, 0, time.UTC)
	for _, lastModified := range []*time.Time{&written, nil} {
		var got *time.Time
		handler := reader{
			client: getObjectFunc(func(context.Context, *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
				return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("{}")), LastModified: lastModified}, nil
			}),
			transform: func(data []byte, modified *time.Time) ([]byte, error) {
				got = modified
				return data, nil
			},
		}
		if response := handler.serve(t.Context()); response.StatusCode != http.StatusOK || got != lastModified {
			t.Fatalf("got HTTP %d and last modified %v, want %v", response.StatusCode, got, lastModified)
		}
	}
}

type failedRead struct{}

func (failedRead) Read([]byte) (int, error) {
	return 0, errors.New("private body read failure")
}

func TestServeAcceptsSnapshotAtSharedLimit(t *testing.T) {
	const prefix = `{"description":"`
	const suffix = `"}`
	source := prefix + strings.Repeat("x", snapshot.MaxBytes-len(prefix)-len(suffix)) + suffix
	handler := reader{
		client: getObjectFunc(func(context.Context, *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
			return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(source))}, nil
		}),
		transform: ignoreLastModified(func(data []byte) ([]byte, error) {
			if string(data) != source {
				t.Fatalf("snapshot changed during read: got %d bytes, want %d", len(data), len(source))
			}
			return data, nil
		}),
	}
	got := handler.serve(t.Context())
	if got.StatusCode != http.StatusOK || got.Body != source {
		t.Fatalf("expected full-size snapshot, got HTTP %d and %d bytes", got.StatusCode, len(got.Body))
	}
}

func TestServeReturnsRetryable503WhenFeedUnavailable(t *testing.T) {
	oversized := strings.NewReader(strings.Repeat("x", snapshot.MaxBytes+2))
	cases := []struct {
		name     string
		source   io.Reader
		readErr  error
		result   string
		parseErr error
	}{
		{name: "missing object", readErr: errors.New("private get failure")},
		{name: "read failure", source: failedRead{}},
		{name: "oversized object", source: oversized},
		{name: "invalid snapshot", source: strings.NewReader("oops"), parseErr: errors.New("private parser failure")},
		{name: "invalid response", source: strings.NewReader("{}"), result: "oops"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := &snapshotBody{Reader: tc.source}
			handler := reader{
				client: getObjectFunc(func(context.Context, *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
					if tc.readErr != nil {
						return nil, tc.readErr
					}
					return &s3.GetObjectOutput{Body: body}, nil
				}),
				allowHeaders: "*",
				transform: ignoreLastModified(func([]byte) ([]byte, error) {
					if tc.result == "" && tc.parseErr == nil {
						t.Fatal("transform called after an S3 read failure")
					}
					return []byte(tc.result), tc.parseErr
				}),
			}
			got := handler.serve(context.Background())
			if got.StatusCode != http.StatusServiceUnavailable ||
				got.Body != `{"error":"Feed is temporarily unavailable."}` ||
				got.Headers["Access-Control-Allow-Origin"] != "*" ||
				got.Headers["Access-Control-Allow-Headers"] != "*" ||
				got.Headers["Cache-Control"] != "no-store" ||
				got.Headers["Retry-After"] != "60" {
				t.Fatalf("unexpected response: %+v", got)
			}
			if tc.source != nil && !body.closed {
				t.Fatal("failed read left the S3 body open")
			}
		})
	}
	if remaining := oversized.Len(); remaining != 1 {
		t.Fatalf("read exceeded its limit, input bytes remaining: %d", remaining)
	}
}

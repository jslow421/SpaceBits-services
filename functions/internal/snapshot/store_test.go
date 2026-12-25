package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type fakeS3 struct {
	object *s3.GetObjectOutput
	get    *s3.GetObjectInput
	getErr error
	put    *s3.PutObjectInput
	putErr error
}

func (f *fakeS3) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.get = input
	return f.object, f.getErr
}

func (f *fakeS3) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.put = input
	return &s3.PutObjectOutput{}, f.putErr
}

type trackedBody struct {
	io.Reader
	closeErr error
	closed   bool
}

func (b *trackedBody) Close() error {
	b.closed = true
	return b.closeErr
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestStoreLoad(t *testing.T) {
	const etag = `"version"`
	data := `"` + strings.Repeat("a", MaxBytes-2) + `"`
	body := &trackedBody{Reader: strings.NewReader(data)}
	client := &fakeS3{object: &s3.GetObjectOutput{Body: body, ETag: aws.String(etag)}}

	got, gotETag, err := NewStore(client, "data", "feed.json").Load(context.Background())
	if err != nil || string(got) != data || gotETag != etag || !body.closed {
		t.Fatalf("Load returned %d bytes, ETag %q, error %v, body closed %t", len(got), gotETag, err, body.closed)
	}
	if aws.ToString(client.get.Bucket) != "data" || aws.ToString(client.get.Key) != "feed.json" {
		t.Fatalf("unexpected get location: %v", client.get)
	}
}

func TestStoreLoadAllowsConditionalCreate(t *testing.T) {
	for _, code := range []string{"AccessDenied", "NoSuchKey", "NotFound"} {
		t.Run(code, func(t *testing.T) {
			client := &fakeS3{getErr: fmt.Errorf("get failed: %w", &smithy.GenericAPIError{Code: code})}
			store := NewStore(client, "data", "feed.json")
			body, etag, err := store.Load(context.Background())
			if body != nil || etag != "" || err != nil {
				t.Fatalf("Load returned %q, %q, %v", body, etag, err)
			}
			if err := store.Save(context.Background(), []byte(`{}`), etag); err != nil {
				t.Fatal(err)
			}
			if aws.ToString(client.put.IfNoneMatch) != "*" || client.put.IfMatch != nil {
				t.Fatal("expected a conditional create")
			}
		})
	}
}

func TestStoreLoadPropagatesGetError(t *testing.T) {
	failure := &smithy.GenericAPIError{Code: "ServiceUnavailable"}
	client := &fakeS3{getErr: failure}
	body, etag, err := NewStore(client, "data", "feed.json").Load(context.Background())
	if body != nil || etag != "" || !errors.Is(err, failure) {
		t.Fatalf("Load returned %q, %q, %v", body, etag, err)
	}
}

func TestStoreLoadRejectsUnusableObjects(t *testing.T) {
	failure := errors.New("stream failed")
	oversized := strings.NewReader(strings.Repeat("a", MaxBytes+2))
	for _, tc := range []struct {
		name     string
		reader   io.Reader
		etag     *string
		closeErr error
		wantErr  error
	}{
		{name: "missing ETag", reader: strings.NewReader(`{}`)},
		{name: "oversized", reader: oversized, etag: aws.String(`"version"`)},
		{name: "read failure", reader: failingReader{failure}, etag: aws.String(`"version"`), wantErr: failure},
		{name: "close failure", reader: strings.NewReader(`{}`), etag: aws.String(`"version"`), closeErr: failure, wantErr: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedBody{Reader: tc.reader, closeErr: tc.closeErr}
			client := &fakeS3{object: &s3.GetObjectOutput{Body: body, ETag: tc.etag}}
			got, etag, err := NewStore(client, "data", "feed.json").Load(context.Background())
			if got != nil || etag != "" || err == nil || !body.closed {
				t.Fatalf("Load returned %d bytes, ETag %q, error %v, body closed %t", len(got), etag, err, body.closed)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Load returned %v, want %v", err, tc.wantErr)
			}
		})
	}
	if oversized.Len() != 1 {
		t.Fatalf("oversized stream has %d bytes remaining, want 1", oversized.Len())
	}
}

func TestStoreSaveUsesETag(t *testing.T) {
	const etag = `"version"`
	data := `"` + strings.Repeat("a", MaxBytes-2) + `"`
	client := &fakeS3{}
	if err := NewStore(client, "data", "feed.json").Save(context.Background(), []byte(data), etag); err != nil {
		t.Fatal(err)
	}
	put := client.put
	if aws.ToString(put.Bucket) != "data" || aws.ToString(put.Key) != "feed.json" ||
		aws.ToString(put.ContentType) != "application/json" || aws.ToString(put.IfMatch) != etag || put.IfNoneMatch != nil {
		t.Fatalf("unexpected put input: %+v", put)
	}
	body, err := io.ReadAll(put.Body)
	if err != nil || string(body) != data {
		t.Fatalf("put body has %d bytes, error %v", len(body), err)
	}
}

func TestStoreSaveRejectsInvalidBodies(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{name: "invalid JSON", body: []byte(`{`)},
		{name: "oversized", body: []byte(`"` + strings.Repeat("a", MaxBytes-1) + `"`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeS3{}
			err := NewStore(client, "data", "feed.json").Save(context.Background(), tc.body, "")
			if err == nil || client.put != nil {
				t.Fatal("expected body rejection before the S3 request")
			}
		})
	}
}

func TestStoreSavePropagatesWriteConflict(t *testing.T) {
	failure := &smithy.GenericAPIError{Code: "PreconditionFailed"}
	client := &fakeS3{putErr: failure}
	if err := NewStore(client, "data", "feed.json").Save(context.Background(), []byte(`{}`), ""); !errors.Is(err, failure) {
		t.Fatalf("Save returned %v, want %v", err, failure)
	}
}

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const (
	testNASAKey    = "test-NASA-key +/"
	testParameter  = "/space_cloud/keys/nasa_api_key"
	testFeed       = `{"links":{"self":"http://api.nasa.gov/neo/rest/v1/feed?start_date=2026-12-24&api_key=test-NASA-key"},"element_count":0,"near_earth_objects":{"2026-12-24":[]}}`
	testObjectPath = "near_earth_objects.json"
)

type parameterFunc func(context.Context, *ssm.GetParameterInput) (*ssm.GetParameterOutput, error)

func (f parameterFunc) GetParameter(ctx context.Context, input *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	return f(ctx, input)
}

type objectWriterFunc func(context.Context, *s3.PutObjectInput) (*s3.PutObjectOutput, error)

func (f objectWriterFunc) PutObject(ctx context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	return f(ctx, input)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCollectWritesSanitizedSnapshotAcrossMidnight(t *testing.T) {
	start := time.Date(2026, 12, 24, 23, 59, 59, 0, time.UTC)
	c := testCollector(t)
	var clockReads int
	c.now = func() time.Time {
		defer func() { clockReads++ }()
		return start.Add(time.Duration(clockReads) * 2 * time.Second)
	}
	c.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		query := request.URL.Query()
		if request.URL.Host != "api.nasa.gov" || request.URL.Scheme != "https" ||
			query.Get("api_key") != testNASAKey || query.Get("start_date") != "2026-12-24" || query.Get("end_date") != "2026-12-24" {
			t.Fatal("incorrect NASA request")
		}
		if deadline, ok := request.Context().Deadline(); !ok || time.Until(deadline) > collectionTimeout {
			t.Fatal("missing collection deadline")
		}
		return testResponse(http.StatusOK, testFeed), nil
	})

	var writes int
	c.s3 = objectWriterFunc(func(_ context.Context, input *s3.PutObjectInput) (*s3.PutObjectOutput, error) {
		writes++
		if aws.ToString(input.Bucket) != c.bucket || aws.ToString(input.Key) != testObjectPath || aws.ToString(input.ContentType) != "application/json" {
			t.Fatal("incorrect S3 write")
		}
		body, err := io.ReadAll(input.Body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "test-NASA-key") || !strings.Contains(string(body), "2026-12-25 00:00:01 UTC") {
			t.Fatal("snapshot did not have a safe URL and fresh UTC timestamp")
		}
		return &s3.PutObjectOutput{}, nil
	})
	if err := c.collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if writes != 1 {
		t.Fatalf("got %d writes, want 1", writes)
	}
}

func TestCollectorDoesNotWriteOnUpstreamFailure(t *testing.T) {
	for _, test := range []struct {
		name      string
		transport roundTripFunc
	}{
		{"redirect", func(_ *http.Request) (*http.Response, error) {
			response := testResponse(http.StatusFound, "")
			response.Header.Set("Location", "https://example.invalid/")
			return response, nil
		}},
		{"transport error", func(request *http.Request) (*http.Response, error) {
			return nil, errors.New(request.URL.String())
		}},
		{"bad response", func(_ *http.Request) (*http.Response, error) {
			return testResponse(http.StatusOK, testNASAKey), nil
		}},
		{"unexpected key echo", func(_ *http.Request) (*http.Response, error) {
			body := strings.Replace(testFeed, "start_date=2026-12-24", "unexpected="+url.QueryEscape(testNASAKey), 1)
			return testResponse(http.StatusOK, body), nil
		}},
		{"oversize response", func(_ *http.Request) (*http.Response, error) {
			return testResponse(http.StatusOK, strings.Repeat("0", snapshot.MaxBytes+1)), nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := testCollector(t)
			var requests int
			c.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				requests++
				return test.transport(request)
			})
			err := c.collect(context.Background())
			if err == nil || strings.Contains(err.Error(), "test-NASA-key") {
				t.Fatal("expected a safe collection error")
			}
			if requests != 1 {
				t.Fatalf("got %d requests, want 1", requests)
			}
		})
	}
}

func TestCollectorDoesNotWriteOversizeEncodedSnapshot(t *testing.T) {
	c := testCollector(t)
	// Encoding HTML-sensitive characters can expand a valid upstream response.
	body := strings.Replace(testFeed, "start_date=2026-12-24", "filter="+strings.Repeat("<", snapshot.MaxBytes/5), 1)
	if len(body) > snapshot.MaxBytes {
		t.Fatal("test did not exercise the encoded snapshot limit")
	}
	c.http.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, body), nil
	})
	if err := c.collect(context.Background()); err == nil || err.Error() != "NEO snapshot exceeds size limit" {
		t.Fatalf("expected encoded snapshot size error, got %v", err)
	}
}

func TestCollectorDoesNotWriteWhenKeyUnavailable(t *testing.T) {
	c := testCollector(t)
	c.ssm = parameterFunc(func(_ context.Context, _ *ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
		return nil, errors.New(testNASAKey)
	})
	c.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		t.Fatal("unexpected upstream request")
		return nil, nil
	})
	if err := c.collect(context.Background()); err == nil || strings.Contains(err.Error(), "test-NASA-key") {
		t.Fatal("expected a safe key retrieval error")
	}
}

func TestCollectorPropagatesWriteFailure(t *testing.T) {
	c := testCollector(t)
	c.http.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, testFeed), nil
	})
	writeError := errors.New("S3 write failed")
	c.s3 = objectWriterFunc(func(_ context.Context, _ *s3.PutObjectInput) (*s3.PutObjectOutput, error) {
		return nil, writeError
	})
	if err := c.collect(context.Background()); !errors.Is(err, writeError) {
		t.Fatalf("expected a write failure, got %v", err)
	}
}

func testCollector(t *testing.T) collector {
	t.Helper()
	return collector{
		http: newNASAClient(),
		ssm: parameterFunc(func(ctx context.Context, input *ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
			if input.Name == nil || *input.Name != testParameter || !aws.ToBool(input.WithDecryption) {
				t.Fatal("expected exact SSM key lookup with decryption")
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing SSM deadline")
			}
			return &ssm.GetParameterOutput{Parameter: &types.Parameter{Value: aws.String(testNASAKey)}}, nil
		}),
		s3: objectWriterFunc(func(_ context.Context, _ *s3.PutObjectInput) (*s3.PutObjectOutput, error) {
			t.Fatal("unexpected write after failure")
			return nil, nil
		}),
		bucket:      "test-bucket",
		key:         testObjectPath,
		keyLocation: testParameter,
		now: func() time.Time {
			return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
		},
	}
}

func testResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

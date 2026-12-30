package feedreader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const readTimeout = 8 * time.Second

type objectReader interface {
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type reader struct {
	client       objectReader
	bucket       string
	key          string
	allowHeaders string
	maxAge       time.Duration
	transform    transformFunc
}

type transformFunc func(data []byte, lastModified *time.Time) ([]byte, error)

func ignoreLastModified(transform func([]byte) ([]byte, error)) transformFunc {
	return func(data []byte, _ *time.Time) ([]byte, error) { return transform(data) }
}

// DefaultMaxAge is how long clients may cache a successful feed response.
const DefaultMaxAge = 5 * time.Minute

// Start serves a stored JSON feed through API Gateway. The transform validates
// the feed and encodes the corresponding response body. Clients may cache a
// successful response for maxAge.
func Start(allowHeaders string, maxAge time.Duration, transform func([]byte) ([]byte, error)) {
	StartWithLastModified(allowHeaders, maxAge, ignoreLastModified(transform))
}

// StartWithLastModified is like Start, but the transform also receives the time
// the stored object was last written, or nil if S3 does not report it.
func StartWithLastModified(allowHeaders string, maxAge time.Duration, transform func(data []byte, lastModified *time.Time) ([]byte, error)) {
	bucket, key := os.Getenv("BUCKET_NAME"), os.Getenv("FILE_NAME")
	if bucket == "" || key == "" {
		log.Fatal("BUCKET_NAME and FILE_NAME are required")
	}
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	handler := reader{
		client: s3.NewFromConfig(cfg), bucket: bucket, key: key,
		allowHeaders: allowHeaders, maxAge: maxAge, transform: transform,
	}
	lambda.Start(func(ctx context.Context, _ events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
		return handler.serve(ctx), nil
	})
}

func (r reader) serve(ctx context.Context) events.APIGatewayProxyResponse {
	headers := map[string]string{
		"Access-Control-Allow-Origin":  "*",
		"Access-Control-Allow-Methods": "GET",
		"Content-Type":                 "application/json",
	}
	if r.allowHeaders != "" {
		headers["Access-Control-Allow-Headers"] = r.allowHeaders
	}
	body, err := r.load(ctx)
	if err == nil {
		headers["Cache-Control"] = fmt.Sprintf("public, max-age=%d", int(r.maxAge.Seconds()))
		return events.APIGatewayProxyResponse{
			StatusCode: http.StatusOK, Headers: headers, Body: string(body),
		}
	}
	log.Printf("feed %s unavailable: %v", r.key, err)
	headers["Cache-Control"] = "no-store"
	headers["Retry-After"] = "60"
	return events.APIGatewayProxyResponse{
		StatusCode: http.StatusServiceUnavailable,
		Headers:    headers,
		Body:       `{"error":"Feed is temporarily unavailable."}`,
	}
}

func (r reader) load(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	object, err := r.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &r.bucket, Key: &r.key})
	if err != nil {
		return nil, err
	}
	defer object.Body.Close()
	body, err := io.ReadAll(io.LimitReader(object.Body, snapshot.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > snapshot.MaxBytes {
		return nil, errors.New("snapshot exceeds read limit")
	}
	response, err := r.transform(body, object.LastModified)
	if err != nil || !json.Valid(response) {
		// Feed errors may contain portions of the source data.
		return nil, errors.New("invalid feed snapshot")
	}
	return response, nil
}

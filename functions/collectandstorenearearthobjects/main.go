package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/jslow421/SpaceBits-services/functions/internal/neo"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const (
	neoFeedURL        = "https://api.nasa.gov/neo/rest/v1/feed"
	collectionTimeout = 25 * time.Second
)

type parameterReader interface {
	GetParameter(context.Context, *ssm.GetParameterInput, ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
}

type objectWriter interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type collector struct {
	http        *http.Client
	ssm         parameterReader
	s3          objectWriter
	bucket      string
	key         string
	keyLocation string
	now         func() time.Time
}

func (c collector) collect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, collectionTimeout)
	defer cancel()

	start := c.now()
	parameter, err := c.ssm.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           &c.keyLocation,
		WithDecryption: aws.Bool(true),
	})
	if err != nil || parameter == nil || parameter.Parameter == nil || aws.ToString(parameter.Parameter.Value) == "" {
		return errors.New("read NASA API key from SSM")
	}

	apiKey := *parameter.Parameter.Value
	body, err := fetchFeed(ctx, c.http, start, apiKey)
	if err != nil {
		return err
	}
	data, err := neo.SnapshotFromFeed(body, start, c.now())
	if err != nil {
		return err
	}
	if len(data) > snapshot.MaxBytes {
		return errors.New("NEO snapshot exceeds size limit")
	}
	if containsCredential(data, apiKey) {
		return errors.New("unexpected credential in NASA feed")
	}
	_, err = c.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      &c.bucket,
		Key:         &c.key,
		Body:        bytes.NewReader(data),
		ContentType: aws.String("application/json"),
	})
	if err != nil {
		return fmt.Errorf("store NEO snapshot: %w", err)
	}
	return nil
}

func containsCredential(body []byte, key string) bool {
	// Guard against an unexpected key echo outside the known link parameters.
	for _, value := range []string{key, url.QueryEscape(key), url.PathEscape(key)} {
		encoded, _ := json.Marshal(value)
		if bytes.Contains(body, encoded[1:len(encoded)-1]) {
			return true
		}
	}
	return false
}

func fetchFeed(ctx context.Context, client *http.Client, start time.Time, key string) ([]byte, error) {
	date := start.UTC().Format(time.DateOnly)
	query := url.Values{
		"start_date": {date},
		"end_date":   {date},
		"api_key":    {key},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, neoFeedURL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("build NASA feed request")
	}
	request.Header.Set("Accept", "application/json")

	response, err := client.Do(request)
	if err != nil {
		// The HTTP error can include the request URL and its API key.
		return nil, errors.New("fetch NASA feed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch NASA feed: unexpected HTTP status %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, snapshot.MaxBytes+1))
	if err != nil {
		return nil, errors.New("read NASA feed response")
	}
	if len(body) > snapshot.MaxBytes {
		return nil, errors.New("NASA feed response exceeds size limit")
	}
	return body, nil
}

func newNASAClient() *http.Client {
	return &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func main() {
	bucket, key, keyLocation := os.Getenv("BUCKET_NAME"), os.Getenv("FILE_NAME"), os.Getenv("KEY_LOCATION")
	if bucket == "" || key == "" || keyLocation == "" {
		log.Fatal("BUCKET_NAME, FILE_NAME and KEY_LOCATION are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cfg, err := config.LoadDefaultConfig(ctx)
	cancel()
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	c := collector{
		http:        newNASAClient(),
		ssm:         ssm.NewFromConfig(cfg),
		s3:          s3.NewFromConfig(cfg),
		bucket:      bucket,
		key:         key,
		keyLocation: keyLocation,
		now:         time.Now,
	}
	lambda.Start(c.collect)
}

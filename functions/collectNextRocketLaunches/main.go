package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const launchURL = "https://fdo.rocketlaunch.live/json/launches/next/5"

type objectWriter interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type collector struct {
	http   *http.Client
	s3     objectWriter
	url    string
	bucket string
	key    string
}

func (c collector) collect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	snapshot, err := fetchLaunches(ctx, c.http, c.url)
	if err != nil {
		return err
	}
	_, err = c.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(c.key),
		Body:        bytes.NewReader(snapshot),
		ContentType: aws.String("application/json"),
	})
	if err != nil {
		return fmt.Errorf("store launch snapshot: %w", err)
	}
	return nil
}

func fetchLaunches(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build launch request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch launches: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch launches: unexpected HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, snapshot.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read launch response: %w", err)
	}
	if len(body) > snapshot.MaxBytes {
		return nil, errors.New("launch response exceeds size limit")
	}
	payload, err := normalizeLaunches(body)
	if err != nil {
		return nil, fmt.Errorf("invalid launch response: %w", err)
	}
	if len(payload) > snapshot.MaxBytes {
		return nil, errors.New("encoded launch snapshot exceeds size limit")
	}
	return payload, nil
}

func main() {
	bucket, key := os.Getenv("DATA_BUCKET"), os.Getenv("BUCKET_KEY")
	if bucket == "" || key == "" {
		log.Fatal("DATA_BUCKET and BUCKET_KEY are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cfg, err := config.LoadDefaultConfig(ctx)
	cancel()
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	c := collector{
		http:   &http.Client{Timeout: 12 * time.Second},
		s3:     s3.NewFromConfig(cfg),
		url:    launchURL,
		bucket: bucket,
		key:    key,
	}
	lambda.Start(c.collect)
}

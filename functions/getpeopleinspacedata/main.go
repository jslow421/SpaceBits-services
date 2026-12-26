package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/people"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const launchLibraryURL = "https://ll.thespacedevs.com/2.3.0"

type objectWriter interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type collector struct {
	http   *http.Client
	apiURL string
	s3     objectWriter
	bucket string
	key    string
	now    func() time.Time
}

func (c collector) collect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	roster, err := fetchRoster(ctx, c.http, c.apiURL, c.now())
	if err != nil {
		return err
	}
	payload, err := json.Marshal(people.Snapshot{
		UpdateTime: c.now().UTC().Format(people.TimestampLayout),
		People:     roster,
	})
	if err != nil {
		return fmt.Errorf("encode people snapshot: %w", err)
	}
	if len(payload) > snapshot.MaxBytes {
		return errors.New("people snapshot exceeds size limit")
	}
	_, err = c.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(c.key),
		Body:        bytes.NewReader(payload),
		ContentType: aws.String("application/json"),
	})
	if err != nil {
		return fmt.Errorf("store people snapshot: %w", err)
	}
	return nil
}

func main() {
	bucket, key := os.Getenv("BUCKET_NAME"), os.Getenv("FILE_NAME")
	if bucket == "" || key == "" {
		log.Fatal("BUCKET_NAME and FILE_NAME are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cfg, err := config.LoadDefaultConfig(ctx)
	cancel()
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	c := collector{
		http: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		apiURL: launchLibraryURL,
		s3:     s3.NewFromConfig(cfg),
		bucket: bucket,
		key:    key,
		now:    time.Now,
	}
	lambda.Start(c.collect)
}

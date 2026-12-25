package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
	"github.com/jslow421/SpaceBits-services/functions/internal/spaceweather"
)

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
	store := snapshot.NewStore(s3.NewFromConfig(cfg), bucket, key)
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	lambda.Start(func(ctx context.Context) error {
		return spaceweather.Collect(ctx, store, client, time.Now)
	})
}

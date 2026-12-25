package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/iss"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

func main() {
	bucket, key := os.Getenv("BUCKET_NAME"), os.Getenv("FILE_NAME")
	if bucket == "" || key == "" {
		log.Fatal("BUCKET_NAME and FILE_NAME are required")
	}
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	store := snapshot.NewStore(s3.NewFromConfig(cfg), bucket, key)
	collector := iss.NewCollector(store)
	lambda.Start(func(ctx context.Context) error {
		return collector.Collect(ctx, time.Now())
	})
}

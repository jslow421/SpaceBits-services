package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/jslow421/SpaceBits-services/functions/internal/deepspace"
)

type snapshotReader interface {
	Load(context.Context) (deepspace.Snapshot, string, error)
}

func readSnapshot(ctx context.Context, store snapshotReader) events.APIGatewayProxyResponse {
	headers := map[string]string{
		"Access-Control-Allow-Origin": "*",
		"Content-Type":                "application/json",
	}
	snapshot, _, err := store.Load(ctx)
	if err == nil {
		var payload []byte
		payload, err = json.Marshal(snapshot)
		if err == nil {
			headers["Cache-Control"] = "public, max-age=300"
			return events.APIGatewayProxyResponse{
				StatusCode: http.StatusOK, Headers: headers, Body: string(payload),
			}
		}
	}
	log.Printf("deep space snapshot unavailable: %v", err)
	headers["Cache-Control"] = "no-store"
	headers["Retry-After"] = "60"
	return events.APIGatewayProxyResponse{
		StatusCode: http.StatusServiceUnavailable,
		Headers:    headers,
		Body:       `{"error":"Deep space estimates are temporarily unavailable."}`,
	}
}

func main() {
	bucket, key := os.Getenv("BUCKET_NAME"), os.Getenv("FILE_NAME")
	if bucket == "" || key == "" {
		log.Fatal("BUCKET_NAME and FILE_NAME are required")
	}
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("load AWS configuration: %v", err)
	}
	store := deepspace.NewStore(s3.NewFromConfig(cfg), bucket, key)
	lambda.Start(func(ctx context.Context, _ events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
		return readSnapshot(ctx, store), nil
	})
}

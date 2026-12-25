package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type objectClient interface {
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// Store reads and conditionally publishes a feed snapshot in S3.
type Store struct {
	client objectClient
	bucket string
	key    string
}

func NewStore(client objectClient, bucket, key string) *Store {
	return &Store{client: client, bucket: bucket, key: key}
}

// Load returns the snapshot bytes and the ETag needed to replace them. An
// absent or inaccessible object returns nil bytes and an empty ETag so the
// caller can attempt a conditional creation.
func (s *Store) Load(ctx context.Context) ([]byte, string, error) {
	object, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &s.key})
	if err != nil {
		var apiError smithy.APIError
		if errors.As(err, &apiError) {
			switch apiError.ErrorCode() {
			case "AccessDenied", "NoSuchKey", "NotFound":
				return nil, "", nil
			}
		}
		return nil, "", fmt.Errorf("read snapshot: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(object.Body, MaxBytes+1))
	closeErr := object.Body.Close()
	if readErr != nil {
		return nil, "", fmt.Errorf("read snapshot body: %w", readErr)
	}
	if closeErr != nil {
		return nil, "", fmt.Errorf("close snapshot body: %w", closeErr)
	}
	if len(body) > MaxBytes {
		return nil, "", fmt.Errorf("snapshot exceeds %d bytes", MaxBytes)
	}
	etag := aws.ToString(object.ETag)
	if etag == "" {
		return nil, "", errors.New("snapshot has no S3 ETag")
	}
	return body, etag, nil
}

// Save replaces the snapshot with a matching ETag or creates it if etag is
// empty and the object does not exist.
func (s *Store) Save(ctx context.Context, body []byte, etag string) error {
	if len(body) > MaxBytes {
		return fmt.Errorf("snapshot exceeds %d bytes", MaxBytes)
	}
	if !json.Valid(body) {
		return errors.New("snapshot is not valid JSON")
	}
	input := &s3.PutObjectInput{
		Bucket:      &s.bucket,
		Key:         &s.key,
		Body:        bytes.NewReader(body),
		ContentType: aws.String("application/json"),
	}
	if etag == "" {
		// A missing object can return AccessDenied without ListBucket. This
		// condition also protects an existing object when read access is denied.
		input.IfNoneMatch = aws.String("*")
	} else {
		input.IfMatch = &etag
	}
	if _, err := s.client.PutObject(ctx, input); err != nil {
		return fmt.Errorf("publish snapshot: %w", err)
	}
	return nil
}

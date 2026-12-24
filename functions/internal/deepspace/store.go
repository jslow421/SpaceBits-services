package deepspace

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

const maxSnapshotBytes = 64 * 1024

var errSnapshotUnreadable = errors.New("snapshot is missing or inaccessible")

type objectClient interface {
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type Store struct {
	client objectClient
	bucket string
	key    string
}

func NewStore(client objectClient, bucket, key string) *Store {
	return &Store{client: client, bucket: bucket, key: key}
}

func (s *Store) Load(ctx context.Context) (Snapshot, string, error) {
	object, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &s.key})
	if err != nil {
		var apiError smithy.APIError
		if errors.As(err, &apiError) {
			switch apiError.ErrorCode() {
			case "AccessDenied", "NoSuchKey", "NotFound":
				return Snapshot{}, "", fmt.Errorf("%w: %w", errSnapshotUnreadable, err)
			}
		}
		return Snapshot{}, "", fmt.Errorf("read snapshot: %w", err)
	}
	defer object.Body.Close()
	body, err := readBounded(object.Body, maxSnapshotBytes)
	if err != nil {
		return Snapshot{}, "", fmt.Errorf("read snapshot body: %w", err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return Snapshot{}, "", fmt.Errorf("decode snapshot: %w", err)
	}
	if err := snapshot.validate(); err != nil {
		return Snapshot{}, "", err
	}
	if etag := aws.ToString(object.ETag); etag != "" {
		return snapshot, etag, nil
	}
	return Snapshot{}, "", fmt.Errorf("snapshot has no S3 ETag")
}

func (s *Store) save(ctx context.Context, snapshot Snapshot, etag string) error {
	if err := snapshot.validate(); err != nil {
		return err
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	input := &s3.PutObjectInput{
		Bucket:      &s.bucket,
		Key:         &s.key,
		Body:        bytes.NewReader(body),
		ContentType: aws.String("application/json"),
	}
	if etag == "" {
		// S3 can return AccessDenied for a missing object without ListBucket.
		// This condition also protects an existing object when read access is denied.
		input.IfNoneMatch = aws.String("*")
	} else {
		input.IfMatch = &etag
	}
	if _, err := s.client.PutObject(ctx, input); err != nil {
		return fmt.Errorf("publish snapshot: %w", err)
	}
	return nil
}

func readBounded(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return body, nil
}

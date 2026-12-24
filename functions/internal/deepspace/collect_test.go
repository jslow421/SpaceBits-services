package deepspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type fetcherFunc func(context.Context, Spacecraft, time.Time) (*Estimate, error)

func (f fetcherFunc) Fetch(ctx context.Context, craft Spacecraft, epoch time.Time) (*Estimate, error) {
	return f(ctx, craft, epoch)
}

type fakeS3 struct {
	body     string
	readErr  error
	writeErr error
	put      *s3.PutObjectInput
	saved    Snapshot
	t        *testing.T
}

func (f *fakeS3) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.checkLocation(input.Bucket, input.Key)
	if f.readErr != nil {
		return nil, f.readErr
	}
	return &s3.GetObjectOutput{
		Body: io.NopCloser(strings.NewReader(f.body)),
		ETag: aws.String(`"etag"`),
	}, nil
}

func (f *fakeS3) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.checkLocation(input.Bucket, input.Key)
	f.put = input
	if f.writeErr != nil {
		return nil, f.writeErr
	}
	if err := json.NewDecoder(input.Body).Decode(&f.saved); err != nil {
		f.t.Fatal(err)
	}
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeS3) checkLocation(bucket, key *string) {
	f.t.Helper()
	if aws.ToString(bucket) != "data" || aws.ToString(key) != "deep-space.json" {
		f.t.Fatalf("unexpected S3 target: %s/%s", aws.ToString(bucket), aws.ToString(key))
	}
}

func testEstimate(epoch time.Time) *Estimate {
	return &Estimate{
		AsOfUTC: epoch, FetchedAtUTC: epoch.Add(time.Hour), DistanceAU: 7,
		OneWayLightTimeSeconds: 3000, SunRelativeSpeedKmS: 15,
	}
}

func TestCollectKeepsPriorEstimateOnPartialFailure(t *testing.T) {
	prior := newSnapshot()
	prior.Spacecraft[0].Estimate = testEstimate(fixtureEpoch.AddDate(0, 0, -1))
	prior.Spacecraft[2].Estimate = testEstimate(fixtureEpoch)
	raw, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	client := &fakeS3{t: t, body: string(raw)}
	timeout := errors.New("simulated timeout")
	var calls []string
	horizons := fetcherFunc(func(_ context.Context, craft Spacecraft, epoch time.Time) (*Estimate, error) {
		calls = append(calls, craft.ID)
		if !epoch.Equal(fixtureEpoch) {
			t.Fatalf("unexpected UTC epoch: %s", epoch)
		}
		if craft.ID == "voyager-1" {
			return nil, timeout
		}
		return testEstimate(epoch), nil
	})
	local := time.FixedZone("Central", -6*60*60)
	err = Collect(context.Background(), NewStore(client, "data", "deep-space.json"), horizons, fixtureEpoch.Add(time.Hour).In(local))
	if !errors.Is(err, timeout) {
		t.Fatalf("partial failure must be reported: %v", err)
	}
	if !reflect.DeepEqual(calls, []string{"voyager-1", "voyager-2"}) {
		t.Fatal("unexpected request sequence", calls)
	}
	if client.put == nil || aws.ToString(client.put.IfMatch) != `"etag"` || client.put.IfNoneMatch != nil {
		t.Fatal("existing snapshot was not updated conditionally")
	}
	if !reflect.DeepEqual(client.saved.Spacecraft[0], prior.Spacecraft[0]) ||
		!reflect.DeepEqual(client.saved.Spacecraft[2], prior.Spacecraft[2]) ||
		!reflect.DeepEqual(client.saved.Spacecraft[1].Estimate, testEstimate(fixtureEpoch)) {
		t.Fatalf("unexpected merged snapshot: %+v", client.saved)
	}
}

func TestCollectFirstSnapshotWithoutListBucket(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDenied", Message: "Cannot list the bucket"}
	client := &fakeS3{t: t, readErr: denied}
	horizons := fetcherFunc(func(_ context.Context, craft Spacecraft, epoch time.Time) (*Estimate, error) {
		if craft.ID != "voyager-1" {
			return nil, errors.New("temporarily unavailable")
		}
		return testEstimate(epoch), nil
	})
	err := Collect(context.Background(), NewStore(client, "data", "deep-space.json"), horizons, fixtureEpoch)
	if err == nil || client.put == nil || aws.ToString(client.put.IfNoneMatch) != "*" || client.put.IfMatch != nil {
		t.Fatalf("initial write must refuse to overwrite an existing snapshot, got err=%v input=%+v", err, client.put)
	}
	if len(client.saved.Spacecraft) != 3 || client.saved.Spacecraft[0].Estimate == nil ||
		client.saved.Spacecraft[1].Estimate != nil || client.saved.Spacecraft[2].Estimate != nil {
		t.Fatalf("unexpected initial snapshot %+v", client.saved)
	}
}

func TestCollectBackoffAndWriteFailure(t *testing.T) {
	missing := &smithy.GenericAPIError{Code: "NoSuchKey"}
	store := &fakeS3{t: t, readErr: missing}
	calls := 0
	rateLimited := fetcherFunc(func(context.Context, Spacecraft, time.Time) (*Estimate, error) {
		calls++
		return nil, errBackOff
	})
	if err := Collect(context.Background(), NewStore(store, "data", "deep-space.json"), rateLimited, fixtureEpoch); !errors.Is(err, errBackOff) ||
		calls != 1 || store.put != nil {
		t.Fatalf("upstream backoff should stop without overwriting the object, got err=%v calls=%d", err, calls)
	}

	conflict := &smithy.GenericAPIError{Code: "PreconditionFailed"}
	store.writeErr = conflict
	ok := fetcherFunc(func(_ context.Context, _ Spacecraft, epoch time.Time) (*Estimate, error) {
		return testEstimate(epoch), nil
	})
	if err := Collect(context.Background(), NewStore(store, "data", "deep-space.json"), ok, fixtureEpoch); !errors.Is(err, conflict) {
		t.Fatalf("write conflict must be reported: %v", err)
	}
}

func TestCorruptStoredSnapshotPreventsRefresh(t *testing.T) {
	client := &fakeS3{t: t, body: `{"schemaVersion":1,"spacecraft":[]}`}
	horizons := fetcherFunc(func(context.Context, Spacecraft, time.Time) (*Estimate, error) {
		t.Fatal("must stop before requesting estimates")
		return nil, nil
	})
	if err := Collect(context.Background(), NewStore(client, "data", "deep-space.json"), horizons, fixtureEpoch); err == nil || client.put != nil {
		t.Fatalf("corrupt snapshot should not be overwritten: %v", err)
	}
}

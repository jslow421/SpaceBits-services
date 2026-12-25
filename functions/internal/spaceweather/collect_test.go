package spaceweather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type testStore struct {
	t       *testing.T
	data    []byte
	etag    string
	loadErr error
	saveErr error
	writes  int
}

func (s *testStore) Load(ctx context.Context) ([]byte, string, error) {
	s.checkDeadline(ctx)
	return s.data, s.etag, s.loadErr
}

func (s *testStore) Save(ctx context.Context, data []byte, etag string) error {
	s.checkDeadline(ctx)
	if etag != s.etag || len(data) > snapshot.MaxBytes {
		s.t.Fatalf("invalid save arguments: ETag %q, size %d", etag, len(data))
	}
	s.writes++
	if s.saveErr != nil {
		return s.saveErr
	}
	s.data = data
	s.etag = "saved"
	return nil
}

func (s *testStore) checkDeadline(ctx context.Context) {
	s.t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > storageTimeout {
		s.t.Fatal("unbounded S3 call")
	}
}

func TestCollectPreservesLastGoodAndPublishesPartialRefresh(t *testing.T) {
	rawAurora, rawKp := auroraFixture(t), kpFixture(t)
	auroraNow := capturedAt
	kpNow := capturedAt
	var now time.Time
	feeds := map[string][]byte{AuroraURL: rawAurora, KpURL: rawKp}
	client := &http.Client{Transport: transportFunc(func(request *http.Request) (*http.Response, error) {
		deadline, bounded := request.Context().Deadline()
		if !bounded || time.Until(deadline) > requestTimeout ||
			request.Method != http.MethodGet || request.Header.Get("Accept") != "application/json" {
			t.Fatal("unexpected or unbounded NOAA request")
		}
		url := request.URL.String()
		data, exists := feeds[url]
		if !exists {
			t.Fatalf("unexpected NOAA URL %q", url)
		}
		now = kpNow
		if url == AuroraURL {
			now = auroraNow
		}
		if data == nil {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	clock := func() time.Time { return now }

	store := &testStore{t: t}
	if err := Collect(t.Context(), store, client, clock); err != nil {
		t.Fatal(err)
	}
	var first Snapshot
	if err := json.Unmarshal(store.data, &first); err != nil {
		t.Fatal(err)
	}
	if err := first.Validate(); err != nil || first.Aurora == nil || first.Geomagnetic == nil {
		t.Fatalf("initial snapshot incomplete or invalid: %v", err)
	}
	firstBody := store.data

	feeds[AuroraURL] = nil
	kpNow = kpNow.Add(time.Minute)
	store.saveErr = errors.New("conditional write failed")
	if err := Collect(t.Context(), store, client, clock); !errors.Is(err, store.saveErr) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected both upstream and write failures, got %v", err)
	}
	if !bytes.Equal(store.data, firstBody) {
		t.Fatal("failed write changed snapshot")
	}

	store.saveErr = nil
	if err := Collect(t.Context(), store, client, clock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected partial refresh error, got %v", err)
	}
	var second Snapshot
	if err := json.Unmarshal(store.data, &second); err != nil {
		t.Fatal(err)
	}
	if second.Aurora == nil || second.Geomagnetic == nil {
		t.Fatal("partial refresh lost a product")
	}
	if *second.Aurora != *first.Aurora || !second.Geomagnetic.FetchedAtUTC.Equal(kpNow) ||
		!second.Geomagnetic.ExpiresAtUTC.Equal(first.Geomagnetic.ExpiresAtUTC) {
		t.Fatal("partial refresh did not retain the aurora and Kp source expiry")
	}

	feeds[KpURL] = []byte(`{}`)
	if err := Collect(t.Context(), store, client, clock); err == nil || store.writes != 3 {
		t.Fatalf("total upstream failure should skip writing: writes %d, error %v", store.writes, err)
	}

	feeds[KpURL] = rawKp
	kpNow = kpNow.Add(-time.Minute)
	if err := Collect(t.Context(), store, client, clock); err == nil || !strings.Contains(err.Error(), "predates") || store.writes != 3 {
		t.Fatalf("older refresh should skip writing: writes %d, error %v", store.writes, err)
	}

	store.data = bytes.Replace(store.data, []byte(`"schemaVersion":1,`), nil, 1)
	kpNow = kpNow.Add(time.Minute)
	if err := Collect(t.Context(), store, client, clock); err == nil || !strings.Contains(err.Error(), "validate stored") || store.writes != 3 {
		t.Fatalf("invalid snapshot should stop the refresh: writes %d, error %v", store.writes, err)
	}

	store = &testStore{t: t}
	if err := Collect(t.Context(), store, client, clock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("initial partial refresh should report the upstream failure, got %v", err)
	}
	var partial Snapshot
	if err := json.Unmarshal(store.data, &partial); err != nil {
		t.Fatal(err)
	}
	if store.writes != 1 || partial.Aurora != nil || partial.Geomagnetic == nil {
		t.Fatal("initial partial refresh did not save the available product")
	}
}

func TestFetchRejectsOversizedResponseAndHTTPFailure(t *testing.T) {
	for status, want := range map[int]string{http.StatusOK: "exceeds size limit", http.StatusTooManyRequests: "429"} {
		client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("too large"))}, nil
		})}
		if _, err := fetch(t.Context(), client, KpURL, 4); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("HTTP %d: got %v, want %q", status, err, want)
		}
	}
}

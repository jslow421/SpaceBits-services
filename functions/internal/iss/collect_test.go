package iss

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	body    []byte
	etag    string
	saved   []byte
	saveErr error
}

func (s *fakeStore) Load(context.Context) ([]byte, string, error) { return s.body, s.etag, nil }

func (s *fakeStore) Save(_ context.Context, body []byte, etag string) error {
	if s.etag != etag {
		return errors.New("stored ETag was not used")
	}
	s.saved = body
	return s.saveErr
}

func TestCollectAndServeNASAFormat(t *testing.T) {
	now := time.Date(2026, time.December, 24, 6, 0, 0, 0, time.UTC)
	// An older issue can still provide enough usable coverage.
	generated := now.Add(-8 * 24 * time.Hour)
	start, stop := generated, now.Add(minForecast)
	store := &fakeStore{}
	collector := Collector{store: store, http: sourceClient(t, http.StatusOK, makeOEM(generated, start, stop)), url: SourceURL}
	if err := collector.Collect(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	body, err := Transform(store.saved, now)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, store.saved) {
		t.Fatal("reader changed the published snapshot")
	}
	s, err := decodeSnapshot(body)
	if err != nil || !s.SourceGeneratedAtUTC.Equal(generated) || !s.FetchedAtUTC.Equal(now) || !s.ValidUntilUTC.Equal(stop) {
		t.Fatalf("snapshot metadata = %+v, %v", s.Source, err)
	}
	if _, err := Transform(body, stop.Add(time.Nanosecond)); err == nil {
		t.Fatal("served an expired trajectory")
	}
}

func TestCollectPreservesCurrentTrajectory(t *testing.T) {
	now := time.Date(2026, time.December, 24, 6, 0, 0, 0, time.UTC)
	start, stop := now.Add(-time.Hour), now.Add(5*24*time.Hour)
	current, err := parseOEM(strings.NewReader(makeOEM(start, start, stop)), now)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		source   string
		status   int
		wantSave bool
		wantErr  bool
	}{
		{name: "newer generation", source: makeOEM(now, start, stop), status: 200, wantSave: true},
		{name: "same generation", source: makeOEM(start, start, stop), status: 200},
		{name: "older generation", source: makeOEM(start.Add(-time.Hour), start, stop), status: 200, wantErr: true},
		{name: "future validity", source: makeOEM(now, now.Add(time.Hour), stop), status: 200, wantErr: true},
		{name: "insufficient forecast", source: makeOEM(now, start, now.Add(24*time.Hour)), status: 200, wantErr: true},
		{name: "broken source", source: "unexpected html", status: 200, wantErr: true},
		{name: "unavailable source", status: 503, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{body: previous, etag: "existing-etag"}
			collector := Collector{store: store, http: sourceClient(t, tc.status, tc.source), url: SourceURL}
			err := collector.Collect(t.Context(), now)
			if (err != nil) != tc.wantErr || (store.saved != nil) != tc.wantSave {
				t.Fatalf("write attempted=%t, error=%v", store.saved != nil, err)
			}
		})
	}
	store := &fakeStore{body: previous, etag: "existing-etag", saveErr: errors.New("precondition failed")}
	collector := Collector{store: store, http: sourceClient(t, 200, makeOEM(now, start, stop)), url: SourceURL}
	if err := collector.Collect(t.Context(), now); !errors.Is(err, store.saveErr) {
		t.Fatalf("expected conditional write error, got %v", err)
	}
}

func TestTransformRejectsMalformedStoredVectors(t *testing.T) {
	for _, input := range []string{`[0,6800,0,0,0,7.7]`, `[0,6800,0,0,null,7.7,0]`, `[0,6800,0,0,0,7.7,0,0]`} {
		var v vector
		if err := json.Unmarshal([]byte(input), &v); err == nil {
			t.Errorf("accepted vector %s", input)
		}
	}
}

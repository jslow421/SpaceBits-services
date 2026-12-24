package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/jslow421/SpaceBits-services/functions/internal/deepspace"
)

type mockSnapshotReader struct {
	snapshot deepspace.Snapshot
	err      error
}

func (m mockSnapshotReader) Load(context.Context) (deepspace.Snapshot, string, error) {
	return m.snapshot, "", m.err
}

func TestReaderServesSnapshotWithPublicCORS(t *testing.T) {
	snapshot := deepspace.Snapshot{
		SchemaVersion: 1,
		Spacecraft: []deepspace.Spacecraft{
			{ID: "voyager-1", HorizonsID: -31, Estimate: &deepspace.Estimate{DistanceAU: 173}},
			{ID: "voyager-2", HorizonsID: -32},
		},
	}
	response := readSnapshot(context.Background(), mockSnapshotReader{snapshot: snapshot})
	if response.StatusCode != http.StatusOK || response.Headers["Access-Control-Allow-Origin"] != "*" ||
		response.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected response: %+v", response)
	}
	var body struct {
		SchemaVersion int              `json:"schemaVersion"`
		Spacecraft    []map[string]any `json:"spacecraft"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.SchemaVersion != 1 || len(body.Spacecraft) != 2 {
		t.Fatalf("unexpected body: %s", response.Body)
	}
	if estimate, exists := body.Spacecraft[1]["estimate"]; !exists || estimate != nil {
		t.Fatalf("missing estimate must be null: %s", response.Body)
	}
}

func TestReaderReturnsRetryable503WithoutInternalError(t *testing.T) {
	internal := errors.New("private storage failure")
	response := readSnapshot(context.Background(), mockSnapshotReader{err: internal})
	if response.StatusCode != http.StatusServiceUnavailable || response.Headers["Access-Control-Allow-Origin"] != "*" ||
		response.Headers["Cache-Control"] != "no-store" || response.Headers["Retry-After"] != "60" {
		t.Fatalf("unexpected response: %+v", response)
	}
	if response.Body != `{"error":"Deep space estimates are temporarily unavailable."}` {
		t.Fatalf("unexpected error body: %s", response.Body)
	}
}

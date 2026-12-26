package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestTransformServesCollectorSnapshot(t *testing.T) {
	data, err := os.ReadFile("../collectlaunchresults/testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, data); err != nil {
		t.Fatal(err)
	}
	got, err := transform(data)
	if err != nil || string(got) != want.String() {
		t.Fatalf("transform = %s, %v; want %s", got, err, want.String())
	}
}

func TestTransformRejectsInvalidSnapshots(t *testing.T) {
	const launch = `{"id":"a","name":"Launch","launched_at":"2026-12-24T11:30:00Z","outcome":"success"}`
	const updated = `"updated_at":"2026-12-25T01:05:22Z"`
	if _, err := transform([]byte(`{` + updated + `,"launches":[` + launch + `]}`)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{`,
		`null`,
		`{"launches":[` + launch + `]}`,
		`{` + updated + `}`,
		`{` + updated + `,"launches":[]}`,
		`{` + updated + `,"launches":[` + strings.Repeat(launch+",", 20) + launch + `]}`,
		`{` + updated + `,"launches":[` + strings.Replace(launch, `"a"`, `""`, 1) + `]}`,
		`{` + updated + `,"launches":[` + strings.Replace(launch, `"Launch"`, `""`, 1) + `]}`,
		`{` + updated + `,"launches":[` + strings.Replace(launch, `"success"`, `"scrubbed"`, 1) + `]}`,
		`{` + updated + `,"launches":[` + strings.Replace(launch, `"launched_at"`, `"other"`, 1) + `]}`,
	} {
		if got, err := transform([]byte(input)); err == nil {
			t.Errorf("transform(%s) = %s; want error", input, got)
		}
	}
}

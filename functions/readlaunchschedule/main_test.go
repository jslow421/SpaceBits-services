package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestTransformServesCollectorSnapshot(t *testing.T) {
	data, err := os.ReadFile("../collectlaunchschedule/testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, data); err != nil {
		t.Fatal(err)
	}
	got, err := transform(data)
	if err != nil || !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("transform = %s, %v; want %s", got, err, want.String())
	}
}

func TestTransformRejectsInvalidSnapshots(t *testing.T) {
	const updated = `"updated_at":"2026-12-25T01:05:22Z"`
	const launch = `{"id":"00000000-0000-4000-8000-000000000001","name":"Launch","net":"2026-12-25T02:15:30Z"}`
	const timed = `,"status":{"id":1},"net_precision":{"id":0},"liftoff_at":"2026-12-25T02:15:30Z"}`
	withTiming := strings.TrimSuffix(launch, "}") + timed
	page := func(launches string) string {
		return "{" + updated + `,"launches":[` + launches + "]}"
	}

	for _, input := range []string{page(""), page(launch), page(withTiming)} {
		if _, err := transform([]byte(input)); err != nil {
			t.Fatalf("transform(%s): %v", input, err)
		}
	}
	for _, input := range []string{
		`{`,
		`null`,
		`{"launches":[` + launch + `]}`,
		`{` + updated + `}`,
		`{` + updated + `,"launches":null}`,
		page(strings.Repeat(launch+",", 25) + launch),
		page(launch + "," + launch),
		page(launch + "," + strings.NewReplacer("000001", "000002", "02:15", "01:15").Replace(launch)),
		page(strings.Replace(launch, "00000000-0000-4000-8000-000000000001", "1", 1)),
		page(strings.Replace(launch, `"net"`, `"other"`, 1)),
		page(strings.Replace(launch, "02:15:30Z", "03:15:30+01:00", 1)),
		page(strings.Replace(withTiming, `"id":1`, `"id":6`, 1)),
		page(strings.Replace(withTiming, `"id":1`, `"id":2`, 1)),
		page(strings.Replace(withTiming, `"id":0`, `"abbrev":"SEC"`, 1)),
		page(strings.ReplaceAll(withTiming, "02:15:30Z", "01:05:22Z")),
		page(strings.TrimSuffix(withTiming, "}") + `,"window_start":"2026-12-25T02:15:30Z"}`),
		page(strings.TrimSuffix(withTiming, "}") + `,"probability":-1}`),
		page(strings.TrimSuffix(launch, "}") + `,"probability":0}`),
	} {
		if got, err := transform([]byte(input)); err == nil {
			t.Errorf("transform(%s) = %s; want error", input, got)
		}
	}
}

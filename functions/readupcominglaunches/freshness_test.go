package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)

func testFeed(metrics *bytes.Buffer) launchFeed {
	return launchFeed{now: func() time.Time { return testNow }, metrics: metrics}
}

func TestRespondAddsOnlyCollectedAt(t *testing.T) {
	data := readFixture(t, "testdata/launches.json")
	// S3 times can carry another zone or fractions, neither of which is published.
	written := time.Date(2026, 12, 29, 11, 30, 12, 987654321, time.FixedZone("EST", -5*60*60))
	var metrics bytes.Buffer
	got, err := testFeed(&metrics).respond(data, &written)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["collected_at"]) != `"2026-12-29T16:30:12Z"` {
		t.Fatalf("unexpected collected_at: %s", fields["collected_at"])
	}
	delete(fields, "collected_at")
	rest, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, rest, readFixture(t, "testdata/response.json"))
}

func TestRespondOmitsCollectedAtWithoutLastModified(t *testing.T) {
	var metrics bytes.Buffer
	got, err := testFeed(&metrics).respond(readFixture(t, "testdata/launches.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, got, readFixture(t, "testdata/response.json"))
	if metrics.Len() != 0 {
		t.Fatalf("unexpected metric: %s", &metrics)
	}
}

func TestRespondRecordsStaleReads(t *testing.T) {
	const line = `{"_aws":{"Timestamp":1798563600000,"CloudWatchMetrics":[{"Namespace":"SpaceBits","Dimensions":[[]],"Metrics":[{"Name":"StaleLaunchSnapshotReads","Unit":"Count"}]}]},"StaleLaunchSnapshotReads":1}` + "\n"
	data := readFixture(t, "testdata/launches.json")
	for _, tt := range []struct {
		name string
		age  time.Duration
		want string
	}{
		{name: "just written", age: 0},
		{name: "one hour old", age: time.Hour},
		{name: "over one hour old", age: time.Hour + time.Second, want: line},
	} {
		t.Run(tt.name, func(t *testing.T) {
			written := testNow.Add(-tt.age)
			var metrics bytes.Buffer
			if _, err := testFeed(&metrics).respond(data, &written); err != nil {
				t.Fatal(err)
			}
			if metrics.String() != tt.want {
				t.Fatalf("metric output\n got: %q\nwant: %q", metrics.String(), tt.want)
			}
			if tt.want != "" && !json.Valid(metrics.Bytes()) {
				t.Fatalf("metric is not JSON: %s", &metrics)
			}
		})
	}
}

func TestRespondRecordsNothingForAnUnservableSnapshot(t *testing.T) {
	written := testNow.Add(-24 * time.Hour)
	var metrics bytes.Buffer
	if got, err := testFeed(&metrics).respond([]byte("{}"), &written); err == nil || got != nil {
		t.Fatalf("malformed snapshot produced %q, %v", got, err)
	}
	if metrics.Len() != 0 {
		t.Fatalf("unexpected metric: %s", &metrics)
	}
}

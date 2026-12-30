package main

import (
	"fmt"
	"testing"
	"time"
)

func TestDecodeLaunchOnlyPublishesConfirmedFutureTiming(t *testing.T) {
	const (
		now    = "2026-12-25T01:00:00Z"
		future = "2026-12-25T02:00:00Z"
	)
	collectedAt, err := time.Parse(time.RFC3339, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, status, precision, net string
		actionable                   bool
	}{
		{"second", `{"id":1}`, `{"id":0}`, future, true},
		{"minute", `{"id":1}`, `{"id":1}`, future, true},
		{"hour", `{"id":1}`, `{"id":2}`, future, false},
		{"day", `{"id":1}`, `{"id":5}`, future, false},
		{"quarter", `{"id":1}`, `{"id":11}`, future, false},
		{"hold", `{"id":5}`, `{"id":0}`, future, false},
		{"TBD after slip", `{"id":2}`, `{"id":0}`, future, false},
		{"TBC", `{"id":8}`, `{"id":0}`, future, false},
		{"unknown status", `{"id":10}`, `{"id":0}`, future, false},
		{"future precision ID", `{"id":1}`, `{"id":100}`, future, false},
		{"null status", `null`, `{"id":0}`, future, false},
		{"null precision", `{"id":1}`, `null`, future, false},
		{"absent precision ID", `{"id":1}`, `{"abbrev":"SEC"}`, future, false},
		{"null precision ID", `{"id":1}`, `{"id":null}`, future, false},
		{"malformed precision ID", `{"id":1}`, `{"id":"0"}`, future, false},
		{"past NET", `{"id":1}`, `{"id":0}`, "2026-12-25T00:59:59Z", false},
		{"NET equals collection", `{"id":1}`, `{"id":0}`, now, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"id":"48255e9b-206e-4dd7-98ce-ee7573f65fdd","name":"Example",
				"net":%q,"status":%s,"net_precision":%s,"window_start":%q,"window_end":%q,"probability":100,"weather_concerns":"Upper-level winds"}`,
				tc.net, tc.status, tc.precision, tc.net, tc.net)
			got, err := decodeLaunch([]byte(raw), collectedAt)
			if err != nil {
				t.Fatal(err)
			}
			if got.Net.Format(time.RFC3339) != tc.net {
				t.Fatalf("lost reference NET: %s", got.Net)
			}
			if tc.actionable {
				if got.LiftoffAt == nil || got.WindowStart == nil || got.WindowEnd == nil ||
					got.Probability == nil || *got.Probability != 100 || got.WeatherConcerns == nil {
					t.Fatalf("missing confirmed timing or weather: %+v", got)
				}
			} else if got.LiftoffAt != nil || got.WindowStart != nil || got.WindowEnd != nil ||
				got.Probability != nil || got.WeatherConcerns != nil {
				t.Fatalf("published actionable timing or weather: %+v", got)
			}
		})
	}
}

func TestDecodeLaunchChecksWindowAndToleratesMalformedMetadata(t *testing.T) {
	collectedAt := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, start, end string
		hasWindow        bool
	}{
		{"in progress", `"2026-12-25T00:00:00Z"`, `"2026-12-25T03:00:00Z"`, true},
		{"reversed", `"2026-12-25T03:00:00Z"`, `"2026-12-25T02:00:00Z"`, false},
		{"outside NET", `"2026-12-25T03:00:00Z"`, `"2026-12-25T04:00:00Z"`, false},
		{"missing end", `"2026-12-25T01:00:00Z"`, `null`, false},
		{"invalid start", `"0001-01-01T00:00:00Z"`, `"2026-12-25T03:00:00Z"`, false},
		{"invalid type", `1200`, `"2026-12-25T03:00:00Z"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"id":"48255e9b-206e-4dd7-98ce-ee7573f65fdd","name":"Example",
				"net":"2026-12-25T02:00:00Z","status":{"id":1},"net_precision":{"id":1},
				"window_start":%s,"window_end":%s,"probability":101,"weather_concerns":{},
				"launch_service_provider":[],"rocket":{"configuration":null},"mission":{"orbit":42,"name":"Mission"},"pad":null}`, tc.start, tc.end)
			got, err := decodeLaunch([]byte(raw), collectedAt)
			if err != nil {
				t.Fatal(err)
			}
			if got.LiftoffAt == nil || (got.WindowStart != nil) != tc.hasWindow || (got.WindowEnd != nil) != tc.hasWindow {
				t.Fatalf("unexpected timing: %+v", got)
			}
			if got.Probability != nil || got.WeatherConcerns != nil || got.Provider != nil || got.Vehicle != nil ||
				got.Orbit != nil || got.Pad != nil || got.Mission == nil || *got.Mission != "Mission" {
				t.Fatalf("unexpected metadata: %+v", got)
			}
		})
	}
}

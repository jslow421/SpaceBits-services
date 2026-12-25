package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/spaceweather"
)

func TestTransformUsesSourceExpiryIndependently(t *testing.T) {
	const fixtures = "../internal/spaceweather/testdata/"
	now := time.Date(2026, 12, 25, 5, 5, 0, 0, time.UTC)
	aurora := &spaceweather.Aurora{
		SourceURL:          spaceweather.AuroraURL,
		ObservationTimeUTC: time.Date(2026, 12, 25, 4, 57, 0, 0, time.UTC),
		ForecastTimeUTC:    time.Date(2026, 12, 25, 5, 40, 0, 0, time.UTC),
		FetchedAtUTC:       now,
		ExpiresAtUTC:       time.Date(2026, 12, 25, 6, 10, 0, 0, time.UTC),
		Grid: spaceweather.Grid{
			LongitudeCount: 360, LatitudeCount: 181, LatitudeStartDeg: -90, StepDeg: 1,
			ValueUnit:    "NOAA SWPC OVATION percent",
			ValuesBase64: base64.StdEncoding.EncodeToString(make([]byte, 360*181)),
		},
	}
	rawKp, err := os.ReadFile(fixtures + "kp.json")
	if err != nil {
		t.Fatal(err)
	}
	kp, err := spaceweather.ParseGeomagnetic(rawKp, now)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := spaceweather.Snapshot{
		SchemaVersion: spaceweather.SchemaVersion, Aurora: aurora, Geomagnetic: kp,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		at     time.Time
		aurora bool
		kp     bool
	}{
		{name: "both products available", at: now, aurora: true, kp: true},
		{name: "map expires at boundary", at: aurora.ExpiresAtUTC, kp: true},
		{name: "all expired", at: kp.ExpiresAtUTC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := transform(data, tc.at)
			if !tc.aurora && !tc.kp {
				if err == nil {
					t.Fatal("served an expired snapshot")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got spaceweather.Snapshot
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if (got.Aurora != nil) != tc.aurora || (got.Geomagnetic != nil) != tc.kp {
				t.Fatal("response did not match the availability of each product")
			}
		})
	}
}

func TestTransformRejectsInvalidSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 25, 5, 5, 0, 0, time.UTC)
	for _, data := range []string{`{}`, `{"schemaVersion":1}`, `{"schemaVersion":1,"aurora":{"grid":{}}}`, `oops`} {
		if _, err := transform([]byte(data), now); err == nil {
			t.Fatalf("accepted invalid snapshot %q", data)
		}
	}
}

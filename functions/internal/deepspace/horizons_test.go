package deepspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var fixtureEpoch = time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)

func fixture(t *testing.T, craft Spacecraft) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/" + craft.ID + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestHorizonsParsesSavedResponses(t *testing.T) {
	tests := []struct {
		distance, minutes, speed float64
		revised                  string
	}{
		{173.504137967130, 1442.98991435, 16.9175251, "2022-08-19"},
		{145.537278543076, 1210.39663699, 15.2626499, "2022-08-19"},
		{67.3078941998908, 559.78268659, 13.5710035, "2026-09-01"},
	}
	fetchedAt := fixtureEpoch.Add(time.Hour)
	for i, craft := range newSnapshot().Spacecraft {
		t.Run(craft.ID, func(t *testing.T) {
			estimate, err := parseHorizons(fixture(t, craft), craft, fixtureEpoch, fetchedAt)
			if err != nil {
				t.Fatal(err)
			}
			expected := tests[i]
			if !estimate.AsOfUTC.Equal(fixtureEpoch) || !estimate.FetchedAtUTC.Equal(fetchedAt) ||
				estimate.DistanceAU != expected.distance ||
				math.Abs(estimate.OneWayLightTimeSeconds-expected.minutes*60) > 1e-9 ||
				estimate.SunRelativeSpeedKmS != expected.speed ||
				estimate.TrajectoryRevisedOn == nil || *estimate.TrajectoryRevisedOn != expected.revised {
				t.Fatalf("unexpected estimate: %+v", estimate)
			}
		})
	}
}

func TestHorizonsRejectsIncorrectData(t *testing.T) {
	craft := newSnapshot().Spacecraft[0]
	body := fixture(t, craft)
	tests := []struct {
		name, from, to, want string
	}{
		{"unknown version", `"version":"1.2"`, `"version":"9.9"`, "unsupported Horizons signature"},
		{"wrong target", "(-31)", "(-32)", "unexpected Horizons target"},
		{"different observer", "GEOCENTRIC", "WRONG OBSERVER", "unexpected Horizons observing center"},
		{"no UTC time heading", "Date__(UT)__HR:MN", "Date__(TDB)__HR:MN", "missing Horizons UTC table heading"},
		{"missing range column", "delta,", "other,", "missing Horizons column"},
		{"unavailable estimate epoch", "2026-Dec-24 00:00,", "2026-Dec-23 00:00,", "missing Horizons row"},
		{"unavailable range", "173.504137967130,", "n.a.,", "invalid Horizons delta"},
		{"infinite range", "173.504137967130,", "+Inf,", "invalid estimate quantities"},
		{"nonpositive speed", "16.9175251,", "0,", "invalid estimate quantities"},
		{"missing table end", "$$EOE", "", "missing Horizons table end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replacement := strings.Replace(string(body), tt.from, tt.to, 1)
			if replacement == string(body) {
				t.Fatalf("fixture has no text matching %q", tt.from)
			}
			_, err := parseHorizons([]byte(replacement), craft, fixtureEpoch, fixtureEpoch)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
		})
	}
	errorBody, err := json.Marshal(map[string]string{"error": "No ephemeris available"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseHorizons(errorBody, craft, fixtureEpoch, fixtureEpoch); err == nil ||
		!strings.Contains(err.Error(), "Horizons returned an error") {
		t.Fatalf("HTTP 200 error payload not detected: %v", err)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (transport roundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestHorizonsRequestAndBackoff(t *testing.T) {
	horizons, err := NewHorizons("ops@example.com")
	if err != nil {
		t.Fatal(err)
	}
	horizons.client.Transport = roundTripper(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet ||
			request.URL.Scheme != "https" || request.URL.Host != "ssd.jpl.nasa.gov" ||
			request.Header.Get("User-Agent") != "SpaceBits-DeepSpace/1.0 (ops@example.com)" {
			t.Fatalf("unexpected request: %v", request)
		}
		query := request.URL.Query()
		for key, want := range map[string]string{
			"COMMAND": "'-31'", "CENTER": "'500@399'", "START_TIME": "'2026-12-24'",
			"STOP_TIME": "'2026-12-25'", "EPHEM_TYPE": "'OBSERVER'", "QUANTITIES": "'20,21,22'",
			"CSV_FORMAT": "'YES'", "RANGE_UNITS": "'AU'", "OBJ_DATA": "'YES'",
		} {
			if query.Get(key) != want {
				t.Errorf("query %s = %q, want %q", key, query.Get(key), want)
			}
		}
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	_, err = horizons.Fetch(context.Background(), newSnapshot().Spacecraft[0], fixtureEpoch)
	if !errors.Is(err, errBackOff) {
		t.Fatalf("expected 429 to trigger backoff, got %v", err)
	}
	if _, err := NewHorizons(""); err == nil {
		t.Error("missing contact accepted")
	}
}

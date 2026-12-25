package iss

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

func loadExcerpt(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("testdata/nasa-oem-excerpt.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestParseNASAArchive(t *testing.T) {
	now := time.Date(2022, time.April, 27, 15, 6, 0, 0, time.UTC)
	s, err := parseOEM(strings.NewReader(loadExcerpt(t)), now)
	if err != nil {
		t.Fatal(err)
	}
	if s.ReferenceFrame != "EME2000" || s.ObjectID != "1998-067A" || s.PositionUnit != "km" || s.VelocityUnit != "km/s" ||
		s.SourceGeneratedAtUTC.Format(time.RFC3339Nano) != "2022-04-27T15:05:27.413Z" || !s.FetchedAtUTC.Equal(now) ||
		s.ValidFromUTC.Format(time.RFC3339) != "2022-04-27T12:00:00Z" || s.ValidUntilUTC.Format(time.RFC3339) != "2022-04-27T12:08:00Z" {
		t.Fatalf("unexpected metadata: %+v", s)
	}
	want := vector{240, -4099.373731145390, -5357.675511146560, 787.821569198745, 4.23718644790459, -2.35653840041877, 5.93854289548336}
	if len(s.Segments) != 1 || len(s.Segments[0].Vectors) != 3 || s.Segments[0].Vectors[1] != want {
		t.Fatalf("unexpected trajectory: %+v", s.Segments)
	}
}

func TestParseRejectsInvalidOEM(t *testing.T) {
	excerpt := loadExcerpt(t)
	now := time.Date(2022, time.April, 27, 15, 6, 0, 0, time.UTC)
	for _, tc := range []struct{ name, old, replacement string }{
		{"wrong version", "VERS = 2.0", "VERS = 3.0"},
		{"wrong originator", "NASA/JSC/FOD/TOPO", "JPL"},
		{"wrong object", "1998-067-A", "1998-067-B"},
		{"wrong frame", "EME2000", "TEME"},
		{"wrong center", "Earth", "Moon"},
		{"wrong time system", "TIME_SYSTEM = UTC", "TIME_SYSTEM = TDB"},
		{"invalid epoch", "15:05:27.413", "16:05:27.413"},
		{"duplicate epoch", "2022-04-27T12:04:00.000", "2022-04-27T12:00:00.000"},
		{"gap", "2022-04-27T12:04:00.000", "2022-04-27T12:04:01.000"},
		{"invalid position", "-4954.469912645210", "NaN"},
		{"invalid speed", "2.84524123202163", "+Inf"},
		{"truncated file", "2022-04-27T12:08:00.000 -2945.333980592410", ""},
		{"bad usable window", "USEABLE_START_TIME = 2022-04-27T12:00:00.000", "USEABLE_START_TIME = 2022-04-27T11:50:00.000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseOEM(strings.NewReader(strings.Replace(excerpt, tc.old, tc.replacement, 1)), now); err == nil {
				t.Fatal("accepted invalid OEM")
			}
		})
	}
}

// makeOEM uses a representative circular orbit for multi-day coverage tests.
func makeOEM(generated, start, stop time.Time) string {
	var body strings.Builder
	fmt.Fprintf(&body, "CCSDS_OEM_VERS = 2.0\nCREATION_DATE = %s\nORIGINATOR = NASA/JSC/FOD/TOPO\n", generated.Format(time.RFC3339))
	writeOEMSegment(&body, start, stop, maxSampleGap, 0)
	return body.String()
}

func writeOEMSegment(body *strings.Builder, start, stop time.Time, cadence time.Duration, phase float64) {
	fmt.Fprintf(body, `META_START
OBJECT_NAME = ISS
OBJECT_ID = 1998-067-A
CENTER_NAME = Earth
REF_FRAME = EME2000
TIME_SYSTEM = UTC
START_TIME = %s
STOP_TIME = %s
META_STOP
`, start.Format(time.RFC3339Nano), stop.Format(time.RFC3339Nano))
	for epoch := start; !epoch.After(stop); epoch = epoch.Add(cadence) {
		angle := epoch.Sub(start).Seconds()*7.7/6800 + phase
		fmt.Fprintf(body, "%s %.10f %.10f 0 %.12f %.12f 0\n", epoch.Format(time.RFC3339Nano),
			6800*math.Cos(angle), 6800*math.Sin(angle), -7.7*math.Sin(angle), 7.7*math.Cos(angle))
	}
}

func TestParsePreservesReboostCadenceAndSegmentBoundary(t *testing.T) {
	start := time.Date(2026, time.December, 24, 6, 0, 0, 0, time.UTC)
	boundary := start.Add(4 * time.Minute)
	var body strings.Builder
	body.WriteString(makeOEM(start, start, boundary))
	writeOEMSegment(&body, boundary, boundary.Add(4*time.Second), 2*time.Second, 7.7*240/6800)
	s, err := parseOEM(strings.NewReader(body.String()), start)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Segments) != 2 || len(s.Segments[1].Vectors) != 3 || s.Segments[1].Vectors[1][0] != 2 || s.Segments[1].Vectors[2][0] != 4 ||
		!s.Segments[0].ValidUntilUTC.Equal(s.Segments[1].ValidFromUTC) {
		t.Fatalf("unexpected segment cadence: %+v", s.Segments)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func sourceClient(t *testing.T, status int, body string) *http.Client {
	t.Helper()
	return &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) > sourceTimeout || req.Method != http.MethodGet || req.URL.String() != SourceURL {
			t.Fatalf("unexpected ISS OEM request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestFetchRejectsHTTPFailureAndOversize(t *testing.T) {
	now := time.Date(2026, time.December, 24, 6, 0, 0, 0, time.UTC)
	if _, err := fetch(t.Context(), sourceClient(t, 503, "unavailable"), SourceURL, now); err == nil {
		t.Fatal("accepted unsuccessful HTTP result")
	}
	body := makeOEM(now, now, now.Add(minForecast)) + strings.Repeat("COMMENT trailing\n", snapshot.MaxBytes/10)
	if _, err := fetch(t.Context(), sourceClient(t, 200, body), SourceURL, now); err == nil || !strings.Contains(err.Error(), "download limit") {
		t.Fatalf("oversize error = %v", err)
	}
}

func TestForecastRequiresContinuousUsableCoverage(t *testing.T) {
	now := time.Date(2026, time.December, 24, 6, 0, 0, 0, time.UTC)
	boundary := now.Add(4 * time.Minute)
	for _, gap := range []time.Duration{0, 2 * time.Second} {
		var body strings.Builder
		body.WriteString(makeOEM(now, now, boundary))
		start := boundary.Add(gap)
		writeOEMSegment(&body, start, start.Add(minForecast), maxSampleGap, 7.7*240/6800)
		s, err := parseOEM(strings.NewReader(body.String()), now)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.hasForecast(now); got != (gap == 0) {
			t.Errorf("gap %v, has forecast = %t", gap, got)
		}
		if gap > 0 && s.usableAt(boundary.Add(time.Second)) {
			t.Error("offered interpolation inside a gap")
		}
	}
}

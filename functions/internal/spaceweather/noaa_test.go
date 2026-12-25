package spaceweather

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func auroraFixture(t *testing.T) []byte {
	t.Helper()
	var frame struct {
		Observation time.Time `json:"Observation Time"`
		Forecast    time.Time `json:"Forecast Time"`
		Format      string    `json:"Data Format"`
		Coordinates [][3]int  `json:"coordinates"`
	}
	data, err := os.ReadFile("testdata/ovation-excerpt.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatal(err)
	}
	values := make(map[[2]int]int, len(frame.Coordinates))
	for _, point := range frame.Coordinates {
		values[[2]int{point[0], point[1]}] = point[2]
	}
	// Complete the excerpt with synthetic zeros and retain NOAA's ordering.
	frame.Coordinates = make([][3]int, 0, longitudeCount*latitudeCount)
	for longitude := 0; longitude < longitudeCount; longitude++ {
		for latitude := latitudeStart; latitude < latitudeStart+latitudeCount; latitude++ {
			frame.Coordinates = append(frame.Coordinates, [3]int{longitude, latitude, values[[2]int{longitude, latitude}]})
		}
	}
	body, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func kpFixture(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/kp.json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

var capturedAt = time.Date(2026, 12, 25, 5, 5, 0, 0, time.UTC)

func TestParseAuroraPreservesNOAAGrid(t *testing.T) {
	raw := auroraFixture(t)
	aurora, err := ParseAurora(raw, capturedAt)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Coordinates [][3]int  `json:"coordinates"`
		Forecast    time.Time `json:"Forecast Time"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	values, err := base64.StdEncoding.DecodeString(aurora.Grid.ValuesBase64)
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 65160 || !aurora.ExpiresAtUTC.Equal(frame.Forecast.Add(30*time.Minute)) {
		t.Fatalf("unexpected OVATION size or validity: %d cells, expires %s", len(values), aurora.ExpiresAtUTC)
	}
	var northernSignal, southernSignal bool
	for _, cell := range frame.Coordinates {
		lon, lat, value := cell[0], cell[1], cell[2]
		if got := int(values[(lat+90)*360+lon]); got != value {
			t.Fatalf("coordinate %d, %d: got %d, want %d", lon, lat, got, value)
		}
		northernSignal = northernSignal || (lat > 0 && value > 0)
		southernSignal = southernSignal || (lat < 0 && value > 0)
	}
	if !northernSignal || !southernSignal {
		t.Fatal("expected captured NOAA activity in both hemispheres")
	}
}

func TestParseAuroraRejectsBadGrid(t *testing.T) {
	data := auroraFixture(t)
	now := capturedAt
	var frame struct {
		Observation time.Time `json:"Observation Time"`
		Forecast    time.Time `json:"Forecast Time"`
		Format      string    `json:"Data Format"`
		Coordinates [][]any   `json:"coordinates"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatal(err)
	}
	for name, cell := range map[string][]any{
		"duplicate coordinate": frame.Coordinates[1],
		"missing value":        {0, -90, nil},
		"out of range level":   {0, -90, 101},
		"invalid longitude":    {360, -90, 0},
		"unexpected column":    {0, -90, 0, 5},
	} {
		t.Run(name, func(t *testing.T) {
			frame.Coordinates[0] = cell
			bad, err := json.Marshal(frame)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseAurora(bad, now); err == nil {
				t.Fatal("accepted malformed OVATION grid")
			}
		})
	}
	if _, err := ParseAurora(data, frame.Forecast.Add(auroraExpiry)); err == nil {
		t.Fatal("accepted expired OVATION grid")
	}
}

func TestParseGeomagneticPreservesKindsAndGScale(t *testing.T) {
	data := kpFixture(t)
	geomagnetic, err := ParseGeomagnetic(data, capturedAt)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make(map[string]bool)
	var reportedStorm bool
	for _, period := range geomagnetic.Series {
		kinds[period.Kind] = true
		if period.NOAAScale != nil {
			reportedStorm = true
		}
	}
	for _, kind := range []string{Observed, Estimated, Predicted} {
		if !kinds[kind] {
			t.Fatalf("missing real NOAA %q rows", kind)
		}
	}
	if !reportedStorm || geomagnetic.PeriodHours != 3 ||
		!geomagnetic.ExpiresAtUTC.Equal(time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected NOAA scale, period or validity")
	}
}

func TestParseGeomagneticRejectsBadOrStaleData(t *testing.T) {
	data := kpFixture(t)
	now := capturedAt
	for name, input := range map[string][]byte{
		"null Kp":      []byte(strings.Replace(string(data), `"kp":`, `"kp":null,"unused":`, 1)),
		"invalid Kp":   []byte(strings.Replace(string(data), `"kp":`, `"kp":10,"unused":`, 1)),
		"unknown kind": []byte(strings.Replace(string(data), `:"observed"`, `:"unknown"`, 1)),
		"legacy table": []byte(`[["time_tag","kp","observed","noaa_scale"]]`),
		"empty series": []byte(`[]`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseGeomagnetic(input, now); err == nil {
				t.Fatal("accepted malformed Kp series")
			}
		})
	}
	if _, err := ParseGeomagnetic(data, now.Add(2*time.Hour)); err == nil {
		t.Fatal("refetch revived Kp series past latest observation expiry")
	}
}

func TestGeomagneticExpiryUsesEndOfOutlookWhenEarlier(t *testing.T) {
	geomagnetic, err := ParseGeomagnetic([]byte(`[
		{"time_tag":"2026-12-25T00:00:00","kp":3.33,"observed":"observed","noaa_scale":null},
		{"time_tag":"2026-12-25T03:00:00","kp":4.33,"observed":"estimated","noaa_scale":null}
	]`), capturedAt)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	if !geomagnetic.ExpiresAtUTC.Equal(want) {
		t.Fatalf("Kp expiry = %s, want %s", geomagnetic.ExpiresAtUTC, want)
	}
}

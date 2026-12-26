package main

import "testing"

func TestTransformPreservesPeopleResponse(t *testing.T) {
	payload := []byte(`{"update_time":"2026-12-25 01:05:22 +0000","people":[
		{"name":"Person A","craft":"ISS","ignored":true},
		{"name":"Person B","craft":"Shenzhou 15"},
		{"name":"Person C","craft":"Tiangong"},
		{"name":"Person D","craft":"Shenzhou15"},
		{"name":"Person E","craft":"Other station"}],"ignored":true}`)
	want := `{"update_time":"2026-12-25 01:05:22 +0000","people":[{"name":"Person A","craft":"ISS"},{"name":"Person B","craft":"Shenzhou15"},{"name":"Person C","craft":"Tiangong"},{"name":"Person D","craft":"Shenzhou15"},{"name":"Person E","craft":"Other station"}]}`

	got, err := transform(payload)
	if err != nil || string(got) != want {
		t.Fatalf("transform = %s, %v; want %s", got, err, want)
	}
}

func TestTransformPreservesEmptyRoster(t *testing.T) {
	want := `{"update_time":"2026-12-25 01:05:22 +0000","people":[]}`
	got, err := transform([]byte(want))
	if err != nil || string(got) != want {
		t.Fatalf("transform = %s, %v; want %s", got, err, want)
	}
}

func TestTransformRejectsInvalidSnapshots(t *testing.T) {
	for _, input := range []string{
		`{`,
		`null`,
		`{"update_time":"2026-12-25 01:05:22 +0000"}`,
		`{"update_time":"2026-12-25 01:05:22 +0000","people":null}`,
		`{"update_time":"2026-12-25 01:05:22 +0000","people":[{"name":"Missing craft"}]}`,
		`{"people":[]}`,
	} {
		if got, err := transform([]byte(input)); err == nil {
			t.Errorf("transform(%s) = %s; want error", input, got)
		}
	}
}

func TestTransformPassesThroughCrewDetails(t *testing.T) {
	want := `{"update_time":"2026-12-25 01:05:22 +0000","people":[` +
		`{"name":"Person A","craft":"ISS","agency":"NASA","nationality":"American / Iranian","days_in_space":255,"launched_at":"2026-10-01T15:10:06Z"},` +
		`{"name":"Person B","craft":"Tiangong","days_in_space":0}]}`

	got, err := transform([]byte(want))
	if err != nil || string(got) != want {
		t.Fatalf("transform = %s, %v; want %s", got, err, want)
	}
}

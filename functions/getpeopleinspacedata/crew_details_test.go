package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/people"
)

func TestCollectWritesCrewDetails(t *testing.T) {
	writer := new(recordingWriter)
	c := testCollector(t, rosterServer(t, nil), writer)
	if err := c.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	var snapshot people.Snapshot
	if err := json.NewDecoder(writer.input.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string, len(snapshot.People))
	for _, person := range snapshot.People {
		encoded, err := json.Marshal(person)
		if err != nil {
			t.Fatal(err)
		}
		got[person.Name] = string(encoded)
	}
	for name, want := range map[string]string{
		"Jessica Watkins": `{"name":"Jessica Watkins","craft":"ISS","agency":"NASA","nationality":"American","days_in_space":255,"launched_at":"2026-10-01T15:10:06Z"}`,
		"Anna Kikina":     `{"name":"Anna Kikina","craft":"ISS","agency":"Roscosmos","nationality":"Russian","days_in_space":321,"launched_at":"2026-07-14T14:47:43Z"}`,
		"Tang Hongbo":     `{"name":"Tang Hongbo","craft":"Tiangong","agency":"CNSA","nationality":"Chinese","days_in_space":310,"launched_at":"2026-11-25T00:18:52Z"}`,
	} {
		if got[name] != want {
			t.Errorf("%s = %s; want %s", name, got[name], want)
		}
	}
}

func TestCrewDetailsNeverFailTheCollection(t *testing.T) {
	now := time.Date(2026, time.December, 25, 1, 5, 22, 0, time.UTC)
	const bare = `{"name":"A","craft":"ISS"}`
	for _, tc := range []struct{ name, fields, want string }{
		{"no details", ``, bare},
		{"null details", `,"agency":null,"nationality":null,"time_in_space":null,"last_flight":null`, bare},
		{"empty details", `,"agency":{"name":"","abbrev":""},"nationality":[],"time_in_space":"","last_flight":""`, bare},
		{"unexpected shapes", `,"agency":"NASA","nationality":"American","time_in_space":255,"last_flight":{}`, bare},
		{"unparseable values", `,"time_in_space":"255 days","last_flight":"yesterday"`, bare},
		{"future launch", `,"last_flight":"2026-12-25T01:05:23Z"`, bare},
		{"launch just now", `,"last_flight":"2026-12-24T19:05:22-06:00"`,
			`{"name":"A","craft":"ISS","launched_at":"2026-12-25T01:05:22Z"}`},
		{"no time in space yet", `,"time_in_space":"P0D"`, `{"name":"A","craft":"ISS","days_in_space":0}`},
		{"agency without an abbreviation", `,"agency":{"name":"Example Agency","abbrev":""}`,
			`{"name":"A","craft":"ISS","agency":"Example Agency"}`},
		{"two nationalities", `,"nationality":[{"nationality_name":"American"},{"nationality_name":""},{"nationality_name":"Iranian"}]`,
			`{"name":"A","craft":"ISS","nationality":"American / Iranian"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var member astronaut
			if err := json.Unmarshal([]byte(`{"id":1,"name":"A","in_space":true`+tc.fields+`}`), &member); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(member.person("ISS", now))
			if err != nil || string(got) != tc.want {
				t.Fatalf("person = %s, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestWholeDays(t *testing.T) {
	for duration, want := range map[string]int{
		"P0D":               0,
		"P255DT12H24M36S":   255,
		"P310DT57M29S":      310,
		"P1DT23H59M59.999S": 1,
		"PT47H":             1,
		"PT59S":             0,
	} {
		if got := wholeDays(duration); got == nil || *got != want {
			t.Errorf("wholeDays(%q) = %v; want %d", duration, got, want)
		}
	}
	for _, duration := range []string{"", "P", "PT", "P1DT", "255", "-P1D", "P1Y", "P1W", "P1.5D", "P9999999999D"} {
		if got := wholeDays(duration); got != nil {
			t.Errorf("wholeDays(%q) = %d; want nil", duration, *got)
		}
	}
}

package neo

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFeedToAPIContract(t *testing.T) {
	requested := time.Date(2026, 12, 25, 0, 40, 0, 0, time.FixedZone("UTC+1", 3600))
	updated := time.Date(2026, 12, 25, 0, 0, 1, 123456789, time.UTC)
	stored, err := SnapshotFromFeed([]byte(readFixture(t, "neo-feed.json")), requested, updated)
	if err != nil {
		t.Fatal(err)
	}
	public, err := APIResponse(stored)
	if err != nil {
		t.Fatal(err)
	}

	want := decodeJSON(t, []byte(readFixture(t, "neo-api.json")))
	if !reflect.DeepEqual(decodeJSON(t, public), want) {
		t.Fatalf("API response did not match contract fixture:\n%s", public)
	}
}

func TestMultiDayFeedPublishesOnlySelectedDay(t *testing.T) {
	var input struct {
		Links   json.RawMessage            `json:"links"`
		Count   int                        `json:"element_count"`
		Objects map[string]json.RawMessage `json:"near_earth_objects"`
	}
	if err := json.Unmarshal([]byte(readFixture(t, "neo-feed.json")), &input); err != nil {
		t.Fatal(err)
	}

	// Reuse the complete asteroid record for a separate day.
	const selectedDay = "2026-12-24"
	input.Objects["2026-12-23"] = input.Objects[selectedDay]
	requested := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name        string
		total       int
		empty       bool
		wantCount   int
		wantFailure bool
	}{
		{"both days populated", 2, false, 1, false},
		{"truncated aggregate", 3, false, 0, true},
		{"selected day empty", 1, true, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			input.Count = test.total
			input.Objects[selectedDay] = input.Objects["2026-12-23"]
			if test.empty {
				input.Objects[selectedDay] = json.RawMessage(`[]`)
			}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			stored, err := SnapshotFromFeed(body, requested, requested)
			if test.wantFailure {
				if err == nil || stored != nil {
					t.Fatal("mismatched aggregate count yielded a snapshot")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := APIResponse(stored); err != nil {
				t.Fatal(err)
			}
			var output snapshot
			if err := json.Unmarshal(stored, &output); err != nil {
				t.Fatal(err)
			}
			if output.Count == nil || int(*output.Count) != test.wantCount || len(output.Objects) != test.wantCount || output.Objects == nil {
				t.Fatalf("snapshot did not publish selected day count %d", test.wantCount)
			}
		})
	}
}

func TestAPIResponseSanitizesLegacySnapshot(t *testing.T) {
	expected := readFixture(t, "neo-api.json")
	legacy := strings.ReplaceAll(expected, "https://api.nasa.gov", "http://api.nasa.gov")
	for _, change := range []struct{ from, to string }{
		{"neo/2033342\"", "neo/2033342?%61pi_key=fixture-secret\""},
		{"sstr=2033342\"", "sstr=2033342&API_KEY=fixture-secret\""},
		{"end_date=2026-12-25&detailed=false", "end_date=2026-12-25&Api_Key=fixture-secret&detailed=false"},
	} {
		updated := strings.Replace(legacy, change.from, change.to, 1)
		if updated == legacy {
			t.Fatalf("fixture is missing %q", change.from)
		}
		legacy = updated
	}

	var wrapped struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(legacy), &wrapped); err != nil {
		t.Fatal(err)
	}
	public, err := APIResponse(wrapped.Data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "fixture-secret") {
		t.Fatal("legacy credential was exposed")
	}
	if !reflect.DeepEqual(decodeJSON(t, public), decodeJSON(t, []byte(expected))) {
		t.Fatal("sanitized response did not match contract fixture")
	}
}

func TestEmptyFeedProducesArray(t *testing.T) {
	for _, response := range []string{
		`{"links":{},"element_count":0,"near_earth_objects":{}}`,
		`{"links":{},"element_count":0,"near_earth_objects":{"2026-12-24":[]}}`,
	} {
		now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
		stored, err := SnapshotFromFeed([]byte(response), now, now)
		if err != nil {
			t.Fatal(err)
		}
		public, err := APIResponse(stored)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(public), `"near_earth_objects":[]`) {
			t.Fatalf("expected an empty array, got %s", public)
		}
	}
}

func TestInvalidFeedDoesNotProduceSnapshot(t *testing.T) {
	feed := readFixture(t, "neo-feed.json")
	now := time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name string
		from string
		to   string
	}{
		{"missing requested day", `"2026-12-24": [`, `"2026-12-25": [`},
		{"truncated requested day", `"element_count": 1`, `"element_count": 2`},
		{"wrong object type", `"id": "2033342"`, `"id": 2033342`},
		{"wrong velocity unit type", `"12.1828466422"`, `12.1828466422`},
		{"missing diameter range", `"feet":`, `"unknown":`},
		{"missing boolean", `"is_sentry_object":`, `"unknown":`},
		{"invalid link", "http://api.nasa.gov", "https://%fixture-secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := strings.Replace(feed, test.from, test.to, 1)
			if input == feed {
				t.Fatal("test did not modify the fixture")
			}
			body, err := SnapshotFromFeed([]byte(input), now, now)
			if err == nil || body != nil {
				t.Fatal("invalid payload yielded a snapshot")
			}
			if strings.Contains(err.Error(), "fixture-secret") {
				t.Fatal("error echoed an invalid link")
			}
		})
	}
}

func TestInvalidSnapshotDoesNotProduceResponse(t *testing.T) {
	for _, body := range []string{
		"not JSON",
		`{"links":{},"element_count":0,"near_earth_objects":[]}`,
		`{"links":{},"element_count":0,"updated_date_time":"2026-12-24 12:00:00 UTC","near_earth_objects":null}`,
		`{"links":{},"element_count":1,"updated_date_time":"2026-12-24 12:00:00 UTC","near_earth_objects":[]}`,
	} {
		if public, err := APIResponse([]byte(body)); err == nil || public != nil {
			t.Fatal("invalid snapshot yielded a response")
		}
	}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func decodeJSON(t *testing.T, body []byte) any {
	t.Helper()
	var output any
	if err := json.Unmarshal(body, &output); err != nil {
		t.Fatal(err)
	}
	return output
}

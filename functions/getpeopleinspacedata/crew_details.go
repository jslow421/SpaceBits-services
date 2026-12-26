package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/people"
)

// durationPattern matches the ISO 8601 durations made of days and smaller units.
// Nine digits a component is far beyond any career and cannot overflow.
var durationPattern = regexp.MustCompile(`^P(?:(\d{1,9})D)?(?:T(?:(\d{1,9})H)?(?:(\d{1,9})M)?(?:(\d{1,9})(?:\.\d+)?S)?)?$`)

// person adds whichever optional details are usable to the name and station.
func (a astronaut) person(station string, now time.Time) people.Person {
	return people.Person{
		Name:        a.Name,
		Craft:       station,
		Agency:      agencyLabel(a.Agency),
		Nationality: nationalityLabel(a.Nationality),
		DaysInSpace: wholeDays(optional[string](a.TimeInSpace)),
		LaunchedAt:  launchedAt(optional[string](a.LastFlight), now),
	}
}

// optional returns the zero value for a field that is absent or has an unexpected shape.
func optional[T any](raw json.RawMessage) T {
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		var zero T
		return zero
	}
	return value
}

func agencyLabel(raw json.RawMessage) string {
	agency := optional[struct {
		Name   string `json:"name"`
		Abbrev string `json:"abbrev"`
	}](raw)
	switch abbrev := strings.TrimSpace(agency.Abbrev); abbrev {
	case "":
		return strings.TrimSpace(agency.Name)
	case "RFSA":
		return "Roscosmos"
	default:
		return abbrev
	}
}

func nationalityLabel(raw json.RawMessage) string {
	var names []string
	for _, nationality := range optional[[]struct {
		Name string `json:"nationality_name"`
	}](raw) {
		if name := strings.TrimSpace(nationality.Name); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, " / ")
}

// wholeDays returns nil for a missing or unparseable duration, which is not the same as zero days.
func wholeDays(duration string) *int {
	parts := durationPattern.FindStringSubmatch(duration)
	// The pattern allows every component to be left out, but a duration needs at least one.
	if parts == nil || strings.HasSuffix(duration, "P") || strings.HasSuffix(duration, "T") {
		return nil
	}
	seconds := 0
	for i, size := range []int{24 * 60 * 60, 60 * 60, 60, 1} {
		if parts[i+1] == "" {
			continue
		}
		count, err := strconv.Atoi(parts[i+1])
		if err != nil {
			return nil
		}
		seconds += count * size
	}
	days := seconds / (24 * 60 * 60)
	return &days
}

// launchedAt drops a launch that is still ahead, which cannot be the current flight.
func launchedAt(lastFlight string, now time.Time) string {
	launch, err := time.Parse(time.RFC3339, lastFlight)
	if err != nil || launch.After(now) {
		return ""
	}
	return launch.UTC().Format(time.RFC3339)
}

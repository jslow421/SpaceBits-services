package deepspace

import (
	"fmt"
	"math"
	"time"
)

const (
	sourceName = "NASA/JPL Horizons"
	sourceURL  = "https://ssd.jpl.nasa.gov/horizons/"
)

type Snapshot struct {
	SchemaVersion int          `json:"schemaVersion"`
	Source        Source       `json:"source"`
	Spacecraft    []Spacecraft `json:"spacecraft"`
}

type Source struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Spacecraft struct {
	ID         string    `json:"id"`
	HorizonsID int       `json:"horizonsId"`
	Estimate   *Estimate `json:"estimate"`
}

type Estimate struct {
	AsOfUTC                time.Time `json:"asOfUtc"`
	FetchedAtUTC           time.Time `json:"fetchedAtUtc"`
	DistanceAU             float64   `json:"distanceAu"`
	OneWayLightTimeSeconds float64   `json:"oneWayLightTimeSeconds"`
	SunRelativeSpeedKmS    float64   `json:"sunRelativeSpeedKmS"`
	TrajectoryRevisedOn    *string   `json:"trajectoryRevisedOn"`
}

func newSnapshot() Snapshot {
	return Snapshot{
		SchemaVersion: 1,
		Source:        Source{Name: sourceName, URL: sourceURL},
		Spacecraft: []Spacecraft{
			{ID: "voyager-1", HorizonsID: -31},
			{ID: "voyager-2", HorizonsID: -32},
			{ID: "new-horizons", HorizonsID: -98},
		},
	}
}

func validPositive(value float64) bool {
	return value > 0 && !math.IsInf(value, 0)
}

func (e *Estimate) validate() error {
	if e.AsOfUTC.IsZero() || !e.AsOfUTC.Equal(e.AsOfUTC.UTC().Truncate(24*time.Hour)) ||
		e.FetchedAtUTC.Before(e.AsOfUTC) {
		return fmt.Errorf("invalid estimate timestamps")
	}
	if !validPositive(e.DistanceAU) || !validPositive(e.OneWayLightTimeSeconds) ||
		!validPositive(e.SunRelativeSpeedKmS) {
		return fmt.Errorf("invalid estimate quantities")
	}
	if e.TrajectoryRevisedOn != nil {
		if _, err := time.Parse(time.DateOnly, *e.TrajectoryRevisedOn); err != nil {
			return fmt.Errorf("invalid trajectory revision date")
		}
	}
	return nil
}

func (s Snapshot) validate() error {
	expected := newSnapshot()
	if s.SchemaVersion != expected.SchemaVersion || s.Source != expected.Source ||
		len(s.Spacecraft) != len(expected.Spacecraft) {
		return fmt.Errorf("unexpected snapshot schema, source or spacecraft roster")
	}
	estimates := 0
	for i, spacecraft := range s.Spacecraft {
		if spacecraft.ID != expected.Spacecraft[i].ID || spacecraft.HorizonsID != expected.Spacecraft[i].HorizonsID {
			return fmt.Errorf("unexpected spacecraft at index %d", i)
		}
		if spacecraft.Estimate == nil {
			continue
		}
		if err := spacecraft.Estimate.validate(); err != nil {
			return fmt.Errorf("invalid %s snapshot: %w", spacecraft.ID, err)
		}
		estimates++
	}
	if estimates == 0 {
		return fmt.Errorf("snapshot has no estimates")
	}
	return nil
}

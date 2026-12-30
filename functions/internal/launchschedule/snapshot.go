// Package launchschedule defines the upcoming launches snapshot shared by its
// collector and reader.
package launchschedule

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const MaxLaunches = 25

var launchID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Code identifies a Launch Library launch status or NET precision. A missing
// ID must be distinguishable from precision 0 (second).
type Code struct {
	ID     *int   `json:"id"`
	Name   string `json:"name"`
	Abbrev string `json:"abbrev"`
}

// Launch is one scheduled flight. Nil pointers serialize as null.
type Launch struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Mission            *string    `json:"mission"`
	Provider           *string    `json:"provider"`
	Vehicle            *string    `json:"vehicle"`
	Pad                *string    `json:"pad"`
	Location           *string    `json:"location"`
	Orbit              *string    `json:"orbit"`
	MissionDescription *string    `json:"mission_description"`
	Status             *Code      `json:"status"`
	NetPrecision       *Code      `json:"net_precision"`
	Net                time.Time  `json:"net"`
	LiftoffAt          *time.Time `json:"liftoff_at"`
	WindowStart        *time.Time `json:"window_start"`
	WindowEnd          *time.Time `json:"window_end"`
	Probability        *int       `json:"probability"`
	WeatherConcerns    *string    `json:"weather_concerns"`
}

func (l Launch) ValidIdentity() bool {
	return launchID.MatchString(l.ID) && strings.TrimSpace(l.Name) != "" && validTime(l.Net)
}

// HasLaunched identifies statuses that belong in the results feed.
func (l Launch) HasLaunched() bool {
	if l.Status == nil || l.Status.ID == nil {
		return false
	}
	switch *l.Status.ID {
	case 3, 4, 6, 7, 9: // Success, Failure, In Flight, Partial Failure, Payload Deployed
		return true
	default:
		return false
	}
}

// HasConfirmedTime requires Go status and second or minute precision. Other
// NET values can be placeholders, even when window timestamps are populated.
func (l Launch) HasConfirmedTime(asOf time.Time) bool {
	return l.Status != nil && l.Status.ID != nil && *l.Status.ID == 1 &&
		l.NetPrecision != nil && l.NetPrecision.ID != nil &&
		(*l.NetPrecision.ID == 0 || *l.NetPrecision.ID == 1) && l.Net.After(asOf)
}

func (l Launch) HasValidWindow() bool {
	return l.WindowStart != nil && l.WindowEnd != nil &&
		validTime(*l.WindowStart) && validTime(*l.WindowEnd) &&
		!l.Net.Before(*l.WindowStart) && !l.Net.After(*l.WindowEnd)
}

// Snapshot lists launches soonest first by reference NET.
type Snapshot struct {
	UpdatedAt time.Time `json:"updated_at"`
	Launches  []Launch  `json:"launches"`
}

func (s Snapshot) Validate() error {
	if !validTime(s.UpdatedAt) {
		return errors.New("launch schedule snapshot has invalid updated_at")
	}
	if s.Launches == nil || len(s.Launches) > MaxLaunches {
		return errors.New("launch schedule snapshot must contain a launches array with at most 25 entries")
	}
	seen := make(map[string]bool, len(s.Launches))
	for i, launch := range s.Launches {
		if !launch.ValidIdentity() || launch.HasLaunched() || seen[launch.ID] {
			return fmt.Errorf("invalid or duplicate scheduled launch at index %d", i)
		}
		seen[launch.ID] = true
		if i > 0 && launch.Net.Before(s.Launches[i-1].Net) {
			return fmt.Errorf("scheduled launches are out of order at index %d", i)
		}
		if launch.Status != nil && launch.Status.ID == nil || launch.NetPrecision != nil && launch.NetPrecision.ID == nil {
			return fmt.Errorf("scheduled launch at index %d has a missing status or precision ID", i)
		}
		if launch.LiftoffAt == nil {
			if launch.WindowStart != nil || launch.WindowEnd != nil || launch.Probability != nil || launch.WeatherConcerns != nil {
				return fmt.Errorf("scheduled launch at index %d has window or weather without a liftoff time", i)
			}
			continue
		}
		if !launch.HasConfirmedTime(s.UpdatedAt) || !validTime(*launch.LiftoffAt) || !launch.LiftoffAt.Equal(launch.Net) {
			return fmt.Errorf("scheduled launch at index %d has an unconfirmed liftoff time", i)
		}
		if (launch.WindowStart != nil || launch.WindowEnd != nil) && !launch.HasValidWindow() {
			return fmt.Errorf("scheduled launch at index %d has an invalid window", i)
		}
		if launch.Probability != nil && (*launch.Probability < 0 || *launch.Probability > 100) {
			return fmt.Errorf("scheduled launch at index %d has invalid launch probability", i)
		}
	}
	return nil
}

func validTime(t time.Time) bool {
	_, offset := t.Zone()
	return !t.IsZero() && offset == 0
}

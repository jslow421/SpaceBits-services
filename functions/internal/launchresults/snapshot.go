// Package launchresults defines the launch results snapshot shared by its
// collector and reader.
package launchresults

import (
	"errors"
	"fmt"
	"time"
)

const MaxLaunches = 20

type Outcome string

const (
	Success        Outcome = "success"
	PartialFailure Outcome = "partial_failure"
	Failure        Outcome = "failure"
	InFlight       Outcome = "in_flight"
	Unconfirmed    Outcome = "unconfirmed"
)

// Launch is one result. Nil pointers serialize as null.
type Launch struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Mission            *string   `json:"mission"`
	LaunchedAt         time.Time `json:"launched_at"`
	Outcome            Outcome   `json:"outcome"`
	Provider           *string   `json:"provider"`
	Vehicle            *string   `json:"vehicle"`
	Pad                *string   `json:"pad"`
	Location           *string   `json:"location"`
	Orbit              *string   `json:"orbit"`
	MissionDescription *string   `json:"mission_description"`
	FailureReason      *string   `json:"failure_reason"`
}

// Snapshot lists launches newest first.
type Snapshot struct {
	UpdatedAt time.Time `json:"updated_at"`
	Launches  []Launch  `json:"launches"`
}

func (s Snapshot) Validate() error {
	if s.UpdatedAt.IsZero() {
		return errors.New("launch results snapshot is missing updated_at")
	}
	if len(s.Launches) == 0 || len(s.Launches) > MaxLaunches {
		return fmt.Errorf("launch results snapshot has %d launches", len(s.Launches))
	}
	for i, launch := range s.Launches {
		if launch.ID == "" || launch.Name == "" || launch.LaunchedAt.IsZero() {
			return fmt.Errorf("launch %d is missing id, name or launched_at", i)
		}
		switch launch.Outcome {
		case Success, PartialFailure, Failure, InFlight, Unconfirmed:
		default:
			return fmt.Errorf("launch %d has an unknown outcome", i)
		}
	}
	return nil
}

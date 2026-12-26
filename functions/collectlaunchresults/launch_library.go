package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/launchresults"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const launchesPath = "/launches/previous/?format=json&limit=20&mode=normal"

// optional leaves its zero value when an upstream field has an unexpected type,
// so that one odd field does not discard the launch.
type optional[T any] struct{ value T }

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	var value T
	if json.Unmarshal(data, &value) == nil {
		o.value = value
	}
	return nil
}

type named struct {
	Name optional[string] `json:"name"`
}

type upstreamLaunch struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Net    string `json:"net"`
	Status optional[struct {
		ID optional[int] `json:"id"`
	}] `json:"status"`
	FailReason optional[string] `json:"failreason"`
	Provider   optional[named]  `json:"launch_service_provider"`
	Rocket     optional[struct {
		Configuration optional[struct {
			Name     optional[string] `json:"name"`
			FullName optional[string] `json:"full_name"`
		}] `json:"configuration"`
	}] `json:"rocket"`
	Mission optional[struct {
		Name        optional[string] `json:"name"`
		Description optional[string] `json:"description"`
		Orbit       optional[struct {
			Name   optional[string] `json:"name"`
			Abbrev optional[string] `json:"abbrev"`
		}] `json:"orbit"`
	}] `json:"mission"`
	Pad optional[struct {
		Name     optional[string] `json:"name"`
		Location optional[named]  `json:"location"`
	}] `json:"pad"`
}

func fetchLaunches(ctx context.Context, client *http.Client, apiURL string) ([]launchresults.Launch, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+launchesPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SpaceBits/1.0 (+https://github.com/jslow421/SpaceBits-services)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Launch Library returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, snapshot.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > snapshot.MaxBytes {
		return nil, errors.New("Launch Library response exceeds size limit")
	}
	return decodeLaunches(body)
}

// decodeLaunches returns the newest launches first. Records without an id,
// name or net are skipped, and a response with no usable record is an error.
func decodeLaunches(body []byte) ([]launchresults.Launch, error) {
	var list struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decode Launch Library response: %w", err)
	}
	launches := make([]launchresults.Launch, 0, len(list.Results))
	for i, raw := range list.Results {
		launch, err := decodeLaunch(raw)
		if err != nil {
			log.Printf("skipping Launch Library result %d: %v", i, err)
			continue
		}
		launches = append(launches, launch)
	}
	if len(launches) == 0 {
		return nil, errors.New("Launch Library returned no usable launches")
	}
	slices.SortStableFunc(launches, func(a, b launchresults.Launch) int {
		return b.LaunchedAt.Compare(a.LaunchedAt)
	})
	return launches[:min(len(launches), launchresults.MaxLaunches)], nil
}

func decodeLaunch(raw []byte) (launchresults.Launch, error) {
	var source upstreamLaunch
	if err := json.Unmarshal(raw, &source); err != nil {
		return launchresults.Launch{}, err
	}
	id, name := strings.TrimSpace(source.ID), strings.TrimSpace(source.Name)
	if id == "" || name == "" {
		return launchresults.Launch{}, errors.New("missing id or name")
	}
	net, err := time.Parse(time.RFC3339, source.Net)
	if err != nil || net.IsZero() {
		return launchresults.Launch{}, errors.New("missing or invalid net")
	}
	mission := source.Mission.value
	rocket := source.Rocket.value.Configuration.value
	pad := source.Pad.value
	return launchresults.Launch{
		ID:                 id,
		Name:               name,
		Mission:            text(mission.Name),
		LaunchedAt:         net.UTC().Truncate(time.Second),
		Outcome:            outcome(source.Status.value.ID.value),
		Provider:           text(source.Provider.value.Name),
		Vehicle:            text(rocket.FullName, rocket.Name),
		Pad:                text(pad.Name),
		Location:           text(pad.Location.value.Name),
		Orbit:              text(mission.Orbit.value.Name, mission.Orbit.value.Abbrev),
		MissionDescription: text(mission.Description),
		FailureReason:      text(source.FailReason),
	}, nil
}

// text returns the first non-blank value, or nil if there is none.
func text(values ...optional[string]) *string {
	for _, candidate := range values {
		if trimmed := strings.TrimSpace(candidate.value); trimmed != "" {
			return &trimmed
		}
	}
	return nil
}

func outcome(statusID int) launchresults.Outcome {
	switch statusID {
	case 3, 9: // Success, Payload Deployed
		return launchresults.Success
	case 4:
		return launchresults.Failure
	case 7:
		return launchresults.PartialFailure
	case 6:
		return launchresults.InFlight
	default:
		return launchresults.Unconfirmed
	}
}

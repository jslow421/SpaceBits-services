package main

import (
	"cmp"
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

	"github.com/jslow421/SpaceBits-services/functions/internal/launchschedule"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const launchesPath = "/launches/upcoming/?format=json&limit=25&mode=normal&hide_recent_previous=true"

// optional leaves its zero value for unexpected upstream field types, so
// malformed optional metadata does not discard an otherwise usable launch.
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

type upstreamCode struct {
	ID     optional[*int]   `json:"id"`
	Name   optional[string] `json:"name"`
	Abbrev optional[string] `json:"abbrev"`
}

func (c upstreamCode) toCode() *launchschedule.Code {
	if c.ID.value == nil {
		return nil
	}
	return &launchschedule.Code{
		ID:     c.ID.value,
		Name:   strings.TrimSpace(c.Name.value),
		Abbrev: strings.TrimSpace(c.Abbrev.value),
	}
}

type upstreamLaunch struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Net             string                 `json:"net"`
	Status          optional[upstreamCode] `json:"status"`
	NetPrecision    optional[upstreamCode] `json:"net_precision"`
	WindowStart     optional[string]       `json:"window_start"`
	WindowEnd       optional[string]       `json:"window_end"`
	Probability     optional[*int]         `json:"probability"`
	WeatherConcerns optional[string]       `json:"weather_concerns"`
	Provider        optional[named]        `json:"launch_service_provider"`
	Rocket          optional[struct {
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

func fetchUpcoming(ctx context.Context, client *http.Client, apiURL string) ([]byte, error) {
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
	return body, nil
}

func decodeSchedule(body []byte, collectedAt time.Time) ([]launchschedule.Launch, error) {
	var page struct {
		Count   *int              `json:"count"`
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decode Launch Library response: %w", err)
	}
	if page.Results == nil || page.Count == nil || *page.Count < len(page.Results) ||
		(len(page.Results) == 0 && *page.Count != 0) {
		return nil, errors.New("Launch Library returned an invalid upcoming launches page")
	}

	launches := make([]launchschedule.Launch, 0, len(page.Results))
	seen := make(map[string]bool, len(page.Results))
	skipped := 0
	for _, raw := range page.Results {
		launch, err := decodeLaunch(raw, collectedAt)
		if err != nil {
			skipped++
			continue
		}
		if seen[launch.ID] {
			return nil, errors.New("Launch Library returned duplicate launch IDs")
		}
		seen[launch.ID] = true
		if !launch.HasLaunched() {
			launches = append(launches, launch)
		}
	}
	if len(launches) == 0 && skipped > 0 {
		return nil, errors.New("Launch Library returned no usable upcoming launches")
	}
	if skipped > 0 {
		log.Printf("skipped %d malformed Launch Library launch records", skipped)
	}
	slices.SortFunc(launches, func(a, b launchschedule.Launch) int {
		if order := a.Net.Compare(b.Net); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return launches[:min(len(launches), launchschedule.MaxLaunches)], nil
}

func decodeLaunch(raw []byte, collectedAt time.Time) (launchschedule.Launch, error) {
	var source upstreamLaunch
	if err := json.Unmarshal(raw, &source); err != nil {
		return launchschedule.Launch{}, err
	}
	net := parseTimestamp(source.Net)
	if net == nil {
		return launchschedule.Launch{}, errors.New("missing or invalid net")
	}
	mission := source.Mission.value
	rocket := source.Rocket.value.Configuration.value
	pad := source.Pad.value
	launch := launchschedule.Launch{
		ID:                 strings.ToLower(strings.TrimSpace(source.ID)),
		Name:               strings.TrimSpace(source.Name),
		Mission:            text(mission.Name),
		Provider:           text(source.Provider.value.Name),
		Vehicle:            text(rocket.FullName, rocket.Name),
		Pad:                text(pad.Name),
		Location:           text(pad.Location.value.Name),
		Orbit:              text(mission.Orbit.value.Name, mission.Orbit.value.Abbrev),
		MissionDescription: text(mission.Description),
		Status:             source.Status.value.toCode(),
		NetPrecision:       source.NetPrecision.value.toCode(),
		Net:                *net,
	}
	if !launch.ValidIdentity() {
		return launchschedule.Launch{}, errors.New("missing or invalid launch identity")
	}
	if launch.HasConfirmedTime(collectedAt) {
		launch.LiftoffAt = net
		launch.WindowStart = parseTimestamp(source.WindowStart.value)
		launch.WindowEnd = parseTimestamp(source.WindowEnd.value)
		if !launch.HasValidWindow() {
			launch.WindowStart, launch.WindowEnd = nil, nil
		}
		if probability := source.Probability.value; probability != nil && *probability >= 0 && *probability <= 100 {
			launch.Probability = probability
		}
		launch.WeatherConcerns = text(source.WeatherConcerns)
	}
	return launch, nil
}

func parseTimestamp(value string) *time.Time {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil || t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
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

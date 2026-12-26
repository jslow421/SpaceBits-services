package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/people"
	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const (
	astronautsPath  = "/astronauts/?format=json&in_space=true&is_human=true&limit=100"
	expeditionsPath = "/expeditions/?format=json&is_active=true&limit=100&mode=detailed"
)

type astronaut struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	InSpace bool   `json:"in_space"`

	// Optional details stay raw, so that an unexpected shape never fails the collection.
	Agency      json.RawMessage `json:"agency"`
	Nationality json.RawMessage `json:"nationality"`
	TimeInSpace json.RawMessage `json:"time_in_space"`
	LastFlight  json.RawMessage `json:"last_flight"`
}

type expedition struct {
	Station struct {
		Name string `json:"name"`
	} `json:"spacestation"`
	Crew []struct {
		Astronaut struct {
			ID int `json:"id"`
		} `json:"astronaut"`
	} `json:"crew"`
}

func fetchRoster(ctx context.Context, client *http.Client, apiURL string, now time.Time) ([]people.Person, error) {
	astronauts, err := fetchList[astronaut](ctx, client, apiURL+astronautsPath)
	if err != nil {
		return nil, fmt.Errorf("get current astronauts: %w", err)
	}
	expeditions, err := fetchList[expedition](ctx, client, apiURL+expeditionsPath)
	if err != nil {
		return nil, fmt.Errorf("get active expeditions: %w", err)
	}
	return matchStations(astronauts, expeditions, now)
}

func fetchList[T any](ctx context.Context, client *http.Client, url string) ([]T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
	var list struct {
		Count   int    `json:"count"`
		Next    string `json:"next"`
		Results []T    `json:"results"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decode Launch Library response: %w", err)
	}
	if list.Count == 0 || list.Count != len(list.Results) || list.Next != "" {
		return nil, errors.New("Launch Library returned an empty or incomplete roster")
	}
	return list.Results, nil
}

func matchStations(astronauts []astronaut, expeditions []expedition, now time.Time) ([]people.Person, error) {
	locations := make(map[int]string)
	for _, expedition := range expeditions {
		station := stationLabel(expedition.Station.Name)
		if station == "" || len(expedition.Crew) == 0 {
			return nil, errors.New("active expedition has no station or crew")
		}
		for _, member := range expedition.Crew {
			id := member.Astronaut.ID
			if id <= 0 {
				return nil, errors.New("expedition crew member is missing an astronaut ID")
			}
			if previous, exists := locations[id]; exists && previous != station {
				return nil, fmt.Errorf("conflicting stations for astronaut %d", id)
			}
			locations[id] = station
		}
	}

	roster := make([]people.Person, 0, len(astronauts))
	observed := make(map[int]bool)
	stations := make(map[string]bool)
	for _, astronaut := range astronauts {
		if astronaut.ID <= 0 || !astronaut.InSpace || strings.TrimSpace(astronaut.Name) == "" {
			return nil, errors.New("invalid astronaut in current roster")
		}
		if observed[astronaut.ID] {
			return nil, fmt.Errorf("duplicate astronaut %d in current roster", astronaut.ID)
		}
		observed[astronaut.ID] = true
		station := locations[astronaut.ID]
		if station == "" {
			// People between stations or on standalone flights may have no expedition.
			station = "Unknown"
		}
		stations[station] = true
		roster = append(roster, astronaut.person(station, now))
	}
	if !stations["ISS"] || !stations["Tiangong"] {
		return nil, errors.New("current roster lacks ISS or Tiangong coverage")
	}
	return roster, nil
}

func stationLabel(name string) string {
	name = strings.TrimSpace(name)
	switch strings.ToLower(name) {
	case "international space station", "iss":
		return "ISS"
	case "tiangong space station", "tiangong":
		return "Tiangong"
	default:
		return name
	}
}

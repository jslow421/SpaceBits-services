package main

import (
	"encoding/json"
	"fmt"
)

// Required scalars are pointers so an absent value is distinguishable from a
// valid zero, false or empty string. Optional fields serialize as null.
type launches struct {
	ValidAuth *bool    `json:"valid_auth"`
	Count     *uint32  `json:"count"`
	Limit     *uint32  `json:"limit"`
	Total     *uint64  `json:"total"`
	LastPage  *uint64  `json:"last_page"`
	Result    []launch `json:"result"`
}

type launch struct {
	ID                 *uint64   `json:"id"`
	COSPARID           *string   `json:"cospar_id"`
	SortDate           *string   `json:"sort_date"`
	Name               *string   `json:"name"`
	Provider           provider  `json:"provider"`
	Vehicle            vehicle   `json:"vehicle"`
	Pad                *pad      `json:"pad"`
	Missions           []mission `json:"missions"`
	MissionDescription *string   `json:"mission_description"`
	LaunchDescription  *string   `json:"launch_description"`
	WinOpen            *string   `json:"win_open"`
	T0                 *string   `json:"t0"`
	WinClose           *string   `json:"win_close"`
	DateString         *string   `json:"date_str"`
	Tags               []tag     `json:"tags"`
	Slug               *string   `json:"slug"`
	WeatherSummary     *string   `json:"weather_summary"`
	WeatherTemp        *int32    `json:"weather_temp"`
	WeatherCondition   *string   `json:"weather_condition"`
	WeatherWindMPH     *int32    `json:"weather_wind_mph"`
	WeatherIcon        *string   `json:"weather_icon"`
	WeatherUpdated     *string   `json:"weather_updated"`
	QuickText          *string   `json:"quick_text"`
	Suborbital         *bool     `json:"suborbital"`
	Modified           *string   `json:"modified"`
}

type provider struct {
	ID   *uint64 `json:"id"`
	Name *string `json:"name"`
	Slug *string `json:"slug"`
}

type vehicle struct {
	ID        *uint64 `json:"id"`
	Name      *string `json:"name"`
	CompanyID *uint64 `json:"company_id"`
	Slug      *string `json:"slug"`
	Pad       *pad    `json:"pad"`
}

type pad struct {
	ID       *uint64  `json:"id"`
	Name     *string  `json:"name"`
	Location location `json:"location"`
}

type location struct {
	ID        *uint64 `json:"id"`
	Name      *string `json:"name"`
	State     *string `json:"state"`
	StateName *string `json:"state_name"`
	Country   *string `json:"country"`
	Slug      *string `json:"slug"`
}

func (p *location) UnmarshalJSON(data []byte) error {
	type locationFields location
	fields := struct {
		*locationFields
		StateName       json.RawMessage `json:"state_name"`
		LegacyStateName json.RawMessage `json:"statename"`
	}{locationFields: (*locationFields)(p)}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.StateName != nil && fields.LegacyStateName != nil {
		return fmt.Errorf("location contains both state_name and statename")
	}
	if fields.StateName == nil {
		fields.StateName = fields.LegacyStateName
	}
	if fields.StateName == nil {
		return nil // validate with the other required location fields
	}
	return json.Unmarshal(fields.StateName, &p.StateName)
}

type mission struct {
	ID          *uint64 `json:"id"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type tag struct {
	ID   *uint64 `json:"id"`
	Text *string `json:"text"`
}

// transform validates the stored snapshot and encodes the response. An empty
// collectedAt is left out of the response.
func transform(data []byte, collectedAt string) ([]byte, error) {
	var snapshot launches
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode launches: %w", err)
	}
	if snapshot.ValidAuth == nil || snapshot.Count == nil || snapshot.Limit == nil ||
		snapshot.Total == nil || snapshot.LastPage == nil || snapshot.Result == nil {
		return nil, fmt.Errorf("launches snapshot is missing required fields")
	}
	for i, item := range snapshot.Result {
		if err := item.validate(); err != nil {
			return nil, fmt.Errorf("result[%d]: %w", i, err)
		}
	}
	return json.Marshal(struct {
		Launches    launches `json:"launches"`
		Date        string   `json:"date"`
		CollectedAt string   `json:"collected_at,omitempty"`
	}{Launches: snapshot, Date: "Coming soon", CollectedAt: collectedAt})
}

func (l launch) validate() error {
	if l.ID == nil || l.SortDate == nil || l.Name == nil || l.MissionDescription == nil ||
		l.LaunchDescription == nil || l.DateString == nil || l.Slug == nil || l.WeatherTemp == nil ||
		l.Suborbital == nil || l.Modified == nil || l.Missions == nil || l.Tags == nil {
		return fmt.Errorf("launch is missing required fields")
	}
	if l.Provider.ID == nil || l.Provider.Name == nil || l.Provider.Slug == nil {
		return fmt.Errorf("provider is missing required fields")
	}
	if l.Vehicle.ID == nil || l.Vehicle.Name == nil || l.Vehicle.CompanyID == nil || l.Vehicle.Slug == nil {
		return fmt.Errorf("vehicle is missing required fields")
	}
	if !l.Pad.valid() {
		return fmt.Errorf("pad is missing required fields")
	}
	if !l.Vehicle.Pad.valid() {
		return fmt.Errorf("vehicle.pad is missing required fields")
	}
	for i, m := range l.Missions {
		if m.ID == nil || m.Name == nil {
			return fmt.Errorf("missions[%d] is missing required fields", i)
		}
	}
	for i, t := range l.Tags {
		if t.ID == nil || t.Text == nil {
			return fmt.Errorf("tags[%d] is missing required fields", i)
		}
	}
	return nil
}

func (p *pad) valid() bool {
	return p == nil || (p.ID != nil && p.Name != nil && p.Location.ID != nil &&
		p.Location.Name != nil && p.Location.State != nil && p.Location.StateName != nil &&
		p.Location.Country != nil && p.Location.Slug != nil)
}

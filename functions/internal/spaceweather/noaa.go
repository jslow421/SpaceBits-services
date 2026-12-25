package spaceweather

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

func ParseAurora(data []byte, fetchedAt time.Time) (*Aurora, error) {
	var raw struct {
		ObservationTime time.Time `json:"Observation Time"`
		ForecastTime    time.Time `json:"Forecast Time"`
		Format          string    `json:"Data Format"`
		Coordinates     [][]*int  `json:"coordinates"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode NOAA OVATION: %w", err)
	}
	const size = longitudeCount * latitudeCount
	if raw.Format != "[Longitude, Latitude, Aurora]" || len(raw.Coordinates) != size {
		return nil, errors.New("unexpected NOAA OVATION data format or grid size")
	}
	values := make([]byte, size)
	var seen [size]bool
	for _, cell := range raw.Coordinates {
		if len(cell) != 3 || cell[0] == nil || cell[1] == nil || cell[2] == nil {
			return nil, errors.New("invalid NOAA OVATION coordinate")
		}
		longitude, latitude, value := *cell[0], *cell[1], *cell[2]
		if longitude < 0 || longitude >= longitudeCount ||
			latitude < latitudeStart || latitude >= latitudeStart+latitudeCount ||
			value < 0 || value > 100 {
			return nil, errors.New("NOAA OVATION coordinate or value out of range")
		}
		index := (latitude-latitudeStart)*longitudeCount + longitude
		if seen[index] {
			return nil, errors.New("duplicate NOAA OVATION coordinate")
		}
		seen[index] = true
		values[index] = byte(value)
	}
	aurora := &Aurora{
		SourceURL: AuroraURL, ObservationTimeUTC: raw.ObservationTime.UTC(),
		ForecastTimeUTC: raw.ForecastTime.UTC(), FetchedAtUTC: fetchedAt.UTC(),
		ExpiresAtUTC: raw.ForecastTime.UTC().Add(auroraExpiry),
		Grid: Grid{
			LongitudeStartDeg: 0, LatitudeStartDeg: latitudeStart,
			LongitudeCount: longitudeCount, LatitudeCount: latitudeCount, StepDeg: 1,
			ValueUnit: auroraUnit, ValuesBase64: base64.StdEncoding.EncodeToString(values),
		},
	}
	if err := aurora.validate(); err != nil {
		return nil, err
	}
	return aurora, nil
}

func ParseGeomagnetic(data []byte, fetchedAt time.Time) (*Geomagnetic, error) {
	var rows []struct {
		TimeTag   string   `json:"time_tag"`
		Kp        *float64 `json:"kp"`
		Kind      string   `json:"observed"`
		NOAAScale *string  `json:"noaa_scale"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("decode NOAA Kp series: %w", err)
	}
	if len(rows) == 0 || len(rows) > kpMaxRows {
		return nil, errors.New("unexpected NOAA Kp series length")
	}
	geomagnetic := &Geomagnetic{
		SourceURL: KpURL, FetchedAtUTC: fetchedAt.UTC(), PeriodHours: int(kpPeriod / time.Hour),
		Series: make([]KpPeriod, 0, len(rows)),
	}
	for _, row := range rows {
		start, err := time.Parse("2006-01-02T15:04:05", row.TimeTag)
		if err != nil {
			return nil, errors.New("invalid NOAA Kp time tag")
		}
		geomagnetic.Series = append(geomagnetic.Series, KpPeriod{
			StartsAtUTC: start, Kp: row.Kp, Kind: row.Kind, NOAAScale: row.NOAAScale,
		})
	}
	sort.Slice(geomagnetic.Series, func(i, j int) bool {
		return geomagnetic.Series[i].StartsAtUTC.Before(geomagnetic.Series[j].StartsAtUTC)
	})
	geomagnetic.ExpiresAtUTC = geomagnetic.expiry()
	if err := geomagnetic.validate(); err != nil {
		return nil, err
	}
	return geomagnetic, nil
}

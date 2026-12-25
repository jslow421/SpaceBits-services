package iss

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

const (
	SourceURL = "https://nasa-public-data.s3.amazonaws.com/iss-coords/current/ISS_OEM/ISS.OEM_J2K_EPH.txt"

	minForecast  = 72 * time.Hour
	maxSpan      = 16 * 24 * time.Hour
	maxSampleGap = 240 * time.Second
)

type source struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Snapshot struct {
	SchemaVersion        int       `json:"schemaVersion"`
	Source               source    `json:"source"`
	ObjectID             string    `json:"objectId"`
	Center               string    `json:"center"`
	ReferenceFrame       string    `json:"referenceFrame"`
	TimeSystem           string    `json:"timeSystem"`
	PositionUnit         string    `json:"positionUnit"`
	VelocityUnit         string    `json:"velocityUnit"`
	SourceGeneratedAtUTC time.Time `json:"sourceGeneratedAtUtc"`
	FetchedAtUTC         time.Time `json:"fetchedAtUtc"`
	ValidFromUTC         time.Time `json:"validFromUtc"`
	ValidUntilUTC        time.Time `json:"validUntilUtc"`
	Segments             []segment `json:"segments"`
}

type segment struct {
	EpochUTC      time.Time `json:"epochUtc"`
	ValidFromUTC  time.Time `json:"validFromUtc"`
	ValidUntilUTC time.Time `json:"validUntilUtc"`
	Vectors       []vector  `json:"vectors"`
}

// vector holds seconds since the segment epoch, position XYZ, and velocity XYZ.
type vector [7]float64

func (v *vector) UnmarshalJSON(data []byte) error {
	var values []*float64
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if len(values) != len(v) {
		return errors.New("invalid state vector size")
	}
	for i, value := range values {
		if value == nil {
			return errors.New("null state vector component")
		}
		v[i] = *value
	}
	return nil
}

func newSnapshot() Snapshot {
	return Snapshot{
		SchemaVersion: 1, Source: source{Name: "NASA/JSC/FOD/TOPO", URL: SourceURL},
		ObjectID: "1998-067A", Center: "EARTH", ReferenceFrame: "EME2000",
		TimeSystem: "UTC", PositionUnit: "km", VelocityUnit: "km/s",
	}
}

func (s Snapshot) validate() error {
	expected := newSnapshot()
	if s.SchemaVersion != expected.SchemaVersion || s.Source != expected.Source || s.ObjectID != expected.ObjectID ||
		s.Center != expected.Center || s.ReferenceFrame != expected.ReferenceFrame || s.TimeSystem != expected.TimeSystem ||
		s.PositionUnit != expected.PositionUnit || s.VelocityUnit != expected.VelocityUnit {
		return errors.New("unexpected ISS snapshot metadata")
	}
	if s.SourceGeneratedAtUTC.IsZero() || s.FetchedAtUTC.Before(s.SourceGeneratedAtUTC) {
		return errors.New("invalid ISS publication timestamps")
	}
	if len(s.Segments) == 0 || !s.ValidFromUTC.Equal(s.Segments[0].ValidFromUTC) ||
		!s.ValidUntilUTC.Equal(s.Segments[len(s.Segments)-1].ValidUntilUTC) || s.ValidUntilUTC.Sub(s.ValidFromUTC) > maxSpan {
		return errors.New("invalid ISS snapshot validity window")
	}
	for i, seg := range s.Segments {
		if i > 0 && seg.ValidFromUTC.Before(s.Segments[i-1].ValidUntilUTC) {
			return errors.New("ISS segments overlap or are out of order")
		}
		if err := seg.validate(); err != nil {
			return fmt.Errorf("ISS segment %d: %w", i+1, err)
		}
	}
	return nil
}

func (seg segment) validate() error {
	if seg.EpochUTC.IsZero() || len(seg.Vectors) < 2 || seg.Vectors[0][0] != 0 {
		return errors.New("missing segment epoch or state vectors")
	}
	for i, v := range seg.Vectors {
		if math.IsNaN(v[0]) || v[0] > maxSpan.Seconds() || (i > 0 &&
			(v[0] <= seg.Vectors[i-1][0] || vectorOffset(v)-vectorOffset(seg.Vectors[i-1]) > maxSampleGap)) {
			return errors.New("invalid state vector spacing")
		}
		radius := math.Hypot(math.Hypot(v[1], v[2]), v[3])
		speed := math.Hypot(math.Hypot(v[4], v[5]), v[6])
		// Broad LEO bounds catch non-finite, zero, and wrong-unit vectors.
		if !(radius >= 6400 && radius <= 7500 && speed >= 6 && speed <= 9) {
			return errors.New("invalid ISS position or velocity")
		}
	}
	end := seg.EpochUTC.Add(vectorOffset(seg.Vectors[len(seg.Vectors)-1]))
	if seg.ValidFromUTC.Before(seg.EpochUTC) || seg.ValidUntilUTC.After(end) || !seg.ValidFromUTC.Before(seg.ValidUntilUTC) {
		return errors.New("segment validity is outside its sampled window")
	}
	return nil
}

func vectorOffset(v vector) time.Duration {
	return time.Duration(math.Round(v[0] * float64(time.Second)))
}

func (s Snapshot) usableAt(now time.Time) bool {
	for _, seg := range s.Segments {
		if !now.Before(seg.ValidFromUTC) && !now.After(seg.ValidUntilUTC) {
			return true
		}
	}
	return false
}

func (s Snapshot) hasForecast(now time.Time) bool {
	through := now.Add(minForecast)
	coveredUntil := now
	for _, seg := range s.Segments {
		if !coveredUntil.Before(seg.ValidFromUTC) && !coveredUntil.After(seg.ValidUntilUTC) {
			if !seg.ValidUntilUTC.Before(through) {
				return true
			}
			coveredUntil = seg.ValidUntilUTC
		}
	}
	return false
}

func decodeSnapshot(data []byte) (Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return Snapshot{}, err
	}
	return s, s.validate()
}

// Transform validates the stored trajectory at the time of a reader request.
func Transform(data []byte, now time.Time) ([]byte, error) {
	s, err := decodeSnapshot(data)
	if err != nil {
		return nil, err
	}
	if now.Before(s.FetchedAtUTC) || !s.usableAt(now) {
		return nil, errors.New("ISS trajectory is unavailable for the current time")
	}
	return json.Marshal(s)
}

package spaceweather

import (
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

const (
	SchemaVersion = 1
	AuroraURL     = "https://services.swpc.noaa.gov/json/ovation_aurora_latest.json"
	KpURL         = "https://services.swpc.noaa.gov/products/noaa-planetary-k-index-forecast.json"

	longitudeCount = 360
	latitudeStart  = -90
	latitudeCount  = 181
	auroraUnit     = "NOAA SWPC OVATION percent"
	auroraExpiry   = 30 * time.Minute
	kpPeriod       = 3 * time.Hour
	kpPublishGrace = time.Hour
	kpMaxRows      = 128

	Observed  = "observed"
	Estimated = "estimated"
	Predicted = "predicted"
)

type Snapshot struct {
	SchemaVersion int          `json:"schemaVersion"`
	Aurora        *Aurora      `json:"aurora"`
	Geomagnetic   *Geomagnetic `json:"geomagnetic"`
}

type Aurora struct {
	SourceURL          string    `json:"sourceUrl"`
	ObservationTimeUTC time.Time `json:"observationTimeUtc"`
	ForecastTimeUTC    time.Time `json:"forecastTimeUtc"`
	FetchedAtUTC       time.Time `json:"fetchedAtUtc"`
	ExpiresAtUTC       time.Time `json:"expiresAtUtc"`
	Grid               Grid      `json:"grid"`
}

type Grid struct {
	LongitudeStartDeg int    `json:"longitudeStartDeg"`
	LatitudeStartDeg  int    `json:"latitudeStartDeg"`
	LongitudeCount    int    `json:"longitudeCount"`
	LatitudeCount     int    `json:"latitudeCount"`
	StepDeg           int    `json:"stepDeg"`
	ValueUnit         string `json:"valueUnit"`
	ValuesBase64      string `json:"valuesBase64"`
}

type Geomagnetic struct {
	SourceURL    string     `json:"sourceUrl"`
	FetchedAtUTC time.Time  `json:"fetchedAtUtc"`
	ExpiresAtUTC time.Time  `json:"expiresAtUtc"`
	PeriodHours  int        `json:"periodHours"`
	Series       []KpPeriod `json:"series"`
}

type KpPeriod struct {
	StartsAtUTC time.Time `json:"startsAtUtc"`
	Kp          *float64  `json:"kp"`
	Kind        string    `json:"kind"`
	NOAAScale   *string   `json:"noaaScale"`
}

func (s Snapshot) Validate() error {
	if s.SchemaVersion != SchemaVersion || (s.Aurora == nil && s.Geomagnetic == nil) {
		return errors.New("unexpected space weather schema or empty snapshot")
	}
	if s.Aurora != nil {
		if err := s.Aurora.validate(); err != nil {
			return fmt.Errorf("invalid aurora: %w", err)
		}
	}
	if s.Geomagnetic != nil {
		if err := s.Geomagnetic.validate(); err != nil {
			return fmt.Errorf("invalid geomagnetic data: %w", err)
		}
	}
	return nil
}

// Available drops expired products from the response without changing storage.
func (s Snapshot) Available(now time.Time) (Snapshot, error) {
	if s.Aurora != nil && (!now.Before(s.Aurora.ExpiresAtUTC) || now.Before(s.Aurora.FetchedAtUTC)) {
		s.Aurora = nil
	}
	if s.Geomagnetic != nil && (!now.Before(s.Geomagnetic.ExpiresAtUTC) || now.Before(s.Geomagnetic.FetchedAtUTC)) {
		s.Geomagnetic = nil
	}
	if s.Aurora == nil && s.Geomagnetic == nil {
		return Snapshot{}, errors.New("no current space weather products")
	}
	return s, nil
}

func (a *Aurora) validate() error {
	if a.SourceURL != AuroraURL ||
		a.ObservationTimeUTC.IsZero() || a.ObservationTimeUTC.After(a.FetchedAtUTC) ||
		a.ForecastTimeUTC.Before(a.ObservationTimeUTC) ||
		a.ForecastTimeUTC.Sub(a.ObservationTimeUTC) > 2*time.Hour ||
		!a.ExpiresAtUTC.Equal(a.ForecastTimeUTC.Add(auroraExpiry)) ||
		!a.FetchedAtUTC.Before(a.ExpiresAtUTC) {
		return errors.New("invalid OVATION source or times")
	}
	grid := a.Grid
	if grid.LongitudeStartDeg != 0 || grid.LatitudeStartDeg != latitudeStart ||
		grid.LongitudeCount != longitudeCount || grid.LatitudeCount != latitudeCount ||
		grid.StepDeg != 1 || grid.ValueUnit != auroraUnit ||
		len(grid.ValuesBase64) != base64.StdEncoding.EncodedLen(longitudeCount*latitudeCount) {
		return errors.New("unexpected OVATION grid format or dimensions")
	}
	values, err := base64.StdEncoding.DecodeString(grid.ValuesBase64)
	if err != nil || len(values) != longitudeCount*latitudeCount {
		return errors.New("invalid OVATION grid encoding")
	}
	for _, value := range values {
		if value > 100 {
			return errors.New("invalid OVATION grid value")
		}
	}
	return nil
}

func (g *Geomagnetic) latestObserved() time.Time {
	for i := len(g.Series) - 1; i >= 0; i-- {
		if g.Series[i].Kind == Observed {
			return g.Series[i].StartsAtUTC
		}
	}
	return time.Time{}
}

func (g *Geomagnetic) expiry() time.Time {
	observed := g.latestObserved()
	if observed.IsZero() {
		return time.Time{}
	}
	for i := len(g.Series) - 1; i >= 0; i-- {
		period := g.Series[i]
		if period.Kind == Estimated || period.Kind == Predicted {
			outlookEnd := period.StartsAtUTC.Add(kpPeriod)
			observedExpiry := observed.Add(2*kpPeriod + kpPublishGrace)
			if outlookEnd.Before(observedExpiry) {
				return outlookEnd
			}
			return observedExpiry
		}
	}
	return time.Time{}
}

func (g *Geomagnetic) validate() error {
	if g.SourceURL != KpURL || g.PeriodHours != int(kpPeriod/time.Hour) ||
		g.FetchedAtUTC.IsZero() || len(g.Series) == 0 || len(g.Series) > kpMaxRows ||
		!g.ExpiresAtUTC.Equal(g.expiry()) || !g.FetchedAtUTC.Before(g.ExpiresAtUTC) {
		return errors.New("invalid Kp source, series size or freshness")
	}
	var previous time.Time
	for _, period := range g.Series {
		start := period.StartsAtUTC
		if start.IsZero() || !start.Equal(start.Truncate(kpPeriod)) || !start.After(previous) ||
			start.After(g.FetchedAtUTC.Add(4*24*time.Hour)) || period.Kp == nil ||
			!(*period.Kp >= 0 && *period.Kp <= 9) {
			return errors.New("invalid Kp period timestamp, ordering or value")
		}
		previous = start
		switch period.Kind {
		case Observed:
			if start.After(g.FetchedAtUTC) {
				return errors.New("future Kp observation")
			}
		case Estimated, Predicted:
		default:
			return errors.New("unknown Kp period kind")
		}
		if scale := period.NOAAScale; scale != nil &&
			(len(*scale) != 2 || (*scale)[0] != 'G' || (*scale)[1] < '1' || (*scale)[1] > '5') {
			return errors.New("invalid NOAA geomagnetic storm scale")
		}
	}
	return nil
}

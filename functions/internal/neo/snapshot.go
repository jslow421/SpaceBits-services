package neo

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

type links struct {
	Next *string `json:"next"`
	Prev *string `json:"prev"`
	This *string `json:"this"`
}

func (l *links) UnmarshalJSON(body []byte) error {
	// NeoWs calls this link "self", while stored snapshots call it "this".
	type storedLinks links
	input := struct {
		storedLinks
		Self *string `json:"self"`
	}{}
	if err := json.Unmarshal(body, &input); err != nil {
		return err
	}
	*l = links(input.storedLinks)
	if l.This == nil {
		l.This = input.Self
	}
	return nil
}

type nearEarthObject struct {
	ID                             string          `json:"id"`
	ReferenceID                    string          `json:"neo_reference_id"`
	Name                           string          `json:"name"`
	JPLURL                         string          `json:"nasa_jpl_url"`
	AbsoluteMagnitude              *float64        `json:"absolute_magnitude_h"`
	EstimatedDiameter              diameter        `json:"estimated_diameter"`
	IsPotentiallyHazardousAsteroid *bool           `json:"is_potentially_hazardous_asteroid"`
	CloseApproaches                []closeApproach `json:"close_approach_data"`
	IsSentryObject                 *bool           `json:"is_sentry_object"`
	Links                          *links          `json:"links"`
}

type diameter struct {
	Kilometers diameterRange `json:"kilometers"`
	Meters     diameterRange `json:"meters"`
	Miles      diameterRange `json:"miles"`
	Feet       diameterRange `json:"feet"`
}

type diameterRange struct {
	Min *float64 `json:"estimated_diameter_min"`
	Max *float64 `json:"estimated_diameter_max"`
}

type closeApproach struct {
	Date             string       `json:"close_approach_date"`
	Epoch            *int64       `json:"epoch_date_close_approach"`
	RelativeVelocity velocity     `json:"relative_velocity"`
	MissDistance     missDistance `json:"miss_distance"`
	OrbitingBody     string       `json:"orbiting_body"`
}

type velocity struct {
	KilometersPerSecond string `json:"kilometers_per_second"`
	KilometersPerHour   string `json:"kilometers_per_hour"`
	MilesPerHour        string `json:"miles_per_hour"`
}

type missDistance struct {
	Astronomical string `json:"astronomical"`
	Lunar        string `json:"lunar"`
	Kilometers   string `json:"kilometers"`
	Miles        string `json:"miles"`
}

type snapshot struct {
	Links   *links            `json:"links"`
	Count   *int32            `json:"element_count"`
	Updated string            `json:"updated_date_time"`
	Objects []nearEarthObject `json:"near_earth_objects"`
}

type feed struct {
	Links   *links                       `json:"links"`
	Count   *int32                       `json:"element_count"`
	Objects map[string][]nearEarthObject `json:"near_earth_objects"`
}

func SnapshotFromFeed(body []byte, requestedAt, updatedAt time.Time) ([]byte, error) {
	var input feed
	if err := json.Unmarshal(body, &input); err != nil || input.Count == nil || input.Objects == nil {
		return nil, errors.New("invalid NASA feed")
	}
	total := 0
	for _, day := range input.Objects {
		if day == nil {
			return nil, errors.New("NASA feed contains an invalid day")
		}
		total += len(day)
	}
	if total != int(*input.Count) {
		return nil, errors.New("NASA feed element count does not match its day lists")
	}

	objects, found := input.Objects[requestedAt.UTC().Format(time.DateOnly)]
	if !found && len(input.Objects) == 0 {
		objects = []nearEarthObject{}
	}
	count := int32(len(objects))
	output := snapshot{
		Links:   input.Links,
		Count:   &count,
		Updated: updatedAt.UTC().Format("2006-01-02 15:04:05.999999999 MST"),
		Objects: objects,
	}
	if err := output.prepare(); err != nil {
		return nil, err
	}

	return json.Marshal(output)
}

func APIResponse(body []byte) ([]byte, error) {
	var data snapshot
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, errors.New("invalid NEO snapshot JSON")
	}
	if err := data.prepare(); err != nil {
		return nil, err
	}

	return json.Marshal(struct {
		Data    snapshot `json:"data"`
		Updated string   `json:"updated_date_time"`
	}{Data: data, Updated: data.Updated})
}

func (s *snapshot) prepare() error {
	if s.Count == nil || int(*s.Count) != len(s.Objects) || s.Updated == "" || s.Objects == nil || s.Links == nil {
		return errors.New("incomplete NEO snapshot")
	}
	if err := s.Links.sanitize(); err != nil {
		return err
	}
	for i := range s.Objects {
		if err := s.Objects[i].prepare(); err != nil {
			return err
		}
	}
	return nil
}

func (o *nearEarthObject) prepare() error {
	if o.ID == "" || o.ReferenceID == "" || o.Name == "" || o.JPLURL == "" || o.AbsoluteMagnitude == nil ||
		o.IsPotentiallyHazardousAsteroid == nil || o.IsSentryObject == nil || o.CloseApproaches == nil || o.Links == nil {
		return errors.New("incomplete near-Earth object")
	}
	for _, unit := range []diameterRange{o.EstimatedDiameter.Kilometers, o.EstimatedDiameter.Meters, o.EstimatedDiameter.Miles, o.EstimatedDiameter.Feet} {
		if unit.Min == nil || unit.Max == nil {
			return errors.New("incomplete asteroid diameter")
		}
	}
	for _, approach := range o.CloseApproaches {
		if approach.Date == "" || approach.Epoch == nil || approach.OrbitingBody == "" ||
			approach.RelativeVelocity.KilometersPerSecond == "" || approach.RelativeVelocity.KilometersPerHour == "" ||
			approach.RelativeVelocity.MilesPerHour == "" || approach.MissDistance.Astronomical == "" ||
			approach.MissDistance.Lunar == "" || approach.MissDistance.Kilometers == "" || approach.MissDistance.Miles == "" {
			return errors.New("incomplete close approach")
		}
	}

	clean, err := publicURL(o.JPLURL)
	if err != nil {
		return err
	}
	o.JPLURL = clean
	return o.Links.sanitize()
}

func (l *links) sanitize() error {
	for _, link := range []*string{l.Next, l.Prev, l.This} {
		if link != nil {
			clean, err := publicURL(*link)
			if err != nil {
				return err
			}
			*link = clean
		}
	}
	return nil
}

var errInvalidLink = errors.New("invalid NASA link in NEO data")

func publicURL(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errInvalidLink
	}
	u.Scheme = "https"
	if u.RawQuery, err = publicQuery(u.RawQuery); err != nil {
		return "", err
	}

	// JPL's Small-Body Database uses a query string inside its URL fragment.
	if path, query, ok := strings.Cut(u.EscapedFragment(), "?"); ok {
		query, err := publicQuery(query)
		if err != nil {
			return "", err
		}
		u.RawFragment = path
		if query != "" {
			u.RawFragment += "?" + query
		}
		u.Fragment, err = url.PathUnescape(u.RawFragment)
		if err != nil {
			return "", errInvalidLink
		}
	}
	return u.String(), nil
}

func publicQuery(raw string) (string, error) {
	if _, err := url.ParseQuery(raw); err != nil {
		return "", errInvalidLink
	}
	parts := strings.Split(raw, "&")
	public := parts[:0]
	for _, part := range parts {
		key, _, _ := strings.Cut(part, "=")
		key, _ = url.QueryUnescape(key) // ParseQuery already validated escapes.
		if !strings.EqualFold(key, "api_key") {
			public = append(public, part)
		}
	}
	return strings.Join(public, "&"), nil
}

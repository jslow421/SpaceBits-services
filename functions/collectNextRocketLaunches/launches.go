package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

type launchObject map[string]json.RawMessage

// Normalize the upstream fields that differ from the current Rust reader's
// contract, keeping unknown fields and nulls on optional fields intact.
func normalizeLaunches(body []byte) ([]byte, error) {
	var response launchObject
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if err := requireFields[bool](response, "valid_auth"); err != nil {
		return nil, err
	}
	if err := requireFields[uint32](response, "count", "limit"); err != nil {
		return nil, err
	}
	if err := requireFields[uint64](response, "total", "last_page"); err != nil {
		return nil, err
	}
	launches, err := requireField[[]launchObject](response, "result")
	if err != nil {
		return nil, err
	}
	var count uint32
	if err := json.Unmarshal(response["count"], &count); err != nil || int(count) != len(launches) {
		return nil, fmt.Errorf("count does not match result length %d", len(launches))
	}
	for i, launch := range launches {
		if err := normalizeLaunch(launch); err != nil {
			return nil, fmt.Errorf("result[%d]: %w", i, err)
		}
	}
	response["result"], err = json.Marshal(launches)
	if err != nil {
		return nil, err
	}
	return json.Marshal(response)
}

func normalizeLaunch(launch launchObject) error {
	if err := requireFields[uint64](launch, "id"); err != nil {
		return err
	}
	// The old collector wrote an empty string when these values were null.
	defaultNullStrings(launch, "mission_description", "launch_description")
	if err := requireFields[string](launch, "sort_date", "name", "mission_description",
		"launch_description", "date_str", "slug", "modified"); err != nil {
		return err
	}
	if err := requireFields[bool](launch, "suborbital"); err != nil {
		return err
	}
	if err := optionalStrings(launch, "cospar_id", "win_open", "t0", "win_close", "weather_summary",
		"weather_condition", "weather_icon", "weather_updated", "quick_text"); err != nil {
		return err
	}
	for _, field := range []string{"weather_temp", "weather_wind_mph"} {
		if err := normalizeWeather(launch, field); err != nil {
			return err
		}
	}
	provider, err := requireField[launchObject](launch, "provider")
	if err != nil {
		return err
	}
	if err := validateNamedObject(provider, "provider"); err != nil {
		return err
	}
	vehicle, err := requireField[launchObject](launch, "vehicle")
	if err != nil {
		return err
	}
	if err := validateNamedObject(vehicle, "vehicle"); err != nil {
		return err
	}
	if err := requireFields[uint64](vehicle, "company_id"); err != nil {
		return fmt.Errorf("vehicle: %w", err)
	}
	if err := normalizePad(launch); err != nil {
		return fmt.Errorf("pad: %w", err)
	}
	if err := normalizePad(vehicle); err != nil {
		return fmt.Errorf("vehicle.pad: %w", err)
	}
	launch["vehicle"], err = json.Marshal(vehicle)
	if err != nil {
		return err
	}
	if err := validateObjects(launch, "missions", "name", "description"); err != nil {
		return err
	}
	return validateObjects(launch, "tags", "text")
}

func normalizePad(parent launchObject) error {
	if missingOrNull(parent["pad"]) {
		return nil
	}
	pad, err := requireField[launchObject](parent, "pad")
	if err != nil {
		return err
	}
	if err := requireFields[uint64](pad, "id"); err != nil {
		return err
	}
	if err := requireFields[string](pad, "name"); err != nil {
		return err
	}
	location, err := requireField[launchObject](pad, "location")
	if err != nil {
		return err
	}
	if !missingOrNull(location["state_name"]) {
		location["statename"] = location["state_name"]
	}
	// The Rust reader accepts either spelling, but rejects both in one object.
	delete(location, "state_name")
	defaultNullStrings(location, "state", "statename")
	if err := requireFields[uint64](location, "id"); err != nil {
		return fmt.Errorf("location: %w", err)
	}
	if err := requireFields[string](location, "name", "state", "statename", "country", "slug"); err != nil {
		return fmt.Errorf("location: %w", err)
	}
	pad["location"], err = json.Marshal(location)
	if err != nil {
		return err
	}
	parent["pad"], err = json.Marshal(pad)
	return err
}

func normalizeWeather(launch launchObject, field string) error {
	raw := launch[field]
	if missingOrNull(raw) {
		if field == "weather_temp" {
			// The Rust reader requires an integer and the old writer used zero.
			launch[field] = json.RawMessage("0")
		}
		return nil
	}
	num := string(raw)
	if raw[0] == '"' {
		if err := json.Unmarshal(raw, &num); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	value, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("%s: expected a finite number", field)
	}
	value = math.Round(value)
	if value < math.MinInt32 || value > math.MaxInt32 {
		return fmt.Errorf("%s: out of the expected integer range", field)
	}
	launch[field] = json.RawMessage(strconv.FormatInt(int64(value), 10))
	return nil
}

func validateNamedObject(object launchObject, label string) error {
	if err := requireFields[uint64](object, "id"); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if err := requireFields[string](object, "name", "slug"); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return nil
}

func validateObjects(launch launchObject, field, requiredText string, optionalText ...string) error {
	items, err := requireField[[]launchObject](launch, field)
	if err != nil {
		return err
	}
	for i, item := range items {
		if err := requireFields[uint64](item, "id"); err != nil {
			return fmt.Errorf("%s[%d]: %w", field, i, err)
		}
		if err := requireFields[string](item, requiredText); err != nil {
			return fmt.Errorf("%s[%d]: %w", field, i, err)
		}
		if err := optionalStrings(item, optionalText...); err != nil {
			return fmt.Errorf("%s[%d]: %w", field, i, err)
		}
	}
	return nil
}

func requireField[T any](object launchObject, field string) (T, error) {
	var value T
	raw := object[field]
	if missingOrNull(raw) {
		return value, fmt.Errorf("%s: missing required value", field)
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, fmt.Errorf("%s: %w", field, err)
	}
	return value, nil
}

func requireFields[T any](object launchObject, fields ...string) error {
	for _, field := range fields {
		if _, err := requireField[T](object, field); err != nil {
			return err
		}
	}
	return nil
}

func defaultNullStrings(object launchObject, fields ...string) {
	for _, field := range fields {
		if missingOrNull(object[field]) {
			object[field] = json.RawMessage(`""`)
		}
	}
}

func optionalStrings(object launchObject, fields ...string) error {
	for _, field := range fields {
		if missingOrNull(object[field]) {
			continue
		}
		if _, err := requireField[string](object, field); err != nil {
			return err
		}
	}
	return nil
}

func missingOrNull(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
}

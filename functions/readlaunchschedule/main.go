package main

import (
	"encoding/json"
	"fmt"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/launchschedule"
)

func transform(data []byte) ([]byte, error) {
	var schedule launchschedule.Snapshot
	if err := json.Unmarshal(data, &schedule); err != nil {
		return nil, fmt.Errorf("decode launch schedule snapshot: %w", err)
	}
	if err := schedule.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(schedule)
}

func main() {
	feedreader.Start("", feedreader.DefaultMaxAge, transform)
}

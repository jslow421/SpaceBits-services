package main

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/spaceweather"
)

// Space weather is collected every five minutes, so cache it more briefly.
const maxAge = time.Minute

func transform(data []byte, now time.Time) ([]byte, error) {
	var snapshot spaceweather.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode space weather snapshot: %w", err)
	}
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	available, err := snapshot.Available(now)
	if err != nil {
		return nil, err
	}
	return json.Marshal(available)
}

func main() {
	feedreader.Start("", maxAge, func(data []byte) ([]byte, error) {
		return transform(data, time.Now())
	})
}

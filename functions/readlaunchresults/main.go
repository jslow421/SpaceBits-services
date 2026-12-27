package main

import (
	"encoding/json"
	"fmt"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/launchresults"
)

func transform(data []byte) ([]byte, error) {
	var snapshot launchresults.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode launch results snapshot: %w", err)
	}
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(snapshot)
}

func main() {
	feedreader.Start("", feedreader.DefaultMaxAge, transform)
}

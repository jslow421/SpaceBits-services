package main

import (
	"encoding/json"
	"fmt"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/people"
)

func transform(data []byte) ([]byte, error) {
	var snapshot people.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode people snapshot: %w", err)
	}
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	for i := range snapshot.People {
		if snapshot.People[i].Craft == "Shenzhou 15" {
			snapshot.People[i].Craft = "Shenzhou15"
		}
	}
	return json.Marshal(snapshot)
}

func main() {
	feedreader.Start("Content-Type,Authorization,", feedreader.DefaultMaxAge, transform)
}

package people

import (
	"errors"
	"strings"
)

const TimestampLayout = "2006-01-02 15:04:05 -0700"

type Person struct {
	Name  string `json:"name"`
	Craft string `json:"craft"`
}

type Snapshot struct {
	UpdateTime string   `json:"update_time"`
	People     []Person `json:"people"`
}

func (s Snapshot) Validate() error {
	if strings.TrimSpace(s.UpdateTime) == "" {
		return errors.New("people snapshot is missing update_time")
	}
	if s.People == nil {
		return errors.New("people snapshot is missing the people list")
	}
	for _, person := range s.People {
		if strings.TrimSpace(person.Name) == "" || strings.TrimSpace(person.Craft) == "" {
			return errors.New("people snapshot contains an empty name or craft")
		}
	}
	return nil
}

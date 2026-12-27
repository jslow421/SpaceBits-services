package main

import (
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/iss"
)

func main() {
	feedreader.Start("", feedreader.DefaultMaxAge, func(data []byte) ([]byte, error) {
		return iss.Transform(data, time.Now())
	})
}

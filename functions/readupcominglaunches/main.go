package main

import (
	"os"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
)

func main() {
	// CloudWatch reads metrics only from lines that are pure JSON, so write to
	// stdout rather than through log, which adds a prefix.
	feed := launchFeed{now: time.Now, metrics: os.Stdout}
	feedreader.StartWithLastModified("", feedreader.DefaultMaxAge, feed.respond)
}

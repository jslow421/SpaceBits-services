package main

import (
	"github.com/jslow421/SpaceBits-services/functions/internal/feedreader"
	"github.com/jslow421/SpaceBits-services/functions/internal/neo"
)

func main() {
	feedreader.Start("*", feedreader.DefaultMaxAge, neo.APIResponse)
}

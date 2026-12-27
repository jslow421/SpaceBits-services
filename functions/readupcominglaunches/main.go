package main

import "github.com/jslow421/SpaceBits-services/functions/internal/feedreader"

func main() {
	feedreader.Start("", feedreader.DefaultMaxAge, transform)
}

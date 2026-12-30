package main

import (
	"fmt"
	"io"
	"time"
)

// The collector runs every 15 minutes, so an older snapshot has missed several updates.
const staleAfter = time.Hour

// An embedded metric format record with no dimensions. The LaunchDataStale
// alarm in infra/lib/infra-stack.ts reads this namespace and metric name.
const staleReadMetric = `{"_aws":{"Timestamp":%d,"CloudWatchMetrics":[{"Namespace":"SpaceBits","Dimensions":[[]],` +
	`"Metrics":[{"Name":"StaleLaunchSnapshotReads","Unit":"Count"}]}]},"StaleLaunchSnapshotReads":1}` + "\n"

type launchFeed struct {
	now     func() time.Time
	metrics io.Writer
}

// respond encodes the response with the time the snapshot was collected, and
// records a metric when the snapshot being served is stale.
func (f launchFeed) respond(data []byte, lastModified *time.Time) ([]byte, error) {
	if lastModified == nil {
		return transform(data, "")
	}
	response, err := transform(data, lastModified.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	if now := f.now(); now.Sub(*lastModified) > staleAfter {
		// A lost metric must not stop the data being served.
		_, _ = fmt.Fprintf(f.metrics, staleReadMetric, now.UnixMilli())
	}
	return response, nil
}

package deepspace

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type estimateFetcher interface {
	Fetch(context.Context, Spacecraft, time.Time) (*Estimate, error)
}

func Collect(ctx context.Context, store *Store, horizons estimateFetcher, now time.Time) error {
	epoch := now.UTC().Truncate(24 * time.Hour)
	snapshot, etag, err := store.Load(ctx)
	switch {
	case errors.Is(err, errSnapshotUnreadable):
		snapshot = newSnapshot()
	case err != nil:
		return err
	}

	updated := false
	var failures []error
	for i, craft := range snapshot.Spacecraft {
		if craft.Estimate != nil && !craft.Estimate.AsOfUTC.Before(epoch) {
			continue
		}
		estimate, err := horizons.Fetch(ctx, craft, epoch)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", craft.ID, err))
			if errors.Is(err, errBackOff) || ctx.Err() != nil {
				break
			}
			continue
		}
		snapshot.Spacecraft[i].Estimate = estimate
		updated = true
	}
	if updated {
		if err := store.save(ctx, snapshot, etag); err != nil {
			failures = append(failures, err)
		}
	}
	// A partial refresh publishes the successful estimates and still reports a Lambda error.
	return errors.Join(failures...)
}

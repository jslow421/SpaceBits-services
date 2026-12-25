package iss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

type snapshotStore interface {
	Load(context.Context) ([]byte, string, error)
	Save(context.Context, []byte, string) error
}

type Collector struct {
	store snapshotStore
	http  *http.Client
	url   string
}

func NewCollector(store *snapshot.Store) *Collector {
	return &Collector{
		store: store, url: SourceURL,
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (c *Collector) Collect(ctx context.Context, now time.Time) error {
	candidate, err := fetch(ctx, c.http, c.url, now)
	if err != nil {
		return err
	}
	if !candidate.hasForecast(now) {
		return errors.New("ISS OEM lacks at least 72 hours of continuous coverage from now")
	}
	previousBody, etag, err := c.store.Load(ctx)
	if err != nil {
		return err
	}
	if previousBody != nil {
		previous, err := decodeSnapshot(previousBody)
		if err != nil {
			return fmt.Errorf("decode stored ISS snapshot: %w", err)
		}
		if candidate.SourceGeneratedAtUTC.Before(previous.SourceGeneratedAtUTC) {
			return errors.New("ISS OEM is older than the published trajectory")
		}
		if candidate.SourceGeneratedAtUTC.Equal(previous.SourceGeneratedAtUTC) {
			return nil
		}
	}
	body, err := json.Marshal(candidate)
	if err != nil {
		return fmt.Errorf("encode ISS snapshot: %w", err)
	}
	return c.store.Save(ctx, body, etag)
}

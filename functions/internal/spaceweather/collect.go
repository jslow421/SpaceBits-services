package spaceweather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const (
	collectionTimeout = 40 * time.Second
	requestTimeout    = 8 * time.Second
	storageTimeout    = 8 * time.Second
	maxKpBytes        = 64 << 10
)

type snapshotStore interface {
	Load(context.Context) ([]byte, string, error)
	Save(context.Context, []byte, string) error
}

func Collect(ctx context.Context, store snapshotStore, client *http.Client, now func() time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, collectionTimeout)
	defer cancel()

	aurora, auroraErr := fetchAurora(ctx, client, now)
	geomagnetic, kpErr := fetchGeomagnetic(ctx, client, now)
	if auroraErr != nil && kpErr != nil {
		return errors.Join(auroraErr, kpErr)
	}

	readCtx, stopRead := context.WithTimeout(ctx, storageTimeout)
	data, etag, err := store.Load(readCtx)
	stopRead()
	if err != nil {
		return errors.Join(auroraErr, kpErr, err)
	}
	var current Snapshot
	if data != nil {
		if err := json.Unmarshal(data, &current); err != nil {
			return errors.Join(auroraErr, kpErr, fmt.Errorf("decode stored space weather snapshot: %w", err))
		}
		if err := current.Validate(); err != nil {
			return errors.Join(auroraErr, kpErr, fmt.Errorf("validate stored space weather snapshot: %w", err))
		}
	} else {
		current.SchemaVersion = SchemaVersion
	}

	updated := false
	if aurora != nil {
		previous := current.Aurora
		if previous != nil && (aurora.FetchedAtUTC.Before(previous.FetchedAtUTC) ||
			aurora.ObservationTimeUTC.Before(previous.ObservationTimeUTC) ||
			(aurora.ObservationTimeUTC.Equal(previous.ObservationTimeUTC) && aurora.ForecastTimeUTC.Before(previous.ForecastTimeUTC))) {
			auroraErr = errors.New("NOAA OVATION response predates retained data")
		} else {
			current.Aurora = aurora
			updated = true
		}
	}
	if geomagnetic != nil {
		previous := current.Geomagnetic
		if previous != nil && (geomagnetic.FetchedAtUTC.Before(previous.FetchedAtUTC) ||
			geomagnetic.latestObserved().Before(previous.latestObserved())) {
			kpErr = errors.New("NOAA Kp response predates retained data")
		} else {
			current.Geomagnetic = geomagnetic
			updated = true
		}
	}
	if !updated {
		return errors.Join(auroraErr, kpErr)
	}

	payload, err := json.Marshal(current)
	if err == nil {
		writeCtx, stopWrite := context.WithTimeout(ctx, storageTimeout)
		err = store.Save(writeCtx, payload, etag)
		stopWrite()
	}
	// Report partial upstream failures even if a valid component was saved.
	return errors.Join(auroraErr, kpErr, err)
}

func fetchAurora(ctx context.Context, client *http.Client, now func() time.Time) (*Aurora, error) {
	body, err := fetch(ctx, client, AuroraURL, snapshot.MaxBytes)
	if err == nil {
		var aurora *Aurora
		aurora, err = ParseAurora(body, now())
		if err == nil {
			return aurora, nil
		}
	}
	return nil, fmt.Errorf("refresh NOAA OVATION: %w", err)
}

func fetchGeomagnetic(ctx context.Context, client *http.Client, now func() time.Time) (*Geomagnetic, error) {
	body, err := fetch(ctx, client, KpURL, maxKpBytes)
	if err == nil {
		var geomagnetic *Geomagnetic
		geomagnetic, err = ParseGeomagnetic(body, now())
		if err == nil {
			return geomagnetic, nil
		}
	}
	return nil, fmt.Errorf("refresh NOAA Kp: %w", err)
}

func fetch(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read NOAA response: %w", err)
	}
	if int64(len(body)) > maxBytes {
		return nil, errors.New("NOAA response exceeds size limit")
	}
	return body, nil
}

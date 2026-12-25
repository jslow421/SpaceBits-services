package iss

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jslow421/SpaceBits-services/functions/internal/snapshot"
)

const sourceTimeout = 20 * time.Second

func fetch(ctx context.Context, client *http.Client, url string, now time.Time) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Snapshot{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Snapshot{}, fmt.Errorf("request ISS OEM: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, fmt.Errorf("ISS OEM returned HTTP %d", resp.StatusCode)
	}
	limited := &io.LimitedReader{R: resp.Body, N: snapshot.MaxBytes + 1}
	s, err := parseOEM(limited, now)
	if limited.N <= 0 {
		return Snapshot{}, errors.New("ISS OEM exceeds download limit")
	}
	return s, err
}

type oemSegment struct {
	metadata map[string]string
	epoch    time.Time
	vectors  []vector
}

func parseOEM(reader io.Reader, fetchedAt time.Time) (Snapshot, error) {
	s := newSnapshot()
	s.FetchedAtUTC = fetchedAt.UTC()
	header := make(map[string]string)
	var current *oemSegment
	inMetadata := false
	appendSegment := func() error {
		seg, err := current.toSegment()
		if err != nil {
			return err
		}
		s.Segments = append(s.Segments, seg)
		return nil
	}

	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "", line == "COMMENT", strings.HasPrefix(line, "COMMENT "), strings.HasPrefix(line, "COMMENT\t"):
			continue
		case line == "META_START" && !inMetadata:
			if current != nil {
				if err := appendSegment(); err != nil {
					return Snapshot{}, err
				}
			}
			current = &oemSegment{metadata: make(map[string]string)}
			inMetadata = true
		case line == "META_STOP" && inMetadata:
			inMetadata = false
		case current == nil:
			if err := readField(header, line); err != nil {
				return Snapshot{}, err
			}
		case inMetadata:
			if err := readField(current.metadata, line); err != nil {
				return Snapshot{}, err
			}
		default:
			if err := current.readVector(line); err != nil {
				return Snapshot{}, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return Snapshot{}, fmt.Errorf("read ISS OEM: %w", err)
	}
	if current == nil || inMetadata || header["CCSDS_OEM_VERS"] != "2.0" || header["ORIGINATOR"] != s.Source.Name {
		return Snapshot{}, errors.New("missing or unsupported ISS OEM header or segment")
	}
	var err error
	s.SourceGeneratedAtUTC, err = parseEpoch(header["CREATION_DATE"])
	if err != nil {
		return Snapshot{}, fmt.Errorf("invalid ISS OEM generation time: %w", err)
	}
	if err := appendSegment(); err != nil {
		return Snapshot{}, err
	}
	s.ValidFromUTC = s.Segments[0].ValidFromUTC
	s.ValidUntilUTC = s.Segments[len(s.Segments)-1].ValidUntilUTC
	return s, s.validate()
}

func readField(fields map[string]string, line string) error {
	key, value, found := strings.Cut(line, "=")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	if !found || key == "" || value == "" {
		return errors.New("invalid ISS OEM metadata field")
	}
	if _, exists := fields[key]; exists {
		return fmt.Errorf("duplicate ISS OEM field %s", key)
	}
	fields[key] = value
	return nil
}

func (s *oemSegment) readVector(line string) error {
	fields := strings.Fields(line)
	if len(fields) != 7 {
		return errors.New("invalid ISS OEM state row")
	}
	epoch, err := parseEpoch(fields[0])
	if err != nil {
		return fmt.Errorf("invalid ISS OEM state epoch: %w", err)
	}
	if len(s.vectors) == 0 {
		s.epoch = epoch
	}
	v := vector{epoch.Sub(s.epoch).Seconds()}
	for i, field := range fields[1:] {
		value, err := strconv.ParseFloat(field, 64)
		if err != nil {
			return fmt.Errorf("invalid ISS OEM state coordinate: %w", err)
		}
		v[i+1] = value
	}
	s.vectors = append(s.vectors, v)
	return nil
}

func (s *oemSegment) toSegment() (segment, error) {
	m := s.metadata
	if m["OBJECT_NAME"] != "ISS" || (m["OBJECT_ID"] != "1998-067-A" && m["OBJECT_ID"] != "1998-067A") ||
		!strings.EqualFold(m["CENTER_NAME"], "EARTH") || m["REF_FRAME"] != "EME2000" || m["TIME_SYSTEM"] != "UTC" || m["REF_FRAME_EPOCH"] != "" {
		return segment{}, errors.New("unexpected ISS OEM object, frame, or time system")
	}
	start, err := parseEpoch(m["START_TIME"])
	if err != nil {
		return segment{}, fmt.Errorf("invalid ISS OEM start time: %w", err)
	}
	stop, err := parseEpoch(m["STOP_TIME"])
	if err != nil {
		return segment{}, fmt.Errorf("invalid ISS OEM stop time: %w", err)
	}
	if len(s.vectors) < 2 || !start.Equal(s.epoch) || stop.Sub(s.epoch).Seconds() != s.vectors[len(s.vectors)-1][0] {
		return segment{}, errors.New("ISS OEM samples do not span the declared interval")
	}
	seg := segment{EpochUTC: s.epoch, ValidFromUTC: start, ValidUntilUTC: stop, Vectors: s.vectors}
	if value := m["USEABLE_START_TIME"]; value != "" {
		seg.ValidFromUTC, err = parseEpoch(value)
		if err != nil {
			return segment{}, fmt.Errorf("invalid ISS OEM usable start time: %w", err)
		}
	}
	if value := m["USEABLE_STOP_TIME"]; value != "" {
		seg.ValidUntilUTC, err = parseEpoch(value)
		if err != nil {
			return segment{}, fmt.Errorf("invalid ISS OEM usable stop time: %w", err)
		}
	}
	return seg, nil
}

func parseEpoch(value string) (time.Time, error) {
	// NASA's KVN encodes UTC with an implicit or explicit Z suffix.
	return time.Parse("2006-01-02T15:04:05", strings.TrimSuffix(value, "Z"))
}

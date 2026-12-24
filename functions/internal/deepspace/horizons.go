package deepspace

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	horizonsEndpoint = "https://ssd.jpl.nasa.gov/api/horizons.api"
	maxHorizonsBytes = 128 * 1024
)

var (
	errBackOff = errors.New("Horizons asked clients to back off")
	targetID   = regexp.MustCompile(`(?m)^Target body name:[^\r\n]+\((-?[0-9]+)\)[ \t]+\{source:`)
	revisedOn  = regexp.MustCompile(`(?m)^\s*Revised:[ \t]+([A-Z][a-z]{2} [0-9]{1,2}, [0-9]{4})`)
)

type Horizons struct {
	client    *http.Client
	endpoint  string
	userAgent string
}

func NewHorizons(contact string) (*Horizons, error) {
	contact = strings.TrimSpace(contact)
	if contact == "" || strings.ContainsAny(contact, "\r\n()") {
		return nil, fmt.Errorf("HORIZONS_CONTACT requires an email address or HTTPS URL")
	}
	address, mailErr := mail.ParseAddress(contact)
	parsedURL, urlErr := url.Parse(contact)
	emailOK := mailErr == nil && address.Address == contact
	urlOK := urlErr == nil && parsedURL.Scheme == "https" && parsedURL.Hostname() != "" && parsedURL.User == nil
	if !emailOK && !urlOK {
		return nil, fmt.Errorf("HORIZONS_CONTACT requires an email address or HTTPS URL")
	}
	return &Horizons{
		client: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		endpoint:  horizonsEndpoint,
		userAgent: "SpaceBits-DeepSpace/1.0 (" + contact + ")",
	}, nil
}

func (h *Horizons) Fetch(ctx context.Context, spacecraft Spacecraft, epoch time.Time) (*Estimate, error) {
	query := url.Values{
		"format":      {"json"},
		"COMMAND":     {"'" + strconv.Itoa(spacecraft.HorizonsID) + "'"},
		"EPHEM_TYPE":  {"'OBSERVER'"},
		"CENTER":      {"'500@399'"},
		"QUANTITIES":  {"'20,21,22'"},
		"CSV_FORMAT":  {"'YES'"},
		"RANGE_UNITS": {"'AU'"},
		"OBJ_DATA":    {"'YES'"},
		"START_TIME":  {"'" + epoch.Format(time.DateOnly) + "'"},
		"STOP_TIME":   {"'" + epoch.AddDate(0, 0, 1).Format(time.DateOnly) + "'"},
		"STEP_SIZE":   {"'1 d'"},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", h.userAgent)
	request.Header.Set("Accept", "application/json")
	response, err := h.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request Horizons: %w", err)
	}
	defer response.Body.Close()

	switch {
	case response.StatusCode == http.StatusOK:
	case response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable ||
		response.Header.Get("Retry-After") != "":
		return nil, fmt.Errorf("%w (HTTP %d)", errBackOff, response.StatusCode)
	default:
		return nil, fmt.Errorf("Horizons responded with HTTP %d", response.StatusCode)
	}
	if mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type")); mediaType != "application/json" {
		return nil, fmt.Errorf("unexpected Horizons content type")
	}
	body, err := readBounded(response.Body, maxHorizonsBytes)
	if err != nil {
		return nil, fmt.Errorf("read Horizons response: %w", err)
	}
	return parseHorizons(body, spacecraft, epoch, time.Now().UTC())
}

func parseHorizons(body []byte, spacecraft Spacecraft, epoch, fetchedAt time.Time) (*Estimate, error) {
	var response struct {
		Signature struct {
			Source  string `json:"source"`
			Version string `json:"version"`
		} `json:"signature"`
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decode Horizons response: %w", err)
	}
	if response.Error != "" {
		return nil, fmt.Errorf("Horizons returned an error for the ephemeris query")
	}
	if response.Signature.Source != "NASA/JPL Horizons API" || response.Signature.Version != "1.2" {
		return nil, fmt.Errorf("unsupported Horizons signature version %q", response.Signature.Version)
	}

	result := strings.ReplaceAll(response.Result, "\r\n", "\n")
	preamble, rows, ok := strings.Cut(result, "\n$$SOE\n")
	if !ok {
		return nil, fmt.Errorf("missing Horizons table start")
	}
	rows, _, ok = strings.Cut(rows, "\n$$EOE")
	if !ok {
		return nil, fmt.Errorf("missing Horizons table end")
	}
	id := targetID.FindStringSubmatch(preamble)
	if len(id) == 0 || id[1] != strconv.Itoa(spacecraft.HorizonsID) {
		return nil, fmt.Errorf("unexpected Horizons target")
	}
	if !strings.Contains(preamble, "\nCenter body name: Earth (399) ") ||
		!strings.Contains(preamble, "\nCenter-site name: GEOCENTRIC\n") {
		return nil, fmt.Errorf("unexpected Horizons observing center")
	}
	header := ""
	for line := range strings.SplitSeq(preamble, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Date__(UT)__HR:MN,") {
			header = line
		}
	}
	if header == "" {
		return nil, fmt.Errorf("missing Horizons UTC table heading")
	}

	table := csv.NewReader(strings.NewReader(header + "\n" + rows))
	columns, err := table.Read()
	if err != nil {
		return nil, fmt.Errorf("decode Horizons table heading: %w", err)
	}
	index := map[string]int{}
	for i, column := range columns {
		index[strings.TrimSpace(column)] = i
	}
	for _, name := range []string{"delta", "1-way_down_LT", "VmagSn"} {
		if _, ok := index[name]; !ok {
			return nil, fmt.Errorf("missing Horizons column %q", name)
		}
	}
	for {
		row, err := table.Read()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("missing Horizons row for %s", epoch.Format(time.DateOnly))
		}
		if err != nil {
			return nil, fmt.Errorf("decode Horizons table row: %w", err)
		}
		if strings.TrimSpace(row[0]) != epoch.Format("2006-Jan-02 15:04") {
			continue
		}

		estimate := &Estimate{AsOfUTC: epoch, FetchedAtUTC: fetchedAt}
		quantities := []struct {
			column string
			value  *float64
		}{
			{"delta", &estimate.DistanceAU},
			{"1-way_down_LT", &estimate.OneWayLightTimeSeconds},
			{"VmagSn", &estimate.SunRelativeSpeedKmS},
		}
		for _, quantity := range quantities {
			value, err := strconv.ParseFloat(strings.TrimSpace(row[index[quantity.column]]), 64)
			if err != nil {
				return nil, fmt.Errorf("invalid Horizons %s value", quantity.column)
			}
			*quantity.value = value
		}
		estimate.OneWayLightTimeSeconds *= 60
		if revision := revisedOn.FindStringSubmatch(preamble); revision != nil {
			if date, err := time.Parse("Jan 2, 2006", revision[1]); err == nil {
				formatted := date.Format(time.DateOnly)
				estimate.TrajectoryRevisedOn = &formatted
			}
		}
		if err := estimate.validate(); err != nil {
			return nil, fmt.Errorf("validate Horizons estimate: %w", err)
		}
		return estimate, nil
	}
}

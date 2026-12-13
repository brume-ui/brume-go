package geocode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brume-ui/brume-go/form"
)

// DefaultNominatimURL is OpenStreetMap's Nominatim search endpoint.
const DefaultNominatimURL = "https://nominatim.openstreetmap.org/search"

const (
	// Limit is the most places a search answers.
	Limit           = 5
	defaultTimeout  = 5 * time.Second
	defaultCacheTTL = 24 * time.Hour
	maxCacheEntries = 1000
	maxBodyBytes    = 1 << 20
)

// Nominatim searches OpenStreetMap's Nominatim (brume-laravel's NominatimGeocoder). Use it by
// pointer: brume.Config{Geocoder: &geocode.Nominatim{UserAgent: "Acme admin (ops@acme.test)"}}.
//
// As Nominatim's usage policy asks, it sends UserAgent (required: Search fails without it), it
// makes at most one outbound request a second per Nominatim value (another is ErrThrottled), and
// it caches answers in memory by the normalised query, locale, countries and URL (at most 1000,
// for CacheTTL). Failures are ErrFailed and are not cached.
type Nominatim struct {
	URL       string        // default DefaultNominatimURL
	UserAgent string        // required, e.g. "Acme admin (https://acme.test)"
	Countries []string      // ISO 3166-1 codes to search within ("tw"); nil searches everywhere
	Timeout   time.Duration // of one request; default 5s
	CacheTTL  time.Duration // default 24h
	Client    *http.Client  // default http.DefaultClient

	mu    sync.Mutex
	last  time.Time // the last outbound request, the one-a-second mark
	cache map[string]cacheEntry
	now   func() time.Time // tests
}

type cacheEntry struct {
	results []Result
	expires time.Time
}

// Search implements Geocoder.
func (n *Nominatim) Search(ctx context.Context, query, locale string) ([]Result, error) {
	if strings.TrimSpace(n.UserAgent) == "" {
		return nil, errors.New("geocode: Nominatim needs a UserAgent that identifies the application (Nominatim's usage policy)")
	}
	query = strings.Join(strings.Fields(query), " ")
	endpoint := n.URL
	if endpoint == "" {
		endpoint = DefaultNominatimURL
	}
	countries := n.countryCodes()
	key := cacheKey(query, locale, countries, endpoint)

	n.mu.Lock()
	now := n.clock()
	if e, ok := n.cache[key]; ok && now.Before(e.expires) {
		n.mu.Unlock()
		return slices.Clone(e.results), nil
	}
	// Held for the whole second on purpose: it is the "one request per second" mark, not a mutex.
	if !n.last.IsZero() && now.Sub(n.last) < time.Second {
		n.mu.Unlock()
		return nil, fmt.Errorf("%w: Nominatim requests are limited to one per second", ErrThrottled)
	}
	n.last = now
	n.mu.Unlock()

	results, err := n.request(ctx, endpoint, query, locale, countries)
	if err != nil {
		return nil, err
	}
	ttl := n.CacheTTL
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	n.mu.Lock()
	n.put(key, results, ttl)
	n.mu.Unlock()
	return slices.Clone(results), nil
}

func (n *Nominatim) clock() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

// cacheKey is sha256 of the JSON of [lowercase query, locale, countries or null, url].
func cacheKey(query, locale, countries, endpoint string) string {
	var c any
	if countries != "" {
		c = countries
	}
	b, _ := json.Marshal([]any{strings.ToLower(query), locale, c, endpoint})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// put caches results under key (n.mu held). A full cache drops its expired entries, then the
// entry that expires first.
func (n *Nominatim) put(key string, results []Result, ttl time.Duration) {
	now := n.clock()
	if n.cache == nil {
		n.cache = map[string]cacheEntry{}
	}
	if _, ok := n.cache[key]; !ok && len(n.cache) >= maxCacheEntries {
		var oldest string
		var oldestAt time.Time
		for k, e := range n.cache {
			if !now.Before(e.expires) {
				delete(n.cache, k)
				continue
			}
			if oldest == "" || e.expires.Before(oldestAt) {
				oldest, oldestAt = k, e.expires
			}
		}
		if len(n.cache) >= maxCacheEntries {
			delete(n.cache, oldest)
		}
	}
	n.cache[key] = cacheEntry{results: slices.Clone(results), expires: now.Add(ttl)}
}

// countryCodes is Countries as Nominatim's countrycodes: lowercase, comma-separated, no spaces;
// "" for none.
func (n *Nominatim) countryCodes() string {
	codes := strings.ToLower(strings.ReplaceAll(strings.Join(n.Countries, ","), " ", ""))
	if strings.Trim(codes, ",") == "" {
		return ""
	}
	return codes
}

func (n *Nominatim) request(ctx context.Context, endpoint, query, locale, countries string) ([]Result, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("geocode: Nominatim URL: %w", err)
	}
	params := u.Query()
	params.Set("q", query)
	params.Set("format", "jsonv2")
	params.Set("limit", strconv.Itoa(Limit))
	params.Set("accept-language", strings.ReplaceAll(locale, "_", "-"))
	if countries != "" {
		params.Set("countrycodes", countries)
	}
	u.RawQuery = params.Encode()

	timeout := n.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("geocode: Nominatim request: %w", err)
	}
	req.Header.Set("User-Agent", n.UserAgent)
	req.Header.Set("Accept", "application/json")
	client := n.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: the geocoding service could not be reached: %v", ErrFailed, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: reading the answer: %v", ErrFailed, err)
	}
	var rows []any
	if resp.StatusCode < 200 || resp.StatusCode > 299 || !isList(body) {
		return nil, fmt.Errorf("%w: the geocoding service answered with status %d", ErrFailed, resp.StatusCode)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&rows); err != nil {
		return nil, fmt.Errorf("%w: the geocoding service answered with status %d", ErrFailed, resp.StatusCode)
	}
	return results(rows), nil
}

// isList reports whether body is a JSON array.
func isList(body []byte) bool {
	t := bytes.TrimLeft(body, " \t\r\n")
	return len(t) > 0 && t[0] == '['
}

// results maps Nominatim's rows (display_name, lat, lon) to at most Limit places, skipping rows
// without a label or with coordinates that are not numbers within range.
func results(rows []any) []Result {
	out := []Result{}
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		label, _ := m["display_name"].(string)
		lat, latOK := form.FormatCoordinate(m["lat"])
		lng, lngOK := form.FormatCoordinate(m["lon"])
		if label == "" || !latOK || !lngOK || !within(lat, 90) || !within(lng, 180) {
			continue
		}
		out = append(out, Result{Label: label, Lat: lat, Lng: lng})
		if len(out) == Limit {
			break
		}
	}
	return out
}

// within reports whether the decimal string v is within ±limit.
func within(v string, limit float64) bool {
	f, err := strconv.ParseFloat(v, 64)
	return err == nil && math.Abs(f) <= limit
}

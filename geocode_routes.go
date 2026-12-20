package brume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
)

// geocodePath is the map search endpoint: GET <prefix>/_brume/geocode?q=.
const geocodePath = "/_brume/geocode"

const (
	geocodeMinQuery = 2
	geocodeMaxQuery = 200
	geocodeMaxLabel = 200
)

// geocodeURL is the search URL map fields get (form.Env.GeocodeURL); "" without Config.Geocoder.
func (a *Admin) geocodeURL() string {
	if a.cfg.Geocoder == nil {
		return ""
	}
	return a.url(geocodePath)
}

// serveGeocode answers GET <prefix>/_brume/geocode?q= for a signed-in user (brume.auth, no
// permission), as brume-laravel's GeocodeController behind throttle:30,1:
//
//  1. 30 a minute per user, invalid queries included (429 "Too Many Attempts.");
//  2. q must be valid UTF-8 and, PHP-trimmed, 2..200 characters (422 geocode_query on q);
//  3. Config.Geocoder.Search(q, request locale): ErrThrottled answers 429 geocode_throttled with
//     Retry-After: 1; any other error or a panic answers 502 geocode_failed, logged unless it
//     wraps ErrFailed;
//  4. 200 GeocodeResponse: at most five places, skipping rows whose label is blank or not
//     UTF-8 and rows whose coordinates are not numbers within range; labels are cut to 200
//     characters and coordinates written as form.FormatCoordinate gives them.
//
// Every answer carries Cache-Control: private, no-store.
func (a *Admin) serveGeocode(w *sessionWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, []string{http.MethodGet, http.MethodHead})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	st := a.state(r)
	ctx := r.Context()
	key := "brume-geocode:" + auth.Subject(st.user)
	too, retry, err := a.geocodeThrottle.TooMany(ctx, key)
	if err == nil && !too {
		_, _, err = a.geocodeThrottle.Hit(ctx, key)
	}
	if err != nil {
		a.logger.Error("brume: geocode throttle", "err", err, "path", r.URL.Path)
		failJSON(w, r, a.ServerErrorPage(r))
		return
	}
	if too {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		writeJSONError(w, http.StatusTooManyRequests, "Too Many Attempts.")
		return
	}

	q, ok := geocodeQuery(r)
	if !ok {
		msg := i18n.T(st.locale, "form.geocode_query", nil)
		writeGeocodeJSON(w, http.StatusUnprocessableEntity, map[string]any{"message": msg, "errors": map[string][]string{"q": {msg}}})
		return
	}
	results, err := a.searchGeocoder(ctx, q, st.locale)
	switch {
	case errors.Is(err, geocode.ErrThrottled):
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusTooManyRequests, i18n.T(st.locale, "form.geocode_throttled", nil))
	case err != nil:
		if !errors.Is(err, geocode.ErrFailed) {
			a.logger.Error("brume: geocode", "err", err, "path", r.URL.Path)
		}
		writeJSONError(w, http.StatusBadGateway, i18n.T(st.locale, "form.geocode_failed", nil))
	default:
		writeGeocodeJSON(w, http.StatusOK, map[string]any{"results": geocodePlaces(results)})
	}
}

// geocodeQuery is the request's q (the last one, as PHP reads it), PHP-trimmed; false unless it
// is valid UTF-8 of 2..200 characters.
func geocodeQuery(r *http.Request) (string, bool) {
	values := r.URL.Query()["q"]
	if len(values) == 0 || !utf8.ValidString(values[len(values)-1]) {
		return "", false
	}
	q := phpval.PHPTrim(values[len(values)-1])
	n := utf8.RuneCountInString(q)
	return q, n >= geocodeMinQuery && n <= geocodeMaxQuery
}

// searchGeocoder calls Config.Geocoder; a panic is an error (Laravel catches any Throwable).
func (a *Admin) searchGeocoder(ctx context.Context, q, locale string) (results []geocode.Result, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			err = fmt.Errorf("geocoder panic: %v\n%s", rec, debug.Stack())
		}
	}()
	return a.cfg.Geocoder.Search(ctx, q, locale)
}

// geocodePlaces is the usable places of a geocoder's answer, at most geocode.Limit.
func geocodePlaces(results []geocode.Result) []geocode.Result {
	places := []geocode.Result{}
	for _, p := range results {
		if phpval.PHPTrim(p.Label) == "" || !utf8.ValidString(p.Label) {
			continue
		}
		lat, latOK := form.FormatCoordinate(p.Lat)
		lng, lngOK := form.FormatCoordinate(p.Lng)
		if !latOK || !lngOK || !coordinateWithin(lat, 90) || !coordinateWithin(lng, 180) {
			continue
		}
		label := p.Label
		if utf8.RuneCountInString(label) > geocodeMaxLabel {
			label = string([]rune(label)[:geocodeMaxLabel])
		}
		places = append(places, geocode.Result{Label: label, Lat: lat, Lng: lng})
		if len(places) == geocode.Limit {
			break
		}
	}
	return places
}

// coordinateWithin is PHP's abs((float) v) <= limit.
func coordinateWithin(v string, limit float64) bool {
	f, err := strconv.ParseFloat(v, 64)
	return err == nil && math.Abs(f) <= limit
}

func writeGeocodeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Package geocode turns address queries into places for the map field's search
// (GET <prefix>/_brume/geocode). Brume calls no geocoding service unless the host sets
// brume.Config.Geocoder (ruling G4b-R3); Nominatim is the built-in one.
package geocode

import (
	"context"
	"errors"
)

// Result is a place: a label and its coordinates as plain decimal strings, Lat within ±90 and
// Lng within ±180.
type Result struct {
	Label string `json:"label"`
	Lat   string `json:"lat"`
	Lng   string `json:"lng"`
}

// Geocoder turns an address query into at most five places. locale is the admin's locale
// ("zh_TW", "en", …).
//
// An error wrapping ErrThrottled answers 429 (try again in a second); any other error answers
// 502, and is logged unless it wraps ErrFailed. Rows with a blank label or coordinates that are
// not numbers within range are dropped by the route, never an error.
type Geocoder interface {
	Search(ctx context.Context, query, locale string) ([]Result, error)
}

var (
	// ErrThrottled is returned when the geocoder must not make another request yet.
	ErrThrottled = errors.New("geocode: too many requests")
	// ErrFailed is returned when the service did not answer usefully (network error, timeout,
	// error status, bad body).
	ErrFailed = errors.New("geocode: the geocoding service failed")
)

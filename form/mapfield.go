package form

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// MapSettings are the defaults of every map field (brume-laravel's brume.map config). The zero
// value is Laravel's: the leaflet provider centred on Taipei {25.0339, 121.5645} at zoom 15, with
// OpenStreetMap's tiles (ruling G4b-R8).
type MapSettings struct {
	Provider string    // "leaflet" (the default) or "google"; a field's Provider overrides it
	Center   *LatLng   // where an empty map is centred; nil for Taipei
	Zoom     int       // an empty map's zoom; 0 for 15
	Tiles    MapTiles  // a Leaflet map's tiles; an empty URL for OpenStreetMap's
	Google   MapGoogle // the google provider's key (required) and map id
}

// LatLng is a point: latitude and longitude in degrees.
type LatLng struct{ Lat, Lng float64 }

// MapTiles are a Leaflet map's tiles: the URL template, the attribution shown on the map and the
// largest zoom (0 sends none). An empty URL means OpenStreetMap's tiles, "© OpenStreetMap
// contributors" and 19.
type MapTiles struct {
	URL         string
	Attribution string
	MaxZoom     int
}

// MapGoogle is the google provider's browser key and, optionally, its map id.
type MapGoogle struct{ Key, MapID string }

// The map defaults (brume-laravel config/brume.php's map section).
var (
	defaultMapCenter = LatLng{Lat: 25.0339, Lng: 121.5645}
	defaultMapTiles  = MapTiles{
		URL:         "https://tile.openstreetmap.org/{z}/{x}/{y}.png",
		Attribution: "© OpenStreetMap contributors",
		MaxZoom:     19,
	}
)

const defaultMapZoom = 15

// errGoogleMapKey is the google provider without Config.Map.Google.Key (ruling G4b-R8).
// The message is the ruling's, verbatim (capitalised, with a full stop).
//
//lint:ignore ST1005 the message is fixed by ruling G4b-R8
var errGoogleMapKey = errors.New("brume: The google map provider needs Config.Map.Google.Key.")

// coordinateSyntax is a submitted bound (Map::SYNTAX): an optional sign, digits, and 1 to 7
// fraction digits after a point if there is one; no exponent, no spaces, no ".5", no "25.".
var coordinateSyntax = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]{1,7})?$`)

// coordinatePlain is a coordinate FormatCoordinate reads digit by digit: sign, whole and fraction.
var coordinatePlain = regexp.MustCompile(`^([+-]?)([0-9]+)(?:\.([0-9]*))?$`)

// Map is a point on a map, edited as two decimal strings ({lat, lng}) and stored in latColumn and
// lngColumn. Both bounds blank is no point (both columns null); one blank is an error on that
// bound. A bound has at most 7 fraction digits, latitude within ±90 and longitude within ±180,
// and is stored and read back as canonical text ("+025.033900" is "25.0339"). A point saved back
// unchanged writes neither column.
//
// The provider, centre, zoom and tiles come from Config.Map unless the field sets them. A Leaflet
// map searches addresses only when Config.Geocoder is set (ruling G4b-R3; see WithoutSearch).
func (f *Form) Map(name, label, latColumn, lngColumn string) *Field {
	fld := newField("map", name, label)
	assertPath(latColumn)
	assertPath(lngColumn)
	fld.startColumn, fld.endColumn = latColumn, lngColumn
	return f.add(fld)
}

// Provider is the map's provider, "leaflet" or "google" (Config.Map.Provider by default).
func (fld *Field) Provider(p string) *Field {
	fld.only("Provider", "map")
	if p != "leaflet" && p != "google" {
		panic("brume: Map provider must be leaflet or google.")
	}
	fld.mapProvider = p
	return fld
}

// Zoom is a map's zoom while it is empty, 1 to 20 (Config.Map.Zoom by default).
func (fld *Field) Zoom(n int) *Field {
	fld.only("Zoom", "map")
	if n < 1 || n > 20 {
		panic("brume: Map zoom must be between 1 and 20.")
	}
	fld.schema.set("zoom", n)
	return fld
}

// Center is where a map is centred while it is empty (Config.Map.Center by default).
func (fld *Field) Center(lat, lng float64) *Field {
	fld.only("Center", "map")
	if !validCenter(lat, lng) {
		panic("brume: Map center must be within latitude ±90 and longitude ±180.")
	}
	fld.schema.set("center", latLngObj(LatLng{Lat: lat, Lng: lng}))
	return fld
}

// WithoutSearch hides a map's address search (the coordinate inputs and the map remain).
func (fld *Field) WithoutSearch() *Field {
	fld.only("WithoutSearch", "map")
	fld.mapNoSearch = true
	return fld
}

func validCenter(lat, lng float64) bool {
	finite := func(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) }
	return finite(lat) && finite(lng) && math.Abs(lat) <= 90 && math.Abs(lng) <= 180
}

func latLngObj(p LatLng) *obj { return newObj().set("lat", p.Lat).set("lng", p.Lng) }

// mapSchema appends a map's keys to its FieldDef o (Map::toSchema): provider, center, zoom, then
// google or tiles, then search. A centre or zoom the field set keeps its place. The google
// provider without a key is an error, an invalid Config.Map.Provider a panic.
func (fld *Field) mapSchema(o *obj, r render) error {
	settings := r.mapSettings
	provider := fld.mapProvider
	if provider == "" {
		provider = settings.Provider
		if provider == "" {
			provider = "leaflet"
		}
		if provider != "leaflet" && provider != "google" {
			panic("brume: Config.Map.Provider must be leaflet or google.")
		}
	}
	o.set("provider", provider)
	if !o.has("center") {
		center := defaultMapCenter
		if settings.Center != nil {
			center = *settings.Center
		}
		o.set("center", latLngObj(center))
	}
	if !o.has("zoom") {
		zoom := settings.Zoom
		if zoom == 0 {
			zoom = defaultMapZoom
		}
		o.set("zoom", zoom)
	}
	if provider == "google" {
		if settings.Google.Key == "" {
			return errGoogleMapKey
		}
		google := newObj().set("key", settings.Google.Key)
		if settings.Google.MapID != "" {
			google.set("mapId", settings.Google.MapID)
		}
		o.set("google", google)
		if !fld.mapNoSearch {
			// Google's place search runs in the browser: search only has to be there, an object.
			o.set("search", newObj())
		}
		return nil
	}
	tiles := settings.Tiles
	if tiles.URL == "" {
		tiles = defaultMapTiles
	}
	t := newObj().set("url", tiles.URL).set("attribution", tiles.Attribution)
	if tiles.MaxZoom != 0 {
		t.set("maxZoom", tiles.MaxZoom)
	}
	o.set("tiles", t)
	if !fld.mapNoSearch && r.geocodeURL != "" {
		o.set("search", newObj().set("url", r.geocodeURL))
	}
	return nil
}

// mapBoundBlank is Map::blank: absent, nil, or empty after JavaScript's trim().
func mapBoundBlank(v any) bool {
	s, isString := v.(string)
	return v == nil || isString && phpval.JSTrim(s) == ""
}

// mapNormalizeBlank is Map::normalizeBlank: a bound JavaScript's trim() empties is nil.
func mapNormalizeBlank(v any) any {
	point, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(point))
	for k, b := range point {
		if (k == "lat" || k == "lng") && mapBoundBlank(b) {
			b = nil
		}
		out[k] = b
	}
	return out
}

// mapAllBlank is Map::allBlankRule's test: a non-empty object whose two bounds are blank.
func mapAllBlank(v any) bool {
	point, ok := v.(map[string]any)
	return ok && len(point) > 0 && mapBoundBlank(point["lat"]) && mapBoundBlank(point["lng"])
}

// mapErrors is Map::valueErrors: a submitted point's errors, suffix "" for the field itself,
// else "lat" or "lng". nil and an empty object or list have none; anything but an object of lat
// and lng is one field error; then each bound is checked: blank while the other is not, not a
// string, not the syntax, out of range.
func (fld *Field) mapErrors(locale string, v any) []structuralError {
	switch x := v.(type) {
	case nil:
		return nil
	case map[string]any:
		if len(x) == 0 {
			return nil
		}
	case []any:
		if len(x) == 0 {
			return nil
		}
	}
	shape := i18n.T(locale, "form.map_invalid", map[string]string{"attribute": fld.label})
	point, ok := v.(map[string]any)
	if !ok || !arrayKeysIn(point, []string{"lat", "lng"}) {
		return []structuralError{{"", shape}}
	}
	var out []structuralError
	for _, b := range []struct {
		name, other, limit string
	}{{"lat", "lng", "90"}, {"lng", "lat", "180"}} {
		item := point[b.name]
		s, isString := item.(string)
		switch {
		case mapBoundBlank(item):
			if !mapBoundBlank(point[b.other]) {
				out = append(out, structuralError{b.name, i18n.T(locale, "form.map_"+b.name+"_required", nil)})
			}
		case !isString:
			out = append(out, structuralError{b.name, shape})
		case !coordinateSyntax.MatchString(s):
			out = append(out, structuralError{b.name, i18n.T(locale, "form.map_syntax", nil)})
		default:
			n := strings.TrimLeft(s, "+")
			if compareDecimal(n, b.limit) > 0 || compareDecimal(n, "-"+b.limit) < 0 {
				out = append(out, structuralError{b.name, i18n.T(locale, "form.map_"+b.name+"_range", nil)})
			}
		}
	}
	return out
}

// mapValue is a map's value for rec: the default on create, else the Value closure or the two
// columns, each bound formatted (Map::valueFor); nil when both bounds are.
func (fld *Field) mapValue(rec source.Record) any {
	var v any
	switch {
	case rec == nil:
		v = fld.def
	case fld.value != nil:
		v = fld.value(rec)
	default:
		v = map[string]any{"lat": recordGet(rec, fld.startColumn), "lng": recordGet(rec, fld.endColumn)}
	}
	point, _ := v.(map[string]any)
	return mapPoint(point["lat"], point["lng"])
}

// mapPoint is the wire value of two stored bounds (Map::point): nil when both are empty.
func mapPoint(lat, lng any) any {
	bound := func(v any) any {
		if s, ok := FormatCoordinate(v); ok {
			return s
		}
		return nil
	}
	a, b := bound(lat), bound(lng)
	if a == nil && b == nil {
		return nil
	}
	return map[string]any{"lat": a, "lng": b}
}

// mapFill writes a validated point to its two columns (Map::fill), each bound as
// FormatCoordinate gives it (nil when blank), skipping a column whose stored value formats the
// same, so an unchanged point leaves the record clean. A value that is neither nil nor an object
// writes nothing.
func (fld *Field) mapFill(out source.Record, v any) error {
	point, ok := v.(map[string]any)
	if !ok && v != nil {
		return nil
	}
	for _, b := range []struct{ name, column string }{{"lat", fld.startColumn}, {"lng", fld.endColumn}} {
		var stored any
		item := point[b.name]
		if s, isString := item.(string); isString && !mapBoundBlank(item) {
			if f, ok := FormatCoordinate(s); ok {
				stored = f
			}
		}
		var current any
		if fld.form.record != nil {
			current = recordGet(fld.form.record, b.column)
		}
		if c, ok := FormatCoordinate(current); ok && c == stored || !ok && stored == nil {
			continue
		}
		if err := writeColumn(out, b.column, stored); err != nil {
			return err
		}
	}
	return nil
}

// FormatCoordinate is a coordinate as plain decimal text (brume-laravel's Map::format): no "+",
// no leading zeros in the whole part, at most 7 fraction digits (more are rounded half away from
// zero), no trailing fraction zeros, and "-0" as "0". A number is first written with 7 fraction
// digits; a numeric string (PHP's is_numeric) is read digit by digit, an exponent form through a
// float. false when v is not a finite number or numeric text ([]byte and json.Number count as
// text).
func FormatCoordinate(v any) (string, bool) {
	var s string
	switch x := v.(type) {
	case nil, bool:
		return "", false
	case string:
		s = x
	case []byte:
		s = string(x)
	case json.Number:
		s = string(x)
	default:
		f, ok := asFloat(numberValue(v))
		if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
			return "", false
		}
		s = strconv.FormatFloat(f, 'f', 7, 64)
	}
	if !phpval.Numeric(s) {
		return "", false
	}
	m := coordinatePlain.FindStringSubmatch(phpval.PHPTrim(s))
	if m == nil {
		// An exponent form ("1.0E-7"), or ".5": through the float, written with 7 digits.
		f, ok := coordinateFloat(s)
		if !ok {
			return "", false
		}
		m = coordinatePlain.FindStringSubmatch(strconv.FormatFloat(f, 'f', 7, 64))
	} else if len(m[3]) > 7 {
		// More precision than the field takes (a float column, decimal(x,9)): the float's
		// shortest text, rounded half away from zero.
		f, ok := coordinateFloat(s)
		if !ok {
			return "", false
		}
		rounded, _ := phpval.CanonicalDecimal(strconv.FormatFloat(f, 'f', -1, 64), 7).(string)
		m = coordinatePlain.FindStringSubmatch(rounded)
	}
	if m == nil {
		return "", false
	}
	whole := strings.TrimLeft(m[2], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := strings.TrimRight(m[3], "0")
	out := whole
	if fraction != "" {
		out += "." + fraction
	}
	if m[1] == "-" && out != "0" {
		out = "-" + out
	}
	return out, true
}

// coordinateFloat is PHP's (float) of a numeric string; false when it is not finite.
func coordinateFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.Trim(s, " \t\n\r\v\f"), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

// asFloat is a number numberValue gave as a float64.
func asFloat(n any) (float64, bool) {
	switch x := n.(type) {
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

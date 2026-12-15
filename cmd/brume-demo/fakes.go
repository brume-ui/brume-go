package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/go-chi/chi/v5"
)

// The -e2e mode: what the Playwright suite needs so that no request leaves the machine and every
// test can start from the seed, as brume-laravel's workbench does in e2e mode
// (WorkbenchServiceProvider::useFakeMapServices and the _demo routes of workbench/routes/brume.php).
// None of it is registered without -e2e.

// tilePNG is one fixed 1×1 PNG, served for every map tile.
var tilePNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

// e2eMapSettings points the Leaflet tiles at the demo's own tile route. Setting the URL replaces
// the whole tiles default, so the attribution and maximum zoom are set with it.
func e2eMapSettings(prefix string) form.MapSettings {
	return form.MapSettings{Tiles: form.MapTiles{
		URL:         prefix + "/_demo/tile/{z}/{x}/{y}.png",
		Attribution: "示範圖磚",
		MaxZoom:     19,
	}}
}

// fakeGeocoder is the workbench's FakeGeocoder: fixed places and the three failure modes, never a
// request to a real service. A query containing 太頻繁 is throttled, 上游故障 fails upstream and
// 查無此地 finds nothing.
type fakeGeocoder struct{}

func (fakeGeocoder) Search(_ context.Context, query, _ string) ([]geocode.Result, error) {
	switch {
	case strings.Contains(query, "太頻繁"):
		return nil, geocode.ErrThrottled
	case strings.Contains(query, "上游故障"):
		return nil, geocode.ErrFailed
	case strings.Contains(query, "查無此地"):
		return []geocode.Result{}, nil
	}
	return []geocode.Result{
		{Label: "台北車站，台北市中正區", Lat: "25.0478", Lng: "121.517"},
		{Label: "西門町，台北市萬華區", Lat: "25.0421", Lng: "121.5081"},
		{Label: "松山文創園區，台北市信義區", Lat: "25.0439", Lng: "121.5606"},
	}, nil
}

// mountE2E registers the e2e-only routes under prefix: the map tiles and the 商品 rich text
// routes. reset puts every product's seeded 商品說明, 常見問題 and ERP 備註 back, legacy writes HTML
// straight into the database (as a migration from an older system would, skipping the
// sanitiser) and raw answers what is stored, with the seeded sample raw and sanitised.
func mountE2E(r chi.Router, prefix string, db *sql.DB, sanitize func(string) string) {
	r.Get(prefix+"/_demo/tile/{z:[0-9]+}/{x:[0-9]+}/{y:[0-9]+}.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(tilePNG)
	})

	r.Post(prefix+"/_demo/rich-text/reset", jsonOnly(func(w http.ResponseWriter, r *http.Request) {
		for i := 1; i <= demoProducts; i++ {
			description, faqs, erpNote := productRichText(i)
			if _, err := db.ExecContext(r.Context(), `UPDATE products SET description = ?, faqs = ?, erp_note = ? WHERE identifier = ?`,
				description, faqs, erpNote, fmt.Sprintf("DEMO-%03d", i)); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		writeJSON(w, map[string]any{"ok": true})
	}))

	r.Post(prefix+"/_demo/rich-text/legacy/{id:[0-9]+}", jsonOnly(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			HTML string `json:"html"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := db.ExecContext(r.Context(), `UPDATE products SET description = ? WHERE id = ?`, body.HTML, chi.URLParam(r, "id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	}))

	r.Get(prefix+"/_demo/rich-text/raw/{id:[0-9]+}", func(w http.ResponseWriter, r *http.Request) {
		var description, faqs sql.NullString
		err := db.QueryRowContext(r.Context(), `SELECT description, faqs FROM products WHERE id = ?`, chi.URLParam(r, "id")).Scan(&description, &faqs)
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var stored any
		if description.Valid {
			stored = description.String
		}
		// The FAQ rows decoded, as the workbench's array cast returns them (null when there are none).
		var rows any
		if faqs.Valid {
			if err := json.Unmarshal([]byte(faqs.String), &rows); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		sample := storefrontSample()
		writeJSON(w, map[string]any{
			"description": stored,
			"faqs":        rows,
			"sample":      sample,
			// The seeded sample as the sanitiser cleans it: what an untouched save must store.
			"sanitisedSample": sanitize(sample),
		})
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// jsonOnly refuses a _demo write that is not sent as JSON, so a plain HTML form on another site
// cannot post to it.
func jsonOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
		next(w, r)
	}
}

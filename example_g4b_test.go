package brume_test

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/brume-ui/brume-go/upload"
)

// The README's rich text, markdown, map and captcha snippets. Only the declarations compile
// here; third-party code (bluemonday, dchest/captcha) stays in the README text.

func ExampleConfig_richText() {
	_, _ = brume.New(brume.Config{
		Secret:  []byte(os.Getenv("BRUME_SECRET")),
		Storage: upload.Local{Dir: "/var/www/storage/app/public", BaseURL: "/storage"},
		RichText: brume.RichTextConfig{
			// sanitize is the host's policy (see the README for a bluemonday one).
			Sanitize: func(html string) string { return sanitize(html) },
			// 0 keeps a limit's default; -1 lifts it.
			Limits: form.HTMLLimits{MaxBytes: 500000, MaxElements: -1},
		},
		MaxImageDimension: 8000,
	})
}

// sanitize is an identity stub so the example compiles: replace it with a real sanitiser such
// as a bluemonday policy. Never return the input unchanged in a real configuration.
func sanitize(html string) string { return html }

func ExampleForm_RichText() {
	_ = func(r *http.Request, f *form.Form) error {
		f.RichText("body", "內文").Required().Height(480).
			ContentCSS("/css/article.css")
		f.RichText("notes", "備註").WithoutImages() // inserting an image by URL still works
		f.RichText("terms", "條款").
			ImageDirectory("uploads/terms").
			Accept("image/png", "image/webp")
		f.Markdown("summary", "摘要").Images().MaxLength(20000)
		return nil
	}
}

func ExampleConfig_map() {
	_, _ = brume.New(brume.Config{
		Secret: []byte(os.Getenv("BRUME_SECRET")),
		Map: form.MapSettings{
			Center: &form.LatLng{Lat: 24.1477, Lng: 120.6736}, // Taichung
			Zoom:   13,
			// Setting Tiles.URL replaces the whole tiles default: set Attribution and
			// MaxZoom with it.
			Tiles: form.MapTiles{
				URL:         "https://tiles.acme.test/{z}/{x}/{y}.png",
				Attribution: "© Acme Maps",
				MaxZoom:     18,
			},
		},
	})
}

func ExampleConfig_mapGoogle() {
	_, _ = brume.New(brume.Config{
		Secret: []byte(os.Getenv("BRUME_SECRET")),
		Map: form.MapSettings{
			Provider: "google",
			Google:   form.MapGoogle{Key: os.Getenv("GOOGLE_MAPS_KEY"), MapID: "DEMO_MAP_ID"},
		},
	})
}

func ExampleConfig_geocoder() {
	_, _ = brume.New(brume.Config{
		Secret: []byte(os.Getenv("BRUME_SECRET")),
		// Opt in to Nominatim, as its usage policy asks: an agent that identifies you.
		Geocoder: &geocode.Nominatim{
			UserAgent: "Acme admin (ops@acme.test)",
			Countries: []string{"tw"},
			Timeout:   5 * time.Second,
		},
	})
}

func ExampleForm_Map() {
	_ = func(r *http.Request, f *form.Form) error {
		f.Map("location", "座標", "lat", "lng").Height(360).Zoom(16)
		f.Map("pickup", "取貨點", "pickup_lat", "pickup_lng").
			Center(25.0478, 121.5170).WithoutSearch()
		f.Map("branch", "分店", "branch_lat", "branch_lng").Provider("google")
		return nil
	}
}

// fixedCaptcha is a CaptchaProvider that answers a fixed code: for tests and demos only.
type fixedCaptcha struct{}

func (fixedCaptcha) Generate(ctx context.Context, config string) (brume.CaptchaChallenge, error) {
	if config != "default" {
		return brume.CaptchaChallenge{}, brume.ErrUnknownCaptchaConfig
	}
	return brume.CaptchaChallenge{ID: "fixed", Image: []byte("\x89PNG..."), ContentType: "image/png"}, nil
}

func (fixedCaptcha) Verify(ctx context.Context, config, id, answer string) bool {
	return id == "fixed" && answer == "7777" // a real provider also forgets id here
}

func ExampleForm_Captcha() {
	_, _ = brume.New(brume.Config{
		Secret:  []byte(os.Getenv("BRUME_SECRET")),
		Captcha: fixedCaptcha{},
	})
	_ = func(r *http.Request, f *form.Form) error {
		f.Text("name", "姓名").Required()
		f.Captcha("驗證碼").CaptchaConfig("default") // at most one, outside when() branches
		return nil
	}
}

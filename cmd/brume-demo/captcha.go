package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"sync"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// captchaAnswer is the demo's fixed answer, as the Laravel workbench forces mews/captcha's
// alphabet to "7" (WorkbenchServiceProvider): the page is demoable and the e2e suite can solve it.
const captchaAnswer = "7777"

// maxCaptchaIDs bounds the open challenges; the oldest is forgotten past it.
const maxCaptchaIDs = 10000

// fixedCaptcha is the demo's brume.CaptchaProvider: every image shows 7777 and every id is
// one-shot (Verify forgets it, right or wrong). Never use a fixed answer in a real admin.
type fixedCaptcha struct {
	mu    sync.Mutex
	open  map[string]struct{}
	order []string
	image []byte
}

func newFixedCaptcha() (*fixedCaptcha, error) {
	img, err := drawCaptcha(captchaAnswer)
	if err != nil {
		return nil, err
	}
	return &fixedCaptcha{open: map[string]struct{}{}, image: img}, nil
}

func (c *fixedCaptcha) Generate(_ context.Context, config string) (brume.CaptchaChallenge, error) {
	if config != "default" {
		return brume.CaptchaChallenge{}, brume.ErrUnknownCaptchaConfig
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return brume.CaptchaChallenge{}, err
	}
	id := hex.EncodeToString(b[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open[id] = struct{}{}
	c.order = append(c.order, id)
	for len(c.order) > maxCaptchaIDs {
		delete(c.open, c.order[0])
		c.order = c.order[1:]
	}
	return brume.CaptchaChallenge{ID: id, Image: c.image, ContentType: "image/png"}, nil
}

func (c *fixedCaptcha) Verify(_ context.Context, config, id, answer string) bool {
	c.mu.Lock()
	_, ok := c.open[id]
	delete(c.open, id) // one-shot: the first check consumes the id, right or wrong
	c.mu.Unlock()
	return ok && config == "default" && strings.TrimSpace(answer) == captchaAnswer
}

// glyph7 is a 5×7 bitmap of the digit 7, the only character the demo draws.
var glyph7 = [7]string{"11111", "00001", "00010", "00100", "01000", "01000", "01000"}

// drawCaptcha draws text (sevens only) as a 120×40 PNG with the standard library.
func drawCaptcha(text string) ([]byte, error) {
	const w, h, scale = 120, 40, 4
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg, ink, noise := color.RGBA{0xf2, 0xf0, 0xea, 0xff}, color.RGBA{0x3a, 0x4a, 0x5c, 0xff}, color.RGBA{0xc9, 0xc4, 0xb5, 0xff}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	for x := 0; x < w; x++ { // two noise lines
		img.Set(x, 8+x*24/w, noise)
		img.Set(x, 32-x*20/w, noise)
	}
	for i := range text {
		left, top := 12+i*26, 6+(i%2)*2
		for row, bits := range glyph7 {
			for col, bit := range bits {
				if bit != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						img.Set(left+col*scale+dx, top+row*scale+dy, ink)
					}
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// captchaDemoResource is 驗證碼示範 (brume-laravel's CaptchaDemoController): a separate one-field
// form, so the main forms stay submittable without a captcha. It is not in the menu.
type captchaDemoResource struct{ db *sql.DB }

func (c captchaDemoResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(c.db, sqlsource.SQLite, "captcha_demos")
}

func (captchaDemoResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Description("送出表單前需要輸入圖片中的文字；列表本身不受驗證碼保護。").
		DefaultSort("id", true)
	g.Column("message", "留言").Primary()
	g.Column("created_at", "建立時間")
	return nil
}

func (captchaDemoResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("message", "留言").Required().MaxLength(100)
	f.Captcha("驗證碼").Help("示範環境的答案固定為 7777。")
	f.Saving(func(_ context.Context, rec source.Record, _ map[string]any) (*page.Feedback, error) {
		at := now()
		if rec["id"] == nil {
			rec["created_at"] = at
		}
		rec["updated_at"] = at
		return nil, nil
	})
	return nil
}

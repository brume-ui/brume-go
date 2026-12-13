package brume

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"strings"

	"github.com/brume-ui/brume-go/form"
)

// CaptchaProvider draws captcha images and checks their answers for form captchas
// (Form.Captcha), as mews/captcha does for brume-laravel (ruling G4b-R4). A provider keeps the
// expected answers itself, keyed by the challenge ID; Brume's session only remembers which
// config and ID it served last, never the answer.
type CaptchaProvider interface {
	// Generate draws a new challenge for the named config ("default" unless the field chose
	// CaptchaConfig). An error wrapping ErrUnknownCaptchaConfig answers the image route 404; any
	// other error is logged and answered 500.
	Generate(ctx context.Context, config string) (CaptchaChallenge, error)
	// Verify reports whether answer (PHP-trimmed, never blank when it matters) solves the
	// challenge id of config. It must be one-shot: the id is consumed by its first Verify,
	// right or wrong, so a replayed session cookie cannot be answered again. Brume also calls it
	// with an empty answer to consume an id the submitted form did not answer. How answers are
	// compared (case, spaces) is the provider's choice.
	Verify(ctx context.Context, config, id, answer string) bool
}

// CaptchaChallenge is one generated captcha: the ID Verify will be given and the image served
// with ContentType ("image/png", say; sniffed when empty).
type CaptchaChallenge struct {
	ID          string
	Image       []byte
	ContentType string
}

// ErrUnknownCaptchaConfig is what a CaptchaProvider's Generate returns for a config it does not
// have: the image route answers 404.
var ErrUnknownCaptchaConfig = errors.New("brume: unknown captcha config")

const (
	// captchaPath is the captcha image route: GET <prefix>/_brume/captcha[/{config}].
	captchaPath = "/_brume/captcha"
	// captchaSessionKey holds {config, id} of the last image served (Captcha::SESSION_KEY).
	captchaSessionKey = "brume.captcha"
)

var captchaConfigRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)

// captchaURL is the image route captcha fields get (form.Env.CaptchaURL); "" without
// Config.Captcha, which makes a form holding a captcha fail (ruling G4b-R5).
func (a *Admin) captchaURL() string {
	if a.cfg.Captcha == nil {
		return ""
	}
	return a.url(captchaPath)
}

// isCaptchaPath reports whether rest (the path within the prefix) is the image route.
func isCaptchaPath(rest string) bool {
	return rest == captchaPath || strings.HasPrefix(rest, captchaPath+"/")
}

// serveCaptcha answers GET <prefix>/_brume/captcha[/{config}] for a signed-in user, as
// brume-laravel's CaptchaController: 404 for a config name that is not ^[A-Za-z0-9_]{1,32}$,
// without Config.Captcha, or when Generate answers ErrUnknownCaptchaConfig; else the image, with
// {config, id} stored under the session's brume.captcha (replacing any earlier one) and
// Cache-Control: no-store, private. The client's ?r= reload parameter is ignored.
func (a *Admin) serveCaptcha(w *sessionWriter, r *http.Request, rest string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, []string{http.MethodGet, http.MethodHead})
		return
	}
	config := "default"
	if c, ok := strings.CutPrefix(rest, captchaPath+"/"); ok {
		config = c
	}
	provider := a.cfg.Captcha
	if provider == nil || !captchaConfigRe.MatchString(config) {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	ch, err := provider.Generate(r.Context(), config)
	switch {
	case errors.Is(err, ErrUnknownCaptchaConfig):
		a.fail(w, r, a.NotFoundPage(r))
		return
	case err == nil && ch.ID == "":
		err = errors.New("brume: the captcha provider returned a challenge without an ID")
	case err == nil && len(ch.Image) == 0:
		err = errors.New("brume: the captcha provider returned a challenge without an image")
	}
	if err != nil {
		a.logger.Error("brume: captcha", "err", err, "path", r.URL.Path)
		a.serverError(w, r)
		return
	}
	a.state(r).sess.Put(captchaSessionKey, map[string]any{"config": config, "id": ch.ID})
	contentType := ch.ContentType
	if contentType == "" {
		contentType = http.DetectContentType(ch.Image)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store, private")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(ch.Image)
	}
}

// checkCaptcha is the save's captcha check (FormSaver.php:57-60) for the form f, and values
// without the answer. The session's brume.captcha is pulled first, whatever follows; its id, if
// any, is given to Config.Captcha's Verify exactly once (with "" when there is no string answer)
// so it is consumed. The answer passes only when that image was served for the field's config
// and Verify accepts it. Without Config.Captcha the error is form's 500 (ruling G4b-R5).
func (a *Admin) checkCaptcha(ctx context.Context, r *http.Request, f *form.Form, env form.Env, values map[string]any) (map[string]any, error) {
	sess := a.state(r).sess
	checked := false
	err := f.CheckCaptcha(env, values, func(config, answer string, answered bool) bool {
		checked = true
		v, _ := sess.Pull(captchaSessionKey)
		issued, _ := v.(map[string]any)
		issuedConfig, _ := issued["config"].(string)
		id, _ := issued["id"].(string)
		if id == "" || issuedConfig == "" {
			return false
		}
		ok := a.cfg.Captcha.Verify(ctx, issuedConfig, id, answer)
		return ok && answered && issuedConfig == config
	})
	if err != nil {
		return nil, err
	}
	if !checked {
		return values, nil // no captcha on this form
	}
	values = maps.Clone(values)
	delete(values, form.CaptchaName)
	return values, nil
}

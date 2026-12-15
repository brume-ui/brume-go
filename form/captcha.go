package form

import (
	"errors"
	"regexp"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/page"
)

// CaptchaName is the captcha field's name: its answer's key in the submitted values.
const CaptchaName = "__captcha__"

// captchaConfigName is a captcha config name (Captcha::config).
var captchaConfigName = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)

// errNoCaptcha is the answer of a form holding a captcha when Env.CaptchaURL is empty, that is
// without Config.Captcha (ruling G4b-R5: a forgotten provider never silently drops the check).
var errNoCaptcha = errors.New("brume: Captcha fields need Config.Captcha")

// Captcha is the form page's captcha (Laravel's captcha()): an image from Config.Captcha and a
// box for its answer, always required. The answer is not a value: it is never in the page's
// values, never filled or logged. The save checks it once, before Submitted and before any other
// validation, and a wrong answer is a 422 on __captcha__ alone. The label defaults to the
// translated 驗證碼. It counts as a field for the dialog's size and presentation.
//
// A form holds at most one, outside when() branches; action forms, quick create and upload
// extras refuse it.
func (f *Form) Captcha(label string) *Field {
	r := f.root()
	if r.parent != nil || f.prefix != "" {
		panic("brume: A captcha belongs to the form page, not to a repeater row, relation picker or embeds.")
	}
	if r.branchDepth > 0 {
		panic("brume: A captcha is always shown and cannot be declared inside a when() branch.")
	}
	for _, e := range r.embeds {
		if e == CaptchaName || hasPathPrefix(e, CaptchaName) {
			panic("brume: Conflicting embeds path: " + CaptchaName)
		}
	}
	if r.captcha != nil || f.pathTaken(CaptchaName) {
		panic("brume: Duplicate or conflicting form field path: " + CaptchaName)
	}
	fld := &Field{typ: "captcha", name: CaptchaName, label: label, schema: newObj(), captchaConfig: "default"}
	fld.schema.set("required", true)
	fld.form, fld.scope = r, f
	r.captcha = fld
	f.nodes = append(f.nodes, fld)
	return fld
}

// pathTaken reports whether a declared field sits at p or conflicts with it.
func (f *Form) pathTaken(p string) bool {
	for _, other := range f.root().fields {
		q := other.path()
		if q == p || hasPathPrefix(q, p) || hasPathPrefix(p, q) {
			return true
		}
	}
	return false
}

// CaptchaConfig picks the provider's named config (^[A-Za-z0-9_]{1,32}$; "default" by
// default). The image URL ends in /<name> unless it is "default".
func (fld *Field) CaptchaConfig(name string) *Field {
	fld.only("CaptchaConfig", "captcha")
	if !captchaConfigName.MatchString(name) {
		panic("brume: Invalid captcha config name.")
	}
	fld.captchaConfig = name
	return fld
}

// refuseOnCaptcha panics with msg on a captcha field (Captcha.php:106-134).
func (fld *Field) refuseOnCaptcha(msg string) {
	if fld.typ == "captcha" {
		panic("brume: " + msg)
	}
}

// captchaLabel is the label for locale: the declared one, else the translated 驗證碼.
func (fld *Field) captchaLabel(locale string) string {
	if fld.label == "" {
		return i18n.T(locale, "form.captcha", nil)
	}
	return fld.label
}

// captchaSrc is the image URL for the route base (Env.CaptchaURL).
func (fld *Field) captchaSrc(base string) string {
	if fld.captchaConfig == "default" {
		return base
	}
	return base + "/" + fld.captchaConfig
}

// CheckCaptcha is the save's captcha check (Captcha::assertAnswer), for a form holding one; a
// form without one passes. It needs env.CaptchaURL (errNoCaptcha otherwise).
//
// verify is called exactly once, with the field's config, the answer (PHP-trimmed) and whether
// there is one (a non-blank string); it must pull the session's issued image and consume it with
// the provider, whatever the answer. Then, as Laravel's bail, required, string and captcha rules:
// no answer (missing, null, blank or an empty list) is validation.required, a non-string is
// validation.string, and verify false is validation.captcha, each with the field's label and
// Messages. A failure is a 422 on __captcha__ alone.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) CheckCaptcha(env Env, values map[string]any, verify func(config, answer string, answered bool) bool) error {
	fld := f.root().captcha
	if fld == nil {
		return nil
	}
	if env.CaptchaURL == "" {
		return errNoCaptcha
	}
	raw := values[CaptchaName]
	if s, ok := raw.(string); ok {
		if s = phpval.PHPTrim(s); s == "" {
			raw = nil
		} else {
			raw = s
		}
	}
	answer, answered := raw.(string)
	passed := verify(fld.captchaConfig, answer, answered)
	rule := ""
	switch {
	case raw == nil || isEmptyList(raw):
		rule = "required"
	case !answered:
		rule = "string"
	case !passed:
		rule = "captcha"
	default:
		return nil
	}
	return page.Invalid(CaptchaName, fld.message(env.Locale, rule, "string", nil))
}

// isEmptyList reports whether v is an empty JSON array or object (Laravel's required fails on
// an empty array).
func isEmptyList(v any) bool {
	switch x := v.(type) {
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

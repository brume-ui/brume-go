package brume

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/internal/session"
)

// toFrontend maps a server locale (zh_TW) to the frontend form (zh-TW).
func toFrontend(locale string) string { return strings.ReplaceAll(locale, "_", "-") }

// sharedProps is the SharedProps shape of brume-laravel's
// HandleBrumeRequests::sharedProps, shared as the "brume" prop.
func (a *Admin) sharedProps(r *http.Request, st *reqState) map[string]any {
	user := st.user
	if st.degraded {
		user = nil
	}
	menu := a.menuFor(r.Context(), user, st.locale)
	locales := make([]string, len(a.locales))
	for i, l := range a.locales {
		locales[i] = toFrontend(l)
	}
	var logo any
	if a.cfg.LogoURL != "" {
		logo = a.cfg.LogoURL
	}
	return map[string]any{
		"schemaVersion": SchemaVersion,
		"app": map[string]any{
			"name":      a.cfg.AppName,
			"logo":      logo,
			"locale":    toFrontend(st.locale),
			"locales":   locales,
			"homeUrl":   a.homeURL(),
			"logoutUrl": a.logoutURL(),
			"layout": map[string]any{
				"menuPosition":       a.cfg.MenuPosition,
				"accent":             a.cfg.Accent,
				"sidebarCollapsible": *a.cfg.SidebarCollapsible,
				"breadcrumbs":        *a.cfg.Breadcrumbs,
			},
		},
		"auth":        map[string]any{"user": userProps(user)},
		"menu":        menu,
		"breadcrumbs": a.breadcrumbs(menu, r.URL.Path, st.locale),
		"flash":       flashProps(st.sess),
	}
}

// userProps exposes only what the UI needs about the signed-in user.
func userProps(u auth.User) any {
	if u == nil {
		return nil
	}
	var avatar any
	if v := u.AvatarURL(); v != "" {
		avatar = v
	}
	return map[string]any{"id": auth.Subject(u), "name": u.Name(), "username": u.Login(), "avatar": avatar}
}

// flashProps is the toast flashed by the previous request under "brume.flash"
// ({type, message}), with a new id every time so the same message flashed
// twice still shows a second toast.
func flashProps(sess *session.Session) any {
	v, _ := sess.Flashed("brume.flash")
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	out["id"] = newUUID()
	return out
}

// validationErrors is Inertia's "errors" prop: the field errors flashed under "errors".
func validationErrors(sess *session.Session) map[string]any {
	if v, ok := sess.Flashed("errors"); ok {
		if m, ok := v.(map[string]any); ok {
			return m
		}
	}
	return map[string]any{}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

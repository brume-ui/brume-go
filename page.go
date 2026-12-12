package brume

import (
	"net/http"

	"github.com/brume-ui/brume-go/i18n"
)

// PageNode is one page of the brume-ui protocol (#/$defs/PageNode), sent as
// envelope.page. Build it with Dashboard or ErrorPage, or by hand.
type PageNode map[string]any

// Dashboard starts a dashboard page ({type: dashboard, title, blocks}), as
// brume-laravel's Dashboard::make.
func Dashboard(title string) PageNode {
	return PageNode{"type": "dashboard", "title": title, "blocks": []any{}}
}

// Card appends a {type: card, title, body} block to a dashboard page and
// returns it.
func (p PageNode) Card(title, body string) PageNode {
	blocks, _ := p["blocks"].([]any)
	p["blocks"] = append(blocks, map[string]any{"type": "card", "title": title, "body": body})
	return p
}

// ErrorPage is the protocol's error page ({type: error, status, title,
// message, action?}) rendered inside the shell. An empty actionLabel leaves
// the action out.
func ErrorPage(status int, title, message, actionLabel, actionURL string) PageNode {
	p := PageNode{"type": "error", "status": status, "title": title, "message": message}
	if actionLabel != "" {
		p["action"] = map[string]string{"label": actionLabel, "url": actionURL}
	}
	return p
}

// NotFoundPage is the 404 page: the path is not a Brume page.
func (a *Admin) NotFoundPage(r *http.Request) PageNode { return a.errorPage(r, 404, "not_found") }

// ForbiddenPage is the 403 page: the user lacks the permission the page needs.
func (a *Admin) ForbiddenPage(r *http.Request) PageNode { return a.errorPage(r, 403, "forbidden") }

// ServerErrorPage is the 500 page: a panic, a page that cannot be encoded, or
// a logged failure (a build func, Find, Attempt or the throttle).
func (a *Admin) ServerErrorPage(r *http.Request) PageNode {
	return a.errorPage(r, 500, "server_error")
}

// expiredPage is the 419 page: the request failed the CSRF check.
func (a *Admin) expiredPage(r *http.Request) PageNode { return a.errorPage(r, 419, "expired") }

func (a *Admin) errorPage(r *http.Request, status int, key string) PageNode {
	loc := a.locale(r)
	t := func(k string) string { return i18n.T(loc, "error."+key+"."+k, nil) }
	return ErrorPage(status, t("title"), t("message"), t("action"), a.homeURL())
}

// defaultHome is brume-laravel's DashboardController: a welcome card.
func (a *Admin) defaultHome(r *http.Request) (PageNode, error) {
	loc := a.locale(r)
	return Dashboard(i18n.T(loc, "menu.dashboard", nil)).
		Card(i18n.T(loc, "dashboard.welcome_title", nil), i18n.T(loc, "dashboard.welcome_body", nil)), nil
}

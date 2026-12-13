package grid

import (
	"errors"
	"log/slog"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source"
)

// Env is what a grid needs to know about the request it answers.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
type Env struct {
	Locale  string
	BaseURL string                    // absolute path of the page, e.g. "/admin/orders" (no trailing slash; "/" at the root)
	Can     func(ability string) bool // already bound to the page's permission key; nil = allow all
	User    auth.User                 // may be nil
	Logger  *slog.Logger
	// RedirectPastEnd makes Envelope stop at a page past the end: it returns ErrPastEnd and the
	// last page, without fetching that page, so the caller can redirect there instead.
	RedirectPastEnd bool
	// Resource, when set, is the list's ListPage.resource: the list belongs to an
	// Admin.Resource. nil (a plain Admin.Grid) leaves the key out.
	Resource *ResourceLinks
	// EditURL, when set, is the _meta.editUrl of the row rec whose normalized key is id ("" leaves
	// it out for that row).
	EditURL func(rec source.Record, id string) string
}

// ResourceLinks is ListPage.resource: what the page needs to open a Resource's forms. An empty
// CreateURL or EditURL (the "{id}" template) is left out.
//
// Plumbing used by brume.Admin.Resource; hosts declare grids through the builder methods only.
// These may change before v0.2.
type ResourceLinks struct {
	Name         string
	CreateURL    string
	EditURL      string
	Presentation string // "modal" or "page"
}

// schema is the ListPage.resource object.
func (l *ResourceLinks) schema() map[string]any {
	out := map[string]any{"name": l.Name, "presentation": l.Presentation}
	if l.CreateURL != "" {
		out["createUrl"] = l.CreateURL
	}
	if l.EditURL != "" {
		out["editUrl"] = l.EditURL
	}
	return out
}

// ErrPastEnd is Envelope's answer, with Env.RedirectPastEnd, to a page past the last one.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
var ErrPastEnd = errors.New("brume: the page is past the end of the list")

// can reports whether the user has ability; a nil Can allows everything.
func (env Env) can(ability string) bool { return env.Can == nil || env.Can(ability) }

// logger is Logger, or slog's default.
func (env Env) logger() *slog.Logger {
	if env.Logger == nil {
		return slog.Default()
	}
	return env.Logger
}

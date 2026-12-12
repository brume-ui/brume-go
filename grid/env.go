package grid

import (
	"errors"
	"log/slog"

	"github.com/brume-ui/brume-go/auth"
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

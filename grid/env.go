package grid

import (
	"log/slog"

	"github.com/brume-ui/brume-go/auth"
)

// Env is what a grid needs to know about the request it answers.
type Env struct {
	Locale  string
	BaseURL string                    // absolute path of the page, e.g. "/admin/orders" (no trailing slash)
	Can     func(ability string) bool // already bound to the page's permission key; nil = allow all
	User    auth.User                 // may be nil
	Logger  *slog.Logger
}

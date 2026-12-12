package brume

import (
	"embed"
	"io/fs"

	"github.com/brume-ui/brume-go/internal/assets"
)

// The precompiled brume-ui frontend, built by `pnpm --dir frontend build`. The "all:" prefix keeps
// .vite/manifest.json in the embed.
//
//go:embed all:dist
var distFS embed.FS

func init() {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	assets.Use(sub)
}

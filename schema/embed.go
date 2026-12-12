// Package schema embeds the vendored brume-ui JSON schema.
package schema

import _ "embed"

// V0 is the raw bytes of v0.json (see README.md for provenance).
//
//go:embed v0.json
var V0 []byte

// Package brand embeds the Busboy mark (black and white only: #111111, #FFFFFF).
// busboy-mark.svg is the v1-white-0 design (ink broom on white); busboy-mark-dark.svg
// is the inverted icon recoloured to white on #111111 for dark mode.
package brand

import _ "embed"

//go:embed busboy-mark.svg
var Mark string

//go:embed busboy-mark-dark.svg
var MarkDark string

// Theme is the shared stylesheet for every HTML view (map page, Storage and
// Stats tabs, the MCP Apps view): the busboy.sh look, font stacks only, no URLs.
//
//go:embed theme.css
var Theme string

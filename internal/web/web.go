// Package web holds Ares's embedded pages: the private app (vanilla HTML/CSS/JS on Sol's UI
// kit), the public no-login pages, and the alkali mark used as logo and favicon.
package web

import "embed"

// Static is the private app and the shared assets.
//
//go:embed static
var Static embed.FS

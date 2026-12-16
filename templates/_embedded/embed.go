// Package embedded holds the go:embed table for templates/site.
//
// Directory name starts with "_" so `go list ./...` ignores it; the package is
// imported explicitly by the parent templates package. The tree is synced from
// templates/site by tools/snapshot-template.sh (go.mod is stored as
// go.mod.tmpl because Go refuses to embed nested-module files).
package embedded

import "embed"

//go:embed all:site
var Site embed.FS

// Package templates embeds the shipped site template tree so cmd/ploykit can
// instantiate it without reading the source checkout.
//
// templates/site is a nested Go module (it builds in place and is skipped by
// the root module's `go list ./...`), and Go's //go:embed refuses to embed a
// directory containing a nested go.mod. The embed table therefore lives in
// templates/_embedded (an underscore directory ignored by `go list ./...`),
// synced from templates/site by tools/snapshot-template.sh, and exposes the
// same "site/..." subtree paths here.
package templates

import (
	"embed"
	"io/fs"
	"path"
	"sort"
	"strings"

	embedded "github.com/haozing/ploykit/templates/_embedded"
)

// Site embeds the site template tree with paths rooted at "site/..." (the
// subtree is templates/site). The template's go.mod is stored as go.mod.tmpl
// in the embedded copy (a literal go.mod inside an embedded tree makes Go skip
// it as a nested module); use SiteFS for the normalized view that presents it
// as go.mod.
var Site embed.FS = embedded.Site

// SiteFS returns the embedded site template rooted at the site directory with
// go.mod restored (and go.mod.tmpl hidden). It is the canonical template
// filesystem handed to the generator and upgrade engine.
func SiteFS() fs.FS {
	sub, err := fs.Sub(Site, "site")
	if err != nil {
		panic("templates: site subtree missing: " + err.Error())
	}
	return &normalizedFS{FS: sub}
}

const goModTemplateName = "go.mod.tmpl"

// normalizedFS maps the embedded go.mod.tmpl entry back to go.mod.
type normalizedFS struct {
	fs.FS
}

func mapName(name string) string {
	name = path.Clean(strings.TrimPrefix(name, "./"))
	if name == "go.mod" {
		return goModTemplateName
	}
	if name == goModTemplateName {
		return ""
	}
	return name
}

func unmapName(name string) string {
	if name == goModTemplateName {
		return "go.mod"
	}
	return name
}

func (f *normalizedFS) Open(name string) (fs.File, error) {
	mapped := mapName(name)
	if mapped == "" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	file, err := f.FS.Open(mapped)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (f *normalizedFS) ReadFile(name string) ([]byte, error) {
	mapped := mapName(name)
	if mapped == "" {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return fs.ReadFile(f.FS, mapped)
}

func (f *normalizedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(f.FS, mapName(name))
	if err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, 0, len(entries))
	for _, e := range entries {
		if e.Name() == goModTemplateName {
			out = append(out, renamedDirEntry{DirEntry: e, name: "go.mod"})
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (f *normalizedFS) Stat(name string) (fs.FileInfo, error) {
	mapped := mapName(name)
	if mapped == "" {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	info, err := fs.Stat(f.FS, mapped)
	if err != nil {
		return nil, err
	}
	if info.Name() == goModTemplateName {
		return renamedFileInfo{FileInfo: info, name: "go.mod"}, nil
	}
	return info, nil
}

type renamedDirEntry struct {
	fs.DirEntry
	name string
}

func (e renamedDirEntry) Name() string { return e.name }

type renamedFileInfo struct {
	fs.FileInfo
	name string
}

func (i renamedFileInfo) Name() string { return i.name }

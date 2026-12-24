package main

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/templates"
)

// embeddedHistory embeds the history snapshot archives. The exact snapshot
// directories (cmd/ploykit/embedded/history/<version>/) include a nested go.mod
// so Go skips them as a nested module; the archive next to each directory is
// what gets embedded (archive/tar+gzip payload extracted to an in-memory FS).
//
//go:embed all:embedded/history
var embeddedHistory embed.FS

type templateStore struct {
	current   string
	currentFS fs.FS
	history   map[string]fs.FS
}

func newTemplateStore(current string) (*templateStore, error) {
	s := &templateStore{
		current:   current,
		currentFS: templates.SiteFS(),
		history:   map[string]fs.FS{},
	}
	entries, err := fs.ReadDir(embeddedHistory, "embedded/history")
	if err != nil {
		return nil, fmt.Errorf("read embedded history: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tar.gz") {
			continue
		}
		version := strings.TrimSuffix(e.Name(), ".tar.gz")
		data, err := fs.ReadFile(embeddedHistory, path.Join("embedded/history", e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read embedded history %s: %w", e.Name(), err)
		}
		tfs, err := sitegen.ExtractTarGz(data)
		if err != nil {
			return nil, fmt.Errorf("embedded history %s: %w", version, err)
		}
		s.history[version] = tfs
	}
	return s, nil
}

func (s *templateStore) Load(version string) (fs.FS, bool) {
	if version == s.current {
		return s.currentFS, true
	}
	f, ok := s.history[version]
	return f, ok
}

func (s *templateStore) Versions() []string {
	seen := map[string]bool{}
	for v := range s.history {
		seen[v] = true
	}
	if s.current != "" {
		seen[s.current] = true
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

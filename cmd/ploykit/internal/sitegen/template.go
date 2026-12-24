package sitegen

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// IsTemplateIgnored reports whether a template-relative path is a local build
// output, dependency directory, secret or VCS metadata that must be excluded
// from embedded snapshots and generated sites. The same rule is implemented in
// tools/snapshot-template.sh.
func IsTemplateIgnored(rel string) bool {
	rel = path.Clean(strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "./"))
	if rel == "." || rel == "" {
		return true
	}
	switch rel {
	case ".git", ".env", ".env.local", "app", "app.exe":
		return true
	}
	if strings.Contains("/"+rel+"/", "/node_modules/") {
		return true
	}
	for _, prefix := range []string{
		".git/",
		"web/node_modules/",
		"web/dist/",
		"renderx-cache/",
		"uploads/",
		"data/",
	} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	if strings.HasPrefix(rel, "cmd/app/frontend/") && rel != "cmd/app/frontend/.placeholder" {
		return true
	}
	return false
}

func shouldSkipTemplateDir(rel string) bool {
	switch rel {
	case ".git", "web/node_modules", "web/dist", "renderx-cache", "uploads", "data":
		return true
	}
	return false
}

// IsExecutableTemplatePath reports template paths written with mode 0755
// (embed.FS does not preserve permission bits).
func IsExecutableTemplatePath(rel string) bool {
	return path.Clean(strings.ReplaceAll(rel, "\\", "/")) == "scripts/site-up.sh"
}

// ReadTemplateFiles reads every non-ignored file from a template filesystem
// into a map keyed by slash-separated relative path.
func ReadTemplateFiles(tfs fs.FS) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(tfs, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		p = strings.TrimPrefix(path.Clean(filepath.ToSlash(p)), "./")
		if p == "." {
			return nil
		}
		if d.IsDir() {
			if shouldSkipTemplateDir(p) {
				return fs.SkipDir
			}
			return nil
		}
		if IsTemplateIgnored(p) {
			return nil
		}
		data, err := fs.ReadFile(tfs, p)
		if err != nil {
			return fmt.Errorf("read template file %s: %w", p, err)
		}
		out[p] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SortedKeys returns the sorted keys of a string-keyed map.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

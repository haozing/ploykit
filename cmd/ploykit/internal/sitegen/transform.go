package sitegen

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SiteIdentity carries the site-specific rewrites that NewSite applies to the
// template files (Go module path and imports, go.mod module/version/replace,
// web/package.json name and @ploykit/* dependency specs). Upgrade reuses the
// same transform on template baselines so hashes, comparisons and writes stay
// in the site's own namespace instead of drifting back to the raw template
// placeholders ("mysite", "mysite-web", registry ranges).
type SiteIdentity struct {
	Module          string
	WebPackage      string
	GoModuleVersion string
	Local           bool
	RepoRoot        string
	NPMRanges       map[string]string
}

// IdentityFromSite derives the SiteIdentity recorded in a generated site by
// reading its go.mod and web/package.json. GoModuleVersion, Local and RepoRoot
// come from the site's own go.mod so an upgrade keeps the versions and local
// replace it was generated with.
func IdentityFromSite(goMod, packageJSON []byte) (SiteIdentity, error) {
	var id SiteIdentity
	lines := strings.Split(strings.ReplaceAll(string(goMod), "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if id.Module == "" {
			if m := reGoModModule.FindStringSubmatch(trimmed); m != nil {
				id.Module = m[1]
				continue
			}
		}
		if id.GoModuleVersion == "" {
			if m := reGoModRequire.FindStringSubmatch(line); m != nil {
				id.GoModuleVersion = m[2]
				continue
			}
			if m := reGoModSingleReq.FindStringSubmatch(line); m != nil {
				id.GoModuleVersion = m[2]
				continue
			}
		}
		if strings.HasPrefix(trimmed, "replace github.com/haozing/ploykit =>") {
			target := strings.TrimSpace(strings.TrimPrefix(trimmed, "replace github.com/haozing/ploykit =>"))
			if unquoted, err := strconv.Unquote(target); err == nil {
				target = unquoted
			}
			if target != "" {
				id.Local = true
				id.RepoRoot = filepath.ToSlash(target)
			}
		}
	}
	if id.Module == "" {
		return SiteIdentity{}, fmt.Errorf("site go.mod has no module line")
	}
	if err := validateModulePath(id.Module); err != nil {
		return SiteIdentity{}, fmt.Errorf("site go.mod: %w", err)
	}
	if id.GoModuleVersion == "" {
		return SiteIdentity{}, fmt.Errorf("site go.mod does not require github.com/haozing/ploykit")
	}

	var pkg struct {
		Name            string            `json:"name"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(packageJSON, &pkg); err != nil {
		return SiteIdentity{}, fmt.Errorf("parse site web/package.json: %w", err)
	}
	if strings.TrimSpace(pkg.Name) == "" {
		return SiteIdentity{}, fmt.Errorf("site web/package.json has no name field")
	}
	id.WebPackage = strings.TrimSpace(pkg.Name)
	ranges := map[string]string{}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		for name, spec := range deps {
			if !strings.HasPrefix(name, "@ploykit/") {
				continue
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(spec)), "file:") {
				continue
			}
			if spec != "" {
				ranges[name] = spec
			}
		}
	}
	id.NPMRanges = ranges
	return id, nil
}

// TransformTemplateFile applies the site identity rewrites to one raw template
// file. It is the single shared implementation used by NewSite (initial
// generation) and upgrade (template baselines and writes).
func TransformTemplateFile(rel string, content []byte, id SiteIdentity) ([]byte, error) {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "./"))
	switch clean {
	case "go.mod":
		if id.Module == "" {
			return nil, fmt.Errorf("site identity is missing the Go module path")
		}
		if id.GoModuleVersion == "" {
			return nil, fmt.Errorf("site identity is missing the framework module version")
		}
		return rewriteGoMod(content, id.Module, id.GoModuleVersion, id.Local, id.RepoRoot)
	case "web/package.json":
		return rewriteTemplatePackageJSON(content, id)
	}
	if strings.HasSuffix(clean, ".go") {
		if id.Module == "" {
			return nil, fmt.Errorf("site identity is missing the Go module path")
		}
		return []byte(strings.ReplaceAll(string(content), `"mysite/`, `"`+id.Module+`/`)), nil
	}
	return append([]byte(nil), content...), nil
}

// TransformTemplateFiles returns a copy of files with TransformTemplateFile
// applied to every path.
func TransformTemplateFiles(files map[string][]byte, id SiteIdentity) (map[string][]byte, error) {
	out := make(map[string][]byte, len(files))
	for _, rel := range SortedKeys(files) {
		transformed, err := TransformTemplateFile(rel, files[rel], id)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		out[rel] = transformed
	}
	return out, nil
}

// rewriteTemplatePackageJSON rewrites web/package.json keeping the site's
// package name and its @ploykit/* dependency specs. In local mode every
// @ploykit/* dependency becomes file:<repo>/packages/<suffix>; otherwise the
// site's existing ranges are kept and newly added template dependencies keep
// the template's pinned range.
func rewriteTemplatePackageJSON(src []byte, id SiteIdentity) ([]byte, error) {
	text := string(src)
	if id.WebPackage == "" {
		return nil, fmt.Errorf("site identity is missing the web package name")
	}
	text, ok := replaceJSONStringValue(text, "name", id.WebPackage)
	if !ok {
		return nil, fmt.Errorf("template web/package.json has no name field")
	}
	var parsed struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(src, &parsed); err != nil {
		return nil, fmt.Errorf("template web/package.json is invalid: %w", err)
	}
	seen := map[string]bool{}
	var deps []string
	for _, m := range []map[string]string{parsed.Dependencies, parsed.DevDependencies} {
		for name := range m {
			if strings.HasPrefix(name, "@ploykit/") && !seen[name] {
				seen[name] = true
				deps = append(deps, name)
			}
		}
	}
	sort.Strings(deps)
	for _, dep := range deps {
		var value string
		if id.Local {
			if strings.TrimSpace(id.RepoRoot) == "" {
				return nil, fmt.Errorf("local site identity is missing the framework checkout path")
			}
			suffix := strings.TrimPrefix(dep, "@ploykit/")
			value = "file:" + strings.TrimRight(filepath.ToSlash(id.RepoRoot), "/") + "/packages/" + suffix
		} else {
			rng, ok := id.NPMRanges[dep]
			if !ok {
				// New template dependency: keep the template's own pinned range.
				continue
			}
			value = rng
		}
		var found bool
		text, found = replaceJSONStringValue(text, dep, value)
		if !found {
			return nil, fmt.Errorf("template web/package.json is missing dependency %q", dep)
		}
	}
	var check map[string]any
	if err := json.Unmarshal([]byte(text), &check); err != nil {
		return nil, fmt.Errorf("rewritten web/package.json is invalid: %w", err)
	}
	return []byte(text), nil
}

// validateTemplatePackageRanges enforces the NewSite release contract that the
// template's @ploykit/* dependencies and versions.json's npm map cover each
// other exactly.
func validateTemplatePackageRanges(src []byte, npmRanges map[string]string) error {
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(src, &pkg); err != nil {
		return fmt.Errorf("template web/package.json is invalid: %w", err)
	}
	for dep := range pkg.Dependencies {
		if !strings.HasPrefix(dep, "@ploykit/") {
			continue
		}
		if _, ok := npmRanges[dep]; !ok {
			return fmt.Errorf("template web/package.json depends on %s which is missing from versions.json", dep)
		}
	}
	keys := make([]string, 0, len(npmRanges))
	for key := range npmRanges {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := pkg.Dependencies[key]; !ok {
			return fmt.Errorf("template web/package.json is missing dependency %q", key)
		}
	}
	return nil
}

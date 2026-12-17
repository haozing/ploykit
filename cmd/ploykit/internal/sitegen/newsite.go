package sitegen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// NewSiteOptions configures NewSite. Production callers pass the embedded
// templates.SiteFS() and versions manifest; tests inject fixture templates.
type NewSiteOptions struct {
	Dir             string
	Template        fs.FS
	TemplateVersion string
	GoModuleVersion string
	NPMRanges       map[string]string
	Brief           []byte // site.yaml bytes; nil = the template's site.yaml
	Local           bool
	RepoRoot        string // framework checkout root (required with Local)
	Module          string // Go module path; empty derives from site name
	GeneratedFrom   string // default "ploykit <goModule>"
}

// NewSiteResult summarizes a generated site.
type NewSiteResult struct {
	Dir        string
	SiteName   string
	Module     string
	WebPackage string
	Version    string
	FileCount  int
	Manifest   Manifest
}

// NewSite instantiates a template into a new (or empty) directory: copies the
// template tree, writes site.yaml, renders the answers-owned generated files,
// rewrites the Go module/imports and framework/npm version pins, and records
// .ploykit-template.json.
func NewSite(opts NewSiteOptions) (NewSiteResult, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return NewSiteResult{}, fmt.Errorf("target directory is required")
	}
	if opts.Template == nil {
		return NewSiteResult{}, fmt.Errorf("template filesystem is required")
	}
	if opts.TemplateVersion == "" {
		return NewSiteResult{}, fmt.Errorf("template version is required")
	}
	if opts.GoModuleVersion == "" {
		return NewSiteResult{}, fmt.Errorf("framework Go module version is required")
	}
	if len(opts.NPMRanges) == 0 {
		return NewSiteResult{}, fmt.Errorf("npm package ranges are required")
	}

	absDir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return NewSiteResult{}, fmt.Errorf("resolve target directory: %w", err)
	}
	if err := checkTargetDir(absDir); err != nil {
		return NewSiteResult{}, err
	}

	tplFiles, err := ReadTemplateFiles(opts.Template)
	if err != nil {
		return NewSiteResult{}, err
	}
	for _, req := range []string{PathSiteYAML, "go.mod", "web/package.json", PathRoutesTable} {
		if _, ok := tplFiles[req]; !ok {
			return NewSiteResult{}, fmt.Errorf("template is missing required file %s", req)
		}
	}

	brief := opts.Brief
	if brief == nil {
		brief = tplFiles[PathSiteYAML]
	}
	answers, err := ParseAnswers(brief)
	if err != nil {
		return NewSiteResult{}, err
	}

	module := strings.TrimSpace(opts.Module)
	if module == "" {
		module = moduleFromName(answers.Name)
		if module == "" {
			return NewSiteResult{}, fmt.Errorf("site name %q has no ASCII letters/digits for a Go module name; pass --module", answers.Name)
		}
	}
	if err := validateModulePath(module); err != nil {
		return NewSiteResult{}, err
	}
	webName := WebPackageName(module)

	var repoRoot string
	if opts.Local {
		repoRoot = strings.TrimSpace(opts.RepoRoot)
		if repoRoot == "" {
			return NewSiteResult{}, fmt.Errorf("--local requires the ploykit checkout root (--repo)")
		}
		abs, err := filepath.Abs(repoRoot)
		if err != nil {
			return NewSiteResult{}, fmt.Errorf("resolve framework root: %w", err)
		}
		repoRoot = filepath.ToSlash(abs)
	}

	files := make(map[string][]byte, len(tplFiles)+4)
	for p, data := range tplFiles {
		files[p] = append([]byte(nil), data...)
	}
	files[PathSiteYAML] = append([]byte(nil), brief...)

	// Rewrite the module name in Go imports (the template uses "mysite/...").
	for p, data := range files {
		if strings.HasSuffix(p, ".go") {
			files[p] = bytes.ReplaceAll(data, []byte(`"mysite/`), []byte(`"`+module+`/`))
		}
	}

	files["go.mod"], err = rewriteGoMod(files["go.mod"], module, opts.GoModuleVersion, opts.Local, repoRoot)
	if err != nil {
		return NewSiteResult{}, err
	}
	files["web/package.json"], err = rewritePackageJSON(files["web/package.json"], webName, opts.Local, repoRoot, opts.NPMRanges)
	if err != nil {
		return NewSiteResult{}, err
	}

	rendered, err := RenderGenerated(answers, opts.Template)
	if err != nil {
		return NewSiteResult{}, err
	}
	for p, data := range rendered {
		files[p] = data
	}
	// The template ships a default llms.txt; when the brief disables it
	// (integrations.llms_txt: false), it must not leak into the generated site.
	if _, ok := rendered[PathLlmsTxt]; !ok {
		delete(files, PathLlmsTxt)
	}

	generatedFrom := opts.GeneratedFrom
	if generatedFrom == "" {
		generatedFrom = "ploykit " + opts.GoModuleVersion
	}
	man := Manifest{
		Template:      TemplateName,
		Version:       opts.TemplateVersion,
		GeneratedFrom: generatedFrom,
		SchemaVersion: SchemaVersion,
		Answers:       answers,
		Files:         make(map[string]FileRecord, len(files)),
	}
	for p, data := range files {
		man.Files[p] = FileRecord{SHA256: HashBytes(data), Owner: ClassifyOwner(p)}
	}
	if err := ValidateManifest(man); err != nil {
		return NewSiteResult{}, fmt.Errorf("template produced invalid file path: %w", err)
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return NewSiteResult{}, fmt.Errorf("create target directory: %w", err)
	}
	for _, p := range SortedKeys(files) {
		full := filepath.Join(absDir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return NewSiteResult{}, fmt.Errorf("create directory for %s: %w", p, err)
		}
		mode := os.FileMode(0o644)
		if IsExecutableTemplatePath(p) {
			mode = 0o755
		}
		if err := os.WriteFile(full, files[p], mode); err != nil {
			return NewSiteResult{}, fmt.Errorf("write %s: %w", p, err)
		}
		if mode != 0o644 {
			_ = os.Chmod(full, mode)
		}
	}
	if err := WriteManifest(absDir, man); err != nil {
		return NewSiteResult{}, err
	}

	return NewSiteResult{
		Dir:        absDir,
		SiteName:   answers.Name,
		Module:     module,
		WebPackage: webName,
		Version:    opts.TemplateVersion,
		FileCount:  len(files),
		Manifest:   man,
	}, nil
}

func checkTargetDir(abs string) error {
	info, err := os.Stat(abs)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("target %s exists and is not a directory", abs)
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			return fmt.Errorf("read target directory %s: %w", abs, err)
		}
		if len(entries) > 0 {
			return fmt.Errorf("target directory %s is not empty", abs)
		}
		return nil
	}
	if os.IsNotExist(err) {
		return nil
	}
	return fmt.Errorf("stat target %s: %w", abs, err)
}

func moduleFromName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var modulePathRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*(?:/[A-Za-z0-9][A-Za-z0-9._~-]*)*$`)

func validateModulePath(module string) error {
	if !modulePathRE.MatchString(module) {
		return fmt.Errorf("invalid Go module path %q (expected e.g. mysite or example.com/my-site)", module)
	}
	return nil
}

// WebPackageName derives the generated web/package.json name from the Go
// module path's last segment (mysite -> mysite-web).
func WebPackageName(module string) string {
	parts := strings.Split(module, "/")
	base := strings.ToLower(parts[len(parts)-1])
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), ".-_")
	if name == "" {
		name = "site"
	}
	return name + "-web"
}

func goModReplacementPath(repoRoot string) string {
	p := filepath.ToSlash(repoRoot)
	if strings.ContainsAny(p, " \t") {
		return strconv.Quote(p)
	}
	return p
}

var (
	reGoModModule    = regexp.MustCompile(`^module\s+(\S+)\s*$`)
	reGoModRequire   = regexp.MustCompile(`^(\s*)github\.com/haozing/ploykit\s+(\S+)\s*$`)
	reGoModSingleReq = regexp.MustCompile(`^(\s*require\s+)github\.com/haozing/ploykit\s+(\S+)(.*)$`)
	reGoModReplace   = regexp.MustCompile(`^\s*replace\s+github\.com/haozing/ploykit\s*=>`)
)

func rewriteGoMod(src []byte, module, goModuleVersion string, local bool, repoRoot string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	moduleDone, requireDone := false, false
	replaceIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if reGoModModule.MatchString(trimmed) && !moduleDone {
			lines[i] = "module " + module
			moduleDone = true
			continue
		}
		if m := reGoModRequire.FindStringSubmatch(line); m != nil {
			ver := goModuleVersion
			if local {
				ver = "v0.0.0"
			}
			lines[i] = m[1] + "github.com/haozing/ploykit " + ver
			requireDone = true
			continue
		}
		if m := reGoModSingleReq.FindStringSubmatch(line); m != nil {
			ver := goModuleVersion
			if local {
				ver = "v0.0.0"
			}
			lines[i] = m[1] + "github.com/haozing/ploykit " + ver + m[3]
			requireDone = true
			continue
		}
		if reGoModReplace.MatchString(line) {
			replaceIdx = i
		}
	}
	if !moduleDone {
		return nil, fmt.Errorf("template go.mod has no module line")
	}
	if !requireDone {
		return nil, fmt.Errorf("template go.mod does not require github.com/haozing/ploykit")
	}
	if replaceIdx >= 0 {
		if local {
			lines[replaceIdx] = "replace github.com/haozing/ploykit => " + goModReplacementPath(repoRoot)
		} else {
			start := replaceIdx
			for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "//") {
				start--
			}
			lines = append(lines[:start], lines[replaceIdx+1:]...)
		}
	} else if local {
		text := strings.TrimRight(strings.Join(lines, "\n"), "\n")
		text += "\n\nreplace github.com/haozing/ploykit => " + goModReplacementPath(repoRoot) + "\n"
		return []byte(text), nil
	}
	out := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	return []byte(out), nil
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func replaceJSONStringValue(text, key, value string) (string, bool) {
	re := regexp.MustCompile(`("` + regexp.QuoteMeta(key) + `"\s*:\s*)"(?:[^"\\]|\\.)*"`)
	found := false
	out := re.ReplaceAllStringFunc(text, func(m string) string {
		found = true
		loc := re.FindStringSubmatchIndex(m)
		return m[loc[2]:loc[3]] + jsonString(value)
	})
	return out, found
}

func rewritePackageJSON(src []byte, webName string, local bool, repoRoot string, npmRanges map[string]string) ([]byte, error) {
	text := string(src)
	var ok bool
	text, ok = replaceJSONStringValue(text, "name", webName)
	if !ok {
		return nil, fmt.Errorf("template web/package.json has no name field")
	}
	pkgs := make([]string, 0, len(npmRanges))
	for p := range npmRanges {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		value := npmRanges[pkg]
		if local {
			suffix := strings.TrimPrefix(pkg, "@ploykit/")
			if suffix == pkg {
				return nil, fmt.Errorf("versions.json npm entry %q is not an @ploykit/* package", pkg)
			}
			value = "file:" + strings.TrimRight(filepath.ToSlash(repoRoot), "/") + "/packages/" + suffix
		}
		var found bool
		text, found = replaceJSONStringValue(text, pkg, value)
		if !found {
			return nil, fmt.Errorf("template web/package.json is missing dependency %q", pkg)
		}
	}
	var parsed struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("rewritten web/package.json is invalid: %w", err)
	}
	for dep := range parsed.Dependencies {
		if strings.HasPrefix(dep, "@ploykit/") {
			if _, ok := npmRanges[dep]; !ok {
				return nil, fmt.Errorf("template web/package.json depends on %s which is missing from versions.json", dep)
			}
		}
	}
	return []byte(text), nil
}

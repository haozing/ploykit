// Package upgrade implements the §4.4 template ownership and upgrade algorithm:
// per-version chain stepping with three-way template file decisions, site.yaml
// answers merging, generated-file re-rendering with drift backup, and
// answers schema migrations.
package upgrade

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
)

// SchemaMigration transforms answers from schema_version n to n+1.
type SchemaMigration func(sitegen.Answers) (sitegen.Answers, error)

// DefaultMigrations is the answers schema migration chain. Schema version 1 is
// the initial site.yaml contract (identity); future schema bumps append entries
// keyed by the old schema version.
var DefaultMigrations = map[int]SchemaMigration{
	1: func(a sitegen.Answers) (sitegen.Answers, error) { return a, nil },
}

// Options configures an upgrade run.
type Options struct {
	Dir            string
	CurrentVersion string
	// LoadTemplate returns the template filesystem for a version. Production
	// serves embedded history snapshots for old versions and the current
	// embedded template for CurrentVersion; tests inject fixtures.
	LoadTemplate func(version string) (fs.FS, bool)
	// HistoryVersions lists the available snapshot versions (used to build the
	// step chain old -> ... -> current).
	HistoryVersions []string
	// RenderGenerated re-renders answers-owned generated files for a step.
	// nil = sitegen.RenderGenerated (the current generator). Tests inject a
	// custom renderer to simulate changed generator rules in a fixture version.
	RenderGenerated      func(version string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error)
	Check                bool
	CurrentSchemaVersion int
	Migrations           map[int]SchemaMigration
	GeneratedFrom        string

	cache map[string]fs.FS
}

// ActionKind labels one upgrade report entry.
type ActionKind string

const (
	ActionUpdate    ActionKind = "updated"
	ActionAdd       ActionKind = "added"
	ActionDelete    ActionKind = "deleted"
	ActionSkip      ActionKind = "skipped"
	ActionConflict  ActionKind = "conflict"
	ActionBackup    ActionKind = "backup"
	ActionAnswers   ActionKind = "answers"
	ActionGenerated ActionKind = "generated"
	ActionField     ActionKind = "answers-field"
	ActionVersion   ActionKind = "version"
)

// Action is one human-readable report entry.
type Action struct {
	Kind   ActionKind
	Path   string
	Detail string
}

// FileChange is one file mutation planned or applied by a run, relative to
// the directory state at the start of the run. Old/New are nil when the file
// did not exist before / does not exist after (see OldExists/NewExists).
// Sidecars (.ploykit-new / .ploykit-local) and the manifest are not included.
type FileChange struct {
	Path      string
	Old       []byte
	OldExists bool
	New       []byte
	NewExists bool
}

// Result is the outcome of Run.
type Result struct {
	FromVersion string
	ToVersion   string
	UpToDate    bool
	Check       bool
	Actions     []Action
	// Plan lists the content changes the run made (or, with Check, would
	// make), sorted by path. Check mode leaves the site directory untouched
	// while still reporting the exact planned file contents here.
	Plan []FileChange
}

// Count returns the number of actions of kind k.
func (r Result) Count(k ActionKind) int {
	n := 0
	for _, a := range r.Actions {
		if a.Kind == k {
			n++
		}
	}
	return n
}

// Pending reports whether the site is not at the current template version (or
// has pending schema migrations); --check exits non-zero when Pending is true.
func (r Result) Pending() bool { return !r.UpToDate }

// FormatReport writes the human-readable upgrade report.
func FormatReport(w io.Writer, res Result, check bool) {
	if res.UpToDate {
		fmt.Fprintf(w, "site template %s is up to date\n", res.ToVersion)
		return
	}
	header := "site upgrade"
	if check {
		header = "site upgrade --check (no files written)"
	}
	fmt.Fprintf(w, "%s: template %s -> %s\n", header, res.FromVersion, res.ToVersion)
	for _, a := range res.Actions {
		switch a.Kind {
		case ActionVersion:
			continue
		case ActionField:
			fmt.Fprintf(w, "  %-14s %s: %s\n", string(a.Kind), a.Path, a.Detail)
			continue
		}
		line := fmt.Sprintf("  %-14s %s", string(a.Kind), a.Path)
		if a.Detail != "" {
			line += " — " + a.Detail
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "summary: %d updated, %d added, %d deleted, %d skipped, %d conflict(s), %d backup(s), %d generated\n",
		res.Count(ActionUpdate), res.Count(ActionAdd), res.Count(ActionDelete), res.Count(ActionSkip),
		res.Count(ActionConflict), res.Count(ActionBackup), res.Count(ActionGenerated),
	)
	if conflicts := res.Count(ActionConflict); conflicts > 0 {
		fmt.Fprintf(w, "warning: %d conflict(s) need manual merge (see .ploykit-new files)\n", conflicts)
	}
	if check {
		fmt.Fprintln(w, "pending updates found; re-run without --check to apply")
	}
}

// Run executes the upgrade (or the --check dry run; no files are written when
// Check is true). Normal runs return nil error even when conflicts are
// reported (the report lists them); a non-empty Result.Pending in check mode
// signals pending updates to the caller.
func Run(opts Options) (Result, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return Result{}, fmt.Errorf("site directory is required")
	}
	if opts.CurrentVersion == "" {
		return Result{}, fmt.Errorf("current template version is required")
	}
	if opts.LoadTemplate == nil {
		return Result{}, fmt.Errorf("template loader is required")
	}
	if opts.RenderGenerated == nil {
		opts.RenderGenerated = func(_ string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error) {
			return sitegen.RenderGenerated(answers, templateFS)
		}
	}
	currentSchema := opts.CurrentSchemaVersion
	if currentSchema == 0 {
		currentSchema = sitegen.SchemaVersion
	}
	res := Result{FromVersion: "", ToVersion: opts.CurrentVersion, Check: opts.Check}

	m, err := sitegen.ReadManifest(opts.Dir)
	if err != nil {
		return res, err
	}
	if _, err := safeJoin(opts.Dir, sitegen.ManifestFile); err != nil {
		return res, fmt.Errorf("%s: %w", sitegen.ManifestFile, err)
	}
	res.FromVersion = m.Version
	if m.Template != "" && m.Template != sitegen.TemplateName {
		return res, fmt.Errorf("unsupported template %q in %s (expected %q)", m.Template, sitegen.ManifestFile, sitegen.TemplateName)
	}
	if m.Version == "" {
		return res, fmt.Errorf("%s has no template version", sitegen.ManifestFile)
	}

	schema := m.SchemaVersion
	if schema == 0 {
		schema = 1
	}
	if schema > currentSchema {
		return res, fmt.Errorf("site answers schema_version %d is newer than this ploykit supports (%d); upgrade ploykit", schema, currentSchema)
	}
	migrations := opts.Migrations
	if migrations == nil {
		migrations = DefaultMigrations
	}
	for v := schema; v < currentSchema; v++ {
		if _, ok := migrations[v]; !ok {
			return res, fmt.Errorf("no answers schema migration registered from schema_version %d to %d", v, v+1)
		}
	}

	cmp, err := compareVersions(m.Version, opts.CurrentVersion)
	if err != nil {
		return res, err
	}
	if cmp == 0 {
		if schema == currentSchema {
			res.UpToDate = true
			return res, nil
		}
		// Same template version but an older answers schema: migrate site.yaml
		// answers and the manifest without a template step.
		curYAML, exists, err := readDiskFile(opts.Dir, sitegen.PathSiteYAML)
		if err != nil {
			return res, err
		}
		if !exists {
			return res, fmt.Errorf("%s is missing from the site directory", sitegen.PathSiteYAML)
		}
		curAnswers, err := sitegen.ParseAnswers(curYAML)
		if err != nil {
			return res, fmt.Errorf("parse %s for schema migration: %w", sitegen.PathSiteYAML, err)
		}
		migrated, err := migrateAnswers(curAnswers, schema, currentSchema, migrations)
		if err != nil {
			return res, err
		}
		res.Actions = append(res.Actions, Action{
			Kind:   ActionAnswers,
			Path:   sitegen.PathSiteYAML,
			Detail: fmt.Sprintf("migrated answers schema_version %d -> %d", schema, currentSchema),
		})
		encoded, err := sitegen.MarshalAnswers(migrated)
		if err != nil {
			return res, err
		}
		if !bytes.Equal(encoded, curYAML) {
			res.Plan = append(res.Plan, FileChange{
				Path:      sitegen.PathSiteYAML,
				Old:       curYAML,
				OldExists: true,
				New:       encoded,
				NewExists: true,
			})
		}
		if !opts.Check {
			if !bytes.Equal(encoded, curYAML) {
				full, err := safeJoin(opts.Dir, sitegen.PathSiteYAML)
				if err != nil {
					return res, err
				}
				if err := os.WriteFile(full, encoded, 0o644); err != nil {
					return res, fmt.Errorf("write %s: %w", sitegen.PathSiteYAML, err)
				}
			}
			m.Answers = migrated
			m.SchemaVersion = currentSchema
			if err := sitegen.WriteManifest(opts.Dir, m); err != nil {
				return res, err
			}
		}
		return res, nil
	}
	if cmp > 0 {
		return res, fmt.Errorf("site template version %s is newer than this ploykit's template %s", m.Version, opts.CurrentVersion)
	}

	oldFS, ok := opts.LoadTemplate(m.Version)
	if !ok {
		return res, fmt.Errorf("history snapshot for template version %q is unavailable (available: %s); cannot upgrade from %s",
			m.Version, strings.Join(availableVersions(opts.HistoryVersions), ", "), m.Version)
	}
	oldFiles, err := sitegen.ReadTemplateFiles(oldFS)
	if err != nil {
		return res, fmt.Errorf("read template %s: %w", m.Version, err)
	}

	chain, err := buildChain(m.Version, opts.CurrentVersion, opts.HistoryVersions)
	if err != nil {
		return res, err
	}
	// Verify every step template is loadable before touching anything.
	for _, v := range chain {
		if _, ok := opts.LoadTemplate(v); !ok {
			return res, fmt.Errorf("history snapshot for template version %q is unavailable (available: %s)", v, strings.Join(availableVersions(opts.HistoryVersions), ", "))
		}
	}

	st := &diskState{
		dir:    opts.Dir,
		check:  opts.Check,
		files:  map[string][]byte{},
		exists: map[string]bool{},
		orig:   map[string]cachedFile{},
	}
	if m.Files == nil {
		m.Files = map[string]sitegen.FileRecord{}
	}

	oldVer := m.Version
	stepSchema := schema
	for _, newVer := range chain {
		newFS, _ := opts.LoadTemplate(newVer)
		newFiles, err := sitegen.ReadTemplateFiles(newFS)
		if err != nil {
			return res, fmt.Errorf("read template %s: %w", newVer, err)
		}
		if err := runStep(&opts, st, &m, &res, oldVer, newVer, oldFiles, newFiles, &stepSchema, currentSchema, migrations); err != nil {
			return res, err
		}
		oldFiles = newFiles
		oldVer = newVer
	}
	res.Plan = st.changes()
	return res, nil
}

func migrateAnswers(a sitegen.Answers, from, to int, migrations map[int]SchemaMigration) (sitegen.Answers, error) {
	for v := from; v < to; v++ {
		fn, ok := migrations[v]
		if !ok {
			return a, fmt.Errorf("no answers schema migration registered from schema_version %d to %d", v, v+1)
		}
		next, err := fn(a)
		if err != nil {
			return a, fmt.Errorf("answers schema migration %d -> %d: %w", v, v+1, err)
		}
		a = next
	}
	return a, nil
}

// safeJoin joins a site-relative slash path onto root and confines the result
// to the site directory. It rejects unsafe relative paths (via
// sitegen.ValidateManifestPath) and any existing path component that is a
// symlink resolving outside the site root.
func safeJoin(root, rel string) (string, error) {
	if err := sitegen.ValidateManifestPath(rel); err != nil {
		return "", fmt.Errorf("unsafe path %q: %w", rel, err)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve site directory %s: %w", root, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve site directory %s: %w", root, err)
	}
	full := filepath.Join(absRoot, filepath.FromSlash(rel))
	if !withinRoot(absRoot, full) {
		return "", fmt.Errorf("path %q escapes the site directory", rel)
	}
	current := absRoot
	for _, elem := range strings.Split(rel, "/") {
		current = filepath.Join(current, elem)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				// Remaining components do not exist yet; ancestors already checked.
				break
			}
			return "", fmt.Errorf("inspect %s: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		resolved, err := filepath.EvalSymlinks(current)
		if err != nil {
			return "", fmt.Errorf("resolve symlink %s: %w", rel, err)
		}
		if !withinRoot(resolvedRoot, resolved) {
			return "", fmt.Errorf("path %q escapes the site directory via symlink", rel)
		}
		current = resolved
	}
	return full, nil
}

// withinRoot reports whether target is root itself or lexically underneath it.
func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readDiskFile(dir, rel string) ([]byte, bool, error) {
	full, err := safeJoin(dir, rel)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read %s: %w", rel, err)
	}
	return data, true, nil
}

func availableVersions(vs []string) []string {
	if len(vs) == 0 {
		return []string{"none"}
	}
	out := append([]string(nil), vs...)
	sort.Strings(out)
	return out
}

func buildChain(oldVersion, currentVersion string, history []string) ([]string, error) {
	seen := map[string]bool{}
	var mids []string
	for _, v := range history {
		if v == "" || seen[v] || v == currentVersion {
			continue
		}
		gt, err := compareVersions(v, oldVersion)
		if err != nil {
			continue
		}
		lt, err := compareVersions(v, currentVersion)
		if err != nil {
			continue
		}
		if gt > 0 && lt < 0 {
			seen[v] = true
			mids = append(mids, v)
		}
	}
	sort.Slice(mids, func(i, j int) bool {
		c, _ := compareVersions(mids[i], mids[j])
		return c < 0
	})
	return append(mids, currentVersion), nil
}

func parseVersion(v string) ([]int, error) {
	s := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if s == "" {
		return nil, fmt.Errorf("invalid template version %q", v)
	}
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return nil, fmt.Errorf("invalid template version %q", v)
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid template version %q", v)
		}
		out[i] = n
	}
	return out, nil
}

func compareVersions(a, b string) (int, error) {
	av, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	bv, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if av[i] < bv[i] {
			return -1, nil
		}
		if av[i] > bv[i] {
			return 1, nil
		}
	}
	return 0, nil
}

// cachedFile is a file's content and existence before a run touches it.
type cachedFile struct {
	data   []byte
	exists bool
}

// diskState caches disk reads and applies writes/deletes in memory always,
// persisting them only when check is false. In --check mode the simulated
// state lets multi-step plans compute the same actions without touching disk.
// orig records each touched path's initial state so Result.Plan can report
// the planned/applied content changes.
type diskState struct {
	dir    string
	check  bool
	files  map[string][]byte
	exists map[string]bool
	orig   map[string]cachedFile
}

func (s *diskState) ensureOrig(rel, full string) {
	if _, ok := s.orig[rel]; ok {
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		s.orig[rel] = cachedFile{exists: false}
		return
	}
	s.orig[rel] = cachedFile{data: append([]byte(nil), data...), exists: true}
}

func (s *diskState) read(rel string) ([]byte, bool, error) {
	full, err := safeJoin(s.dir, rel)
	if err != nil {
		return nil, false, err
	}
	if ex, ok := s.exists[rel]; ok {
		if !ex {
			return nil, false, nil
		}
		return append([]byte(nil), s.files[rel]...), true, nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			s.exists[rel] = false
			s.orig[rel] = cachedFile{exists: false}
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read %s: %w", rel, err)
	}
	s.files[rel] = append([]byte(nil), data...)
	s.exists[rel] = true
	s.orig[rel] = cachedFile{data: append([]byte(nil), data...), exists: true}
	return data, true, nil
}

func (s *diskState) write(rel string, data []byte) error {
	full, err := safeJoin(s.dir, rel)
	if err != nil {
		return err
	}
	s.ensureOrig(rel, full)
	s.files[rel] = append([]byte(nil), data...)
	s.exists[rel] = true
	if s.check {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("create directory for %s: %w", rel, err)
	}
	mode := os.FileMode(0o644)
	if sitegen.IsExecutableTemplatePath(rel) {
		mode = 0o755
	}
	if err := os.WriteFile(full, data, mode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if mode != 0o644 {
		_ = os.Chmod(full, mode)
	}
	return nil
}

func (s *diskState) remove(rel string) error {
	full, err := safeJoin(s.dir, rel)
	if err != nil {
		return err
	}
	s.ensureOrig(rel, full)
	s.exists[rel] = false
	delete(s.files, rel)
	if s.check {
		return nil
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}
	return nil
}

// changes returns the net initial-state -> final-state differences for every
// path touched during the run, sorted by path.
func (s *diskState) changes() []FileChange {
	if len(s.orig) == 0 {
		return nil
	}
	paths := make([]string, 0, len(s.orig))
	for p := range s.orig {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []FileChange
	for _, p := range paths {
		orig := s.orig[p]
		newExists := false
		var newData []byte
		if ex, ok := s.exists[p]; ok && ex {
			newExists = true
			newData = s.files[p]
		}
		if orig.exists == newExists && (!orig.exists || bytes.Equal(orig.data, newData)) {
			continue
		}
		out = append(out, FileChange{
			Path:      p,
			Old:       orig.data,
			OldExists: orig.exists,
			New:       newData,
			NewExists: newExists,
		})
	}
	return out
}

func (s *diskState) writeSidecar(rel, suffix string, data []byte) error {
	name := rel + suffix
	full, err := safeJoin(s.dir, name)
	if err != nil {
		return err
	}
	if s.check {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("create directory for %s: %w", name, err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func runStep(opts *Options, st *diskState, m *sitegen.Manifest, res *Result, oldVer, newVer string, oldFiles, newFiles map[string][]byte, stepSchema *int, currentSchema int, migrations map[int]SchemaMigration) error {
	oldRecorded := make(map[string]sitegen.FileRecord, len(m.Files))
	for p, rec := range m.Files {
		oldRecorded[p] = rec
	}

	// 1. Template-owned files present in the new template.
	for _, path := range sitegen.SortedKeys(newFiles) {
		data := newFiles[path]
		owner := sitegen.ClassifyOwner(path)
		if owner != sitegen.OwnerTemplate {
			continue
		}
		rec, recorded := oldRecorded[path]
		oldData, inOld := oldFiles[path]
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		newHash := sitegen.HashBytes(data)

		if recorded && rec.Owner != sitegen.OwnerTemplate {
			// Path ownership changed away from template in a previous manifest;
			// don't overwrite user-owned content.
			continue
		}

		if !recorded {
			if exists {
				if err := st.writeSidecar(path, ".ploykit-new", data); err != nil {
					return err
				}
				addAction(res, ActionConflict, path, fmt.Sprintf("new template file collides with an existing local file; kept local file, wrote %s.ploykit-new", path))
			} else {
				if err := st.write(path, data); err != nil {
					return err
				}
				addAction(res, ActionAdd, path, fmt.Sprintf("new in template %s", newVer))
			}
			m.Files[path] = sitegen.FileRecord{SHA256: newHash, Owner: sitegen.OwnerTemplate}
			continue
		}

		templateChanged := !inOld || !bytes.Equal(oldData, data)
		if !templateChanged {
			if exists && sitegen.HashBytes(cur) != rec.SHA256 {
				addAction(res, ActionSkip, path, "locally modified, template unchanged")
			} else if !exists {
				addAction(res, ActionSkip, path, "missing locally, template unchanged")
			}
			m.Files[path] = sitegen.FileRecord{SHA256: newHash, Owner: sitegen.OwnerTemplate}
			continue
		}

		if !exists {
			if err := st.writeSidecar(path, ".ploykit-new", data); err != nil {
				return err
			}
			addAction(res, ActionConflict, path, fmt.Sprintf("deleted locally but changed in template %s; kept deletion and wrote %s.ploykit-new", newVer, path))
			m.Files[path] = sitegen.FileRecord{SHA256: newHash, Owner: sitegen.OwnerTemplate}
			continue
		}
		if sitegen.HashBytes(cur) == rec.SHA256 {
			if err := st.write(path, data); err != nil {
				return err
			}
			addAction(res, ActionUpdate, path, fmt.Sprintf("updated to template %s", newVer))
		} else {
			if err := st.writeSidecar(path, ".ploykit-new", data); err != nil {
				return err
			}
			addAction(res, ActionConflict, path, fmt.Sprintf("locally modified and changed in template %s; kept local file, wrote %s.ploykit-new", newVer, path))
		}
		m.Files[path] = sitegen.FileRecord{SHA256: newHash, Owner: sitegen.OwnerTemplate}
	}

	// 2. Template-owned files removed by the new template.
	for _, path := range sitegen.SortedKeys(oldRecorded) {
		rec := oldRecorded[path]
		if rec.Owner != sitegen.OwnerTemplate {
			continue
		}
		if _, still := newFiles[path]; still {
			continue
		}
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		if !exists {
			delete(m.Files, path)
			continue
		}
		if sitegen.HashBytes(cur) == rec.SHA256 {
			if err := st.remove(path); err != nil {
				return err
			}
			addAction(res, ActionDelete, path, fmt.Sprintf("removed in template %s", newVer))
		} else {
			addAction(res, ActionConflict, path, fmt.Sprintf("template removed %s in %s but the file was modified locally; kept local file", path, newVer))
		}
		delete(m.Files, path)
	}

	// 3. Answers-owned site.yaml: merge user answers with new defaults.
	newYAML, ok := newFiles[sitegen.PathSiteYAML]
	if !ok {
		return fmt.Errorf("template %s is missing %s", newVer, sitegen.PathSiteYAML)
	}
	curYAML, exists, err := st.read(sitegen.PathSiteYAML)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s is missing from the site directory", sitegen.PathSiteYAML)
	}
	mergedYAML, report, err := sitegen.MergeSiteYAML(curYAML, newYAML)
	if err != nil {
		return fmt.Errorf("upgrade %s -> %s: %w", oldVer, newVer, err)
	}
	answers, err := sitegen.ParseAnswers(mergedYAML)
	if err != nil {
		return fmt.Errorf("upgrade %s -> %s: merged site.yaml: %w", oldVer, newVer, err)
	}
	migratedSchema := false
	if *stepSchema < currentSchema {
		migrated, err := migrateAnswers(answers, *stepSchema, currentSchema, migrations)
		if err != nil {
			return fmt.Errorf("upgrade %s -> %s: %w", oldVer, newVer, err)
		}
		encoded, err := sitegen.MarshalAnswers(migrated)
		if err != nil {
			return err
		}
		if !bytes.Equal(encoded, mergedYAML) {
			mergedYAML = encoded
			migratedSchema = true
		}
		answers = migrated
		*stepSchema = currentSchema
	}
	for _, f := range report.Added {
		addAction(res, ActionField, sitegen.PathSiteYAML, "added default for new field "+f)
	}
	for _, f := range report.Removed {
		addAction(res, ActionField, sitegen.PathSiteYAML, "removed field "+f+" (no longer in template)")
	}
	if !bytes.Equal(mergedYAML, curYAML) {
		if err := st.write(sitegen.PathSiteYAML, mergedYAML); err != nil {
			return err
		}
		if migratedSchema {
			addAction(res, ActionAnswers, sitegen.PathSiteYAML, "merged and migrated answers with template defaults")
		} else {
			addAction(res, ActionAnswers, sitegen.PathSiteYAML, "merged answers with template defaults")
		}
	} else if migratedSchema {
		addAction(res, ActionAnswers, sitegen.PathSiteYAML, "migrated answers schema_version")
	}
	m.Files[sitegen.PathSiteYAML] = sitegen.FileRecord{SHA256: sitegen.HashBytes(mergedYAML), Owner: sitegen.OwnerAnswers}

	// 4. Answers-owned generated files: re-render from merged answers.
	rendered, err := opts.RenderGenerated(newVer, answers, opts.mustTemplate(newVer))
	if err != nil {
		return fmt.Errorf("upgrade %s -> %s: render generated files: %w", oldVer, newVer, err)
	}
	requiredRendered := []string{sitegen.PathSiteGo, sitegen.PathSiteConfig, sitegen.PathRoutesTable, sitegen.PathWebIndex}
	if answers.Integrations.LlmsTxt {
		requiredRendered = append(requiredRendered, sitegen.PathLlmsTxt)
	}
	for _, req := range requiredRendered {
		if _, ok := rendered[req]; !ok {
			return fmt.Errorf("upgrade %s -> %s: renderer did not return %s", oldVer, newVer, req)
		}
	}
	for _, path := range sitegen.SortedKeys(rendered) {
		data := rendered[path]
		owner := sitegen.ClassifyOwner(path)
		if owner != sitegen.OwnerAnswers {
			return fmt.Errorf("upgrade %s -> %s: renderer returned non-answers path %s", oldVer, newVer, path)
		}
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		rec, recorded := oldRecorded[path]
		if exists {
			curHash := sitegen.HashBytes(cur)
			drift := false
			if recorded {
				drift = curHash != rec.SHA256
			} else {
				drift = curHash != sitegen.HashBytes(data)
			}
			if drift {
				if err := st.writeSidecar(path, ".ploykit-local", cur); err != nil {
					return err
				}
				addAction(res, ActionBackup, path, fmt.Sprintf("local edits detected; backed up to %s.ploykit-local", path))
			}
		}
		if !exists || !bytes.Equal(cur, data) {
			if err := st.write(path, data); err != nil {
				return err
			}
			addAction(res, ActionGenerated, path, fmt.Sprintf("re-rendered from answers (template %s)", newVer))
		}
		m.Files[path] = sitegen.FileRecord{SHA256: sitegen.HashBytes(data), Owner: sitegen.OwnerAnswers}
	}

	// 4b. Optional generated llms.txt: remove the file when site.yaml disables
	// integrations.llms_txt (and drop it from the manifest).
	if _, want := rendered[sitegen.PathLlmsTxt]; !want {
		if rec, recorded := oldRecorded[sitegen.PathLlmsTxt]; recorded && rec.Owner == sitegen.OwnerAnswers {
			cur, exists, err := st.read(sitegen.PathLlmsTxt)
			if err != nil {
				return err
			}
			if exists {
				if sitegen.HashBytes(cur) != rec.SHA256 {
					if err := st.writeSidecar(sitegen.PathLlmsTxt, ".ploykit-local", cur); err != nil {
						return err
					}
					addAction(res, ActionBackup, sitegen.PathLlmsTxt, fmt.Sprintf("local edits detected; backed up to %s.ploykit-local", sitegen.PathLlmsTxt))
				}
				if err := st.remove(sitegen.PathLlmsTxt); err != nil {
					return err
				}
				addAction(res, ActionDelete, sitegen.PathLlmsTxt, "removed (llms.txt disabled in site.yaml)")
			}
			delete(m.Files, sitegen.PathLlmsTxt)
		}
	}

	// 5. Site-owned files are never touched. Recompute their manifest hashes
	// from disk for the new template's set (and previously recorded site paths
	// still present on disk).
	for _, path := range sitegen.SortedKeys(newFiles) {
		if sitegen.ClassifyOwner(path) != sitegen.OwnerSite {
			continue
		}
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		if exists {
			m.Files[path] = sitegen.FileRecord{SHA256: sitegen.HashBytes(cur), Owner: sitegen.OwnerSite}
		} else {
			delete(m.Files, path)
		}
	}
	for path, rec := range oldRecorded {
		if rec.Owner != sitegen.OwnerSite {
			continue
		}
		if _, inNew := newFiles[path]; inNew {
			continue
		}
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		if exists {
			m.Files[path] = sitegen.FileRecord{SHA256: sitegen.HashBytes(cur), Owner: sitegen.OwnerSite}
		} else {
			delete(m.Files, path)
		}
	}

	// 6. Advance the manifest for this step.
	m.Version = newVer
	m.Template = sitegen.TemplateName
	m.SchemaVersion = currentSchema
	m.Answers = answers
	if opts.GeneratedFrom != "" {
		m.GeneratedFrom = opts.GeneratedFrom
	}
	addAction(res, ActionVersion, "", fmt.Sprintf("template %s -> %s", oldVer, newVer))
	if !opts.Check {
		if err := sitegen.WriteManifest(st.dir, *m); err != nil {
			return err
		}
	}
	return nil
}

func addAction(res *Result, kind ActionKind, path, detail string) {
	res.Actions = append(res.Actions, Action{Kind: kind, Path: path, Detail: detail})
}

// mustTemplate returns a template filesystem for version, caching it for the
// duration of the run (Run verified the version is loadable before mutating).
func (o *Options) mustTemplate(version string) fs.FS {
	if o.cache == nil {
		o.cache = map[string]fs.FS{}
	}
	if f, ok := o.cache[version]; ok {
		return f
	}
	f, ok := o.LoadTemplate(version)
	if !ok {
		panic("template became unavailable during upgrade: " + version)
	}
	o.cache[version] = f
	return f
}

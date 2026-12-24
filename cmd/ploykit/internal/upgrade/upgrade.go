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
	"reflect"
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
	formatReport(w, res, check, "site upgrade")
}

// FormatRenderReport writes the human-readable report for `site render`.
func FormatRenderReport(w io.Writer, res Result, check bool) {
	formatReport(w, res, check, "site render")
}

func formatReport(w io.Writer, res Result, check bool, command string) {
	if res.UpToDate {
		fmt.Fprintf(w, "site template %s is up to date\n", res.ToVersion)
		return
	}
	header := command
	if check {
		header = command + " --check (no files written)"
	}
	if res.FromVersion != "" && res.FromVersion != res.ToVersion {
		fmt.Fprintf(w, "%s: template %s -> %s\n", header, res.FromVersion, res.ToVersion)
	} else {
		fmt.Fprintf(w, "%s: template %s\n", header, res.ToVersion)
	}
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
//
// Every decision (template three-way comparison, site.yaml merge/schema
// migration, generated-file rendering and path confinement) is staged in
// memory before anything is written. A non-check run then commits all staged
// file mutations through same-directory temp files + rename (rolling back on
// failure) and atomically replaces .ploykit-template.json last as the commit
// point. Conflicts leave <path>.ploykit-new sidecars and a pending_merges
// entry in the manifest; that entry keeps the site out of "up to date" until
// the sidecar is removed after manual merging.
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

	manifestDirty, err := reconcilePendingMerges(opts.Dir, &m)
	if err != nil {
		return res, err
	}

	cmp, err := compareVersions(m.Version, opts.CurrentVersion)
	if err != nil {
		return res, err
	}
	if cmp == 0 {
		st := newDiskState(opts.Dir)
		if schema < currentSchema {
			if err := migrateSiteAnswersInPlace(&opts, st, &m, &res, schema, currentSchema, migrations); err != nil {
				return res, err
			}
			manifestDirty = true
		}
		renderedChanged, err := renderAnswersFromSiteYAML(&opts, st, &m, &res, opts.CurrentVersion, opts.mustTemplate(opts.CurrentVersion))
		if err != nil {
			return res, err
		}
		if len(m.PendingMerges) > 0 {
			addPendingMergeActions(&res, &m)
		}
		if schema < currentSchema || renderedChanged || len(m.PendingMerges) > 0 {
			res.UpToDate = false
			res.Plan = st.changes()
			if !opts.Check && (manifestDirty || renderedChanged || len(st.changes()) > 0 || len(st.sidecars) > 0) {
				if err := st.commit(&m); err != nil {
					return res, err
				}
			}
			return res, nil
		}
		if !opts.Check && manifestDirty {
			if err := st.commit(&m); err != nil {
				return res, err
			}
		}
		res.UpToDate = true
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

	identity, err := siteIdentityForUpgrade(opts.Dir)
	if err != nil {
		return res, err
	}
	oldFiles, err = sitegen.TransformTemplateFiles(oldFiles, identity)
	if err != nil {
		return res, fmt.Errorf("transform template %s: %w", m.Version, err)
	}

	st := newDiskState(opts.Dir)
	if m.Files == nil {
		m.Files = map[string]sitegen.FileRecord{}
	}

	oldVer := m.Version
	stepSchema := schema
	for _, newVer := range chain {
		newFS, _ := opts.LoadTemplate(newVer)
		rawNewFiles, err := sitegen.ReadTemplateFiles(newFS)
		if err != nil {
			return res, fmt.Errorf("read template %s: %w", newVer, err)
		}
		newFiles, err := sitegen.TransformTemplateFiles(rawNewFiles, identity)
		if err != nil {
			return res, fmt.Errorf("transform template %s: %w", newVer, err)
		}
		if err := runStep(&opts, st, &m, &res, oldVer, newVer, oldFiles, newFiles, &stepSchema, currentSchema, migrations); err != nil {
			return res, err
		}
		oldFiles = newFiles
		oldVer = newVer
	}
	if len(m.PendingMerges) > 0 {
		addPendingMergeActions(&res, &m)
	}
	res.Plan = st.changes()
	if !opts.Check {
		if err := st.commit(&m); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Render regenerates the answers-owned files (site.go, site-config.ts, the
// routes-table collection block, index.html and optional llms.txt) from the
// site's current site.yaml at its recorded template version. It does not
// change the template version; cross-version changes go through Run / `site
// upgrade`. Local edits to generated files follow the same drift rules
// (backed up to <file>.ploykit-local and overwritten).
func Render(opts Options) (Result, error) {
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
	res := Result{ToVersion: opts.CurrentVersion, Check: opts.Check}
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
	cmp, err := compareVersions(m.Version, opts.CurrentVersion)
	if err != nil {
		return res, err
	}
	if cmp != 0 {
		if cmp < 0 {
			return res, fmt.Errorf("site template version %s is not current (%s); run `ploykit site upgrade` first", m.Version, opts.CurrentVersion)
		}
		return res, fmt.Errorf("site template version %s is newer than this ploykit's template %s", m.Version, opts.CurrentVersion)
	}
	currentSchema := opts.CurrentSchemaVersion
	if currentSchema == 0 {
		currentSchema = sitegen.SchemaVersion
	}
	schema := m.SchemaVersion
	if schema == 0 {
		schema = 1
	}
	if schema > currentSchema {
		return res, fmt.Errorf("site answers schema_version %d is newer than this ploykit supports (%d); upgrade ploykit", schema, currentSchema)
	}
	if schema < currentSchema {
		return res, fmt.Errorf("site answers schema_version %d is older than this ploykit supports (%d); run `ploykit site upgrade` first", schema, currentSchema)
	}
	templateFS, ok := opts.LoadTemplate(m.Version)
	if !ok {
		return res, fmt.Errorf("template %q is unavailable", m.Version)
	}
	st := newDiskState(opts.Dir)
	changed, err := renderAnswersFromSiteYAML(&opts, st, &m, &res, m.Version, templateFS)
	if err != nil {
		return res, err
	}
	res.Plan = st.changes()
	res.UpToDate = !changed
	if !opts.Check && (changed || len(st.changes()) > 0 || len(st.sidecars) > 0) {
		if err := st.commit(&m); err != nil {
			return res, err
		}
	}
	return res, nil
}

// reconcilePendingMerges prunes pending_merges entries whose .ploykit-new
// sidecar is no longer on disk (the user merged it and deleted the sidecar).
// It reports whether the manifest changed.
func reconcilePendingMerges(dir string, m *sitegen.Manifest) (bool, error) {
	if len(m.PendingMerges) == 0 {
		m.PendingMerges = nil
		return false, nil
	}
	changed := false
	for _, path := range sitegen.SortedKeys(m.PendingMerges) {
		full, err := safeJoin(dir, path+".ploykit-new")
		if err != nil {
			return false, fmt.Errorf("resolve sidecar for pending merge %s: %w", path, err)
		}
		if _, err := os.Stat(full); err != nil {
			if os.IsNotExist(err) {
				delete(m.PendingMerges, path)
				changed = true
				continue
			}
			return false, fmt.Errorf("inspect %s.ploykit-new: %w", path, err)
		}
	}
	if len(m.PendingMerges) == 0 {
		m.PendingMerges = nil
	}
	return changed, nil
}

func recordPendingMerge(m *sitegen.Manifest, path, kind string) {
	if m.PendingMerges == nil {
		m.PendingMerges = map[string]string{}
	}
	m.PendingMerges[path] = kind
}

func addPendingMergeActions(res *Result, m *sitegen.Manifest) {
	reported := map[string]bool{}
	for _, a := range res.Actions {
		if a.Kind == ActionConflict {
			reported[a.Path] = true
		}
	}
	for _, path := range sitegen.SortedKeys(m.PendingMerges) {
		if reported[path] {
			continue
		}
		addAction(res, ActionConflict, path, fmt.Sprintf("unresolved merge (%s); merge %s.ploykit-new into %s and delete the sidecar", m.PendingMerges[path], path, path))
	}
}

func siteIdentityForUpgrade(dir string) (sitegen.SiteIdentity, error) {
	goMod, exists, err := readDiskFile(dir, "go.mod")
	if err != nil {
		return sitegen.SiteIdentity{}, err
	}
	if !exists {
		return sitegen.SiteIdentity{}, fmt.Errorf("site go.mod is missing from the site directory")
	}
	pkgJSON, exists, err := readDiskFile(dir, "web/package.json")
	if err != nil {
		return sitegen.SiteIdentity{}, err
	}
	if !exists {
		return sitegen.SiteIdentity{}, fmt.Errorf("site web/package.json is missing from the site directory")
	}
	id, err := sitegen.IdentityFromSite(goMod, pkgJSON)
	if err != nil {
		return sitegen.SiteIdentity{}, err
	}
	return id, nil
}

func migrateSiteAnswersInPlace(opts *Options, st *diskState, m *sitegen.Manifest, res *Result, schema, currentSchema int, migrations map[int]SchemaMigration) error {
	curYAML, exists, err := st.read(sitegen.PathSiteYAML)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s is missing from the site directory", sitegen.PathSiteYAML)
	}
	curAnswers, err := sitegen.ParseAnswers(curYAML)
	if err != nil {
		return fmt.Errorf("parse %s for schema migration: %w", sitegen.PathSiteYAML, err)
	}
	migrated, err := migrateAnswers(curAnswers, schema, currentSchema, migrations)
	if err != nil {
		return err
	}
	res.Actions = append(res.Actions, Action{
		Kind:   ActionAnswers,
		Path:   sitegen.PathSiteYAML,
		Detail: fmt.Sprintf("migrated answers schema_version %d -> %d", schema, currentSchema),
	})
	encoded, err := sitegen.MarshalAnswers(migrated)
	if err != nil {
		return err
	}
	if !bytes.Equal(encoded, curYAML) {
		if err := st.write(sitegen.PathSiteYAML, encoded); err != nil {
			return err
		}
	}
	m.Answers = migrated
	m.SchemaVersion = currentSchema
	return nil
}

func renderAnswersFromSiteYAML(opts *Options, st *diskState, m *sitegen.Manifest, res *Result, version string, templateFS fs.FS) (bool, error) {
	curYAML, exists, err := st.read(sitegen.PathSiteYAML)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, fmt.Errorf("%s is missing from the site directory", sitegen.PathSiteYAML)
	}
	answers, err := sitegen.ParseAnswers(curYAML)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", sitegen.PathSiteYAML, err)
	}
	prev, prevErr := sitegen.NormalizeAnswers(m.Answers)
	answersChanged := prevErr != nil || !reflect.DeepEqual(answers, prev)
	recorded := make(map[string]sitegen.FileRecord, len(m.Files))
	for p, rec := range m.Files {
		recorded[p] = rec
	}
	rendered, err := opts.RenderGenerated(version, answers, templateFS)
	if err != nil {
		return false, fmt.Errorf("render generated files: %w", err)
	}
	if err := validateRendered(answers, rendered); err != nil {
		return false, err
	}
	if err := applyRenderedFiles(st, m, res, recorded, rendered, version); err != nil {
		return false, err
	}
	rec := m.Files[sitegen.PathSiteYAML]
	want := sitegen.FileRecord{SHA256: sitegen.HashBytes(curYAML), Owner: sitegen.OwnerAnswers}
	if rec != want {
		m.Files[sitegen.PathSiteYAML] = want
	}
	if answersChanged {
		m.Answers = answers
		addAction(res, ActionAnswers, sitegen.PathSiteYAML, "site.yaml changed; re-rendered answers-owned files")
	}
	changed := answersChanged || len(st.changes()) > 0 || len(st.sidecars) > 0
	return changed, nil
}

func validateRendered(answers sitegen.Answers, rendered map[string][]byte) error {
	required := []string{sitegen.PathSiteGo, sitegen.PathSiteConfig, sitegen.PathRoutesTable, sitegen.PathWebIndex}
	if answers.Integrations.LlmsTxt {
		required = append(required, sitegen.PathLlmsTxt)
	}
	for _, req := range required {
		if _, ok := rendered[req]; !ok {
			return fmt.Errorf("renderer did not return %s", req)
		}
	}
	for _, path := range sitegen.SortedKeys(rendered) {
		if sitegen.ClassifyOwner(path) != sitegen.OwnerAnswers {
			return fmt.Errorf("renderer returned non-answers path %s", path)
		}
	}
	return nil
}

func applyRenderedFiles(st *diskState, m *sitegen.Manifest, res *Result, recorded map[string]sitegen.FileRecord, rendered map[string][]byte, version string) error {
	for _, path := range sitegen.SortedKeys(rendered) {
		data := rendered[path]
		cur, exists, err := st.read(path)
		if err != nil {
			return err
		}
		rec, hasRec := recorded[path]
		if exists {
			curHash := sitegen.HashBytes(cur)
			drift := false
			if hasRec {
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
			addAction(res, ActionGenerated, path, fmt.Sprintf("re-rendered from answers (template %s)", version))
		}
		m.Files[path] = sitegen.FileRecord{SHA256: sitegen.HashBytes(data), Owner: sitegen.OwnerAnswers}
	}

	// Optional generated llms.txt: remove the file when site.yaml disables
	// integrations.llms_txt (and drop it from the manifest).
	if _, want := rendered[sitegen.PathLlmsTxt]; !want {
		if rec, recordedPath := recorded[sitegen.PathLlmsTxt]; recordedPath && rec.Owner == sitegen.OwnerAnswers {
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
	return nil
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

// diskState is an in-memory staging view of the site directory. Reads fall
// through to disk once; writes/deletes/sidecars are recorded for the run's
// commit so any planning or rendering error leaves the site untouched. In
// --check mode the staged state is never committed.
type diskState struct {
	dir      string
	files    map[string][]byte
	exists   map[string]bool
	orig     map[string]cachedFile
	sidecars map[string][]byte
}

func newDiskState(dir string) *diskState {
	return &diskState{
		dir:      dir,
		files:    map[string][]byte{},
		exists:   map[string]bool{},
		orig:     map[string]cachedFile{},
		sidecars: map[string][]byte{},
	}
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
	if _, err := safeJoin(s.dir, name); err != nil {
		return err
	}
	if s.sidecars == nil {
		s.sidecars = map[string][]byte{}
	}
	s.sidecars[name] = append([]byte(nil), data...)
	return nil
}

type fileOp struct {
	rel    string
	full   string
	remove bool
	data   []byte
	mode   os.FileMode
}

func (s *diskState) planFileOps() ([]fileOp, error) {
	var ops []fileOp
	for _, rel := range sitegen.SortedKeys(s.orig) {
		orig := s.orig[rel]
		ex := s.exists[rel]
		var data []byte
		if ex {
			data = s.files[rel]
		}
		if orig.exists == ex && (!ex || bytes.Equal(orig.data, data)) {
			continue
		}
		full, err := safeJoin(s.dir, rel)
		if err != nil {
			return nil, err
		}
		if ex {
			mode := os.FileMode(0o644)
			if sitegen.IsExecutableTemplatePath(rel) {
				mode = 0o755
			}
			ops = append(ops, fileOp{rel: rel, full: full, data: append([]byte(nil), data...), mode: mode})
		} else {
			ops = append(ops, fileOp{rel: rel, full: full, remove: true})
		}
	}
	for _, rel := range sitegen.SortedKeys(s.sidecars) {
		full, err := safeJoin(s.dir, rel)
		if err != nil {
			return nil, err
		}
		ops = append(ops, fileOp{rel: rel, full: full, data: append([]byte(nil), s.sidecars[rel]...), mode: 0o644})
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].rel < ops[j].rel })
	return ops, nil
}

// renameFile is a seam for commit-rollback tests.
var renameFile = os.Rename

func writeTempFile(dir string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, ".ploykit-tmp-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(name)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func writeFileAtomic(full string, data []byte, mode os.FileMode) error {
	tmp, err := writeTempFile(filepath.Dir(full), data, mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func mkdirAllTracked(dir string) ([]string, error) {
	var missing []string
	cur := dir
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if !info.IsDir() {
				return missing, fmt.Errorf("%s is not a directory", cur)
			}
			break
		}
		if !os.IsNotExist(err) {
			return missing, err
		}
		missing = append(missing, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return missing, err
	}
	return missing, nil
}

func removeEmptyDirs(dirs []string) {
	for _, dir := range dirs {
		_ = os.Remove(dir)
	}
}

// commit applies the staged file mutations atomically per file (same-directory
// temp file + rename) and replaces the manifest last as the commit point. If
// any rename/remove fails, previously applied mutations are rolled back from
// in-memory backups and temporary files/created directories are cleaned up.
func (s *diskState) commit(m *sitegen.Manifest) error {
	manifestData, err := sitegen.EncodeManifest(*m)
	if err != nil {
		return err
	}
	manifestFull, err := safeJoin(s.dir, sitegen.ManifestFile)
	if err != nil {
		return err
	}
	ops, err := s.planFileOps()
	if err != nil {
		return err
	}

	type tempWrite struct {
		op  fileOp
		tmp string
	}
	var staged []tempWrite
	var createdDirs []string
	cleanupTemps := func() {
		for _, sw := range staged {
			if sw.tmp != "" {
				_ = os.Remove(sw.tmp)
			}
		}
	}
	for _, op := range ops {
		if op.remove {
			continue
		}
		created, err := mkdirAllTracked(filepath.Dir(op.full))
		createdDirs = append(createdDirs, created...)
		if err != nil {
			cleanupTemps()
			removeEmptyDirs(createdDirs)
			return fmt.Errorf("create directory for %s: %w", op.rel, err)
		}
		tmp, err := writeTempFile(filepath.Dir(op.full), op.data, op.mode)
		if err != nil {
			cleanupTemps()
			removeEmptyDirs(createdDirs)
			return fmt.Errorf("stage %s: %w", op.rel, err)
		}
		staged = append(staged, tempWrite{op: op, tmp: tmp})
	}
	created, err := mkdirAllTracked(s.dir)
	createdDirs = append(createdDirs, created...)
	if err != nil {
		cleanupTemps()
		removeEmptyDirs(createdDirs)
		return fmt.Errorf("create directory for %s: %w", sitegen.ManifestFile, err)
	}
	manifestTmp, err := writeTempFile(s.dir, manifestData, 0o644)
	if err != nil {
		cleanupTemps()
		removeEmptyDirs(createdDirs)
		return fmt.Errorf("stage %s: %w", sitegen.ManifestFile, err)
	}

	type backup struct {
		data   []byte
		mode   os.FileMode
		exists bool
	}
	backups := map[string]backup{}
	recordBackup := func(full string) error {
		if _, ok := backups[full]; ok {
			return nil
		}
		info, err := os.Stat(full)
		if err != nil {
			if os.IsNotExist(err) {
				backups[full] = backup{}
				return nil
			}
			return err
		}
		if info.IsDir() {
			return fmt.Errorf("%s is a directory", full)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		backups[full] = backup{data: data, mode: info.Mode().Perm(), exists: true}
		return nil
	}
	var applied []string
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			full := applied[i]
			bk := backups[full]
			if bk.exists {
				_ = writeFileAtomic(full, bk.data, bk.mode)
			} else {
				_ = os.Remove(full)
			}
		}
		_ = os.Remove(manifestTmp)
		cleanupTemps()
		removeEmptyDirs(createdDirs)
	}
	for i := range staged {
		sw := &staged[i]
		if err := recordBackup(sw.op.full); err != nil {
			rollback()
			return fmt.Errorf("backup %s: %w", sw.op.rel, err)
		}
		if err := renameFile(sw.tmp, sw.op.full); err != nil {
			rollback()
			return fmt.Errorf("replace %s: %w", sw.op.rel, err)
		}
		sw.tmp = ""
		applied = append(applied, sw.op.full)
	}
	for _, op := range ops {
		if !op.remove {
			continue
		}
		if err := recordBackup(op.full); err != nil {
			rollback()
			return fmt.Errorf("backup %s: %w", op.rel, err)
		}
		if err := os.Remove(op.full); err != nil && !os.IsNotExist(err) {
			rollback()
			return fmt.Errorf("remove %s: %w", op.rel, err)
		}
		applied = append(applied, op.full)
	}
	if err := recordBackup(manifestFull); err != nil {
		rollback()
		return fmt.Errorf("backup %s: %w", sitegen.ManifestFile, err)
	}
	if err := renameFile(manifestTmp, manifestFull); err != nil {
		rollback()
		return fmt.Errorf("replace %s: %w", sitegen.ManifestFile, err)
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
				recordPendingMerge(m, path, sitegen.PendingMergeNewFileCollision)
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
			recordPendingMerge(m, path, sitegen.PendingMergeDeletedLocally)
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
			recordPendingMerge(m, path, sitegen.PendingMergeTemplateChanged)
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
	if err := validateRendered(answers, rendered); err != nil {
		return fmt.Errorf("upgrade %s -> %s: %w", oldVer, newVer, err)
	}
	if err := applyRenderedFiles(st, m, res, oldRecorded, rendered, newVer); err != nil {
		return err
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

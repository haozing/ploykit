package pgmigrate

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const noTxMarker = "-- migrate:no-transaction"

type Hook func(ctx context.Context, conn *pgxpool.Conn) error

type StatusRow struct {
	Version   string
	Applied   bool
	AppliedAt *string

	Orphan bool
}

type Migrator struct {
	pool   *pgxpool.Pool
	fsys   fs.FS
	subdir string
	hooks  map[string][]Hook
}

func New(pool *pgxpool.Pool, fsys fs.FS, subdir string) *Migrator {
	return &Migrator{pool: pool, fsys: fsys, subdir: subdir, hooks: map[string][]Hook{}}
}

func (m *Migrator) RegisterPreHook(version string, h Hook) {
	m.hooks[version] = append(m.hooks[version], h)
}

var fileRe = regexp.MustCompile(`^([0-9]{3,})_([a-z0-9_]+)\.(up|down)\.sql$`)

type migrationFile struct {
	version string
	kind    string
	name    string
	data    string
}

func versionLess(a, b string) bool {
	na, nb := leadingNum(a), leadingNum(b)
	if na != nb {
		return na < nb
	}
	return a < b
}

func leadingNum(v string) uint64 {
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	n, _ := strconv.ParseUint(v[:i], 10, 64)
	return n
}

func sortVersions(vs []string) {
	sort.Slice(vs, func(i, j int) bool { return versionLess(vs[i], vs[j]) })
}

// scan keys every migration by its FULL stem ("001_core", "1001_rls"), not
// the numeric prefix alone: two migrators legitimately share one
// schema_migrations table across different FS trees (framework 001-999 +
// product 1001+), and an identity key of digits-only silently skipped the
// second tree's migration whenever the prefixes collided — no error, no
// table (veilgateai issue 1). The numeric prefix stays the ORDER key and the
// per-FS uniqueness key: two files with the same prefix inside one FS is a
// mistake (their order is undefined) and is rejected here.
func (m *Migrator) scan() (map[string]migrationFile, map[string]migrationFile, []string, error) {
	entries, err := fs.ReadDir(m.fsys, m.subdir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pgm: read migrations dir: %w", err)
	}
	ups, downs := map[string]migrationFile{}, map[string]migrationFile{}
	upPrefix, downPrefix := map[string]string{}, map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		mat := fileRe.FindStringSubmatch(e.Name())
		if mat == nil {
			return nil, nil, nil, fmt.Errorf("pgm: invalid migration filename %q (must be NNN_name.up|down.sql)", e.Name())
		}

		raw, err := fs.ReadFile(m.fsys, path.Join(m.subdir, e.Name()))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("pgm: read %s: %w", e.Name(), err)
		}

		mf := migrationFile{version: mat[1] + "_" + mat[2], kind: mat[3], name: e.Name(),
			data: strings.TrimPrefix(string(raw), "\uFEFF")}
		if !hasNoTxMarker(mf.data) {
			if err := rejectEmbeddedTx(e.Name(), mf.data); err != nil {
				return nil, nil, nil, err
			}
		}
		if mf.kind == "up" {
			if prev, dup := upPrefix[mat[1]]; dup {
				return nil, nil, nil, fmt.Errorf(
					"pgm: duplicate up version prefix %q: %s and %s both use it", mat[1], prev, e.Name())
			}
			upPrefix[mat[1]] = e.Name()
			ups[mf.version] = mf
		} else {
			if prev, dup := downPrefix[mat[1]]; dup {
				return nil, nil, nil, fmt.Errorf(
					"pgm: duplicate down version prefix %q: %s and %s both use it", mat[1], prev, e.Name())
			}
			downPrefix[mat[1]] = e.Name()
			downs[mf.version] = mf
		}
	}
	versions := make([]string, 0, len(ups))
	for v := range ups {
		versions = append(versions, v)
	}
	sortVersions(versions)
	return ups, downs, versions, nil
}

// Embedded transaction guards (veilgateai issue 5): execMigrationOn wraps
// every transactional file in BEGIN ... COMMIT itself. A file that carries
// its own BEGIN at the top (or COMMIT at the end — the psql hand-migration
// habit) makes the inner COMMIT commit the DDL early, leaving the bookkeeping
// INSERT in a separate transaction; a crash in that window replays into
// 42P07 "already exists" on the next boot. Detected at scan time so Down and
// Status refuse the file too, not just Up. Files marked
// "-- migrate:no-transaction" manage their own boundaries by definition and
// are exempt.
var (
	leadingBeginRe   = regexp.MustCompile(`(?is)\A\s*(?:--[^\n]*\r?\n|/\*.*?\*/\s*)*BEGIN\b`)
	trailingCommitRe = regexp.MustCompile(`(?is)\bCOMMIT\s*;?\s*(?:--[^\n]*\r?\n?|/\*.*?\*/\s*)*\z`)
)

func rejectEmbeddedTx(name, data string) error {
	if leadingBeginRe.MatchString(data) {
		return fmt.Errorf(
			"pgm: %s starts with its own BEGIN: pgmigrate already wraps every transactional file in BEGIN...COMMIT — remove the inner BEGIN/COMMIT pair (or mark the file \"-- migrate:no-transaction\")", name)
	}
	if trailingCommitRe.MatchString(data) {
		return fmt.Errorf(
			"pgm: %s ends with its own COMMIT: pgmigrate already wraps every transactional file in BEGIN...COMMIT — remove the inner BEGIN/COMMIT pair (or mark the file \"-- migrate:no-transaction\")", name)
	}
	return nil
}

type dbRunner interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func ensureVersionTableOn(ctx context.Context, q dbRunner) error {
	_, err := q.Exec(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version    TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`)
	return err
}

// legacyDigits strips a stem to its numeric prefix. Releases before the
// stem-identity fix stored only the digits ("002") in
// schema_migrations.version; such a row matches ANY FS version sharing the
// prefix, because the original identity is unrecoverable. Up resolves the
// ambiguity once by claiming the row (rewriting it to the stem); Status and
// Down match it read-only.
func legacyDigits(stem string) string {
	if i := strings.IndexByte(stem, '_'); i > 0 {
		return stem[:i]
	}
	return stem
}

func appliedMatch(row, stem string) bool {
	return row == stem || row == legacyDigits(stem)
}

// appliedAt resolves when a FS version was applied, matching both the exact
// stem row and the legacy digits-only row.
func appliedAt(applied map[string]string, stem string) (string, bool) {
	if at, ok := applied[stem]; ok {
		return at, true
	}
	at, ok := applied[legacyDigits(stem)]
	return at, ok
}

func appliedOn(ctx context.Context, q dbRunner) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT version, to_char(applied_at, 'YYYY-MM-DD HH24:MI:SS') FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	applied := map[string]string{}
	for rows.Next() {
		var v, at string
		if err := rows.Scan(&v, &at); err != nil {
			return nil, err
		}
		applied[v] = at
	}
	return applied, rows.Err()
}

func (m *Migrator) Up(ctx context.Context, limit int) ([]string, error) {
	var appliedList []string
	err := m.withRunLock(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		applied, err := appliedOn(ctx, conn)
		if err != nil {
			return err
		}
		ups, _, versions, err := m.scan()
		if err != nil {
			return err
		}
		// Claim legacy digit-only rows for this FS's stems (inside the run
		// lock): the row keeps meaning "this FS's migration ran" but becomes
		// unambiguous. A second migrator sharing the numeric prefix used to
		// silently match the legacy row and skip its own migration forever
		// (veilgateai issue 1); after the claim it simply runs.
		for _, v := range versions {
			if _, ok := applied[v]; ok {
				continue
			}
			d := legacyDigits(v)
			at, ok := applied[d]
			if !ok || d == v {
				continue
			}
			if _, err := conn.Exec(ctx,
				`UPDATE schema_migrations SET version=$1 WHERE version=$2`, v, d); err != nil {
				return fmt.Errorf("pgm: claim legacy row %q for %s: %w", d, v, err)
			}
			applied[v] = at
			delete(applied, d)
		}
		n := 0
		for _, v := range versions {
			if _, ok := applied[v]; ok {
				continue
			}
			if limit > 0 && n >= limit {
				break
			}
			for _, h := range m.hooks[v] {
				if err := h(ctx, conn); err != nil {
					return fmt.Errorf("pgm: pre-hook of %s: %w", v, err)
				}
			}
			if err := execMigrationOn(ctx, conn, ups[v], true); err != nil {
				return err
			}
			appliedList = append(appliedList, v)
			n++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return appliedList, nil
}

// Down rolls back the N most recently applied migrations (limit > 0), or the
// entire applied history for a negative limit. It is NOT a goose-style
// "down-to-version": pass a COUNT, never a target version (orkome field
// report — a round-trip test written with the goose mental model was wrong
// from birth). limit == 0 is rejected: the old silent reading of 0 was
// "roll back everything", which is a real-accident generator.
func (m *Migrator) Down(ctx context.Context, limit int) ([]string, error) {
	if limit == 0 {
		return nil, fmt.Errorf("pgm: Down limit=0 拒绝执行(旧语义静默等于全量回滚):传显式正数回滚最近 N 个;确认要全量回滚传负数(limit<0),会先记 Error 日志")
	}
	full := limit < 0
	if full {
		slog.Error("pgm: Down full rollback requested (limit<0), rolling back ALL applied versions")
	}
	var rolled []string
	err := m.withRunLock(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		applied, err := appliedOn(ctx, conn)
		if err != nil {
			return err
		}
		_, downs, versions, err := m.scan()
		if err != nil {
			return err
		}
		var appliedVersions []string
		for _, v := range versions {
			if _, ok := appliedAt(applied, v); ok {
				appliedVersions = append(appliedVersions, v)
			}
		}
		n := 0
		for i := len(appliedVersions) - 1; i >= 0; i-- {
			v := appliedVersions[i]
			if !full && n >= limit {
				break
			}
			down, ok := downs[v]
			if !ok {
				return fmt.Errorf("pgm: %s is missing its down file, cannot roll back", v)
			}
			if err := execMigrationOn(ctx, conn, down, false); err != nil {
				return err
			}
			rolled = append(rolled, v)
			n++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rolled, nil
}

func (m *Migrator) Status(ctx context.Context) ([]StatusRow, error) {
	if err := ensureVersionTableOn(ctx, m.pool); err != nil {
		return nil, err
	}
	applied, err := appliedOn(ctx, m.pool)
	if err != nil {
		return nil, err
	}
	_, _, versions, err := m.scan()
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(versions))
	out := make([]StatusRow, 0, len(versions))
	for _, v := range versions {
		known[v] = true
		row := StatusRow{Version: v}
		if at, ok := appliedAt(applied, v); ok {
			row.Applied = true
			row.AppliedAt = &at
		}
		out = append(out, row)
	}
	// Orphans are DB rows no FS version claims — reported with the RAW row
	// value (stem or digits), not normalized: an orphan from another
	// migrator's tree is exactly the cross-FS drift Status exists to surface.
	var orphans []string
	for r := range applied {
		claimed := false
		for _, v := range versions {
			if appliedMatch(r, v) {
				claimed = true
				break
			}
		}
		if !claimed {
			orphans = append(orphans, r)
		}
	}
	sortVersions(orphans)
	for _, v := range orphans {
		at := applied[v]
		out = append(out, StatusRow{Version: v, Applied: true, AppliedAt: &at, Orphan: true})
	}
	return out, nil
}

func (m *Migrator) withRunLock(ctx context.Context, fn func(ctx context.Context, conn *pgxpool.Conn) error) error {
	conn, err := m.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("pgm: acquire conn: %w", err)
	}
	defer conn.Release()

	if err := ensureVersionTableOn(ctx, conn); err != nil {
		return fmt.Errorf("pgm: ensure version table: %w", err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('ploykit_migrations'))`); err != nil {
		return fmt.Errorf("pgm: advisory lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('ploykit_migrations'))`)
	}()
	return fn(ctx, conn)
}

func hasNoTxMarker(data string) bool {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(data), "\uFEFF"))
	if len(s) < len(noTxMarker) {
		return false
	}
	return strings.EqualFold(s[:len(noTxMarker)], noTxMarker)
}

func execMigrationOn(ctx context.Context, conn *pgxpool.Conn, mf migrationFile, isUp bool) error {
	bookkeeping := fmt.Sprintf("INSERT INTO schema_migrations(version) VALUES ('%s');", mf.version)
	if !isUp {
		// Delete the row this FS version matches — the exact stem, or the
		// legacy digits-only row for the same prefix. Deliberately NOT
		// split_part: another migrator's tree may own a different stem with
		// the same digits, and rolling this one back must not erase its
		// bookkeeping (that would re-run the other tree's migration).
		bookkeeping = fmt.Sprintf(
			"DELETE FROM schema_migrations WHERE version = '%s' OR version = '%s';",
			mf.version, legacyDigits(mf.version))
	}

	pgc := conn.Conn().PgConn()

	if hasNoTxMarker(mf.data) {
		if _, err := pgc.Exec(ctx, mf.data).ReadAll(); err != nil {
			return fmt.Errorf("pgm: exec %s: %w", mf.name, err)
		}
		results, err := pgc.Exec(ctx, bookkeeping).ReadAll()
		if err != nil {
			return noTxBookkeepError(mf, err)
		}
		if !isUp && len(results) > 0 && results[len(results)-1].CommandTag.RowsAffected() == 0 {

			return noTxBookkeepError(mf, fmt.Errorf("DELETE 命中 0 行(账面与迁移目录在锁外被改动)"))
		}
		return nil
	}

	body := strings.TrimSpace(mf.data)
	if !strings.HasSuffix(body, ";") {
		body += ";"
	}
	script := fmt.Sprintf("BEGIN;\n%s\n%s\nCOMMIT;", body, bookkeeping)
	if _, err := pgc.Exec(ctx, script).ReadAll(); err != nil {
		_, _ = pgc.Exec(ctx, "ROLLBACK").ReadAll()
		return fmt.Errorf("pgm: exec %s: %w", mf.name, err)
	}
	return nil
}

func noTxBookkeepError(mf migrationFile, err error) error {
	return fmt.Errorf(
		"pgm: no-transaction 迁移 %s 已执行但记账失败: %w\n"+
			"迁移体不在事务内,pgm 无法自动回滚;请人工修复后重试:\n"+
			"  ① 确认迁移体已实际生效 → 手工补账: INSERT INTO schema_migrations(version) VALUES ('%s');\n"+
			"  ② 或手工回滚迁移体的全部变更后,删除半途状态再重跑",
		mf.name, err, mf.version)
}

func Up(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, subdir string) error {
	_, err := New(pool, fsys, subdir).Up(ctx, 0)
	return err
}

// Tables lists every base table visible in the current schema, framework and
// product tables alike, sorted (P1-1, orkome pack rollout): migrations know
// the DDL surface, so test-isolation code (TRUNCATE lists, allowlist guards)
// should derive its table list from here instead of hand-maintaining a
// second inventory that silently rots every time a migration adds a table.
// The pgmigrate bookkeeping table (schema_migrations) is excluded.
func Tables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'
		ORDER BY table_name`)
	if err != nil {
		return nil, fmt.Errorf("pgmigrate: list tables: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("pgmigrate: list tables: %w", err)
		}
		if name == "schema_migrations" {
			continue
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

package pgpart

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultRetentionMonths = 12

	EnsureAhead = 2
)

type Table struct {
	Pool   *pgxpool.Pool
	Parent string

	RetentionMonths int

	// PartitionColumn is the RANGE partition key column used by the DEFAULT
	// partition prune/absorb statements. Empty keeps "created_at", the key of
	// the framework tables (audit_event, analytics_event).
	PartitionColumn string
}

type Round struct {
	Skipped bool
	Created []string
	Dropped []string

	// Absorbed is the number of rows moved out of the DEFAULT partition into
	// month partitions this round (veilgateai issue 4 recovery path): rows
	// that landed in the safety-net default while no worker was running.
	Absorbed int64
}

// querier is the subset of pgx shared by *pgxpool.Pool, *pgxpool.Conn and
// pgx.Tx, so the maintenance statements can run either standalone or inside
// one transaction on the connection that holds the advisory lock.
type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (t *Table) retention() int {
	if t.RetentionMonths <= 0 {
		return DefaultRetentionMonths
	}
	return t.RetentionMonths
}

func (t *Table) partitionColumn() string {
	if t.PartitionColumn != "" {
		return t.PartitionColumn
	}
	return "created_at"
}

func (t *Table) advisoryKey() string {
	return "ploykit_pgpart:" + t.Parent
}

func quoteIdent(name string) string {
	return pgx.Identifier{name}.Sanitize()
}

// defaultName is the safety-net DEFAULT partition's name. 054/055 create it;
// parsePartitionMonth cannot parse it, so DropExpired never touches it.
func (t *Table) defaultName() string {
	return t.Parent + "_default"
}

func MonthStart(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func partitionName(parent string, month time.Time) string {
	return parent + "_" + month.UTC().Format("2006_01")
}

func parsePartitionMonth(parent, relname string) (time.Time, bool) {
	prefix := parent + "_"
	if !strings.HasPrefix(relname, prefix) {
		return time.Time{}, false
	}
	m, err := time.Parse("2006_01", relname[len(prefix):])
	if err != nil {
		return time.Time{}, false
	}
	return m, true
}

func boundLiteral(m time.Time) string {
	return "'" + m.UTC().Format("2006-01-02T15:04:05+00:00") + "'"
}

func (t *Table) Maintain(ctx context.Context, now time.Time) (Round, error) {
	conn, err := t.Pool.Acquire(ctx)
	if err != nil {
		return Round{}, fmt.Errorf("pgpart: acquire conn: %w", err)
	}
	defer conn.Release()

	var locked bool
	if err := conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock(hashtext($1))`, t.advisoryKey()).Scan(&locked); err != nil {
		return Round{}, fmt.Errorf("pgpart: advisory lock: %w", err)
	}
	if !locked {
		return Round{Skipped: true}, nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx),
			`SELECT pg_advisory_unlock(hashtext($1))`, t.advisoryKey())
	}()

	// The session advisory lock above already serializes this connection with
	// other Maintain/EnsureForward rounds; the transaction inside
	// ensureForwardOn only needs its own lock when called through
	// EnsureForward.
	created, absorbed, err := t.ensureForwardOn(ctx, conn, now, false)
	if err != nil {
		return Round{}, err
	}
	dropped, err := t.dropExpiredOn(ctx, conn, now)
	return Round{Created: created, Dropped: dropped, Absorbed: absorbed}, err
}

// EnsureForward is the public single-purpose form of the forward-creation
// half of Maintain (see ensureForwardTx for what "forward" now includes —
// gap backfill and default-partition absorption). Absorbed-row accounting is
// only reported through Maintain's Round.
func (t *Table) EnsureForward(ctx context.Context, now time.Time) ([]string, error) {
	conn, err := t.Pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("pgpart: acquire conn: %w", err)
	}
	defer conn.Release()
	created, _, err := t.ensureForwardOn(ctx, conn, now, true)
	return created, err
}

// ensureForwardOn runs the whole forward-maintenance step in one transaction
// on conn. DETACH, partition creation, absorption and re-ATTACH commit or
// roll back together: the old shape DETACHed the default partition
// immediately on the pool (autocommit), so a failed absorption left the
// safety-net partition permanently detached, and the next round saw no
// missing months and reported success while writes beyond the pre-created
// horizon had nowhere to land.
func (t *Table) ensureForwardOn(ctx context.Context, conn *pgxpool.Conn, now time.Time, takeLock bool) ([]string, int64, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("pgpart: begin: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	if takeLock {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtext($1))`, t.advisoryKey()); err != nil {
			return nil, 0, fmt.Errorf("pgpart: transaction advisory lock: %w", err)
		}
	}
	created, absorbed, err := t.ensureForwardTx(ctx, tx, now)
	if err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, fmt.Errorf("pgpart: commit: %w", err)
	}
	return created, absorbed, nil
}

// ensureForwardTx guarantees a month partition exists for every month from
// the earliest attached partition (clamped to the retention cutoff) through
// now+EnsureAhead. The "from earliest attached" start is the gap backfill:
// when the maintenance worker was down for months, 035/036 left a hole
// between migration-month and now, and merely creating now..now+2 would keep
// that hole forever. When the DEFAULT partition (054/055 safety net) is
// attached and holds rows, it is detached first — PostgreSQL refuses to
// CREATE a partition whose range covers rows sitting in the default — then
// the rows are moved into the freshly created partitions and the default is
// re-attached (rows too far in the future stay in it; rows past the cutoff
// are deleted, matching DropExpired's semantics for that age). A DEFAULT
// table found detached (a crash in an older release, or an operator DETACH)
// is treated the same way so the safety net is restored.
func (t *Table) ensureForwardTx(ctx context.Context, q querier, now time.Time) ([]string, int64, error) {
	months, err := t.attachedMonths(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	cutoff := MonthStart(now).AddDate(0, -(t.retention() - 1), 0)
	start := MonthStart(now)
	if len(months) > 0 && months[0].Before(start) {
		start = months[0]
	}
	if start.Before(cutoff) {
		start = cutoff
	}
	fwdEnd := MonthStart(now).AddDate(0, EnsureAhead+1, 0)

	var missing []time.Time
	for m := start; m.Before(fwdEnd); m = m.AddDate(0, 1, 0) {
		attached, err := t.partitionAttached(ctx, q, partitionName(t.Parent, m))
		if err != nil {
			return nil, 0, err
		}
		if !attached {
			missing = append(missing, m)
		}
	}

	defName := t.defaultName()
	defAttached, err := t.partitionAttached(ctx, q, defName)
	if err != nil {
		return nil, 0, err
	}
	// Recovery: a previous failed absorption (or the pre-transaction code)
	// could leave the relation as a standalone table with the default name.
	orphan := false
	if !defAttached {
		orphan, err = t.relationExists(ctx, q, defName)
		if err != nil {
			return nil, 0, fmt.Errorf("pgpart: probe default relation %s: %w", defName, err)
		}
	}
	if len(missing) == 0 && !orphan {
		return nil, 0, nil
	}

	parentIdent := quoteIdent(t.Parent)
	defIdent := quoteIdent(defName)

	// A default partition holding rows BLOCKS creating any partition whose
	// range covers them ("updated partition constraint for default partition
	// would be violated"). Detach it for the creation+absorption window, then
	// re-attach — this is also the recovery path for rows accumulated while
	// the worker was down.
	detached := orphan
	if defAttached {
		var hasRows bool
		if err := q.QueryRow(ctx,
			fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s LIMIT 1)`, defIdent)).Scan(&hasRows); err != nil {
			return nil, 0, fmt.Errorf("pgpart: probe default partition %s: %w", defName, err)
		}
		if hasRows {
			if _, err := q.Exec(ctx, fmt.Sprintf(
				`ALTER TABLE %s DETACH PARTITION %s`, parentIdent, defIdent)); err != nil {
				return nil, 0, fmt.Errorf("pgpart: detach default %s: %w", defName, err)
			}
			detached = true
		}
	}

	var created []string
	for _, month := range missing {
		end := month.AddDate(0, 1, 0)
		name := partitionName(t.Parent, month)
		if _, err := q.Exec(ctx, fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM (%s) TO (%s)`,
			quoteIdent(name), parentIdent, boundLiteral(month), boundLiteral(end))); err != nil {
			return nil, 0, fmt.Errorf("pgpart: create partition %s: %w", name, err)
		}
		if ok, err := t.partitionAttached(ctx, q, name); err != nil {
			return nil, 0, err
		} else if !ok {
			continue
		}
		created = append(created, name)
	}

	var absorbed int64
	if detached {
		partCol := quoteIdent(t.partitionColumn())
		// Three-step absorption, lossless except past-retention rows:
		//  1. rows below the cutoff are deleted (DropExpired would drop the
		//     partition holding them anyway — same retention semantics);
		//  2. rows inside the covered window [start, fwdEnd) move into the
		//     month partitions just created — bounded on both ends because a
		//     row outside every partition's range has nowhere to land;
		//  3. the default is re-attached holding only rows no partition
		//     covers (future-dated strays migrate as the months roll).
		if _, err := q.Exec(ctx, fmt.Sprintf(
			`DELETE FROM %s WHERE %s < %s`, defIdent, partCol, boundLiteral(cutoff))); err != nil {
			return nil, 0, fmt.Errorf("pgpart: prune default %s below cutoff: %w", defName, err)
		}
		cols, alwaysIdentity, err := t.absorbColumns(ctx, q, t.Parent, defName)
		if err != nil {
			return nil, 0, err
		}
		tag, err := q.Exec(ctx, absorbSQL(defName, t.Parent, cols, alwaysIdentity, t.partitionColumn(), start, fwdEnd))
		if err != nil {
			return nil, 0, fmt.Errorf("pgpart: absorb default %s rows: %w", defName, err)
		}
		absorbed += tag.RowsAffected()
		if _, err := q.Exec(ctx, fmt.Sprintf(
			`ALTER TABLE %s ATTACH PARTITION %s DEFAULT`, parentIdent, defIdent)); err != nil {
			return nil, 0, fmt.Errorf("pgpart: re-attach default %s: %w", defName, err)
		}
	}
	return created, absorbed, nil
}

// absorbColumns lists the parent's insertable columns in ordinal order and
// reports whether any is GENERATED ALWAYS AS IDENTITY. Stored generated
// columns are skipped because PostgreSQL recomputes them on INSERT. Every
// parent column must exist on the detached default table; a mismatch aborts
// the absorption instead of dropping values silently.
func (t *Table) absorbColumns(ctx context.Context, q querier, parent, child string) ([]string, bool, error) {
	rows, err := q.Query(ctx, `
		SELECT a.attname, a.attidentity = 'a'
		FROM pg_attribute a
		WHERE a.attrelid = $1::regclass
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		  AND a.attgenerated = ''
		ORDER BY a.attnum`, parent)
	if err != nil {
		return nil, false, fmt.Errorf("pgpart: read columns of %s: %w", parent, err)
	}
	defer rows.Close()
	var cols []string
	alwaysIdentity := false
	for rows.Next() {
		var name string
		var always bool
		if err := rows.Scan(&name, &always); err != nil {
			return nil, false, err
		}
		cols = append(cols, name)
		if always {
			alwaysIdentity = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(cols) == 0 {
		return nil, false, fmt.Errorf("pgpart: parent %s has no insertable columns", parent)
	}

	childRows, err := q.Query(ctx, `
		SELECT attname FROM pg_attribute
		WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped`, child)
	if err != nil {
		return nil, false, fmt.Errorf("pgpart: read columns of default %s: %w", child, err)
	}
	defer childRows.Close()
	childCols := map[string]bool{}
	for childRows.Next() {
		var name string
		if err := childRows.Scan(&name); err != nil {
			return nil, false, err
		}
		childCols[name] = true
	}
	if err := childRows.Err(); err != nil {
		return nil, false, err
	}
	for _, c := range cols {
		if !childCols[c] {
			return nil, false, fmt.Errorf(
				"pgpart: default partition %s lacks column %q required by %s; refusing to absorb (default kept intact)",
				child, c, parent)
		}
	}
	return cols, alwaysIdentity, nil
}

// absorbSQL builds the row-move statement for the detached DEFAULT table.
// The explicit column list (never SELECT *), quoted identifiers and
// OVERRIDING SYSTEM VALUE for GENERATED ALWAYS AS IDENTITY columns keep the
// move lossless; analytics_event.id previously hit SQLSTATE 428C9 here.
func absorbSQL(defName, parent string, cols []string, alwaysIdentity bool, partCol string, start, fwdEnd time.Time) string {
	colList := joinQuoted(cols)
	// analytics_event.id is GENERATED ALWAYS AS IDENTITY: an INSERT that
	// names it without OVERRIDING SYSTEM VALUE fails with 428C9, which used
	// to abort the old absorption AFTER the default had been detached (in
	// autocommit). The identity value is preserved, not regenerated.
	override := ""
	if alwaysIdentity {
		override = " OVERRIDING SYSTEM VALUE"
	}
	part := quoteIdent(partCol)
	return fmt.Sprintf(
		`WITH del AS (DELETE FROM %s WHERE %s >= %s AND %s < %s RETURNING %s)
		 INSERT INTO %s (%s)%s SELECT %s FROM del`,
		quoteIdent(defName), part, boundLiteral(start), part, boundLiteral(fwdEnd), colList,
		quoteIdent(parent), colList, override, colList)
}

func joinQuoted(cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = quoteIdent(c)
	}
	return strings.Join(out, ", ")
}

// attachedMonths lists the month partitions currently attached, in order.
// The DEFAULT partition is not a month partition and is excluded.
func (t *Table) attachedMonths(ctx context.Context, q querier) ([]time.Time, error) {
	rows, err := q.Query(ctx, `
		SELECT c.relname FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = $1::regclass
		ORDER BY c.relname`, t.Parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var months []time.Time
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if m, ok := parsePartitionMonth(t.Parent, n); ok {
			months = append(months, m)
		}
	}
	return months, rows.Err()
}

func (t *Table) partitionAttached(ctx context.Context, q querier, name string) (bool, error) {
	var yes bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
			WHERE i.inhparent = $1::regclass AND c.relname = $2)`,
		t.Parent, name).Scan(&yes)
	return yes, err
}

func (t *Table) relationExists(ctx context.Context, q querier, name string) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists)
	return exists, err
}

func (t *Table) DropExpired(ctx context.Context, now time.Time) ([]string, error) {
	return t.dropExpiredOn(ctx, t.Pool, now)
}

func (t *Table) dropExpiredOn(ctx context.Context, q querier, now time.Time) ([]string, error) {
	cutoff := MonthStart(now).AddDate(0, -(t.retention() - 1), 0)

	rows, err := q.Query(ctx, `
		SELECT c.relname FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = $1::regclass
		ORDER BY c.relname`, t.Parent)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var dropped []string
	for _, name := range names {
		month, ok := parsePartitionMonth(t.Parent, name)
		if !ok {
			continue
		}
		if month.AddDate(0, 1, 0).After(cutoff) {
			continue
		}
		if _, err := q.Exec(ctx, fmt.Sprintf(
			`ALTER TABLE %s DETACH PARTITION %s CONCURRENTLY`, quoteIdent(t.Parent), quoteIdent(name))); err != nil {
			return dropped, fmt.Errorf("pgpart: detach %s: %w", name, err)
		}
		if _, err := q.Exec(ctx, fmt.Sprintf(`DROP TABLE %s`, quoteIdent(name))); err != nil {
			return dropped, fmt.Errorf("pgpart: drop detached %s: %w", name, err)
		}
		dropped = append(dropped, name)
	}
	return dropped, nil
}

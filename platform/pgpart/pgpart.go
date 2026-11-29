package pgpart

import (
	"context"
	"fmt"
	"strings"
	"time"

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

func (t *Table) retention() int {
	if t.RetentionMonths <= 0 {
		return DefaultRetentionMonths
	}
	return t.RetentionMonths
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
		`SELECT pg_try_advisory_lock(hashtext($1))`, "ploykit_pgpart:"+t.Parent).Scan(&locked); err != nil {
		return Round{}, fmt.Errorf("pgpart: advisory lock: %w", err)
	}
	if !locked {
		return Round{Skipped: true}, nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx),
			`SELECT pg_advisory_unlock(hashtext($1))`, "ploykit_pgpart:"+t.Parent)
	}()

	created, absorbed, err := t.ensureForward(ctx, now)
	if err != nil {
		return Round{Created: created, Absorbed: absorbed}, err
	}
	dropped, err := t.DropExpired(ctx, now)
	return Round{Created: created, Dropped: dropped, Absorbed: absorbed}, err
}

// EnsureForward is the public single-purpose form of the forward-creation
// half of Maintain (see ensureForward for what "forward" now includes —
// gap backfill and default-partition absorption). Absorbed-row accounting is
// only reported through Maintain's Round.
func (t *Table) EnsureForward(ctx context.Context, now time.Time) ([]string, error) {
	created, _, err := t.ensureForward(ctx, now)
	return created, err
}

// ensureForward guarantees a month partition exists for every month from the
// earliest attached partition (clamped to the retention cutoff) through
// now+EnsureAhead. The "from earliest attached" start is the gap backfill:
// when the maintenance worker was down for months, 035/036 left a hole
// between migration-month and now, and merely creating now..now+2 would keep
// that hole forever. When the DEFAULT partition (054/055 safety net) is
// attached and holds rows, it is detached first — PostgreSQL refuses to
// CREATE a partition whose range covers rows sitting in the default — then
// the rows are moved into the freshly created partitions and the default is
// re-attached (rows too far in the future stay in it; rows past the cutoff
// are deleted, matching DropExpired's semantics for that age).
func (t *Table) ensureForward(ctx context.Context, now time.Time) ([]string, int64, error) {
	months, err := t.attachedMonths(ctx)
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
		attached, err := t.partitionAttached(ctx, partitionName(t.Parent, m))
		if err != nil {
			return nil, 0, err
		}
		if !attached {
			missing = append(missing, m)
		}
	}
	if len(missing) == 0 {
		return nil, 0, nil
	}

	var absorbed int64
	defName := t.defaultName()
	defAttached, err := t.partitionAttached(ctx, defName)
	if err != nil {
		return nil, 0, err
	}
	// A default partition holding rows BLOCKS creating any partition whose
	// range covers them ("updated partition constraint for default partition
	// would be violated"). Detach it for the creation+absorption window, then
	// re-attach — this is also the recovery path for rows accumulated while
	// the worker was down.
	detached := false
	if defAttached {
		var hasRows bool
		if err := t.Pool.QueryRow(ctx,
			fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s LIMIT 1)`, defName)).Scan(&hasRows); err != nil {
			return nil, 0, fmt.Errorf("pgpart: probe default partition %s: %w", defName, err)
		}
		if hasRows {
			if _, err := t.Pool.Exec(ctx, fmt.Sprintf(
				`ALTER TABLE %s DETACH PARTITION %s`, t.Parent, defName)); err != nil {
				return nil, 0, fmt.Errorf("pgpart: detach default %s: %w", defName, err)
			}
			detached = true
		}
	}

	var created []string
	for _, month := range missing {
		end := month.AddDate(0, 1, 0)
		name := partitionName(t.Parent, month)
		if _, err := t.Pool.Exec(ctx, fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM (%s) TO (%s)`,
			name, t.Parent, boundLiteral(month), boundLiteral(end))); err != nil {
			return created, absorbed, fmt.Errorf("pgpart: create partition %s: %w", name, err)
		}
		if ok, err := t.partitionAttached(ctx, name); err != nil {
			return created, absorbed, err
		} else if !ok {
			continue
		}
		created = append(created, name)
	}

	if detached {
		// Three-step absorption, lossless except past-retention rows:
		//  1. rows below the cutoff are deleted (DropExpired would drop the
		//     partition holding them anyway — same retention semantics);
		//  2. rows inside the covered window [start, fwdEnd) move into the
		//     month partitions just created — bounded on both ends because a
		//     row outside every partition's range has nowhere to land;
		//  3. the default is re-attached holding only rows no partition
		//     covers (future-dated strays migrate as the months roll).
		if _, err := t.Pool.Exec(ctx, fmt.Sprintf(
			`DELETE FROM %s WHERE created_at < %s`, defName, boundLiteral(cutoff))); err != nil {
			return created, absorbed, fmt.Errorf("pgpart: prune default %s below cutoff: %w", defName, err)
		}
		tag, err := t.Pool.Exec(ctx, fmt.Sprintf(
			`WITH del AS (DELETE FROM %s WHERE created_at >= %s AND created_at < %s RETURNING *)
			 INSERT INTO %s SELECT * FROM del`,
			defName, boundLiteral(start), boundLiteral(fwdEnd), t.Parent))
		if err != nil {
			return created, absorbed, fmt.Errorf("pgpart: absorb default %s rows: %w", defName, err)
		}
		absorbed += tag.RowsAffected()
		if _, err := t.Pool.Exec(ctx, fmt.Sprintf(
			`ALTER TABLE %s ATTACH PARTITION %s DEFAULT`, t.Parent, defName)); err != nil {
			return created, absorbed, fmt.Errorf("pgpart: re-attach default %s: %w", defName, err)
		}
	}
	return created, absorbed, nil
}

// attachedMonths lists the month partitions currently attached, in order.
// The DEFAULT partition is not a month partition and is excluded.
func (t *Table) attachedMonths(ctx context.Context) ([]time.Time, error) {
	rows, err := t.Pool.Query(ctx, `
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

func (t *Table) partitionAttached(ctx context.Context, name string) (bool, error) {
	var yes bool
	err := t.Pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
			WHERE i.inhparent = $1::regclass AND c.relname = $2)`,
		t.Parent, name).Scan(&yes)
	return yes, err
}

func (t *Table) DropExpired(ctx context.Context, now time.Time) ([]string, error) {
	cutoff := MonthStart(now).AddDate(0, -(t.retention() - 1), 0)

	rows, err := t.Pool.Query(ctx, `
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
		if _, err := t.Pool.Exec(ctx, fmt.Sprintf(
			`ALTER TABLE %s DETACH PARTITION %s CONCURRENTLY`, t.Parent, name)); err != nil {
			return dropped, fmt.Errorf("pgpart: detach %s: %w", name, err)
		}
		if _, err := t.Pool.Exec(ctx, fmt.Sprintf(`DROP TABLE %s`, name)); err != nil {
			return dropped, fmt.Errorf("pgpart: drop detached %s: %w", name, err)
		}
		dropped = append(dropped, name)
	}
	return dropped, nil
}

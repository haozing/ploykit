package audit

import (
	"context"
	"encoding/csv"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/webx"
)

// DefaultRecordTimeout bounds Record's detached write so a stuck database
// cannot hold the caller's goroutine indefinitely.
const DefaultRecordTimeout = 5 * time.Second

// Recorder writes and queries audit_event. Create it with NewRecorder and
// share it across the process; Record/RecordTx are safe for concurrent use.
type Recorder struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	timeout time.Duration
	// writer defaults to pool; tests may inject a blocking execer to assert
	// the bounded-write contract without a database.
	writer execer
}

// NewRecorder builds the audit writer. PARTITION PREREQUISITE (veilgateai
// issue 4): audit_event is partitioned by month and the write path never
// creates partitions. Start audit/adapters/workers.RetentionWorker, or call
// audit.EnsurePartitions at boot, or rely on the 054 DEFAULT partition to
// catch rows when maintenance is down. RecordTx returns the write error so the
// caller can roll back its transaction (pass a pgx.Tx, not the pool); whether
// the business write and the audit row live or die together is decided by the
// caller. The worker lives in a separate import path
// (audit/adapters/workers); if nothing imports it, `go mod tidy` drops it —
// one more reason to prefer the explicit boot call.
func NewRecorder(pool *pgxpool.Pool, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.Default()
	}
	r := &Recorder{pool: pool, log: log, timeout: DefaultRecordTimeout}
	r.writer = pool
	return r
}

// SetWriteTimeout overrides the bound Record applies to its detached write.
// Values <= 0 restore DefaultRecordTimeout. Configure it at boot before the
// recorder is shared; do not call it concurrently with Record.
func (r *Recorder) SetWriteTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultRecordTimeout
	}
	r.timeout = d
}

// execer abstracts the shared write surface of pool and tx so Record /
// RecordTx keep one SQL source of truth.
type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// RecordTx writes the audit entry inside the caller's transaction: it returns
// the write error so the caller can decide whether to roll back (pass a
// pgx.Tx, not the pool). It does not swallow errors, does not detach from the
// caller's ctx and applies no timeout of its own — the caller's transaction
// or request deadline governs. Product gates that need "business write and
// audit live or die together" should use this instead of hand-writing INSERT
// SQL (which silently decouples from schema evolution).
func (r *Recorder) RecordTx(ctx context.Context, tx execer, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error {
	_, err := r.record(ctx, tx, workspaceID, p, action, resourceType, resourceID, meta)
	return err
}

// Record writes the audit entry synchronously on the caller's goroutine,
// best-effort: failures are logged and swallowed. It is NOT fire-and-forget —
// the call blocks until the INSERT completes or the write timeout fires. The
// write is detached from the caller's cancellation/deadline (so a client
// disconnect cannot drop an audit row for work that already happened) but is
// bounded by its own timeout (DefaultRecordTimeout unless SetWriteTimeout
// overrides it), so a stuck database cannot hold the request goroutine
// indefinitely. Callers that need the audit row to commit or roll back
// atomically with business state should use RecordTx instead.
func (r *Recorder) Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = DefaultRecordTimeout
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	writer := r.writer
	if writer == nil {
		writer = r.pool
	}
	if _, err := r.record(wctx, writer, workspaceID, p, action, resourceType, resourceID, meta); err != nil {
		r.log.Error("audit write failed", "action", action, "err", err)
	}
}

func (r *Recorder) record(ctx context.Context, q execer, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) (pgconn.CommandTag, error) {
	actorType, actorID := "system", ""
	snapshot := map[string]any{}
	if p != nil {
		switch p.Source {
		case webx.SourcePAT:
			actorType = "pat"
		case webx.SourceSession:
			actorType = "user"
		}
		actorID = p.UserID
		snapshot = map[string]any{"email": p.Email}
		// A Principal with no Source is the documented shape for
		// machine-initiated calls (pg.ServiceIdentity): it already records
		// as actor_type "system"; mark the snapshot so the audit view does
		// not present a derived service UUID as a person (veilgateai issue 2).
		if p.Source == "" {
			snapshot["kind"] = "service"
		}
		if p.WorkspaceID != "" {
			snapshot["role"] = p.Role
			snapshot["workspace_id"] = p.WorkspaceID
		}
	}
	var wsID any
	if workspaceID != nil {
		wsID = *workspaceID
	}
	cleanSnapshot, ok := sanitizeValue(snapshot, false, 0).(map[string]any)
	if !ok {
		cleanSnapshot = snapshot
	}
	metaVal, err := prepareMeta(meta)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return q.Exec(ctx, `INSERT INTO audit_event
		(workspace_id, actor_type, actor_id, actor_snapshot, action, resource_type, resource_id, request_id, metadata)
		VALUES ($1, $2, $3, COALESCE($4, '{}'::jsonb), $5, $6, $7, $8, COALESCE($9, '{}'::jsonb))`,
		wsID, actorType, strOrNil(sanitizeText(actorID)), cleanSnapshot,
		sanitizeText(action), sanitizeText(resourceType), strOrNil(sanitizeText(resourceID)),
		r.requestID(ctx), metaVal)
}

func (r *Recorder) requestID(ctx context.Context) any {
	if v, ok := ctx.Value(requestIDKey{}).(string); ok && v != "" {
		if clean := sanitizeText(v); clean != "" {
			return clean
		}
		return nil
	}
	if v := webx.RequestIDFromCtx(ctx); v != "" {
		if clean := sanitizeText(v); clean != "" {
			return clean
		}
	}
	return nil
}

type requestIDKey struct{}

// WithRequestID attaches an explicit request ID to ctx, overriding the one
// installed by webx.RequestIDMiddleware. Record/RecordTx fall back to
// webx.RequestIDFromCtx when no explicit override is present.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func strOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// List is the legacy list API. It delegates to Query so the item shape
// (JSON-friendly UUID strings, workspace_id, request_id) and pagination
// semantics stay identical.
//
// Deprecated: use Query with ListQuery{WorkspaceID: workspaceID}.
func (r *Recorder) List(ctx context.Context, workspaceID string, limit int) ([]map[string]any, error) {
	items, _, err := r.Query(ctx, ListQuery{WorkspaceID: workspaceID, Limit: limit})
	return items, err
}

// ListQuery is the filter and pagination input for Query, CountFiltered and
// the CSV export methods. Empty string / nil fields are ignored; To is an
// exclusive upper bound.
type ListQuery struct {
	WorkspaceID   string
	ActorID       string
	Action        string
	ResourceType  string
	RequestID     string
	From, To      *time.Time
	Limit, Offset int
}

const (
	colWorkspaceID  = "workspace_id"
	colActorID      = "actor_id"
	colAction       = "action"
	colResourceType = "resource_type"
	colCreatedAt    = "created_at"
)

func (q ListQuery) whereClause() (string, []any) {
	var conds []string
	var args []any
	add := func(col, op string, v any) {
		args = append(args, v)
		conds = append(conds, col+" "+op+" $"+strconv.Itoa(len(args)))
	}
	if q.WorkspaceID != "" {
		add(colWorkspaceID, "=", q.WorkspaceID)
	}
	if q.ActorID != "" {
		add(colActorID, "=", q.ActorID)
	}
	if q.Action != "" {
		add(colAction, "=", q.Action)
	}
	if q.ResourceType != "" {
		add(colResourceType, "=", q.ResourceType)
	}
	if q.RequestID != "" {
		add("request_id", "=", q.RequestID)
	}
	if q.From != nil {
		add(colCreatedAt, ">=", *q.From)
	}
	if q.To != nil {
		add(colCreatedAt, "<", *q.To)
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// WhereClause returns the SQL WHERE fragment and bind arguments for q. It is
// exported so the admin domain can reuse the same filter semantics instead of
// maintaining a drifting copy.
func (q ListQuery) WhereClause() (string, []any) {
	return q.whereClause()
}

type page struct{ limit, offset int }

func normalizePage(limit, offset, def, max int) page {
	if limit <= 0 {
		limit = def
	}
	if limit > max {
		limit = max
	}
	if offset < 0 {
		offset = 0
	}
	return page{limit, offset}
}

func pageArgs(args []any, pg page) ([]any, string, string) {
	all := append(append([]any{}, args...), pg.limit, pg.offset)
	return all,
		"$" + strconv.Itoa(len(all)-1),
		"$" + strconv.Itoa(len(all))
}

func (r *Recorder) Query(ctx context.Context, q ListQuery) ([]map[string]any, int, error) {
	pg := normalizePage(q.Limit, q.Offset, 100, 500)
	where, args := q.whereClause()

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM audit_event`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	all, limitPh, offsetPh := pageArgs(args, pg)
	rows, err := r.pool.Query(ctx, `SELECT id::text, COALESCE(workspace_id::text,''), actor_type, NULLIF(actor_id, ''), actor_snapshot, action,
		resource_type, resource_id, request_id, metadata, created_at
		FROM audit_event`+where+` ORDER BY created_at DESC, id DESC LIMIT `+limitPh+` OFFSET `+offsetPh, all...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, wsID, actorType, action, rtype string
		var actorID, resourceID, requestID any
		var createdAt any
		var snapshot, metadata map[string]any
		if err := rows.Scan(&id, &wsID, &actorType, &actorID, &snapshot, &action, &rtype, &resourceID, &requestID, &metadata, &createdAt); err != nil {
			return nil, 0, err
		}
		out = append(out, map[string]any{
			"id": id, "workspace_id": wsID, "actor_type": actorType, "actor_id": actorID,
			"actor_snapshot": snapshot, "action": action, "resource_type": rtype,
			"resource_id": resourceID, "request_id": requestID, "metadata": metadata, "created_at": createdAt,
		})
	}
	return out, total, rows.Err()
}

var csvColumns = []string{
	"created_at", "actor_type", "actor_id", "actor_email", "action",
	"resource_type", "resource_id", "request_id", "metadata",
}

// CSVColumns returns a copy of the CSV export header columns.
func CSVColumns() []string {
	out := make([]string, len(csvColumns))
	copy(out, csvColumns)
	return out
}

// CSVCell prefixes a leading quote to values that spreadsheets could treat as
// formulas: the OWASP set (=, +, -, @, tab, CR, LF) plus a leading UTF-8 BOM.
func CSVCell(s string) string {
	if s == "" {
		return s
	}
	if strings.HasPrefix(s, "\uFEFF") {
		return "'" + s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + s
	}
	return s
}

// CountFiltered returns how many audit events match q (no pagination) — the
// export endpoint exposes it so consumers can detect the 5000-row cap
// truncating their export instead of silently receiving fewer rows.
func (r *Recorder) CountFiltered(ctx context.Context, q ListQuery) (int, error) {
	where, args := q.whereClause()
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM audit_event`+where, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// ExportMaxRows is the export cap; exports beyond it truncate (surfaced by the
// endpoint via X-Truncated, not silently).
const ExportMaxRows = 5000

// ExportCSV writes up to ExportMaxRows matching rows as CSV and returns the
// number written. It is the compatibility form of ExportCSVStatus; callers
// that need to know whether the server cap cut the export should use
// ExportCSVStatus.
func (r *Recorder) ExportCSV(ctx context.Context, q ListQuery, w io.Writer) (int, error) {
	n, _, err := r.ExportCSVStatus(ctx, q, w)
	return n, err
}

// ExportCSVStatus writes matching rows as CSV and reports whether the server
// cap cut the result. Truncation is detected in the same query (one extra row
// is probed past the cap), so it reflects the exact export snapshot instead of
// comparing against a separate count(*) query. An explicit limit smaller than
// ExportMaxRows is caller-chosen pagination and is never reported as
// truncation.
func (r *Recorder) ExportCSVStatus(ctx context.Context, q ListQuery, w io.Writer) (int, bool, error) {
	pg := normalizePage(q.Limit, q.Offset, ExportMaxRows, ExportMaxRows)
	probeExtra := q.Limit <= 0 || q.Limit >= ExportMaxRows
	fetchLimit := pg.limit
	if probeExtra {
		fetchLimit++
	}
	where, args := q.whereClause()
	all := append(append([]any{}, args...), fetchLimit, pg.offset)
	limitPh := "$" + strconv.Itoa(len(all)-1)
	offsetPh := "$" + strconv.Itoa(len(all))

	rows, err := r.pool.Query(ctx, `SELECT created_at, actor_type, COALESCE(actor_id, ''),
		COALESCE(actor_snapshot->>'email', ''), action, resource_type,
		COALESCE(resource_id, ''), COALESCE(request_id, ''), metadata::text
		FROM audit_event`+where+` ORDER BY created_at DESC, id DESC LIMIT `+limitPh+` OFFSET `+offsetPh, all...)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()

	n := 0
	truncated := false
	cw := csv.NewWriter(w)
	if err := cw.Write(csvColumns); err != nil {
		return n, truncated, err
	}
	for rows.Next() {
		if n >= pg.limit {
			truncated = true
			break
		}
		var createdAt time.Time
		var actorType, actorID, actorEmail, action, rtype, resourceID, requestID, metadata string
		if err := rows.Scan(&createdAt, &actorType, &actorID, &actorEmail,
			&action, &rtype, &resourceID, &requestID, &metadata); err != nil {
			return n, truncated, err
		}
		if err := cw.Write([]string{
			createdAt.UTC().Format(time.RFC3339Nano), CSVCell(actorType), CSVCell(actorID), CSVCell(actorEmail),
			CSVCell(action), CSVCell(rtype), CSVCell(resourceID), CSVCell(requestID), CSVCell(metadata),
		}); err != nil {
			return n, truncated, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, truncated, err
	}
	cw.Flush()
	return n, truncated, cw.Error()
}

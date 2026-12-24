package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
)

type Task struct {
	ID        string     `json:"id"`
	Number    int64      `json:"number"`
	Title     string     `json:"title"`
	Done      bool       `json:"done"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

type QuotaPort interface {
	Consume(ctx context.Context, workspaceID, key string, n int64, now time.Time) error

	Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error
}

const quotaKeyTasksMonthly = "tasks_monthly"

func taskQuotaIdemKey(taskID string) string { return "task_create:" + taskID }

type combinedQuotaReleaser interface {
	ReleaseCombinedConsume(ctx context.Context, req quota.CombinedReleaseRequest) (quota.CombinedReleaseResult, error)
}

// releaseTaskQuota reverses the combined plan+wallet charge taken when taskID
// was created. QuotaReleaser keeps its legacy compatibility seam: a legacy
// fake that only implements QuotaPort still receives Release(1); the real
// quota.Service implements ReleaseCombinedConsume and releases the plan share
// plus wallet allocations back to their original lots.
func (d Deps) releaseTaskQuota(ctx context.Context, workspaceID, taskID string, createdAt, now time.Time) error {
	if d.QuotaReleaser != nil {
		if q, ok := d.QuotaReleaser.(combinedQuotaReleaser); ok {
			return releaseCombinedTaskQuota(ctx, q, workspaceID, taskID, createdAt, now)
		}
		return d.QuotaReleaser.Release(ctx, workspaceID, quotaKeyTasksMonthly, 1, now)
	}
	if d.Quota != nil {
		return releaseCombinedTaskQuota(ctx, d.Quota, workspaceID, taskID, createdAt, now)
	}
	return nil
}

// releaseCombinedTaskQuota reverses the create-time admission. Tasks created
// through the combined plan+wallet path carry a `task_create:<id>` op and are
// released against their original period/lots. A legacy task with no op only
// receives the plan-counter fallback when it was created in the SAME monthly
// period: ReleaseCombinedConsume's fallback debits Period(now), so passing a
// fallback for an older task would refund someone else's current-month usage.
func releaseCombinedTaskQuota(ctx context.Context, q combinedQuotaReleaser, workspaceID, taskID string, createdAt, now time.Time) error {
	fallback := int64(0)
	period := ""
	if !createdAt.IsZero() {
		period = quota.Period(createdAt)
		if period == quota.Period(now) {
			fallback = 1
		}
	}
	_, err := q.ReleaseCombinedConsume(ctx, quota.CombinedReleaseRequest{
		WorkspaceID:        workspaceID,
		Key:                quotaKeyTasksMonthly,
		IdemKey:            taskQuotaIdemKey(taskID),
		FallbackPlanAmount: fallback,
		Period:             period,
		Now:                now,
	})
	return err
}

type EventPublisher func(event string, payload any)

type Deps struct {
	Pool      *pgxpool.Pool
	Quota     *quota.Service
	Analytics *app.TrackService
	Authz     *authz.Authorizer

	Webhooks *webhooksapp.WebhookService

	QuotaReleaser QuotaPort

	Publish EventPublisher

	Emitter *events.Emitter

	// afterCharge is a test seam invoked inside the create transaction right
	// after combined plan+wallet admission and before the task INSERT. A
	// non-nil error rolls the whole transaction back (crash/fault injection).
	afterCharge func(ctx context.Context, tx pgx.Tx) error
}

func Mount(mux webx.Router, d Deps, wsMW func(http.Handler) http.Handler) {
	require := authz.Require(d.Authz, "tasks:read")
	write := authz.Require(d.Authz, "tasks:write")
	done := authz.RequireOwn(d.Authz, "tasks:write", d.taskOwner)
	mux.Handle("GET /api/tasks", wsMW(require(webx.P(d.list))))
	mux.Handle("POST /api/tasks", wsMW(write(webx.P(d.create))))
	mux.Handle("GET /api/tasks/{taskId}", wsMW(require(webx.P(d.get))))
	mux.Handle("POST /api/tasks/{taskId}/done", wsMW(done(webx.P(d.done))))
	mux.Handle("PATCH /api/tasks/{taskId}", wsMW(write(webx.P(d.update))))
	mux.Handle("DELETE /api/tasks/{taskId}", wsMW(write(webx.P(d.delete))))
	mux.Handle("GET /api/task-stats", wsMW(require(webx.P(d.stats))))
}

func (d Deps) stats(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	n, err := d.Analytics.CountByTypeInWorkspace(r.Context(), p.WorkspaceID, "task_created", time.Now().Add(-24*time.Hour))
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]int{"task_created_24h": n})
}

const (
	opCreate   = "create"
	opComplete = "complete"
)

const (
	KindTaskCreated   = "task.created"
	KindTaskCompleted = "task.completed"
	wsEventCompleted  = KindTaskCompleted
	wsEventDeleted    = "task.deleted"
)

const idemIndexName = "task_ws_idem_key"

type taskEvent struct {
	Type    string
	Payload map[string]any
}

func taskEventFor(op string, t Task) (taskEvent, bool) {
	payload := map[string]any{
		"task_id": t.ID,
		"number":  t.Number,
		"title":   t.Title,
	}
	switch op {
	case opCreate:
		return taskEvent{Type: KindTaskCreated, Payload: payload}, true
	case opComplete:
		return taskEvent{Type: KindTaskCompleted, Payload: payload}, true
	default:
		return taskEvent{}, false
	}
}

// webhookBridge turns task domain events into webhook deliveries. It runs in
// the events worker (River), so a failed Emit is retried and the outbound
// event ID is the bus event's stable idempotency key — receivers can dedupe
// replays and a crash cannot silently drop the delivery.
func webhookBridge(whk *webhooksapp.WebhookService) events.Handler {
	return func(ctx context.Context, ev events.Event) error {
		if whk == nil {
			return nil
		}
		var p struct {
			Task Task `json:"task"`
		}
		if len(ev.Payload) > 0 {
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				slog.Warn("task webhook bridge: bad payload", "kind", ev.Kind,
					"workspace_id", ev.WorkspaceID, "err", err)
				return nil
			}
		}
		op := ""
		switch ev.Kind {
		case KindTaskCreated:
			op = opCreate
		case KindTaskCompleted:
			op = opComplete
		default:
			return nil
		}
		out, ok := taskEventFor(op, p.Task)
		if !ok {
			return nil
		}
		if _, err := whk.Emit(ctx, ev.WorkspaceID.String(), webhooksapp.OutboundEvent{
			ID:      ev.IDempotencyKey,
			Type:    out.Type,
			Payload: out.Payload,
		}); err != nil {
			return err
		}
		return nil
	}
}

// emitCompletedEvent records the completion event in the same transaction as
// the done transition (River retries the webhook bridge on failure). The idem
// key is stable per task+transition so a replay cannot fan out a second
// delivery.
func (d Deps) emitCompletedEvent(ctx context.Context, tx pgx.Tx, workspaceID, actorID string, t Task) error {
	if d.Emitter == nil {
		return nil
	}
	wsID, err := uuid.Parse(workspaceID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"workspace_id": workspaceID, "actor_id": actorID, "task": t,
	})
	if err != nil {
		return err
	}
	return d.Emitter.Emit(ctx, tx, events.Event{
		Kind:           KindTaskCompleted,
		WorkspaceID:    wsID,
		Payload:        payload,
		IDempotencyKey: "task:" + t.ID + ":completed",
	})
}

func (d Deps) publishWs(event string, t Task, workspaceID string) {
	if d.Publish == nil {
		return
	}
	d.Publish(event, map[string]any{"workspace_id": workspaceID, "task": t})
}

func validateTitle(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(t)
	return t, n >= 1 && n <= 200
}

// identityFor converts the principal's string ids into the tenant-channel
// identity. task/workspace ids are uuids end to end; a parse failure means the
// request never went through workspace middleware and every task query would
// match nothing anyway — callers turn it into the same 500/404 they would have
// gotten from a malformed uuid hitting a uuid column.
func identityFor(ws, user string) (pg.Identity, error) {
	wsID, err := uuid.Parse(ws)
	if err != nil {
		return pg.Identity{}, err
	}
	userID, err := uuid.Parse(user)
	if err != nil {
		return pg.Identity{}, err
	}
	return pg.Identity{WorkspaceID: wsID, UserID: userID}, nil
}

// taskIDFromPath parses the {taskId} path parameter as a UUID. A malformed id
// is treated as "not found" before any SQL runs, so it can never reach a uuid
// column and surface as a 500 (PG 22P02) or diverge by endpoint.
func taskIDFromPath(r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.PathValue("taskId"))
	if raw == "" {
		return "", false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", false
	}
	return id.String(), true
}

func (d Deps) taskOwner(r *http.Request, p *webx.Principal) bool {
	taskID, ok := taskIDFromPath(r)
	if !ok || d.Pool == nil {
		return false
	}
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		return false
	}
	var owner string
	err = pg.TenantScan(
		r.Context(),
		d.Pool, id,
		`SELECT created_by FROM task WHERE id = $1 AND workspace_id = $2 AND removed_at IS NULL`,
		[]any{taskID, p.WorkspaceID},
		&owner,
	)
	return err == nil && owner == p.UserID
}

func taskIdemFingerprint(workspaceID, userID, title string) string {
	payload, _ := json.Marshal(struct {
		WorkspaceID string `json:"workspace_id"`
		UserID      string `json:"user_id"`
		Title       string `json:"title"`
	}{WorkspaceID: workspaceID, UserID: userID, Title: title})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

type taskIdemRecord struct {
	Task        Task
	Fingerprint string
	CreatedBy   string
}

// validateTaskIdemReplay binds a client Idempotency-Key to the original
// create request. New rows carry the stored fingerprint; legacy rows (empty
// fingerprint) fall back to comparing the persisted creator + title.
func validateTaskIdemReplay(rec taskIdemRecord, workspaceID, userID, title string) error {
	want := taskIdemFingerprint(workspaceID, userID, title)
	if rec.Fingerprint != "" {
		if rec.Fingerprint != want {
			return webx.NewConflict("idempotency key was already used with a different request payload")
		}
		return nil
	}
	if rec.CreatedBy != userID || rec.Task.Title != title {
		return webx.NewConflict("idempotency key was already used with a different request payload")
	}
	return nil
}

func scanTaskIdem(row pgx.Row) (taskIdemRecord, error) {
	var rec taskIdemRecord
	err := row.Scan(&rec.Task.ID, &rec.Task.Number, &rec.Task.Title, &rec.Task.Done,
		&rec.Task.CreatedAt, &rec.Task.UpdatedAt, &rec.Fingerprint, &rec.CreatedBy)
	return rec, err
}

func (d Deps) findByIdemKey(ctx context.Context, id pg.Identity, key string) (taskIdemRecord, bool, error) {
	var rec taskIdemRecord
	err := pg.TenantScan(ctx, d.Pool, id, `
		SELECT id, number, title, done, created_at, updated_at, idempotency_fingerprint, COALESCE(created_by::text,'')
		FROM task WHERE workspace_id = $1 AND idempotency_key = $2 AND removed_at IS NULL`,
		[]any{id.WorkspaceID, key},
		&rec.Task.ID, &rec.Task.Number, &rec.Task.Title, &rec.Task.Done,
		&rec.Task.CreatedAt, &rec.Task.UpdatedAt, &rec.Fingerprint, &rec.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return taskIdemRecord{}, false, nil
	}
	if err != nil {
		return taskIdemRecord{}, false, err
	}
	return rec, true, nil
}

func findByIdemKeyTx(ctx context.Context, tx pgx.Tx, workspaceID, key string) (taskIdemRecord, bool, error) {
	rec, err := scanTaskIdem(tx.QueryRow(ctx, `
		SELECT id, number, title, done, created_at, updated_at, idempotency_fingerprint, COALESCE(created_by::text,'')
		FROM task WHERE workspace_id = $1 AND idempotency_key = $2 AND removed_at IS NULL`,
		workspaceID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return taskIdemRecord{}, false, nil
	}
	if err != nil {
		return taskIdemRecord{}, false, err
	}
	return rec, true, nil
}

func (d Deps) create(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		Title string `json:"title"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	title, ok := validateTitle(req.Title)
	if !ok {
		webx.ErrValidation(w, "title must be 1-200 characters after trim")
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	id, ierr := identityFor(p.WorkspaceID, p.UserID)
	if ierr != nil {
		webx.ErrInternal(w)
		return
	}
	fingerprint := taskIdemFingerprint(p.WorkspaceID, p.UserID, title)

	// Fast replay path: same key + same request returns the existing task
	// without touching the quota transaction; a different payload is 409.
	if idemKey != "" {
		rec, found, err := d.findByIdemKey(r.Context(), id, idemKey)
		if err != nil {
			webx.ErrInternal(w)
			return
		}
		if found {
			if cerr := validateTaskIdemReplay(rec, p.WorkspaceID, p.UserID, title); cerr != nil {
				webx.WriteErr(w, cerr)
				return
			}
			webx.WriteJSON(w, http.StatusOK, rec.Task)
			return
		}
	}

	if d.Quota == nil || d.Pool == nil {
		webx.ErrInternal(w)
		return
	}
	taskID := uuid.NewString()
	now := time.Now().UTC()

	var (
		t              Task
		replayExisting bool
	)
	// ONE transaction: task-number serialization, idempotency resolution,
	// combined plan+wallet admission, task INSERT and transactional event
	// commit or roll back together. A crash or any error after the charge
	// rolls the quota back with the transaction — there is no best-effort
	// release on the create path.
	err := pg.WithTenant(r.Context(), d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "task_number:"+p.WorkspaceID); err != nil {
			return err
		}
		if idemKey != "" {
			rec, found, err := findByIdemKeyTx(ctx, tx, p.WorkspaceID, idemKey)
			if err != nil {
				return err
			}
			if found {
				if cerr := validateTaskIdemReplay(rec, p.WorkspaceID, p.UserID, title); cerr != nil {
					return cerr
				}
				t = rec.Task
				replayExisting = true
				return nil
			}
		}
		if _, err := d.Quota.ConsumeWithWalletTx(ctx, tx, quota.CombinedConsumeRequest{
			WorkspaceID: p.WorkspaceID,
			Key:         quotaKeyTasksMonthly,
			Amount:      1,
			Policy:      quota.WalletPolicyPlanFirst,
			IdemKey:     taskQuotaIdemKey(taskID),
			Now:         now,
		}); err != nil {
			return err
		}
		if d.afterCharge != nil {
			if err := d.afterCharge(ctx, tx); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO task (id, workspace_id, number, title, created_by, idempotency_key, idempotency_fingerprint)
			VALUES ($1, $2, (SELECT COALESCE(max(number),0)+1 FROM task WHERE workspace_id=$2), $3, $4, NULLIF($5,''), NULLIF($6,''))
			RETURNING id, number, title, done, created_at, updated_at`,
			taskID, p.WorkspaceID, title, p.UserID, idemKey, fingerprint).
			Scan(&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return err
		}
		if d.Emitter != nil {
			payload, merr := json.Marshal(map[string]any{
				"workspace_id": p.WorkspaceID, "actor_id": p.UserID, "task": t,
			})
			if merr != nil {
				return merr
			}
			if eerr := d.Emitter.Emit(ctx, tx, events.Event{
				Kind:           KindTaskCreated,
				WorkspaceID:    id.WorkspaceID,
				Payload:        payload,
				IDempotencyKey: "task:" + t.ID,
			}); eerr != nil {
				return eerr
			}
		}
		return nil
	})
	if err != nil {
		// Defensive fallback for the unique index race (the advisory lock
		// normally serializes same-workspace creates): the rolled-back charge
		// left no quota/wallet change; resolve the winner's row.
		if idemKey != "" && pg.IsUniqueViolation(err, idemIndexName) {
			rec, found, qerr := d.findByIdemKey(context.WithoutCancel(r.Context()), id, idemKey)
			if qerr == nil && found {
				if cerr := validateTaskIdemReplay(rec, p.WorkspaceID, p.UserID, title); cerr != nil {
					webx.WriteErr(w, cerr)
					return
				}
				webx.WriteJSON(w, http.StatusOK, rec.Task)
				return
			}
			webx.ErrConflict(w, "concurrent duplicate idempotency key")
			return
		}
		var we *webx.Error
		if errors.As(err, &we) {
			webx.WriteErr(w, we)
			return
		}
		webx.ErrInternal(w)
		return
	}
	if replayExisting {
		webx.WriteJSON(w, http.StatusOK, t)
		return
	}

	d.Analytics.Track(r.Context(), app.Event{
		WorkspaceID: p.WorkspaceID, UserID: p.UserID,
		Type: "task_created", EntityType: "task", EntityID: t.ID,
	})

	d.publishWs(KindTaskCreated, t, p.WorkspaceID)
	webx.WriteJSON(w, http.StatusCreated, t)
}

func (d Deps) list(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	out := []Task{}
	err = pg.WithTenant(r.Context(), d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, number, title, done, created_at, updated_at
			FROM task WHERE workspace_id = $1 AND removed_at IS NULL
			ORDER BY number DESC LIMIT 100`, p.WorkspaceID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t Task
			if err := rows.Scan(&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, out)
}

func (d Deps) done(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	taskID, ok := taskIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "task not found")
		return
	}
	var t Task
	transitioned := false
	err = pg.WithTenant(r.Context(), d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE task SET done=true, updated_at=now()
			WHERE workspace_id=$1 AND id=$2 AND removed_at IS NULL AND done=false
			RETURNING id, number, title, done, created_at, updated_at`,
			p.WorkspaceID, taskID).
			Scan(&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt)
		if err == nil {
			transitioned = true
			return d.emitCompletedEvent(ctx, tx, p.WorkspaceID, p.UserID, t)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// Already done: read the row so a repeat POST stays 200 without
		// replaying completion side effects. Missing rows bubble ErrNoRows.
		return tx.QueryRow(ctx, `
			SELECT id, number, title, done, created_at, updated_at
			FROM task WHERE workspace_id=$1 AND id=$2 AND removed_at IS NULL`,
			p.WorkspaceID, taskID).
			Scan(&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		webx.ErrNotFound(w, "task not found")
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if transitioned {
		d.Analytics.Track(r.Context(), app.Event{
			WorkspaceID: p.WorkspaceID, UserID: p.UserID,
			Type: "task_completed", EntityType: "task", EntityID: t.ID,
		})
		d.publishWs(wsEventCompleted, t, p.WorkspaceID)
	}
	webx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (d Deps) get(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	taskID, ok := taskIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "task not found")
		return
	}
	var t Task
	err = pg.TenantScan(r.Context(), d.Pool, id, `
		SELECT id, number, title, done, created_at, updated_at
		FROM task WHERE workspace_id = $1 AND id = $2 AND removed_at IS NULL`,
		[]any{p.WorkspaceID, taskID},
		&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		webx.ErrNotFound(w, "task not found")
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, t)
}

func (d Deps) update(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		Title *string `json:"title"`
		Done  *bool   `json:"done"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Title == nil && req.Done == nil {
		webx.ErrValidation(w, "at least one of title or done is required")
		return
	}
	var titleArg, doneArg any
	if req.Title != nil {
		title, ok := validateTitle(*req.Title)
		if !ok {
			webx.ErrValidation(w, "title must be 1-200 characters after trim")
			return
		}
		titleArg = title
	}
	if req.Done != nil {
		doneArg = *req.Done
	}
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	taskID, ok := taskIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "task not found")
		return
	}
	var t Task
	becameDone := false
	err = pg.WithTenant(r.Context(), d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		var wasDone bool
		if err := tx.QueryRow(ctx, `
			SELECT done FROM task
			WHERE workspace_id = $1 AND id = $2 AND removed_at IS NULL
			FOR UPDATE`, p.WorkspaceID, taskID).Scan(&wasDone); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			UPDATE task SET
				title = COALESCE($3, title),
				done = COALESCE($4, done),
				updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND removed_at IS NULL
			RETURNING id, number, title, done, created_at, updated_at`,
			p.WorkspaceID, taskID, titleArg, doneArg).
			Scan(&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return err
		}
		if req.Done != nil && *req.Done && !wasDone {
			becameDone = true
			return d.emitCompletedEvent(ctx, tx, p.WorkspaceID, p.UserID, t)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		webx.ErrNotFound(w, "task not found")
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if becameDone {
		d.Analytics.Track(r.Context(), app.Event{
			WorkspaceID: p.WorkspaceID, UserID: p.UserID,
			Type: "task_completed", EntityType: "task", EntityID: t.ID,
		})
		d.publishWs(wsEventCompleted, t, p.WorkspaceID)
	}
	webx.WriteJSON(w, http.StatusOK, t)
}

func (d Deps) delete(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	taskID, ok := taskIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "task not found")
		return
	}
	var t Task
	err = pg.TenantScan(r.Context(), d.Pool, id, `
		UPDATE task SET removed_at = now()
		WHERE workspace_id = $1 AND id = $2 AND removed_at IS NULL
		RETURNING id, number, title, done, created_at, updated_at`,
		[]any{p.WorkspaceID, taskID},
		&t.ID, &t.Number, &t.Title, &t.Done, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// A repeat DELETE on an already soft-deleted task stays 404, but is a
		// convenient retry hook when the original delete's refund failed: try
		// once more if the row is still pending (idempotent combined release).
		d.retryPendingDeletedTask(r.Context(), id, taskID)
		webx.ErrNotFound(w, "task not found")
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	// The soft delete already committed; the quota refund is retryable. On
	// failure quota_released_at stays NULL and RetryPendingQuotaReleases (the
	// task feature's periodic worker, also callable directly) retries until it
	// succeeds. Combined release is idempotent, so a crash between the refund
	// and the marker update cannot double-release.
	if err := d.releaseDeletedTaskQuota(r.Context(), id, t.ID, t.CreatedAt, time.Now().UTC()); err != nil {
		slog.Warn("quota release after task delete failed; left pending for retry",
			"workspace_id", p.WorkspaceID, "task_id", t.ID, "err", err)
	}
	d.publishWs(wsEventDeleted, t, p.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
}

// releaseDeletedTaskQuota reverses a deleted task's combined admission and
// marks the row compensated. A failure before the marker is retried by
// RetryPendingQuotaReleases; the release itself is idempotent.
func (d Deps) releaseDeletedTaskQuota(ctx context.Context, id pg.Identity, taskID string, createdAt, now time.Time) error {
	if err := d.releaseTaskQuota(ctx, id.WorkspaceID.String(), taskID, createdAt, now); err != nil {
		return err
	}
	_, err := pg.TenantExec(ctx, d.Pool, id,
		`UPDATE task SET quota_released_at = COALESCE(quota_released_at, now())
		 WHERE workspace_id = $1 AND id = $2`,
		id.WorkspaceID.String(), taskID)
	return err
}

// retryPendingDeletedTask opportunistically retries a soft-deleted task whose
// quota refund is still pending; called from the repeat-DELETE 404 path.
func (d Deps) retryPendingDeletedTask(ctx context.Context, id pg.Identity, taskID string) {
	if d.Pool == nil || taskID == "" {
		return
	}
	var createdAt time.Time
	err := pg.TenantScan(ctx, d.Pool, id, `
		SELECT created_at FROM task
		WHERE workspace_id = $1 AND id = $2 AND removed_at IS NOT NULL AND quota_released_at IS NULL`,
		[]any{id.WorkspaceID.String(), taskID}, &createdAt)
	if err != nil {
		return
	}
	if err := d.releaseDeletedTaskQuota(ctx, id, taskID, createdAt, time.Now().UTC()); err != nil {
		slog.Warn("pending quota release retry after repeat delete failed",
			"workspace_id", id.WorkspaceID.String(), "task_id", taskID, "err", err)
	}
}

// RetryPendingQuotaReleases reverses quota for soft-deleted tasks whose
// release failed (or whose process died between delete and refund). Safe to
// call repeatedly: successful rows are marked quota_released_at and skipped,
// while a re-run of an already-released combined admission replays without a
// second decrement.
func (d Deps) RetryPendingQuotaReleases(ctx context.Context) (int, error) {
	if d.Pool == nil {
		return 0, nil
	}
	// task has FORCE RLS: a cross-tenant query without the tenant GUC sees
	// zero rows on a non-bypass role. Enumerate workspaces and scan each
	// through the tenant channel (service identity) instead.
	wsRows, err := d.Pool.Query(ctx, `SELECT id::text FROM workspace ORDER BY id`)
	if err != nil {
		return 0, err
	}
	var wsIDs []string
	for wsRows.Next() {
		var wsID string
		if err := wsRows.Scan(&wsID); err != nil {
			wsRows.Close()
			return 0, err
		}
		wsIDs = append(wsIDs, wsID)
	}
	if err := wsRows.Err(); err != nil {
		wsRows.Close()
		return 0, err
	}
	wsRows.Close()

	released := 0
	for _, wsID := range wsIDs {
		wsUUID, perr := uuid.Parse(wsID)
		if perr != nil {
			slog.Warn("task quota release retry skipped: bad workspace id",
				"workspace_id", wsID, "err", perr)
			continue
		}
		id := pg.ServiceIdentity(wsUUID)
		type pendingRelease struct {
			taskID    string
			createdAt time.Time
		}
		var pending []pendingRelease
		if err := pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `
				SELECT id::text, created_at FROM task
				WHERE workspace_id = $1 AND removed_at IS NOT NULL AND quota_released_at IS NULL
				ORDER BY removed_at ASC LIMIT 100`, id.WorkspaceID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var p pendingRelease
				if err := rows.Scan(&p.taskID, &p.createdAt); err != nil {
					return err
				}
				pending = append(pending, p)
			}
			return rows.Err()
		}); err != nil {
			slog.Warn("task quota release pending scan failed", "workspace_id", wsID, "err", err)
			continue
		}
		for _, p := range pending {
			if err := d.releaseDeletedTaskQuota(ctx, id, p.taskID, p.createdAt, time.Now().UTC()); err != nil {
				slog.Warn("task quota release retry failed",
					"workspace_id", wsID, "task_id", p.taskID, "err", err)
				continue
			}
			released++
		}
	}
	return released, nil
}

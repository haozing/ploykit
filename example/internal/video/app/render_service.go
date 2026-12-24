package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// RenderService owns the render lifecycle surface (remediation plan Task 17,
// completed by delivery-audit P1-13): submission (SubmitRender — the §4.6
// gate order: capability → params → snapshot → geometry → quota + row + river
// job + audit in ONE transaction), status reads (GetRender/ListRenders), the
// idempotency replay loader (renderBySubmissionKey) and the user-facing
// cancel. Like the other split services it holds the parent ProjectService
// (one backing state, split responsibility) — the façade methods delegate
// here with one-line bodies. Cancel goes through the RenderCanceler port —
// the implementation (render.NewCanceler) performs the DB CAS and fires the
// injected CancelRegistry — so HTTP and MCP faces call THIS service (through
// the façade) and never import the render package. The composition root
// wires one RenderService and both faces share it.
type RenderService struct {
	svc    *ProjectService
	cancel RenderCanceler
}

// NewRenderService assembles the render surface. cancel nil = cancel calls
// fail closed (ErrNotConfigured-shaped pool error comes from the unwired
// implementation; here a nil port answers not-cancellable, mirroring the
// "capability absent" posture of every other optional surface).
func NewRenderService(parent *ProjectService, cancel RenderCanceler) *RenderService {
	return &RenderService{svc: parent, cancel: cancel}
}

// Cancel stops a queued/running render on behalf of a workspace member
// (freefilm P1-12): the row CASes to interrupted (quota released through the
// released_at one-shot claim) and the in-flight capture/encode context is
// canceled. Reports whether a live render was stopped — the adapters map
// false to 409 E_VIDEO_RENDER_NOT_CANCELLABLE.
func (r *RenderService) Cancel(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	if r.cancel == nil {
		return nil, ErrRenderNotCancellable
	}
	stopped, err := r.cancel.CancelByUser(ctx, p.WorkspaceID, renderID, p.UserID)
	if err != nil {
		return nil, err
	}
	if !stopped {
		return nil, ErrRenderNotCancellable
	}
	return &Render{ID: renderID, Workspace: p.WorkspaceID, Status: RenderInterrupted}, nil
}

// SubmitRender is the render gate (§4.6 order, fixed): CapAvailable check →
// quota ConsumeWith(idempotency=renderID) → INSERT video_render(queued,
// ir_snapshot) → Enqueue → audit. Reversing any two steps breaks the
// fail-closed property (a queued row with no quota, or spent quota with no
// row).
func (r *RenderService) SubmitRender(ctx context.Context, p *webx.Principal, projectID string, params RenderParams, expectedVersion *int, submissionKey string) (*Render, error) {
	s := r.svc
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	// Idempotency key: validate at the service boundary (adapters used to
	// byte-truncate independently, which could split a multi-byte rune and
	// surface a Postgres 22021 as E_INTERNAL, or silently collide prefixes).
	submissionKey = strings.TrimSpace(submissionKey)
	if !utf8.ValidString(submissionKey) {
		return nil, webx.NewValidation("idempotency key must be valid UTF-8")
	}
	if len(submissionKey) > 128 {
		return nil, webx.NewValidation("idempotency key must be at most 128 bytes")
	}
	// 1. capability gate BEFORE any side effect
	if s.ports.Cap == nil || !s.ports.Cap.CapAvailable() {
		return nil, ErrNotConfigured
	}
	// 1b. render-parameter range gate (e2e agent3 Bug-3): pure check, no pool
	// touch — a bad submission must fail closed before the quota transaction.
	if perr := params.validate(); perr != nil {
		return nil, perr
	}
	// snapshot the project (also validates ownership)
	pr, err := s.Get(ctx, p, projectID)
	if err != nil {
		return nil, err
	}
	if expectedVersion != nil && *expectedVersion != pr.Version {
		return nil, conflict(pr.Version)
	}
	// Bind the idempotency key to the REQUEST payload (project + params as
	// supplied), before normalize fills defaults from the project snapshot.
	requestFingerprint := renderSubmissionFingerprint(projectID, params)
	params.normalize(pr.IR)

	// Geometry gates (Task 2 / F-02 + HEAD's effective-output gate):
	//   - an explicit output_mode runs the Task 2 resolver (scale keeps the
	//     CSS viewport, reflow requires a SceneSpec recompile, inherit rejects
	//     an overriding size);
	//   - the zero-value mode keeps the legacy contract: a same-aspect size
	//     override is accepted (HEAD's "preserve the canvas aspect ratio"
	//     scaling) while a non-proportional or odd size is rejected here;
	//   - both paths run HEAD's even/aspect/scale bounds. A rejected geometry
	//     costs no quota, creates no render row and no river job.
	if params.OutputMode != "" {
		if _, gerr := ResolveGeometry(pr.IR, params); gerr != nil {
			return nil, gerr
		}
	}
	if gerr := validateEffectiveRenderGeometry(pr.IR, params); gerr != nil {
		return nil, gerr
	}
	// Hard frame-count ceiling on the effective timeline (meta and voice
	// together). validateMeta/validateAudio bound each side at write time,
	// but a historical snapshot or direct DB row must not bypass the cap
	// either: an unbounded frames_total would let one render pin the shared
	// browser slot for up to renderJobBudget's 90-minute ceiling.
	if derr := validateEffectiveRenderDuration(pr.IR, params.FPS); derr != nil {
		return nil, derr
	}
	now := s.now().UTC()
	normalizedFingerprint := renderSubmissionFingerprint(projectID, params)

	// Duplicate submission fast path: return the existing render before any
	// precheck so a retry still succeeds when quota was exhausted by the
	// first submission. The key is bound to the project+params request: a
	// replay with a different request is 409 E_CONFLICT.
	if submissionKey != "" {
		existing, ferr := r.replaySubmission(ctx, p.WorkspaceID, submissionKey, requestFingerprint, normalizedFingerprint)
		if ferr != nil {
			return nil, ferr
		} else if existing != nil {
			return existing, nil
		}
	}

	planCode := s.admissionPlanCode(ctx, p.WorkspaceID)
	limits := s.admission.limitsFor(s.admission.isPaidPlan(planCode))

	// 2. cheap precheck (read-only): budget + quota Available + wallet balance.
	if perr := s.precheckAdmission(ctx, p.WorkspaceID, now, limits); perr != nil {
		// A concurrent duplicate may have committed between the fast path and
		// the precheck: return that row instead of a false quota/budget error.
		if submissionKey != "" {
			existing, ferr := r.replaySubmission(ctx, p.WorkspaceID, submissionKey, requestFingerprint, normalizedFingerprint)
			if ferr != nil {
				return nil, ferr
			} else if existing != nil {
				return existing, nil
			}
		}
		return nil, perr
	}

	// 3. ONE transaction for the whole submission: combined admission (plan +
	// wallet), DB lease + 24h budget, render row, river job and audit commit
	// or roll back together.
	period := now.Format("2006-01")
	if s.ports.Quota != nil {
		period = s.ports.Quota.Period(now)
	}
	renderID := ids.NewV7().String()
	admissionKey := ""
	if s.ports.Quota != nil {
		admissionKey = submissionKey
		if admissionKey == "" {
			// Stable per-render idempotency key when the caller opted out of a
			// submission key; failure compensation still has an original key.
			admissionKey = renderID
		}
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Serialize against project deletion: FOR SHARE conflicts with Delete's
	// FOR UPDATE. If the project vanished between the snapshot and this
	// transaction, fail with the same 404 instead of inserting a render that
	// would immediately cascade away (delivery audit 53-02).
	var lockedProject string
	if lerr := tx.QueryRow(ctx,
		`SELECT id::text FROM video_project WHERE id=$1 AND workspace_id=$2 FOR SHARE`,
		projectID, p.WorkspaceID).Scan(&lockedProject); lerr != nil {
		if errors.Is(lerr, pgx.ErrNoRows) {
			return nil, ErrProjectNotFound
		}
		return nil, lerr
	}
	if s.ports.Quota != nil {
		res, qerr := s.ports.Quota.ConsumeWithWalletTx(ctx, tx, QuotaCombinedConsumeRequest{
			WorkspaceID: p.WorkspaceID,
			Key:         QuotaKey,
			Amount:      1,
			Policy:      QuotaWalletPolicyPlanFirst,
			IdemKey:     admissionKey,
			Now:         now,
		})
		if qerr != nil {
			if s.ports.Quota.IsIdemReplay(qerr) {
				tx.Rollback(ctx)
				return r.replayAfterAdmission(ctx, p.WorkspaceID, submissionKey, requestFingerprint, normalizedFingerprint)
			}
			return nil, qerr
		}
		if res.Replay {
			// Another concurrent submission with the same key won the race:
			// this transaction wrote nothing; return its committed row.
			tx.Rollback(ctx)
			return r.replayAfterAdmission(ctx, p.WorkspaceID, submissionKey, requestFingerprint, normalizedFingerprint)
		}
	}
	if lerr := s.acquireRenderSlotTx(ctx, tx, p.WorkspaceID, renderID, now, limits); lerr != nil {
		return nil, lerr
	}
	var row Render
	err = tx.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, params, ir_snapshot, frames_total, created_by, submission_key, submission_fingerprint, quota_period, admission_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		RETURNING id, project_id, workspace_id, status, params, frames_done, frames_total, output_key, error,
		          created_by, created_at, updated_at, finished_at`,
		renderID, projectID, p.WorkspaceID, RenderQueued, mustJSON(params), irBytes(pr.IR),
		DurationFrames(pr.IR, params.FPS), p.UserID, submissionKey, requestFingerprint, period, admissionKey).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if err != nil {
		// The (workspace_id, submission_key) unique index rejects a duplicate
		// when quota is not wired (or key set but quota nil): same replay
		// contract as the idem table.
		if submissionKey != "" && pg.IsUniqueViolation(err, "uq_video_render_submission") {
			tx.Rollback(ctx)
			return r.replayAfterAdmission(ctx, p.WorkspaceID, submissionKey, requestFingerprint, normalizedFingerprint)
		}
		return nil, err
	}
	if s.ports.Enqueue != nil {
		if eerr := s.ports.Enqueue.InsertTx(ctx, tx, RenderArgs{RenderID: renderID},
			&river.InsertOpts{Queue: RenderQueue}); eerr != nil {
			return nil, eerr
		}
	}
	if s.ports.Audit != nil {
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			AuditRenderCreated, "video_render", renderID,
			map[string]any{"project_id": projectID, "origin": originOf(ctx), "idempotent": submissionKey != ""}); aerr != nil {
			return nil, aerr
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &row, nil
}

// renderSubmissionFingerprint binds a client submission key to the project +
// normalized render params request. The same key with a different request is
// 409 E_CONFLICT instead of replaying the old render (P2-07).
func renderSubmissionFingerprint(projectID string, params RenderParams) string {
	payload, _ := json.Marshal(struct {
		ProjectID string       `json:"project_id"`
		Params    RenderParams `json:"params"`
	}{ProjectID: projectID, Params: params})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// validateEffectiveRenderDuration enforces the MaxRenderDurationSec ceiling
// on the EFFECTIVE timeline (max(meta.durationSec, voice.durationSec) * fps)
// at submission time, after normalize has filled params.FPS. It closes the
// historical-snapshot hole: even if a stored IR predates the write-time
// audio/meta bounds, SubmitRender refuses an unbounded frame count before any
// quota/admission transaction starts.
func validateEffectiveRenderDuration(ir *IR, fps int) error {
	if fps <= 0 {
		fps = ir.Meta.FPS
	}
	if fps <= 0 {
		return nil // Validate reports the invalid fps elsewhere
	}
	frames := DurationFrames(ir, fps)
	maxFrames := MaxRenderDurationSec * fps
	if frames <= maxFrames {
		return nil
	}
	field := "meta.durationSec"
	if ir.Audio != nil && ir.Audio.Voice != nil && ir.Audio.Voice.DurationSec > ir.Meta.DurationSec {
		field = "audio.voice.durationSec"
	}
	return irInvalid(ve(field, fmt.Sprintf(
		"effective render duration exceeds %d seconds (10 minutes): %d frames at %d fps",
		MaxRenderDurationSec, frames, fps)))
}

// replayAfterAdmission returns the render committed by the winning submission
// for submissionKey. A replay without a submission key cannot resolve a row
// (per-render admission keys are unique); surface a conflict instead of a
// double charge.
func (r *RenderService) replayAfterAdmission(ctx context.Context, wsID, submissionKey, requestFingerprint, normalizedFingerprint string) (*Render, error) {
	if submissionKey != "" {
		if existing, err := r.replaySubmission(ctx, wsID, submissionKey, requestFingerprint, normalizedFingerprint); err != nil {
			return nil, err
		} else if existing != nil {
			return existing, nil
		}
	}
	return nil, webx.NewConflict("render submission was already admitted; retry with the same idempotency key")
}

// replaySubmission loads the render a previous submission with the same
// idempotency key created and verifies it belongs to the same request. Returns
// (nil, nil) when no row exists yet. A stored fingerprint mismatch — or, for
// pre-1018 legacy rows with an empty fingerprint, a stored project/params
// mismatch — surfaces 409 E_CONFLICT.
func (r *RenderService) replaySubmission(ctx context.Context, wsID, key, requestFingerprint, normalizedFingerprint string) (*Render, error) {
	existing, storedFP, err := r.loadRenderBySubmissionKey(ctx, wsID, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if storedFP == "" {
		// Legacy row: derive the fingerprint from the persisted project+params
		// (the row stores the normalized params that produced it) and compare
		// against the normalized request fingerprint.
		storedFP = renderSubmissionFingerprint(existing.ProjectID, existing.Params)
		if storedFP != normalizedFingerprint {
			return nil, webx.NewConflict("idempotency key was already used with a different render submission")
		}
		return existing, nil
	}
	if storedFP != requestFingerprint {
		return nil, webx.NewConflict("idempotency key was already used with a different render submission")
	}
	return existing, nil
}

// loadRenderBySubmissionKey loads the render a previous submission with the
// same idempotency key created (replay path), plus its stored fingerprint.
func (r *RenderService) loadRenderBySubmissionKey(ctx context.Context, wsID, key string) (*Render, string, error) {
	var row Render
	var fingerprint string
	err := r.svc.pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total, output_key, error,
		       created_by, created_at, updated_at, finished_at, submission_fingerprint
		FROM video_render WHERE workspace_id=$1 AND submission_key=$2`, wsID, key).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt, &fingerprint)
	if err != nil {
		return nil, "", err
	}
	row.submissionFingerprint = fingerprint
	return &row, fingerprint, nil
}

// renderBySubmissionKey loads the render a previous submission with the
// same idempotency key created (replay path).
func (r *RenderService) renderBySubmissionKey(ctx context.Context, wsID, key string) (*Render, error) {
	var row Render
	err := r.svc.pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total, output_key, error,
		       created_by, created_at, updated_at, finished_at
		FROM video_render WHERE workspace_id=$1 AND submission_key=$2`, wsID, key).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// GetRender loads one render (membership enforced through the workspace).
func (r *RenderService) GetRender(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	if !uuidShape(renderID) {
		return nil, ErrRenderNotFound
	}
	ok, aerr := r.svc.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	var row Render
	err := r.svc.pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total,
		       output_key, error, created_by, created_at, updated_at, finished_at
		FROM video_render WHERE id=$1 AND workspace_id=$2`, renderID, p.WorkspaceID).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRenderNotFound
	}
	if err != nil {
		return nil, err
	}
	row.deriveURLs()
	return &row, nil
}

// ListRenders lists a project's render history, newest first.
func (r *RenderService) ListRenders(ctx context.Context, p *webx.Principal, projectID string) ([]Render, error) {
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	ok, aerr := r.svc.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	rows, err := r.svc.pool.Query(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total,
		       output_key, error, created_by, created_at, updated_at, finished_at
		FROM video_render WHERE project_id=$1 AND workspace_id=$2
		ORDER BY created_at DESC LIMIT 100`, projectID, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Render{}
	for rows.Next() {
		var row Render
		var pd RenderParams
		row.Params = pd
		if err := rows.Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt); err != nil {
			return nil, err
		}
		row.deriveURLs()
		out = append(out, row)
	}
	return out, rows.Err()
}

// deriveURLs fills the REST convenience fields from OutputKey (openapi
// VideoRender schema). Thumb: the pipeline writes <render>/thumb.png next to
// output.mp4 (§4.9.6 — first frame of the encoded deliverable via
// capx.ExtractFrameAt); absent when the render never succeeded or the
// best-effort extraction failed.
func (r *Render) deriveURLs() {
	if r.OutputKey != "" {
		r.OutputURL = "/api/video/files/" + r.OutputKey
		if thumb := strings.Replace(r.OutputKey, "output.mp4", "thumb.png", 1); thumb != r.OutputKey {
			r.ThumbURL = "/api/video/files/" + thumb
		}
	}
}

// paramsDest adapts *RenderParams for row scanning.
type paramsDest struct{ dst *RenderParams }

func (d paramsDest) Scan(src any) error {
	b, ok := src.([]byte)
	if !ok && src != nil {
		return fmt.Errorf("params column not []byte")
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, d.dst); err != nil {
			return err
		}
	}
	return nil
}

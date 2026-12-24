package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// Advisory scene / render reviews (delivery audit r3, T3-13).
//
// Component publication is the ONLY review-gated state machine: a variant
// becomes published through SubmitVisualReview and nothing else. Scene and
// render reviews are ADVISORY — the author/agent REQUESTS one (the reviewer
// photographs the project's lowered IR, or pulls early/middle/late frames out
// of a finished render's encoded MP4), and the report is persisted here with
// its tenant, subject and version provenance. RecomposeScene and the render
// worker never consult these rows, so a FAIL cannot block a recompose or a
// render; the report itself is the product. What the audit rejected was an
// adapter only tests could reach: generation and readback are real HTTP/MCP
// service calls, and the report has an owner (this table).
//
// Report ownership: every row names the workspace (tenant predicate on every
// read), the subject (project id; render id for kind=render), the project
// version + source hash that was photographed, and the reviewer's report
// (evidence storage keys + sha256 + digest).

const (
	ReviewKindScene  = "scene"
	ReviewKindRender = "render"

	AuditSceneReviewed  = "video.project.scene_reviewed"
	AuditRenderReviewed = "video.render.reviewed"
)

// ErrReviewReportNotFound answers a readback with no report for the subject.
var ErrReviewReportNotFound = webx.NewError(404, "E_VIDEO_REVIEW_NOT_FOUND",
	"no review report exists for this subject yet — generate one first")

// ErrRenderNotReviewable answers a render review request for a render that
// has not succeeded: there is no encoded output to photograph.
var ErrRenderNotReviewable = webx.NewError(409, "E_VIDEO_RENDER_NOT_SUCCEEDED",
	"only a succeeded render has an encoded output to review")

// ReviewReportRecord is one persisted advisory report. Report is the
// reviewer's document (checks, evidence keys, hashes, digest).
type ReviewReportRecord struct {
	ID             string       `json:"id"`
	Kind           string       `json:"kind"`
	WorkspaceID    string       `json:"workspace_id"`
	ProjectID      string       `json:"project_id"`
	RenderID       string       `json:"render_id,omitempty"`
	ProjectVersion int          `json:"project_version"`
	SourceHash     string       `json:"source_hash,omitempty"`
	Status         ReviewStatus `json:"status"`
	Report         ReviewReport `json:"report"`
	EvidenceDigest string       `json:"evidence_digest,omitempty"`
	CreatedBy      string       `json:"created_by"`
	CreatedAt      time.Time    `json:"created_at"`
}

// ReviewService owns the advisory scene/render review surface. It holds the
// parent ProjectService (one backing state, split responsibility) — the
// façade methods delegate here, so HTTP and MCP share the same gates.
type ReviewService struct {
	svc      *ProjectService
	reviewer EvidenceReviewer
}

// NewReviewService assembles the advisory review surface. A nil reviewer is
// rejected at the call (503 E_NOT_CONFIGURED) — never a silent no-op.
func NewReviewService(parent *ProjectService, reviewer EvidenceReviewer) *ReviewService {
	return &ReviewService{svc: parent, reviewer: reviewer}
}

// UseReviewService attaches the production review surface at the composition
// root (main.go, after the reviewer exists).
func (s *ProjectService) UseReviewService(rs *ReviewService) {
	if rs != nil {
		s.reviews = rs
	}
}

func (s *ProjectService) reviewsOf() *ReviewService {
	if s.reviews == nil {
		return &ReviewService{svc: s}
	}
	return s.reviews
}

// ReviewSceneNow generates and persists an advisory review of the project's
// current lowered IR. It photographs the stored document as-is (legacy and
// custom included): the report says what the project would render NOW.
func (s *ProjectService) ReviewSceneNow(ctx context.Context, p *webx.Principal, projectID string) (*ReviewReportRecord, error) {
	return s.reviewsOf().reviewScene(ctx, p, projectID)
}

// LatestSceneReview reads the newest advisory scene review of the project.
func (s *ProjectService) LatestSceneReview(ctx context.Context, p *webx.Principal, projectID string) (*ReviewReportRecord, error) {
	return s.reviewsOf().latest(ctx, p, ReviewKindScene, projectID, "")
}

// ReviewRenderNow generates and persists an advisory review of a finished
// render: its encoded MP4's early/middle/late frames are extracted and stored
// as tenant-scoped evidence.
func (s *ProjectService) ReviewRenderNow(ctx context.Context, p *webx.Principal, renderID string) (*ReviewReportRecord, error) {
	return s.reviewsOf().reviewRender(ctx, p, renderID)
}

// LatestRenderReview reads the newest advisory review of the render.
func (s *ProjectService) LatestRenderReview(ctx context.Context, p *webx.Principal, renderID string) (*ReviewReportRecord, error) {
	return s.reviewsOf().latest(ctx, p, ReviewKindRender, "", renderID)
}

// reviewScene is the generation lane for kind=scene.
func (r *ReviewService) reviewScene(ctx context.Context, p *webx.Principal, projectID string) (*ReviewReportRecord, error) {
	s := r.svc
	if err := r.gate(ctx, p); err != nil {
		return nil, err
	}
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	if r.reviewer == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED",
			"scene review: the visual-evidence reviewer is not wired")
	}
	var irJSON, specJSON []byte
	var version int
	var sourceHash string
	err := s.pool.QueryRow(ctx,
		`SELECT ir, scene_spec, version, COALESCE(source_hash, '') FROM video_project WHERE id=$1 AND workspace_id=$2`,
		projectID, p.WorkspaceID).Scan(&irJSON, &specJSON, &version, &sourceHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	var ir *IR
	if len(irJSON) > 0 {
		ir = &IR{}
		if uerr := json.Unmarshal(irJSON, ir); uerr != nil {
			return nil, fmt.Errorf("stored ir unreadable: %w", uerr)
		}
	}
	var spec *SceneSpec
	if len(specJSON) > 0 {
		var stored SceneSpec
		if uerr := json.Unmarshal(specJSON, &stored); uerr != nil {
			return nil, fmt.Errorf("stored scene spec unreadable: %w", uerr)
		}
		spec = &stored
	}
	report, err := r.reviewer.ReviewScene(ctx, p.WorkspaceID, projectID, ir, spec)
	if err != nil {
		return nil, err
	}
	rec := &ReviewReportRecord{
		ID: ids.NewV7().String(), Kind: ReviewKindScene,
		WorkspaceID: p.WorkspaceID, ProjectID: projectID,
		ProjectVersion: version, SourceHash: sourceHash,
		Status: report.Status, Report: *report, EvidenceDigest: report.EvidenceDigest,
		CreatedBy: p.UserID, CreatedAt: s.now(),
	}
	if err := r.persist(ctx, rec); err != nil {
		return nil, err
	}
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditSceneReviewed, "video_project", projectID,
			map[string]any{"review_id": rec.ID, "status": string(report.Status),
				"version": version, "sourceHash": sourceHash, "origin": originOf(ctx)})
	}
	return rec, nil
}

// reviewRender is the generation lane for kind=render.
func (r *ReviewService) reviewRender(ctx context.Context, p *webx.Principal, renderID string) (*ReviewReportRecord, error) {
	s := r.svc
	if err := r.gate(ctx, p); err != nil {
		return nil, err
	}
	if !uuidShape(renderID) {
		return nil, ErrRenderNotFound
	}
	if r.reviewer == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED",
			"render review: the visual-evidence reviewer is not wired")
	}
	var projectID, status, outputKey string
	var snapshot []byte
	err := s.pool.QueryRow(ctx,
		`SELECT project_id, status, output_key, ir_snapshot FROM video_render WHERE id=$1 AND workspace_id=$2`,
		renderID, p.WorkspaceID).Scan(&projectID, &status, &outputKey, &snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRenderNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != RenderSucceeded || outputKey == "" {
		return nil, ErrRenderNotReviewable
	}
	durationSec := 0.0
	if len(snapshot) > 0 {
		var ir IR
		if uerr := json.Unmarshal(snapshot, &ir); uerr == nil {
			if ir.Meta.FPS > 0 {
				durationSec = float64(DurationFrames(&ir, ir.Meta.FPS)) / float64(ir.Meta.FPS)
			} else if ir.Meta.DurationSec > 0 {
				durationSec = ir.Meta.DurationSec
			}
		}
	}
	report, err := r.reviewer.ReviewRender(ctx, p.WorkspaceID, renderID, outputKey, durationSec)
	if err != nil {
		return nil, err
	}
	rec := &ReviewReportRecord{
		ID: ids.NewV7().String(), Kind: ReviewKindRender,
		WorkspaceID: p.WorkspaceID, ProjectID: projectID, RenderID: renderID,
		Status: report.Status, Report: *report, EvidenceDigest: report.EvidenceDigest,
		CreatedBy: p.UserID, CreatedAt: s.now(),
	}
	if err := r.persist(ctx, rec); err != nil {
		return nil, err
	}
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditRenderReviewed, "video_render", renderID,
			map[string]any{"review_id": rec.ID, "status": string(report.Status),
				"project_id": projectID, "origin": originOf(ctx)})
	}
	return rec, nil
}

// latest reads the newest report of one kind for its subject.
func (r *ReviewService) latest(ctx context.Context, p *webx.Principal, kind, projectID, renderID string) (*ReviewReportRecord, error) {
	s := r.svc
	if kind == ReviewKindRender && !uuidShape(renderID) {
		return nil, ErrRenderNotFound
	}
	if kind != ReviewKindRender && !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	if err := r.gate(ctx, p); err != nil {
		return nil, err
	}
	query := `SELECT id, kind, workspace_id, COALESCE(project_id::text, ''), COALESCE(render_id::text, ''),
	                 project_version, source_hash, status, report, evidence_digest, created_by, created_at
	          FROM video_review_report
	          WHERE workspace_id=$1 AND project_id=$2 AND kind=$3
	          ORDER BY created_at DESC, id DESC LIMIT 1`
	args := []any{p.WorkspaceID, projectID, kind}
	existQuery, existArgs, existErr := `SELECT 1 FROM video_project WHERE id=$1 AND workspace_id=$2`,
		[]any{projectID, p.WorkspaceID}, ErrProjectNotFound
	if kind == ReviewKindRender {
		query = `SELECT id, kind, workspace_id, COALESCE(project_id::text, ''), COALESCE(render_id::text, ''),
	                    project_version, source_hash, status, report, evidence_digest, created_by, created_at
	             FROM video_review_report
	             WHERE workspace_id=$1 AND render_id=$2 AND kind=$3
	             ORDER BY created_at DESC, id DESC LIMIT 1`
		args = []any{p.WorkspaceID, renderID, kind}
		existQuery, existArgs, existErr = `SELECT 1 FROM video_render WHERE id=$1 AND workspace_id=$2`,
			[]any{renderID, p.WorkspaceID}, ErrRenderNotFound
	}
	// The SUBJECT must exist under the tenant predicate before "no report
	// yet" can be claimed: a foreign project reads as not-found, not as an
	// unreviewed one.
	var one int
	if err := s.pool.QueryRow(ctx, existQuery, existArgs...).Scan(&one); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, existErr
		}
		return nil, err
	}
	rec, err := scanReviewReport(s.pool.QueryRow(ctx, query, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewReportNotFound
	}
	if err != nil {
		return nil, err
	}
	return rec, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanReviewReport(row rowScanner) (*ReviewReportRecord, error) {
	var rec ReviewReportRecord
	var status string
	var raw []byte
	if err := row.Scan(&rec.ID, &rec.Kind, &rec.WorkspaceID, &rec.ProjectID, &rec.RenderID,
		&rec.ProjectVersion, &rec.SourceHash, &status, &raw, &rec.EvidenceDigest,
		&rec.CreatedBy, &rec.CreatedAt); err != nil {
		return nil, err
	}
	rec.Status = ReviewStatus(status)
	if len(raw) > 0 {
		if uerr := json.Unmarshal(raw, &rec.Report); uerr != nil {
			return nil, fmt.Errorf("stored review report unreadable: %w", uerr)
		}
	}
	return &rec, nil
}

// persist writes one generated report. The row is immutable: a re-review is a
// new row, so "latest" is the report the author just generated.
func (r *ReviewService) persist(ctx context.Context, rec *ReviewReportRecord) error {
	raw, err := json.Marshal(rec.Report)
	if err != nil {
		return fmt.Errorf("persist review report: %w", err)
	}
	_, err = r.svc.pool.Exec(ctx,
		`INSERT INTO video_review_report
		   (id, workspace_id, kind, project_id, render_id, project_version, source_hash,
		    status, report, evidence_digest, created_by, created_at)
		 VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12)`,
		rec.ID, rec.WorkspaceID, rec.Kind, rec.ProjectID, rec.RenderID,
		rec.ProjectVersion, rec.SourceHash, string(rec.Status), raw, rec.EvidenceDigest,
		rec.CreatedBy, rec.CreatedAt)
	if err != nil {
		return fmt.Errorf("persist review report: %w", err)
	}
	return nil
}

// gate is the shared principal + workspace-access check; each lane checks
// its own subject id shape with its own not-found sentinel.
func (r *ReviewService) gate(ctx context.Context, p *webx.Principal) error {
	s := r.svc
	if p == nil || p.WorkspaceID == "" {
		return ErrForbidden
	}
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return aerr
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

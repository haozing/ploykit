package app

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/webx"
)

const (
	maxSearchTermRunes  = 100
	maxAuditActorRunes  = 200
	maxAuditFilterRunes = 128
)

// requirePlatformAdmin is the service-layer defense-in-depth check mirroring
// PlatformAdminGuard: every admin-domain entry point that receives a principal
// refuses non-admins, impersonated sessions and PAT callers, even when a
// product calls the service directly (CLI, MCP tool, internal job) instead of
// going through the admin HTTP routes.
func requirePlatformAdmin(p *webx.Principal) error {
	if p == nil || !p.IsPlatformAdmin {
		return webx.NewForbidden("platform admin required")
	}
	if p.ImpersonatedBy != "" {
		return webx.NewForbidden("impersonated session cannot perform admin operations")
	}
	if p.Source == webx.SourcePAT {
		return webx.NewForbidden("personal access tokens are not accepted on the admin API; use a browser session")
	}
	return nil
}

func boundedTerm(s string, max int, field string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", webx.NewValidation(field + " is too long (max " + strconv.Itoa(max) + " characters)")
	}
	return s, nil
}

func validateUserStatusFilter(status string) error {
	if status != "" && status != "active" && status != "disabled" && status != "deleted" {
		return webx.NewValidation("invalid status filter")
	}
	return nil
}

func mapAdminErr(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return webx.NewNotFound("user not found")
	case errors.Is(err, ErrAdminTarget):
		return webx.NewForbidden("cannot target another platform admin")
	case errors.Is(err, ErrLastAdmin):
		return webx.NewConflict("cannot remove the last active platform admin")
	case errors.Is(err, ErrUserDeleted):
		return webx.NewConflict("deleted accounts cannot be modified")
	default:
		return err
	}
}

type AdminService struct {
	repo        Repo
	now         Clock
	auditor     Auditor
	revoker     SessionRevoker
	planChanger PlanChanger
}

func NewAdminService(repo Repo, now Clock) *AdminService {
	return &AdminService{repo: repo, now: now}
}

func (s *AdminService) WithSessionRevoker(r SessionRevoker) *AdminService {
	s.revoker = r
	return s
}

func (s *AdminService) WithAuditor(a Auditor) *AdminService {
	s.auditor = a
	return s
}

func (s *AdminService) WithPlanChanger(pc PlanChanger) *AdminService {
	s.planChanger = pc
	return s
}

func (s *AdminService) CountUsers(ctx context.Context, q, status string) (int, error) {
	q, err := boundedTerm(q, maxSearchTermRunes, "q")
	if err != nil {
		return 0, err
	}
	if err := validateUserStatusFilter(status); err != nil {
		return 0, err
	}
	return s.repo.CountUsers(ctx, q, status)
}

func (s *AdminService) CountWorkspaces(ctx context.Context, q string) (int, error) {
	q, err := boundedTerm(q, maxSearchTermRunes, "q")
	if err != nil {
		return 0, err
	}
	return s.repo.CountWorkspaces(ctx, q)
}

func (s *AdminService) Stats(ctx context.Context) (*PlatformStats, error) {
	return s.repo.GetStats(ctx)
}

func (s *AdminService) ListUsers(ctx context.Context, q, status string, page, pageSize int) ([]AdminUser, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	q, err := boundedTerm(q, maxSearchTermRunes, "q")
	if err != nil {
		return nil, err
	}
	if err := validateUserStatusFilter(status); err != nil {
		return nil, err
	}
	return s.repo.ListUsers(ctx, q, status, pageSize, (page-1)*pageSize)
}

func (s *AdminService) txAuditorReady() bool {
	if s.auditor == nil {
		return false
	}
	_, ok := s.auditor.(TxAuditor)
	return ok
}

func (s *AdminService) recordLifecycleTx(ctx context.Context, tx pgx.Tx, p *webx.Principal, action, userID string, meta map[string]any) error {
	if txa, ok := s.auditor.(TxAuditor); ok {
		return txa.RecordTx(ctx, tx, nil, p, action, "user", userID, meta)
	}
	return nil
}

func (s *AdminService) DisableUser(ctx context.Context, p *webx.Principal, userID string) error {
	if err := requirePlatformAdmin(p); err != nil {
		return err
	}
	if p.UserID == userID {
		return webx.NewValidation("cannot disable yourself")
	}
	meta := map[string]any{"user_id": userID}
	if txRepo, ok := s.repo.(UserLifecycleTx); ok && s.txAuditorReady() {
		err := txRepo.SetUserStatusTx(ctx, userID, "disabled", func(ctx context.Context, tx pgx.Tx) error {
			if s.revoker != nil {
				if err := s.revoker.RevokeAllUserSessions(ctx, userID); err != nil {
					return err
				}
			}
			return s.recordLifecycleTx(ctx, tx, p, "admin.user_disable", userID, meta)
		})
		if err != nil {
			return mapAdminErr(err)
		}
		return nil
	}
	if err := s.repo.SetUserStatus(ctx, userID, "disabled"); err != nil {
		return mapAdminErr(err)
	}
	if s.revoker != nil {
		if err := s.revoker.RevokeAllUserSessions(ctx, userID); err != nil {
			return err
		}
	}

	if s.auditor != nil {
		s.auditor.Record(ctx, nil, p, "admin.user_disable", "user", userID, meta)
	}
	return nil
}

func (s *AdminService) EnableUser(ctx context.Context, p *webx.Principal, userID string) error {
	if err := requirePlatformAdmin(p); err != nil {
		return err
	}
	meta := map[string]any{"user_id": userID}
	if txRepo, ok := s.repo.(UserLifecycleTx); ok && s.txAuditorReady() {
		err := txRepo.SetUserStatusTx(ctx, userID, "active", func(ctx context.Context, tx pgx.Tx) error {
			return s.recordLifecycleTx(ctx, tx, p, "admin.user_enable", userID, meta)
		})
		if err != nil {
			return mapAdminErr(err)
		}
		return nil
	}
	if err := s.repo.SetUserStatus(ctx, userID, "active"); err != nil {
		return mapAdminErr(err)
	}
	if s.auditor != nil {
		s.auditor.Record(ctx, nil, p, "admin.user_enable", "user", userID, meta)
	}
	return nil
}

func (s *AdminService) SetPlatformAdmin(ctx context.Context, p *webx.Principal, userID string, isAdmin bool) error {
	if err := requirePlatformAdmin(p); err != nil {
		return err
	}
	if p.UserID == userID && !isAdmin {
		return webx.NewValidation("cannot demote yourself")
	}
	meta := map[string]any{"is_admin": isAdmin}
	if txRepo, ok := s.repo.(UserLifecycleTx); ok && s.txAuditorReady() {
		err := txRepo.SetPlatformAdminTx(ctx, userID, isAdmin, func(ctx context.Context, tx pgx.Tx) error {
			return s.recordLifecycleTx(ctx, tx, p, "admin.user_role_change", userID, meta)
		})
		if err != nil {
			return mapAdminErr(err)
		}
		return nil
	}
	if err := s.repo.SetPlatformAdmin(ctx, userID, isAdmin); err != nil {
		return mapAdminErr(err)
	}

	if s.auditor != nil {
		s.auditor.Record(ctx, nil, p, "admin.user_role_change", "user", userID, meta)
	}
	return nil
}

func (s *AdminService) Impersonate(ctx context.Context, p *webx.Principal, targetID string) (AdminUser, error) {
	if err := requirePlatformAdmin(p); err != nil {
		return AdminUser{}, err
	}
	if p.ImpersonatedBy != "" {
		return AdminUser{}, webx.NewForbidden("impersonated session cannot impersonate (chain prevention)")
	}
	if p.UserID == targetID {
		return AdminUser{}, webx.NewValidation("cannot impersonate yourself")
	}
	target, ok, err := s.repo.GetUserByID(ctx, targetID)
	if err != nil {
		return AdminUser{}, err
	}
	if !ok {
		return AdminUser{}, webx.NewNotFound("user not found")
	}
	if target.IsPlatformAdmin {
		return AdminUser{}, webx.NewForbidden("cannot impersonate another platform admin")
	}
	if target.Status != "active" {
		return AdminUser{}, webx.NewForbidden("target user is not active")
	}
	return target, nil
}

func (s *AdminService) ListWorkspaces(ctx context.Context, q string, page, pageSize int) ([]AdminWorkspace, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	q, err := boundedTerm(q, maxSearchTermRunes, "q")
	if err != nil {
		return nil, err
	}
	return s.repo.ListWorkspaces(ctx, q, pageSize, (page-1)*pageSize)
}

func (s *AdminService) ChangePlan(ctx context.Context, p *webx.Principal, workspaceID, toPlan string) error {
	if err := requirePlatformAdmin(p); err != nil {
		return err
	}
	if s.planChanger == nil {
		return errNotWired("billing plan change")
	}
	// The billing domain performs validation, the transactional plan change
	// (hooks, plan_expires_at/subscription bookkeeping) and the
	// admin.plan_change audit row; admin must not write plan SQL directly.
	return s.planChanger.ChangePlan(ctx, p, workspaceID, toPlan)
}

// ListAudit is the legacy simple audit listing.
//
// Deprecated: use QueryAudit (filtered, paginated) or ExportAuditCSV instead.
// The legacy method bypasses audit.Recorder.Query and the extended audit
// filters (ADR 0002 keeps audit reads on the query surface); it is retained
// for source compatibility and will be removed in a future major version.
func (s *AdminService) ListAudit(ctx context.Context, workspaceID string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.repo.ListAudit(ctx, workspaceID, limit)
}

func validateAuditQuery(q audit.ListQuery) error {
	for _, f := range []struct {
		name string
		val  string
	}{
		{"workspace", q.WorkspaceID},
		{"actor_id", q.ActorID},
		{"action", q.Action},
		{"resource_type", q.ResourceType},
		{"request_id", q.RequestID},
	} {
		if utf8.RuneCountInString(f.val) > maxAuditFilterRunes {
			return webx.NewValidation(f.name + " is too long (max " + strconv.Itoa(maxAuditFilterRunes) + " characters)")
		}
	}
	return nil
}

// auditPrefixActor returns the trimmed email prefix when actor is neither
// empty, shadowed by an explicit actor_id filter, nor a UUID. ok=false means
// the caller should use the legacy id-resolution path (empty/UUID).
func auditPrefixActor(q audit.ListQuery, actor string) (prefix string, ok bool, err error) {
	actor = strings.TrimSpace(actor)
	if actor == "" || q.ActorID != "" {
		return "", false, nil
	}
	if utf8.RuneCountInString(actor) > maxAuditActorRunes {
		return "", false, webx.NewValidation("actor is too long (max " + strconv.Itoa(maxAuditActorRunes) + " characters)")
	}
	if _, err := uuid.Parse(actor); err == nil {
		return "", false, nil
	}
	return actor, true, nil
}

func (s *AdminService) QueryAudit(ctx context.Context, q audit.ListQuery, actor string) ([]AuditEntry, int, error) {
	if err := validateAuditQuery(q); err != nil {
		return nil, 0, err
	}
	prefix, isPrefix, err := auditPrefixActor(q, actor)
	if err != nil {
		return nil, 0, err
	}
	if isPrefix {
		if pa, ok := s.repo.(PrefixAuditor); ok {
			return pa.QueryAuditExtPrefix(ctx, q, prefix)
		}
	}
	ids, err := s.resolveAuditActor(ctx, &q, actor)
	if err != nil {
		return nil, 0, err
	}
	if ids != nil && len(ids) == 0 {
		return []AuditEntry{}, 0, nil
	}
	if len(ids) > 0 {
		return s.repo.QueryAuditExt(ctx, q, ids)
	}
	return s.repo.QueryAudit(ctx, q)
}

const auditActorIDsMax = 50

func (s *AdminService) resolveAuditActor(ctx context.Context, q *audit.ListQuery, actor string) ([]string, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" || q.ActorID != "" {
		return nil, nil
	}
	if _, err := uuid.Parse(actor); err == nil {
		q.ActorID = actor
		return nil, nil
	}
	if utf8.RuneCountInString(actor) > maxAuditActorRunes {
		return nil, webx.NewValidation("actor is too long (max " + strconv.Itoa(maxAuditActorRunes) + " characters)")
	}
	ids, err := s.repo.UserIDsByEmailPrefix(ctx, actor, auditActorIDsMax)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

func (s *AdminService) CountAudit(ctx context.Context, q audit.ListQuery, actor string) (int, error) {
	if err := validateAuditQuery(q); err != nil {
		return 0, err
	}
	prefix, isPrefix, err := auditPrefixActor(q, actor)
	if err != nil {
		return 0, err
	}
	q.Limit, q.Offset = 1, 0
	if isPrefix {
		if pa, ok := s.repo.(PrefixAuditor); ok {
			_, total, err := pa.QueryAuditExtPrefix(ctx, q, prefix)
			return total, err
		}
	}
	ids, err := s.resolveAuditActor(ctx, &q, actor)
	if err != nil {
		return 0, err
	}
	if ids != nil && len(ids) == 0 {
		return 0, nil
	}
	if len(ids) > 0 {
		_, total, err := s.repo.QueryAuditExt(ctx, q, ids)
		return total, err
	}
	_, total, err := s.repo.QueryAudit(ctx, q)
	return total, err
}

func (s *AdminService) ExportAuditCSV(ctx context.Context, q audit.ListQuery, actor string, maxRows int, w io.Writer) (bool, error) {
	if err := validateAuditQuery(q); err != nil {
		return false, err
	}
	prefix, isPrefix, err := auditPrefixActor(q, actor)
	if err != nil {
		return false, err
	}
	if isPrefix {
		if pa, ok := s.repo.(PrefixAuditor); ok {
			return pa.ExportAuditCSVPrefix(ctx, q, prefix, maxRows, w)
		}
	}
	ids, err := s.resolveAuditActor(ctx, &q, actor)
	if err != nil {
		return false, err
	}
	return s.repo.ExportAuditCSV(ctx, q, ids, maxRows, w)
}

func (s *AdminService) AnalyticsSummary(ctx context.Context, since time.Time) ([]AnalyticsSummary, error) {
	return s.repo.AnalyticsSummary(ctx, since)
}

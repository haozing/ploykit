package legal

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/haozing/ploykit/platform/webx"
)

// Auditor is the audit surface the legal module consumes — the exact Record
// signature of *audit.Recorder, as an interface so hermetic tests substitute
// a fake. Record is fire-and-forget by contract (it logs its own failures),
// so an audit write can never fail a user-facing operation.
type Auditor interface {
	Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any)
}

// Service carries the user-facing legal operations: explicit re-acceptance
// and the admin acceptance-history query. The implicit write points live on
// the identity hooks (Module.Hooks); this is everything that needs a
// principal or an operator's eye.
type Service struct {
	repo    AcceptanceRepo
	auditor Auditor
	now     func() time.Time
}

// Audit action / resource names for the re-acceptance write.
const (
	actionReaccept  = "legal.acceptance.reaccept"
	resourceTypeDoc = "legal_doc"
)

func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Reaccept records an explicit, user-initiated acceptance of one document's
// current version (POST /api/legal/acceptances territory — the handler is a
// thin wrapper around this call). Idempotent: re-accepting a version the
// user already explicitly accepted is a silent no-op; an existing implicit
// signup/login_implicit row is upgraded in place to an explicit reaccept
// record (see AcceptanceRepo.UpsertReacceptance). When an Auditor is wired
// the action lands in the audit trail only when evidence actually changed.
func (s *Service) Reaccept(ctx context.Context, p *webx.Principal, docKey string) error {
	_, err := s.ReacceptExplicit(ctx, p, docKey)
	return err
}

// ReacceptExplicit is Reaccept plus the evidence-change outcome: changed is
// true when a new row was inserted or an implicit row was upgraded to an
// explicit reaccept, false when the version was already explicitly accepted
// (a true no-op — no audit record either).
func (s *Service) ReacceptExplicit(ctx context.Context, p *webx.Principal, docKey string) (changed bool, err error) {
	if p == nil || p.UserID == "" {
		return false, webx.NewValidation("legal: reaccept requires an authenticated principal")
	}
	if p.Source == webx.SourcePAT || p.Source == webx.SourceSystem {
		// Signing a legal document is a human act; machine tokens must never
		// produce acceptance evidence under the token owner's identity.
		return false, webx.NewForbidden("legal: acceptance requires a human session")
	}
	doc, ok := docByKey(docKey)
	if !ok {
		return false, webx.NewValidation("legal: unknown document key " + docKey)
	}
	if doc.EffectiveFrom.After(s.nowTime()) {
		return false, webx.NewValidation("legal: document version " + doc.Version + " is not yet effective")
	}
	env := evidenceFrom(ctx)
	n, err := s.repo.UpsertReacceptance(ctx, rowsFor(p.UserID, []Doc{doc}, MethodReaccept, env))
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	if s.auditor != nil {
		s.auditor.Record(ctx, nil, p, actionReaccept, resourceTypeDoc, doc.Key, map[string]any{
			"doc_version": doc.Version,
			"method":      MethodReaccept,
			"ip":          env.ip,
		})
	}
	return true, nil
}

// AcceptancesByUser returns a user's full acceptance history, newest first —
// the admin evidence export behind "which version did this user agree to"
// disputes and DSAR responses.
func (s *Service) AcceptancesByUser(ctx context.Context, userID string) ([]Acceptance, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, webx.NewValidation("legal: userID must be a UUID")
	}
	return s.repo.AcceptancesByUser(ctx, userID)
}

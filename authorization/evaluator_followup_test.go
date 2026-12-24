package authorization

import (
	"context"
	"testing"
	"time"
)

// TestPointerPrincipalsApplyCredentialChecks pins C-030: both T and *T
// satisfy the Principal interface (value receivers), so the evaluator must
// run the same session/credential/scope-binding checks for pointer forms.
func TestPointerPrincipalsApplyCredentialChecks(t *testing.T) {
	now := goldenNow()
	catalog := goldenCatalog(t)

	t.Run("pointer session with expired idle expiry is rejected", func(t *testing.T) {
		principal := &SessionPrincipal{
			SubjectID: "user-1", SessionID: "session-1",
			Assurance:      AssuranceAAL2,
			AbsoluteExpiry: now.Add(time.Hour),
			IdleExpiry:     now.Add(-time.Second),
		}
		decision := Evaluate(Request{
			Operation: goldenOperation(t, catalog, "op.project.manage"),
			Principal: principal,
			Scope:     ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject},
			Facts:     goldenManageFacts(now),
			Now:       now,
		})
		if decision.Allowed() || decision.Stage != StageAuthentication || decision.ReasonCode != ReasonSessionInactive {
			t.Fatalf("pointer session decision = %+v, want deny(authentication, session_inactive)", decision)
		}
	})

	t.Run("pointer scoped token cannot substitute a different project scope", func(t *testing.T) {
		principal := &ScopedTokenPrincipal{
			SubjectID: "user-3", TokenID: "token-3",
			Scope: ProjectScope{WorkspaceID: goldenTenant, ProjectID: "p2"},
		}
		decision := Evaluate(Request{
			Operation: goldenOperation(t, catalog, "op.project.token_read"),
			Principal: principal,
			Scope:     ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject},
			Facts:     Facts{},
			Now:       now,
		})
		if decision.Allowed() || decision.Stage != StageScope || decision.ReasonCode != ReasonPrincipalScopeMismatch {
			t.Fatalf("pointer scoped token decision = %+v, want deny(scope, principal_scope_mismatch)", decision)
		}
	})

	t.Run("pointer machine credential outside its validity window is rejected", func(t *testing.T) {
		principal := &MachineCredentialPrincipal{
			CredentialID: "cred-1",
			Scope:        ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject},
			NotBefore:    now.Add(time.Hour),
			ExpiresAt:    now.Add(2 * time.Hour),
		}
		decision := Evaluate(Request{
			Operation: goldenOperation(t, catalog, "op.project.machine_run"),
			Principal: principal,
			Scope:     ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject},
			Facts:     Facts{CredentialGrantActive: true},
			Now:       now,
		})
		if decision.Allowed() || decision.Stage != StageAuthentication || decision.ReasonCode != ReasonCredentialInactive {
			t.Fatalf("pointer machine decision = %+v, want deny(authentication, credential_inactive)", decision)
		}
	})
}

type staticFactsProvider Facts

func (p staticFactsProvider) Facts(context.Context, Principal, Scope) (Facts, error) {
	return Facts(p), nil
}

// TestNewEvaluatorNormalizesProgrammaticCatalog pins C-027: a Catalog built as
// a Go literal (zero-valued RecentAuth/Assurance/Idempotency) must behave like
// its YAML equivalent after NewEvaluator instead of challenging every request.
func TestNewEvaluatorNormalizesProgrammaticCatalog(t *testing.T) {
	catalog := Catalog{
		CatalogSchemaVersion: CurrentCatalogSchemaVersion,
		Roles:                RoleVocab{Project: []string{"role_caller"}},
		Operations: []Operation{{
			OperationID:         "op.literal",
			AuthMethod:          AuthMethodSession,
			Scope:               ScopeKindProjectPath,
			AllowedProjectRoles: []string{"role_caller"},
			Assurance:           AssuranceAAL1,
		}},
	}
	now := goldenNow()
	facts := Facts{
		ActiveUser: true, ActiveSession: true,
		ActiveWorkspaceMembership: true, ActiveProjectMembership: true,
		ProjectRoles: []string{"role_caller"}, Assurance: AssuranceAAL1,
	}
	evaluator, err := NewEvaluator(catalog, NewRegistry(), staticFactsProvider(facts))
	if err != nil {
		t.Fatalf("NewEvaluator(programmatic catalog): %v", err)
	}
	op, ok := evaluator.Catalog().Operation("op.literal")
	if !ok {
		t.Fatal("normalized catalog lost op.literal")
	}
	if op.RecentAuth != RecentAuthNone || op.Idempotency != IdempotencyNone {
		t.Fatalf("catalog not normalized: recent_auth=%q idempotency=%q", op.RecentAuth, op.Idempotency)
	}
	decision, err := evaluator.Authorize(context.Background(), "op.literal",
		&SessionPrincipal{
			SubjectID: "user-1", SessionID: "session-1", Assurance: AssuranceAAL1,
			AbsoluteExpiry: now.Add(time.Hour), IdleExpiry: now.Add(time.Hour),
		},
		ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject}, now)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !decision.Allowed() {
		t.Fatalf("literal catalog decision = %+v, want allow", decision)
	}
}

type denyAuthRule struct{ called *bool }

func (denyAuthRule) RuleName() string { return "deny_anonymous" }
func (denyAuthRule) Stage() Stage     { return StageAuthentication }
func (r denyAuthRule) Evaluate(Request) (Decision, bool) {
	if r.called != nil {
		*r.called = true
	}
	return Decision{Outcome: OutcomeDeny, Stage: StageAuthentication, ReasonCode: "anonymous_blocked"}, true
}

// TestUnauthenticatedOperationRunsProductAuthRules pins C-073.
func TestUnauthenticatedOperationRunsProductAuthRules(t *testing.T) {
	now := goldenNow()
	called := false
	decision := Evaluate(Request{
		Operation: goldenOperation(t, goldenCatalog(t), "op.platform.public"),
		Principal: nil,
		Scope:     PlatformScope{},
		Facts:     Facts{},
		Now:       now,
		Rules:     []Rule{denyAuthRule{called: &called}},
	})
	if !called {
		t.Fatal("product StageAuthentication rule was not invoked for unauthenticated operation")
	}
	if decision.Allowed() || decision.Stage != StageAuthentication || decision.ReasonCode != "anonymous_blocked" {
		t.Fatalf("decision = %+v, want deny(authentication, anonymous_blocked)", decision)
	}
}

package authorization

import (
	"testing"
	"time"
)

// TestRecentAuthChallengeSelectsStaleLeg pins C-017: the recent-auth rule
// requests the proof that is actually stale (AAL1 = password, AAL2 = MFA)
// instead of always projecting AAL2 for password_and_mfa. A password-stale /
// MFA-fresh session must challenge for the password; both-stale must converge
// password → MFA over two retries.
func TestRecentAuthChallengeSelectsStaleLeg(t *testing.T) {
	now := goldenNow()
	catalog := goldenCatalog(t)
	manage := goldenOperation(t, catalog, "op.project.manage")
	principal := goldenSessionPrincipal(now, AssuranceAAL2)
	scope := ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject}
	base := goldenManageFacts(now) // fresh password + fresh MFA

	evaluate := func(facts Facts) Decision {
		return Evaluate(Request{
			Operation: manage,
			Principal: principal,
			Scope:     scope,
			Facts:     facts,
			Now:       now,
		})
	}

	t.Run("password stale + MFA fresh → AAL1 password challenge, then allow", func(t *testing.T) {
		facts := base
		facts.RecentPasswordAt = now.Add(-11 * time.Minute)
		decision := evaluate(facts)
		if decision.Outcome != OutcomeChallenge || decision.Challenge == nil {
			t.Fatalf("decision = %+v, want challenge", decision)
		}
		if decision.Challenge.RequiredAssurance != AssuranceAAL1 ||
			decision.ReasonCode != ReasonRecentAuthRequired {
			t.Fatalf("challenge = %+v reason=%q, want aal1 recent_auth_required", decision.Challenge, decision.ReasonCode)
		}
		facts.RecentPasswordAt = now.Add(-time.Minute)
		if decision := evaluate(facts); !decision.Allowed() {
			t.Fatalf("fresh password + fresh MFA denied: %+v", decision)
		}
	})

	t.Run("MFA stale + password fresh → AAL2 MFA challenge, then allow", func(t *testing.T) {
		facts := base
		facts.RecentMFAAt = now.Add(-11 * time.Minute)
		decision := evaluate(facts)
		if decision.Outcome != OutcomeChallenge || decision.Challenge == nil ||
			decision.Challenge.RequiredAssurance != AssuranceAAL2 {
			t.Fatalf("decision = %+v, want aal2 challenge", decision)
		}
		facts.RecentMFAAt = now.Add(-time.Minute)
		if decision := evaluate(facts); !decision.Allowed() {
			t.Fatalf("fresh password + fresh MFA denied: %+v", decision)
		}
	})

	t.Run("both stale → password leg first, then MFA leg, then allow", func(t *testing.T) {
		facts := base
		facts.RecentPasswordAt = now.Add(-11 * time.Minute)
		facts.RecentMFAAt = now.Add(-11 * time.Minute)

		first := evaluate(facts)
		if first.Outcome != OutcomeChallenge || first.Challenge == nil ||
			first.Challenge.RequiredAssurance != AssuranceAAL1 {
			t.Fatalf("first challenge = %+v, want aal1 password leg", first)
		}

		facts.RecentPasswordAt = now.Add(-time.Minute) // confirm-password completed
		second := evaluate(facts)
		if second.Outcome != OutcomeChallenge || second.Challenge == nil ||
			second.Challenge.RequiredAssurance != AssuranceAAL2 {
			t.Fatalf("second challenge = %+v, want aal2 mfa leg", second)
		}

		facts.RecentMFAAt = now.Add(-time.Minute) // verify-mfa completed
		if third := evaluate(facts); !third.Allowed() {
			t.Fatalf("both legs fresh denied: %+v", third)
		}
	})
}

// TestRecentAuthPasswordlessSubstitutesMFA pins the passwordless leg of
// C-017: an account with no password cannot clear a password challenge, so a
// fresh MFA proof satisfies the password requirement instead.
func TestRecentAuthPasswordlessSubstitutesMFA(t *testing.T) {
	now := goldenNow()
	catalog := goldenCatalog(t)
	manage := goldenOperation(t, catalog, "op.project.manage") // aal2, password_and_mfa
	passwordOp := goldenOperation(t, catalog, "op.project.password_recent")
	principal := goldenSessionPrincipal(now, AssuranceAAL2)
	scope := ProjectScope{WorkspaceID: goldenTenant, ProjectID: goldenProject}

	base := goldenManageFacts(now)
	base.Passwordless = true
	base.RecentPasswordAt = time.Time{} // never confirmed: no password exists

	t.Run("password_and_mfa with fresh MFA and no password → allow", func(t *testing.T) {
		decision := Evaluate(Request{Operation: manage, Principal: principal, Scope: scope, Facts: base, Now: now})
		if !decision.Allowed() {
			t.Fatalf("passwordless account with fresh MFA denied: %+v", decision)
		}
	})

	t.Run("password_and_mfa with stale MFA and no password → AAL2 MFA challenge", func(t *testing.T) {
		facts := base
		facts.RecentMFAAt = now.Add(-11 * time.Minute)
		decision := Evaluate(Request{Operation: manage, Principal: principal, Scope: scope, Facts: facts, Now: now})
		if decision.Outcome != OutcomeChallenge || decision.Challenge == nil ||
			decision.Challenge.RequiredAssurance != AssuranceAAL2 {
			t.Fatalf("decision = %+v, want aal2 mfa challenge (never aal1 password)", decision)
		}
	})

	t.Run("recent_auth password on passwordless account requires fresh MFA", func(t *testing.T) {
		passwordPrincipal := goldenSessionPrincipal(now, AssuranceAAL1)
		facts := Facts{
			ActiveUser: true, ActiveSession: true,
			ActiveWorkspaceMembership: true, ActiveProjectMembership: true,
			ProjectRoles: []string{"role_caller"}, Assurance: AssuranceAAL1,
			Passwordless: true, RecentMFAAt: now.Add(-time.Minute),
		}
		if decision := Evaluate(Request{Operation: passwordOp, Principal: passwordPrincipal, Scope: scope, Facts: facts, Now: now}); !decision.Allowed() {
			t.Fatalf("passwordless with fresh MFA denied: %+v", decision)
		}
		facts.RecentMFAAt = now.Add(-11 * time.Minute)
		decision := Evaluate(Request{Operation: passwordOp, Principal: passwordPrincipal, Scope: scope, Facts: facts, Now: now})
		if decision.Outcome != OutcomeChallenge || decision.Challenge == nil ||
			decision.Challenge.RequiredAssurance != AssuranceAAL2 {
			t.Fatalf("decision = %+v, want aal2 mfa challenge", decision)
		}
	})
}

package authorization

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haozing/ploykit/authorization"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

func mustParseCatalog(t *testing.T, raw string) authorization.Catalog {
	t.Helper()
	catalog, err := authorization.ParseCatalog([]byte(raw), authorization.NewRegistry())
	if err != nil {
		t.Fatalf("ParseCatalog: %v", err)
	}
	return catalog
}

// mustEmbeddedCatalog parses the shipped catalog.yaml without a database —
// the pure-catalog seam of the package.
func mustEmbeddedCatalog(t *testing.T) authorization.Catalog {
	t.Helper()
	raw, err := catalogFS.ReadFile("catalog.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return mustParseCatalog(t, string(raw))
}

// newTestStrong assembles the gate without a pg.DB: resolver/catalog/evaluator
// wiring only. Facts never load in this configuration, so the DB-less Strong
// is safe for resolver and decision-logic tests.
func newTestStrong(t *testing.T) *Strong {
	t.Helper()
	return newTestStrongWith(t, NewTxFactsProvider(nil), nil)
}

// newTestStrongWith wires the gate to an injected facts provider and
// transaction runner so middleware tests can exercise the transaction
// lifecycle without a database.
func newTestStrongWith(t *testing.T, provider sessionFactsProvider, db txRunner) *Strong {
	t.Helper()
	catalog := mustEmbeddedCatalog(t)
	resolver := NewResolver()
	if err := resolver.Bind(catalog); err != nil {
		t.Fatalf("resolver.Bind: %v", err)
	}
	eval, err := authorization.NewEvaluator(catalog, authorization.NewRegistry(), provider)
	if err != nil {
		t.Fatalf("NewEvaluator: %v", err)
	}
	return &Strong{eval: eval, resolver: resolver, provider: provider, db: db,
		cfg: webx.DefaultAuthConfig(), log: slog.New(slog.DiscardHandler), now: func() time.Time {
			return time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)
		}}
}

func TestEmbeddedCatalogDeclaresTheNamedPair(t *testing.T) {
	// ADR 0005 names exactly this pair for the reference wiring; the catalog
	// must not silently grow beyond it without a decision (example weight is
	// capped by ADR 0013: the named pair + one AAL2-grade op).
	catalog := mustEmbeddedCatalog(t)
	if got := len(catalog.Operations); got != 3 {
		t.Fatalf("catalog declares %d operations, want 3 (delete + transfer_ownership + token.create)", got)
	}
	for _, opID := range []string{"workspace.delete", "workspace.transfer_ownership"} {
		op, ok := catalog.Operation(opID)
		if !ok {
			t.Fatalf("catalog is missing %q", opID)
		}
		if op.AuthMethod != authorization.AuthMethodSession ||
			op.Scope != authorization.ScopeKindWorkspacePath ||
			len(op.AllowedWorkspaceRoles) != 1 || op.AllowedWorkspaceRoles[0] != "owner" {
			t.Fatalf("%q misconfigured: %+v", opID, op)
		}
		if op.RecentAuth != authorization.RecentAuthPassword || op.RecentAuthWindowSeconds != 900 {
			t.Fatalf("%q recent-auth wiring drifted: %+v", opID, op)
		}
	}
	// the AAL2-grade op: PAT creation needs password AND mfa freshness
	token, ok := catalog.Operation("token.create")
	if !ok {
		t.Fatal("catalog is missing token.create")
	}
	if token.AuthMethod != authorization.AuthMethodSession ||
		token.Scope != authorization.ScopeKindPlatform ||
		token.Assurance != authorization.AssuranceAAL2 ||
		token.RecentAuth != authorization.RecentAuthPasswordAndMFA ||
		token.RecentAuthWindowSeconds != 900 ||
		len(token.AllowedWorkspaceRoles) != 0 {
		t.Fatalf("token.create misconfigured: %+v", token)
	}
}

// testNow is the shared decision clock; facts and windows in the tests are
// phrased relative to it.
var testNow = time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)

func testSessionPrincipal() authorization.SessionPrincipal {
	return authorization.SessionPrincipal{
		SubjectID:      "11111111-1111-1111-1111-111111111111",
		SessionID:      "22222222-2222-2222-2222-222222222222",
		AbsoluteExpiry: testNow.Add(time.Hour), IdleExpiry: testNow.Add(time.Hour),
	}
}

func ownerFacts(stale time.Duration) authorization.Facts {
	return authorization.Facts{
		ActiveUser: true, ActiveSession: true, ActiveWorkspaceMembership: true,
		WorkspaceRoles:   []string{"owner"},
		Assurance:        authorization.AssuranceAAL1,
		RecentPasswordAt: testNow.Add(-stale),
	}
}

// TestEvaluateTerminalOrderPinsComposition pins the computed form of ADR
// 0011's composition order on the example catalog: a stale-password owner is
// challenged, but behind a non-owner's challenge sits a terminal role denial
// that must surface instead.
func TestEvaluateTerminalOrderPinsComposition(t *testing.T) {
	strong := newTestStrong(t)
	opID := "workspace.delete"
	principal := testSessionPrincipal()
	scope := authorization.WorkspaceScope{WorkspaceID: "ws-1"}

	// owner with a 30-minute-old confirmation (window is 900s): challenge.
	decision, err := strong.evaluate(opID, principal, scope,
		ownerFacts(30*time.Minute), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Outcome != authorization.OutcomeChallenge || decision.Challenge == nil {
		t.Fatalf("stale-password owner: %+v, want challenge", decision)
	}
	if decision.Challenge.TargetOperationID != opID ||
		decision.Challenge.MaxAge != 900*time.Second ||
		decision.Challenge.RequiredAssurance != authorization.AssuranceAAL1 {
		t.Fatalf("challenge payload drifted: %+v", decision.Challenge)
	}

	// the challenge is recoverable: forced-fresh facts let the owner through.
	terminal, err := strong.evaluate(opID, principal, scope,
		forcedFreshFacts(ownerFacts(30*time.Minute), testNow), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !terminal.Allowed() {
		t.Fatalf("forced-fresh owner must pass the remaining stages: %+v", terminal)
	}

	// plain member with the same stale confirmation: the naive decision is a
	// challenge (authentication stage runs first), but the terminal check
	// denies at the role stage — the middleware must project THAT.
	memberFacts := ownerFacts(30 * time.Minute)
	memberFacts.WorkspaceRoles = []string{"member"}
	naive, err := strong.evaluate(opID, principal, scope, memberFacts, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if naive.Outcome != authorization.OutcomeChallenge {
		t.Fatalf("naive member decision: %+v, want challenge before the terminal check", naive)
	}
	terminal, err = strong.evaluate(opID, principal, scope,
		forcedFreshFacts(memberFacts, testNow), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Outcome != authorization.OutcomeDeny ||
		terminal.Stage != authorization.StageRole ||
		terminal.ReasonCode != authorization.ReasonWorkspaceRoleNotAllowed {
		t.Fatalf("terminal check must deny the non-owner at role stage: %+v", terminal)
	}
}

func TestForcedFreshFactsSatisfyEveryFreshnessRule(t *testing.T) {
	now := testNow
	facts := forcedFreshFacts(authorization.Facts{}, now)
	if facts.Assurance != authorization.AssuranceAAL2 ||
		facts.RecentPasswordAt != now || facts.RecentMFAAt != now {
		t.Fatalf("forced-fresh facts incomplete: %+v", facts)
	}
	// membership/role facts pass through untouched — the terminal check must
	// still see them.
	facts = forcedFreshFacts(ownerFacts(time.Minute), now)
	if !facts.ActiveWorkspaceMembership || len(facts.WorkspaceRoles) != 1 {
		t.Fatalf("forced-fresh facts dropped membership facts: %+v", facts)
	}
}

// TestTokenCreateChallengeSelectsStaleLeg pins C-017 on the example catalog:
// token.create (aal2 + password_and_mfa) must challenge the stale proof, and
// a passwordless account with a fresh MFA proof is allowed.
func TestTokenCreateChallengeSelectsStaleLeg(t *testing.T) {
	strong := newTestStrong(t)
	principal := testSessionPrincipal()
	scope := authorization.PlatformScope{}
	base := authorization.Facts{
		ActiveUser: true, ActiveSession: true,
		Assurance:        authorization.AssuranceAAL2,
		RecentPasswordAt: testNow.Add(-20 * time.Minute), // stale (900s window)
		RecentMFAAt:      testNow.Add(-time.Minute),      // fresh
	}

	decision, err := strong.evaluate("token.create", principal, scope, base, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Outcome != authorization.OutcomeChallenge || decision.Challenge == nil ||
		decision.Challenge.RequiredAssurance != authorization.AssuranceAAL1 {
		t.Fatalf("password-stale/MFA-fresh decision = %+v, want aal1 password challenge", decision)
	}

	both := base
	both.RecentMFAAt = testNow.Add(-20 * time.Minute)
	first, err := strong.evaluate("token.create", principal, scope, both, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if first.Outcome != authorization.OutcomeChallenge || first.Challenge == nil ||
		first.Challenge.RequiredAssurance != authorization.AssuranceAAL1 {
		t.Fatalf("both-stale first decision = %+v, want aal1 password challenge", first)
	}
	both.RecentPasswordAt = testNow.Add(-time.Minute)
	second, err := strong.evaluate("token.create", principal, scope, both, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if second.Outcome != authorization.OutcomeChallenge || second.Challenge == nil ||
		second.Challenge.RequiredAssurance != authorization.AssuranceAAL2 {
		t.Fatalf("both-stale second decision = %+v, want aal2 mfa challenge", second)
	}

	// Passwordless (OAuth / code / devtenant) account: no password stamp is
	// possible; a fresh MFA proof satisfies password_and_mfa.
	passwordless := base
	passwordless.Passwordless = true
	passwordless.RecentPasswordAt = time.Time{}
	if decision, err := strong.evaluate("token.create", principal, scope, passwordless, testNow); err != nil {
		t.Fatal(err)
	} else if !decision.Allowed() {
		t.Fatalf("passwordless fresh-MFA decision = %+v, want allow", decision)
	}
	passwordless.RecentMFAAt = testNow.Add(-20 * time.Minute)
	if decision, err := strong.evaluate("token.create", principal, scope, passwordless, testNow); err != nil {
		t.Fatal(err)
	} else if decision.Outcome != authorization.OutcomeChallenge || decision.Challenge == nil ||
		decision.Challenge.RequiredAssurance != authorization.AssuranceAAL2 {
		t.Fatalf("passwordless stale-MFA decision = %+v, want aal2 mfa challenge", decision)
	}
}

// compile-time: the concrete provider keeps satisfying the gate's seam.
var _ sessionFactsProvider = (*TxFactsProvider)(nil)

// TestStrongMiddlewareDenials pins the gate's pre-transaction denials over
// HTTP shapes without a database: unknown route shape (fail-closed policy
// denial) and non-session transport (terminal authentication denial).
func TestStrongMiddlewareDenials(t *testing.T) {
	strong := newTestStrong(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler must not run behind a denial")
	})
	gate := strong.Middleware()(next)

	sessionReq := func(method, path string) *http.Request {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: "tk_auth", Value: "sometoken"})
		return req.WithContext(webx.WithPrincipal(req.Context(), &webx.Principal{
			UserID: "u-1", SessionID: "s-1", Source: webx.SourceSession,
		}))
	}

	// unknown route shape → policy-stage fail-closed denial
	w := httptest.NewRecorder()
	gate.ServeHTTP(w, sessionReq("GET", "/api/workspaces/w1/members"))
	var body struct {
		Code    string         `json:"error"`
		Details map[string]any `json:"details"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Equal(t, authorization.DenialCodePermissionDenied, body.Code)
	require.Equal(t, "policy", body.Details["stage"])
	require.Equal(t, authorization.ReasonUnknownOperationOrScope, body.Details["reason"])

	// PAT transport on a session-only operation → terminal authentication
	// denial, never a challenge
	patReq := httptest.NewRequest("DELETE", "/api/workspaces/w1", nil)
	patReq.Header.Set("Authorization", "Bearer tk_"+strings.Repeat("a", 40))
	w = httptest.NewRecorder()
	gate.ServeHTTP(w, patReq)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Equal(t, authorization.DenialCodePermissionDenied, body.Code)
	require.Equal(t, "authentication", body.Details["stage"])
	require.Equal(t, authorization.ReasonAuthMethodNotAllowed, body.Details["reason"])

	// cookie present but unresolved → 401 (credential did not verify)
	w = httptest.NewRecorder()
	gate.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/workspaces/w1", nil).
		WithContext(webx.WithPrincipal(context.Background(), nil)))
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// anonymous (no credential at all) → 401
	w = httptest.NewRecorder()
	gate.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/workspaces/w1", nil))
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// mixed transport (cookie + bearer) → 401 E_AUTH_TRANSPORT_CONFLICT,
	// before anything else forms an opinion
	mixed := httptest.NewRequest("DELETE", "/api/workspaces/w1", nil)
	mixed.AddCookie(&http.Cookie{Name: "tk_auth", Value: "sometoken"})
	mixed.Header.Set("Authorization", "Bearer tk_"+strings.Repeat("a", 40))
	w = httptest.NewRecorder()
	gate.ServeHTTP(w, mixed)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	var conflict struct {
		Code string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conflict))
	require.Equal(t, webx.CodeAuthTransportConflict, conflict.Code)
}

// stubTxCtxKey marks the context handed to the authorization transaction
// callback, standing in for pg's ambient tx scope. The guarded handler must
// never see it.
type stubTxCtxKey struct{}

type stubFactsProvider struct {
	principal authorization.SessionPrincipal
	alive     bool
	facts     authorization.Facts
	err       error
}

func (p *stubFactsProvider) SessionPrincipal(context.Context, *webx.Principal) (authorization.SessionPrincipal, bool, error) {
	return p.principal, p.alive, p.err
}

func (p *stubFactsProvider) Facts(context.Context, authorization.Principal, authorization.Scope) (authorization.Facts, error) {
	return p.facts, p.err
}

// stubTxRunner tracks how many authorization transactions are open and can
// inject a commit failure after the callback returns nil.
type stubTxRunner struct {
	open    atomic.Int32
	maxOpen atomic.Int32
	err     error
}

func (r *stubTxRunner) Within(ctx context.Context, fn func(ctx context.Context) error) error {
	n := r.open.Add(1)
	for {
		max := r.maxOpen.Load()
		if n <= max || r.maxOpen.CompareAndSwap(max, n) {
			break
		}
	}
	defer r.open.Add(-1)
	if err := fn(context.WithValue(ctx, stubTxCtxKey{}, true)); err != nil {
		return err
	}
	return r.err
}

func strongSessionRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(&http.Cookie{Name: "tk_auth", Value: "sometoken"})
	p := testSessionPrincipal()
	return req.WithContext(webx.WithPrincipal(req.Context(), &webx.Principal{
		UserID: p.SubjectID, SessionID: p.SessionID, Source: webx.SourceSession,
	}))
}

// TestStrongHandlerRunsOutsideAuthorizationTx pins the transaction boundary:
// facts and decision run inside a bounded transaction, and the guarded handler
// runs only after that transaction has closed and with the original request
// context (no ambient authorization tx leaking downstream).
func TestStrongHandlerRunsOutsideAuthorizationTx(t *testing.T) {
	provider := &stubFactsProvider{
		principal: testSessionPrincipal(),
		alive:     true,
		facts:     ownerFacts(time.Minute),
	}
	runner := &stubTxRunner{}
	strong := newTestStrongWith(t, provider, runner)

	var calls, openInHandler atomic.Int32
	var leakedTxCtx atomic.Bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		openInHandler.Store(runner.open.Load())
		if r.Context().Value(stubTxCtxKey{}) != nil {
			leakedTxCtx.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	})
	gate := strong.Middleware()(next)

	w := httptest.NewRecorder()
	gate.ServeHTTP(w, strongSessionRequest("DELETE", "/api/workspaces/ws-1"))

	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	require.Equal(t, int32(1), calls.Load(), "allowed request must reach the handler")
	require.Zero(t, openInHandler.Load(), "handler must not run while the authorization transaction is open")
	require.False(t, leakedTxCtx.Load(), "handler must receive the original request context, not the authorization tx context")
	require.Equal(t, int32(1), runner.maxOpen.Load(), "facts must be evaluated in one bounded transaction")
}

// TestStrongCommitFailureProjectsClean500 pins the commit-after-response
// defect: a failed authorization transaction commit must not run the handler
// or append an error envelope to a response body that was already sent.
func TestStrongCommitFailureProjectsClean500(t *testing.T) {
	provider := &stubFactsProvider{
		principal: testSessionPrincipal(),
		alive:     true,
		facts:     ownerFacts(time.Minute),
	}
	runner := &stubTxRunner{err: errors.New("simulated commit failure")}
	strong := newTestStrongWith(t, provider, runner)

	var calls atomic.Int32
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	gate := strong.Middleware()(next)

	w := httptest.NewRecorder()
	gate.ServeHTTP(w, strongSessionRequest("DELETE", "/api/workspaces/ws-1"))

	require.Zero(t, calls.Load(), "a failed authorization transaction must not reach the handler")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	var body struct {
		Code string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body),
		"a commit failure must yield one clean error envelope, got %q", w.Body.String())
	require.Equal(t, webx.CodeInternal, body.Code)
}

// TestStrongSlowHandlerDoesNotHoldAuthorizationTx pins the concurrency
// consequence: while an allowed handler is blocked mid-request, its
// authorization transaction is already closed, so a concurrent request's gate
// evaluation completes without waiting on that handler or its connection.
func TestStrongSlowHandlerDoesNotHoldAuthorizationTx(t *testing.T) {
	provider := &stubFactsProvider{
		principal: testSessionPrincipal(),
		alive:     true,
		facts:     ownerFacts(time.Minute),
	}
	runner := &stubTxRunner{}
	strong := newTestStrongWith(t, provider, runner)

	entered := make(chan struct{})
	release := make(chan struct{})
	var first atomic.Bool
	var openInHandler atomic.Int32
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openInHandler.Store(runner.open.Load())
		if first.CompareAndSwap(false, true) {
			close(entered)
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		}
		w.WriteHeader(http.StatusOK)
	})
	gate := strong.Middleware()(next)

	done1 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		gate.ServeHTTP(w, strongSessionRequest("DELETE", "/api/workspaces/ws-1"))
		done1 <- w
	}()
	<-entered

	require.Zero(t, runner.open.Load(),
		"the authorization transaction must stay open for facts resolution only, not the handler duration")

	done2 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		gate.ServeHTTP(w, strongSessionRequest("DELETE", "/api/workspaces/ws-2"))
		done2 <- w
	}()
	select {
	case w2 := <-done2:
		require.Equal(t, http.StatusOK, w2.Code, "body: %s", w2.Body.String())
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent request blocked behind the slow handler's authorization transaction")
	}
	require.Zero(t, openInHandler.Load(), "handlers must observe no open authorization transaction")

	close(release)
	w1 := <-done1
	require.Equal(t, http.StatusOK, w1.Code, "body: %s", w1.Body.String())
}

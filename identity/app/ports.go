package app

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/webx"
)

type Clock func() time.Time

type EmailSender interface {
	SendLoginCode(ctx context.Context, to, code string) error
	SendInvite(ctx context.Context, to, workspaceName, invitationID string) error
	SendPasswordReset(ctx context.Context, to, link string) error
	SendEmailVerification(ctx context.Context, to, link string) error
}

// NoopEmailSender satisfies EmailSender with every send as a no-op (orkome F12):
// products that only use code login embed it and override exactly the sends they
// need, instead of hand-writing no-op stubs for SendInvite / SendPasswordReset /
// SendEmailVerification on every adapter.
//
//	type DevMailer struct {
//	    app.NoopEmailSender // invites/resets/verifications silently dropped
//	}
//	func (DevMailer) SendLoginCode(ctx context.Context, to, code string) error { ... }
type NoopEmailSender struct{}

func (NoopEmailSender) SendLoginCode(ctx context.Context, to, code string) error {
	return nil
}
func (NoopEmailSender) SendInvite(ctx context.Context, to, workspaceName, invitationID string) error {
	return nil
}
func (NoopEmailSender) SendPasswordReset(ctx context.Context, to, link string) error {
	return nil
}
func (NoopEmailSender) SendEmailVerification(ctx context.Context, to, link string) error {
	return nil
}

var _ EmailSender = NoopEmailSender{}

type Auditor interface {
	Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any)
}

type Repo interface {
	UpsertUserByEmail(ctx context.Context, email string, now time.Time) (User, error)
	GetUser(ctx context.Context, id string) (User, error)
	GetUserByEmail(ctx context.Context, email string) (User, bool, error)

	// ListUsersByIDs batch-resolves users by id (missing ids skipped) — the
	// display echo for created_by audit trails on admin surfaces.
	ListUsersByIDs(ctx context.Context, ids []string) ([]User, error)
	UpdateProfile(ctx context.Context, id, displayName, avatarURL string) (User, error)
	CreateUserWithPassword(ctx context.Context, email, passwordHash, displayName string) (User, error)
	SetPasswordHash(ctx context.Context, userID, passwordHash string, now time.Time) error
	SetEmailVerified(ctx context.Context, userID string, at time.Time) error

	FindOAuthAccount(ctx context.Context, provider, subject string) (userID string, ok bool, err error)

	LinkOAuthAccount(ctx context.Context, provider, subject, userID, emailAtLink string, now time.Time) error

	GetFedProvider(ctx context.Context, workspaceID string) (*FedProviderRow, bool, error)

	UpsertFedProvider(ctx context.Context, row *FedProviderRow, now time.Time) error

	DeleteFedProvider(ctx context.Context, workspaceID string) error

	CreateChallenge(ctx context.Context, email, kind, secretHash string, expiresAt time.Time) error
	LatestPendingChallenge(ctx context.Context, email, kind string) (*Challenge, error)
	IncChallengeAttempts(ctx context.Context, id string) error
	ConsumeChallenge(ctx context.Context, id string) error

	CreateSession(ctx context.Context, in webx.SessionCreate) (token string, exp time.Time, err error)
	VerifySession(ctx context.Context, token string, now time.Time) (*webx.Principal, error)

	// ConfirmSessionPassword stamps password_confirmed_at on a live session
	// (step-up): POST /auth/confirm-password → RequireRecentAuth unblocks.
	ConfirmSessionPassword(ctx context.Context, sessionID string, now time.Time) error

	RenewSession(ctx context.Context, token string, now time.Time) (exp time.Time, renewed bool, err error)
	RevokeSession(ctx context.Context, token string) error
	RevokeAllUserSessions(ctx context.Context, userID string) error
	ListUserSessions(ctx context.Context, userID string) ([]SessionInfo, error)

	RevokeUserSessionByID(ctx context.Context, userID, sessionID string, now time.Time) error

	CreatePAT(ctx context.Context, userID, name, tokenHash, prefix string, expiresAt *time.Time, scope *webx.CredentialScope) (PAT, error)
	ResolvePAT(ctx context.Context, token string, now time.Time) (*webx.Principal, error)
	ListPATs(ctx context.Context, userID string) ([]PAT, error)
	RevokePAT(ctx context.Context, userID, patID string, now time.Time) error

	CountRecentAttempts(ctx context.Context, ipHash, identity string, since time.Time) (int, error)
	// EarliestRecentAttempt returns the oldest failed attempt inside the window
	// (found=false when there is none). It is what turns a bare 429 into
	// "429, retry in N seconds": the limiter releases only when that oldest
	// row ages out of the sliding window.
	EarliestRecentAttempt(ctx context.Context, ipHash, identity string, since time.Time) (at time.Time, found bool, err error)
	// CountRecentFailuresByIP is the cross-account view of the same table:
	// every failed attempt from one IP fingerprint, whatever identity it
	// targeted. It backs SessionConfig.MaxFailuresPerIP — the ceiling that
	// sees one password sprayed across many accounts, which the (ipHash,
	// identity) pair above cannot. An IP over that ceiling is answered before
	// it records another row, so the scan stays bounded by the ceiling itself
	// and the existing (ip_hash, identity, created_at) index prefix serves it.
	CountRecentFailuresByIP(ctx context.Context, ipHash string, since time.Time) (int, error)
	// EarliestRecentFailureByIP is EarliestRecentAttempt's counterpart for the
	// per-IP ceiling: the oldest failure from this IP inside the window, which
	// is when the ceiling can first release.
	EarliestRecentFailureByIP(ctx context.Context, ipHash string, since time.Time) (at time.Time, found bool, err error)
	RecordAttempt(ctx context.Context, ipHash, identity string, success bool, at time.Time) error
	CleanupAttempts(ctx context.Context, before time.Time) error

	RunInTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error
	CreateUserWithPasswordTx(ctx context.Context, tx pgx.Tx, email, passwordHash, displayName string) (User, error)

	// LockFirstAdminTx takes the transaction-scoped advisory lock that
	// serializes the zero-to-one platform-admin bootstrap (CreateFirstAdmin):
	// the admin-count check, user insert and promotion must be one atomic
	// 0→1 observation across concurrent callers.
	LockFirstAdminTx(ctx context.Context, tx pgx.Tx) error
	// CountPlatformAdminsTx counts existing platform admins inside the lock.
	CountPlatformAdminsTx(ctx context.Context, tx pgx.Tx) (int, error)
	// SetPlatformAdminTx promotes the freshly created user inside the same tx
	// as its insert (never a second transaction: a crash between them must not
	// leave a promoted-less first admin candidate or an admin without a user
	// creation record).
	SetPlatformAdminTx(ctx context.Context, tx pgx.Tx, userID string) error

	SoftDeleteUserTx(ctx context.Context, tx pgx.Tx, userID string, now time.Time) error
}

// UnverifiedUserCreator is the optional Repo capability federated JIT
// provisioning uses: insert a user WITHOUT stamping email_verified_at. A
// tenant-configured IdP's email assertion is not proof of ownership of the
// global mailbox (C-001), so federated JIT accounts must not be born
// "verified" — otherwise a later trusted-provider login for that address
// would auto-merge into the tenant-created account. Repos that do not
// implement this refuse federated JIT signup instead of trusting the email.
type UnverifiedUserCreator interface {
	CreateUnverifiedUserByEmail(ctx context.Context, email string, now time.Time) (User, error)
}

// ChallengeAttemptLimiter is the optional Repo capability that makes the
// challenge attempt ceiling atomic: check-and-increment in one statement so
// concurrent guesses cannot all pass the pre-increment count check (C-039).
// Repos that do not implement it keep the read-then-increment fallback.
type ChallengeAttemptLimiter interface {
	ReserveChallengeAttempt(ctx context.Context, id string, max int) (ok bool, err error)
}

type OAuthIdentity struct {
	Provider      string
	Subject       string
	Email         string
	Name          string
	EmailVerified bool
}

type OAuthProvider interface {
	Name() string

	AuthURL(state, redirectURI string) string

	Exchange(ctx context.Context, code, redirectURI string) (OAuthIdentity, error)
}

type FedProviderRow struct {
	WorkspaceID  string    `json:"workspace_id"`
	IssuerURL    string    `json:"issuer_url"`
	ClientID     string    `json:"client_id"`
	ClientSecret string    `json:"client_secret"`
	Scopes       string    `json:"scopes"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type FedOIDCProvider interface {
	Name() string

	AuthURL(state, redirectURI, verifier string) string

	Exchange(ctx context.Context, code, redirectURI, verifier string) (OAuthIdentity, error)
}

type FedResolver interface {
	Resolve(ctx context.Context, issuerURL, clientID, clientSecret, scopes string) (FedOIDCProvider, error)
}

type SessionInfo struct {
	ID         string    `json:"id"`
	IPHash     string    `json:"ip_hash"`
	UserAgent  string    `json:"user_agent"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`

	Current bool `json:"current"`

	ImpersonatedBy string `json:"impersonated_by,omitempty"`
}

package app

import (
	"context"
	"crypto/hmac"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity"
	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
)

type SessionConfig struct {
	SecretPepper string

	AllowSignup    bool
	AllowedEmails  []string
	AllowedDomains []string

	DevCode string

	Production bool

	MaxAttemptsPerIP int
	AttemptWindow    time.Duration

	// MaxFailuresPerIP caps failed password logins per IP fingerprint across
	// ALL accounts inside AttemptWindow. 0 keeps the historical behavior (no
	// cross-account ceiling). MaxAttemptsPerIP above counts per (IP, account):
	// it stops one account being brute-forced from one address, but cannot see
	// one password sprayed across many accounts, which is bounded only by a
	// webx.RateLimit the product mounts on /auth/ itself
	// (zhanoo.com walkthrough, 2026-12-13).
	//
	// Opt-in on purpose, and only behind a correctly configured
	// TRUSTED_PROXIES: the ceiling is keyed on the client IP fingerprint, and
	// when every caller collapses onto the proxy's address (no trusted proxy
	// listed) an attacker burns the ceiling for the whole site with
	// MaxFailuresPerIP bad logins per window — a login outage, not a
	// protection. devx.TrustedProxyCheck flags that deployment at boot.
	MaxFailuresPerIP int
}

func (c SessionConfig) withDefaults() SessionConfig {
	if c.Production && c.DevCode != "" {

		panic("identity: SessionConfig.Production=true but DevCode is set (I15): universal login codes must not exist in production")
	}
	if c.MaxAttemptsPerIP == 0 {
		c.MaxAttemptsPerIP = 10
	}
	if c.AttemptWindow == 0 {
		c.AttemptWindow = 15 * time.Minute
	}
	return c
}

type SessionService struct {
	repo  Repo
	mail  EmailSender
	cfg   SessionConfig
	now   Clock
	ttl   time.Duration
	hooks identity.IdentityHooks

	signupGate func() (allowed bool, domains []string)
}

func NewSessionService(repo Repo, mail EmailSender, cfg SessionConfig, sessionTTL, _ time.Duration, now Clock) *SessionService {
	return &SessionService{repo: repo, mail: mail, cfg: cfg.withDefaults(), now: now, ttl: sessionTTL}
}

func (s *SessionService) WithHooks(h identity.IdentityHooks) *SessionService {
	s.hooks = h
	return s
}

func (s *SessionService) sessionIDOf(ctx context.Context, token string) string {
	p, err := s.repo.VerifySession(ctx, token, s.now())
	if err != nil {
		slog.Warn("identity: session id lookup for AfterLogin failed", "err", err)
		return ""
	}
	if p == nil {
		return ""
	}
	return p.SessionID
}

func (s *SessionService) fireLoginFailed(ctx context.Context, email, ipHash string) {
	if s.hooks.OnLoginFailed == nil {
		return
	}
	if err := s.hooks.OnLoginFailed(ctx, email, ipHash); err != nil {
		slog.Warn("identity: OnLoginFailed hook failed", "err", err, "email", email)
	}
}

func (s *SessionService) SignupBlocked(email string) bool { return s.signupBlocked(email) }

func (s *SessionService) FireOnLoginFailed(ctx context.Context, email, ipHash string) {
	s.fireLoginFailed(ctx, email, ipHash)
}

func (s *SessionService) CompleteThirdPartyLogin(ctx context.Context, userID string, jitNew bool, ipHash, userAgent string) (*LoginResult, error) {
	user, err := s.repo.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	token, exp, err := s.repo.CreateSession(ctx, webx.SessionCreate{
		UserID: user.ID, IPHash: ipHash, UserAgent: userAgent, Now: s.now(),
	})
	if err != nil {
		return nil, err
	}

	_ = s.repo.RecordAttempt(ctx, ipHash, user.Email, true, s.now())
	res := &LoginResult{Token: token, Exp: exp, User: user, Registered: jitNew}
	if jitNew && s.hooks.AfterRegister != nil {
		if err := s.hooks.AfterRegister(ctx, user.ID); err != nil {
			slog.Error("identity: AfterRegister hook failed (third-party JIT)", "err", err, "user_id", user.ID)
			res.ProvisioningPending = true
			res.ProvisioningError = err.Error()
		}
	}
	if s.hooks.AfterLogin != nil {

		if err := s.hooks.AfterLogin(ctx, user.ID, s.sessionIDOf(ctx, token)); err != nil {
			slog.Warn("identity: AfterLogin hook failed", "err", err, "user_id", user.ID)
		}
	}
	return res, nil
}

// LoginResult is the outcome of any session-establishing call. The
// register-related flags let callers see — and recover from — the split
// between "the account exists" and "the post-commit provisioning ran"
// (ADR 0016): a half-provisioned account still logs in, and the next login
// re-fires the provisioning hook.
type LoginResult struct {
	Token string    `json:"-"`
	Exp   time.Time `json:"expires_at"`
	User  User      `json:"user"`
	// Registered reports that THIS login created the user (JIT paths, and
	// always true for password Register).
	Registered bool `json:"registered,omitempty"`
	// ProvisioningPending: post-commit AfterRegister provisioning failed —
	// the account's next login re-fires it; UIs may show "finishing setup".
	ProvisioningPending bool `json:"provisioning_pending,omitempty"`
	// ProvisioningError is in-process diagnostic detail only (never on the wire).
	ProvisioningError string `json:"-"`
}

func (s *SessionService) tooManyAttempts(ctx context.Context, ipHash, email string) (bool, error) {
	n, err := s.repo.CountRecentAttempts(ctx, ipHash, email, s.now().Add(-s.cfg.AttemptWindow))
	if err != nil {
		return false, err
	}
	return n >= s.cfg.MaxAttemptsPerIP, nil
}

// rateLimitedError builds the 429 for a tripped login/MFA limiter, including
// how long the caller should wait. The wait is the time until the OLDEST failed
// attempt leaves the sliding window — the first moment the count can drop below
// the threshold.
//
// Without this hint clients see only "too many attempts, retry later" and are
// left guessing (risk-engine field report: the login page could do nothing but
// print the English sentence). The fallback keeps the message honest if the
// earliest row cannot be read.
func (s *SessionService) rateLimitedError(ctx context.Context, ipHash, email string) error {
	const msg = "too many attempts, retry later"
	since := s.now().Add(-s.cfg.AttemptWindow)
	earliest, found, err := s.repo.EarliestRecentAttempt(ctx, ipHash, email, since)
	if err != nil || !found {
		return webx.NewRateLimited(msg)
	}
	wait := earliest.Add(s.cfg.AttemptWindow).Sub(s.now())
	if wait <= 0 {
		return webx.NewRateLimited(msg)
	}
	return webx.NewRateLimitedRetry(msg, wait)
}

// tooManyIPFailures reports whether ipHash has exhausted the cross-account
// ceiling (SessionConfig.MaxFailuresPerIP). A disabled ceiling never limits.
func (s *SessionService) tooManyIPFailures(ctx context.Context, ipHash string) (bool, error) {
	if s.cfg.MaxFailuresPerIP <= 0 {
		return false, nil
	}
	n, err := s.repo.CountRecentFailuresByIP(ctx, ipHash, s.now().Add(-s.cfg.AttemptWindow))
	if err != nil {
		return false, err
	}
	return n >= s.cfg.MaxFailuresPerIP, nil
}

// ipRateLimitedError is rateLimitedError for the per-IP ceiling: the same 429
// body, so the answer does not reveal which of the two limiters tripped, with
// the wait computed from this IP's oldest failure in the window.
func (s *SessionService) ipRateLimitedError(ctx context.Context, ipHash string) error {
	const msg = "too many attempts, retry later"
	since := s.now().Add(-s.cfg.AttemptWindow)
	earliest, found, err := s.repo.EarliestRecentFailureByIP(ctx, ipHash, since)
	if err != nil || !found {
		return webx.NewRateLimited(msg)
	}
	wait := earliest.Add(s.cfg.AttemptWindow).Sub(s.now())
	if wait <= 0 {
		return webx.NewRateLimited(msg)
	}
	return webx.NewRateLimitedRetry(msg, wait)
}

func (s *SessionService) SendCode(ctx context.Context, ipHash, rawEmail string) error {
	email := domain.NormalizeEmail(rawEmail)
	if !domain.EmailOK(email) {
		return webx.NewValidation("invalid email")
	}
	limited, err := s.tooManyAttempts(ctx, ipHash, email)
	if err != nil {
		return err
	}
	if limited {
		return s.rateLimitedError(ctx, ipHash, email)
	}
	if latest, err := s.repo.LatestPendingChallenge(ctx, email, "login_code"); err != nil {
		return err
	} else if latest != nil && s.now().Sub(latest.CreatedAt) < domain.ResendCooldown {
		return webx.NewRateLimited("please wait before requesting another code")
	}
	code, err := domain.IssueCode()
	if err != nil {
		return err
	}
	if err := s.repo.CreateChallenge(ctx, email, "login_code",
		domain.HashSecret(s.cfg.SecretPepper, code), domain.CodeExpiry(s.now())); err != nil {
		return err
	}
	return s.mail.SendLoginCode(ctx, email, code)
}

func (s *SessionService) VerifyCode(ctx context.Context, ipHash, userAgent, rawEmail, code string) (*LoginResult, error) {
	email := domain.NormalizeEmail(rawEmail)
	if !domain.EmailOK(email) {
		return nil, webx.NewValidation("invalid email")
	}

	if s.cfg.Production && s.cfg.DevCode != "" && code == s.cfg.DevCode {
		slog.Error("identity: dev code login attempted under Production (I15)", "ip_hash", ipHash)
		s.fireLoginFailed(ctx, email, ipHash)
		return nil, webx.NewUnauthenticated("invalid code")
	}

	if s.cfg.DevCode != "" && code == s.cfg.DevCode {
		// The dev code bypasses the challenge entirely (it is a local
		// development convenience), but it must not bypass the login attempt
		// limiter: an attacker who learns or guesses a non-default custom code
		// gets the same per-account brute-force budget as every other door.
		if limited, err := s.tooManyAttempts(ctx, ipHash, email); err != nil {
			return nil, err
		} else if limited {
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, s.rateLimitedError(ctx, ipHash, email)
		}
	} else {
		if !domain.CodeOK(code) {
			_ = s.repo.RecordAttempt(ctx, ipHash, email, false, s.now())
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, webx.NewValidation("invalid code format")
		}
		ch, err := s.repo.LatestPendingChallenge(ctx, email, "login_code")
		if err != nil {
			return nil, err
		}
		now := s.now()
		if ch == nil || now.After(ch.ExpiresAt) {
			_ = s.repo.RecordAttempt(ctx, ipHash, email, false, now)
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, webx.NewUnauthenticated("code expired or not found")
		}
		atomicAttempts := false
		if limiter, ok := s.repo.(ChallengeAttemptLimiter); ok {
			reserved, err := limiter.ReserveChallengeAttempt(ctx, ch.ID, domain.CodeMaxTries)
			if err != nil {
				return nil, err
			}
			if !reserved {
				_ = s.repo.RecordAttempt(ctx, ipHash, email, false, now)
				s.fireLoginFailed(ctx, email, ipHash)
				return nil, webx.NewUnauthenticated("too many attempts")
			}
			atomicAttempts = true
		} else if ch.Attempts >= domain.CodeMaxTries {
			_ = s.repo.RecordAttempt(ctx, ipHash, email, false, now)
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, webx.NewUnauthenticated("too many attempts")
		}

		if !hmac.Equal([]byte(ch.SecretHash), []byte(domain.HashSecret(s.cfg.SecretPepper, code))) {
			if !atomicAttempts {
				_ = s.repo.IncChallengeAttempts(ctx, ch.ID)
			}
			_ = s.repo.RecordAttempt(ctx, ipHash, email, false, now)
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, webx.NewUnauthenticated("code mismatch")
		}
		if err := s.repo.ConsumeChallenge(ctx, ch.ID); err != nil {
			if errors.Is(err, ErrNotFound) {
				// Concurrent double-submit lost the consume race: answer the
				// same 401 as an expired/used code, not an unmapped 500.
				return nil, webx.NewUnauthenticated("code expired or not found")
			}
			return nil, err
		}
	}

	if s.signupBlocked(email) {
		if _, exists, err := s.repo.GetUserByEmail(ctx, email); err != nil {
			return nil, err
		} else if !exists {
			s.fireLoginFailed(ctx, email, ipHash)
			return nil, webx.NewForbidden("signup is not open for this email")
		}
	}

	// JIT detection is unconditional so LoginResult.Registered is truthful
	// even when no hooks are wired (one indexed lookup per code login).
	_, existed, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	jitNew := !existed
	user, err := s.repo.UpsertUserByEmail(ctx, email, s.now())
	if err != nil {
		return nil, err
	}
	if user.Status != "active" {
		return nil, webx.NewForbidden("account disabled")
	}
	token, exp, err := s.repo.CreateSession(ctx, webx.SessionCreate{
		UserID: user.ID, IPHash: ipHash, UserAgent: userAgent, Now: s.now(),
	})
	if err != nil {
		return nil, err
	}
	_ = s.repo.RecordAttempt(ctx, ipHash, email, true, s.now())

	res := &LoginResult{Token: token, Exp: exp, User: user, Registered: jitNew}
	if jitNew && s.hooks.AfterRegister != nil {
		if err := s.hooks.AfterRegister(ctx, user.ID); err != nil {
			slog.Error("identity: AfterRegister hook failed (JIT code login)", "err", err, "user_id", user.ID)
			res.ProvisioningPending = true
			res.ProvisioningError = err.Error()
		}
	}
	if s.hooks.AfterLogin != nil {

		if err := s.hooks.AfterLogin(ctx, user.ID, s.sessionIDOf(ctx, token)); err != nil {
			slog.Warn("identity: AfterLogin hook failed", "err", err, "user_id", user.ID)
		}
	}
	return res, nil
}

// defaultDisplayName derives the display name Register uses when the optional
// display_name is empty or whitespace-only: the email local part normalized
// to the 1..100-rune display-name contract (same rule as JIT provisioning).
func defaultDisplayName(email string) string {
	local := email
	if at := strings.IndexByte(email, '@'); at >= 0 {
		local = email[:at]
	}
	name, ok := domain.NormalizeDisplayName(local)
	if ok {
		return name
	}
	r := []rune(name)
	if len(r) > domain.DisplayNameMaxLen {
		r = r[:domain.DisplayNameMaxLen]
	}
	return string(r)
}

func (s *SessionService) Register(ctx context.Context, ipHash, userAgent, rawEmail, password, displayName string) (*LoginResult, error) {
	email := domain.NormalizeEmail(rawEmail)
	if !domain.EmailOK(email) {
		return nil, webx.NewValidation("invalid email")
	}
	if !domain.PasswordOK(password) {
		return nil, webx.NewValidation("password too weak (need 10+ chars, 3 of 4 character kinds)")
	}

	displayName, ok := domain.NormalizeDisplayName(displayName)
	if !ok {
		if displayName != "" {
			return nil, webx.NewValidation("display_name must be at most 100 characters after trim")
		}
		// display_name is optional on the registration form: default to the
		// email local part, matching the JIT naming rule (C-059).
		displayName = defaultDisplayName(email)
	}
	if s.signupBlocked(email) {
		return nil, webx.NewForbidden("signup is not open for this email")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	var user User
	if s.hooks.OnRegisterTx != nil {

		err = s.repo.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			user, err = s.repo.CreateUserWithPasswordTx(ctx, tx, email, hash, displayName)
			if err != nil {
				return err
			}
			return s.hooks.OnRegisterTx(ctx, tx, user.ID)
		})
	} else {
		user, err = s.repo.CreateUserWithPassword(ctx, email, hash, displayName)
	}
	if err != nil {
		if errors.Is(err, ErrDuplicate) {
			return nil, webx.NewConflict("email already registered")
		}
		return nil, err
	}

	token, exp, err := s.repo.CreateSession(ctx, webx.SessionCreate{
		UserID: user.ID, IPHash: ipHash, UserAgent: userAgent, Now: s.now(),
		PasswordConfirmed: true,
	})
	if err != nil {
		return nil, err
	}
	// Post-commit provisioning is decoupled from the creation transaction
	// (ADR 0016): a failure here leaves a live, logged-in account flagged
	// for convergence on the next login instead of a rolled-back registration.
	res := &LoginResult{Token: token, Exp: exp, User: user, Registered: true}
	if s.hooks.AfterRegister != nil {
		if err := s.hooks.AfterRegister(ctx, user.ID); err != nil {
			slog.Error("identity: AfterRegister hook failed (password register)", "err", err, "user_id", user.ID)
			res.ProvisioningPending = true
			res.ProvisioningError = err.Error()
		}
	}
	return res, nil
}

func (s *SessionService) LoginWithPassword(ctx context.Context, ipHash, userAgent, rawEmail, password string) (*LoginResult, error) {
	email := domain.NormalizeEmail(rawEmail)
	// The cross-account ceiling is checked ahead of every RecordAttempt below:
	// an IP already over it is answered without appending another row, so a
	// spraying address cannot grow login_attempt for the rest of the window.
	// (Disabled ceiling = no query, the historical path byte for byte.)
	if limited, err := s.tooManyIPFailures(ctx, ipHash); err != nil {
		return nil, err
	} else if limited {
		s.fireLoginFailed(ctx, email, ipHash)
		return nil, s.ipRateLimitedError(ctx, ipHash)
	}
	if !domain.EmailOK(email) || password == "" {
		_ = s.repo.RecordAttempt(ctx, ipHash, email, false, s.now())
		s.fireLoginFailed(ctx, email, ipHash)
		return nil, webx.NewValidation("invalid credentials")
	}
	if limited, err := s.tooManyAttempts(ctx, ipHash, email); err != nil {
		return nil, err
	} else if limited {
		s.fireLoginFailed(ctx, email, ipHash)
		return nil, s.rateLimitedError(ctx, ipHash, email)
	}
	user, exists, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}

	hash := user.PasswordHash
	if !exists {
		hash = dummyPHC()
	}
	if !exists || user.Status != "active" || !VerifyPassword(password, hash) {
		_ = s.repo.RecordAttempt(ctx, ipHash, email, false, s.now())
		s.fireLoginFailed(ctx, email, ipHash)
		return nil, webx.NewUnauthenticated("invalid credentials")
	}
	token, exp, err := s.repo.CreateSession(ctx, webx.SessionCreate{
		UserID: user.ID, IPHash: ipHash, UserAgent: userAgent, Now: s.now(),
		PasswordConfirmed: true,
	})
	if err != nil {
		return nil, err
	}
	_ = s.repo.RecordAttempt(ctx, ipHash, email, true, s.now())
	if s.hooks.AfterLogin != nil {

		if err := s.hooks.AfterLogin(ctx, user.ID, s.sessionIDOf(ctx, token)); err != nil {
			slog.Warn("identity: AfterLogin hook failed", "err", err, "user_id", user.ID)
		}
	}
	return &LoginResult{Token: token, Exp: exp, User: user}, nil
}

// ConfirmPassword re-verifies the caller's password and stamps the current
// session (step-up). It backs the two-phase protocol of
// webx.RequireRecentAuth: 403 E_REAUTH_REQUIRED → confirm here → retry the
// original request. Failed confirmations go through the same attempt limiter
// as login (a hijacked session must not brute-force the password).
func (s *SessionService) ConfirmPassword(ctx context.Context, ipHash string, p *webx.Principal, password string) (time.Time, error) {
	user, err := s.repo.GetUser(ctx, p.UserID)
	if err != nil {
		return time.Time{}, err
	}
	if user.PasswordHash == "" {
		return time.Time{}, webx.NewValidation("account has no password; set one with change-password before confirming")
	}
	if limited, err := s.tooManyAttempts(ctx, ipHash, user.Email); err != nil {
		return time.Time{}, err
	} else if limited {
		s.fireLoginFailed(ctx, user.Email, ipHash)
		return time.Time{}, s.rateLimitedError(ctx, ipHash, user.Email)
	}
	if password == "" || !VerifyPassword(password, user.PasswordHash) {
		_ = s.repo.RecordAttempt(ctx, ipHash, user.Email, false, s.now())
		s.fireLoginFailed(ctx, user.Email, ipHash)
		return time.Time{}, webx.NewUnauthenticated("invalid password")
	}
	now := s.now()
	if err := s.repo.ConfirmSessionPassword(ctx, p.SessionID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			return time.Time{}, webx.NewUnauthenticated("session no longer valid")
		}
		return time.Time{}, err
	}
	return now, nil
}

func (s *SessionService) ChangePassword(ctx context.Context, ipHash string, p *webx.Principal, oldPassword, newPassword string) (*LoginResult, error) {
	user, err := s.repo.GetUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	// Passwordless accounts (OAuth / email-code / provisioned JIT) have no
	// old password to verify: ChangePassword is their only way to set an
	// initial password (which in turn unlocks confirm-password step-up), so
	// the old-password check and its limiter apply only when a password exists.
	if user.PasswordHash != "" {
		if limited, err := s.tooManyAttempts(ctx, ipHash, user.Email); err != nil {
			return nil, err
		} else if limited {
			s.fireLoginFailed(ctx, user.Email, ipHash)
			return nil, s.rateLimitedError(ctx, ipHash, user.Email)
		}
		if !VerifyPassword(oldPassword, user.PasswordHash) {
			_ = s.repo.RecordAttempt(ctx, ipHash, user.Email, false, s.now())
			s.fireLoginFailed(ctx, user.Email, ipHash)
			return nil, webx.NewUnauthenticated("current password is incorrect")
		}
		if newPassword == oldPassword {
			return nil, webx.NewValidation("new password must differ from the current password")
		}
	}
	if !domain.PasswordOK(newPassword) {
		return nil, webx.NewValidation("new password too weak")
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetPasswordHash(ctx, user.ID, hash, s.now()); err != nil {
		return nil, err
	}
	if err := s.repo.RevokeAllUserSessions(ctx, user.ID); err != nil {
		return nil, err
	}
	_ = s.repo.RecordAttempt(ctx, ipHash, user.Email, true, s.now())
	token, exp, err := s.repo.CreateSession(ctx, webx.SessionCreate{
		UserID: user.ID, Now: s.now(),
		PasswordConfirmed: true,
	})
	if err != nil {
		return nil, err
	}
	if s.hooks.AfterPasswordChange != nil {

		if err := s.hooks.AfterPasswordChange(ctx, user.ID); err != nil {
			slog.Warn("identity: AfterPasswordChange hook failed", "err", err, "user_id", user.ID)
		}
	}
	return &LoginResult{Token: token, Exp: exp, User: user}, nil
}

func (s *SessionService) Me(ctx context.Context, p *webx.Principal) (User, error) {
	u, err := s.repo.GetUser(ctx, p.UserID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return User{}, webx.NewUnauthenticated("session no longer valid")
		}
		return User{}, err
	}
	return u, nil
}

func (s *SessionService) UpdateProfile(ctx context.Context, p *webx.Principal, displayName, avatarURL string) (User, error) {

	displayName, ok := domain.NormalizeDisplayName(displayName)
	if !ok {
		return User{}, webx.NewValidation("display_name must be 1-100 characters after trim")
	}

	avatarURL = strings.TrimSpace(avatarURL)
	if !domain.AvatarURLOK(avatarURL) {
		return User{}, webx.NewValidation("avatar_url must be empty or an http(s) URL of at most 2048 characters")
	}
	return s.repo.UpdateProfile(ctx, p.UserID, displayName, avatarURL)
}

func (s *SessionService) Logout(ctx context.Context, token string) error {
	return s.repo.RevokeSession(ctx, token)
}

func (s *SessionService) ListSessions(ctx context.Context, p *webx.Principal) ([]SessionInfo, error) {
	return s.repo.ListUserSessions(ctx, p.UserID)
}

func (s *SessionService) RevokeSessionByID(ctx context.Context, p *webx.Principal, sessionID string) error {
	if err := s.repo.RevokeUserSessionByID(ctx, p.UserID, sessionID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("session not found")
		}
		return err
	}
	return nil
}

func (s *SessionService) RevokeAllSessions(ctx context.Context, p *webx.Principal) error {
	return s.repo.RevokeAllUserSessions(ctx, p.UserID)
}

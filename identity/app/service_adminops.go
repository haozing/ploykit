package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
)

func (s *AccountService) ResetPasswordFor(ctx context.Context, targetUserID string) error {
	u, err := s.repo.GetUser(ctx, targetUserID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("user not found")
		}
		return err
	}
	return s.RequestPasswordReset(ctx, u.Email)
}

func (s *AccountService) ResendVerificationFor(ctx context.Context, email string) error {
	u, ok, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return err
	}
	if !ok {
		return webx.NewNotFound("user not found")
	}
	if u.EmailVerified {
		return webx.NewConflict("email already verified")
	}
	if ch, err := s.repo.LatestPendingChallenge(ctx, email, kindVerifyLink); err != nil {
		return err
	} else if ch != nil && s.now().Sub(ch.CreatedAt) < linkCooldown {
		return webx.NewRateLimited("too many requests, retry later")
	}
	token, err := domain.MintLinkToken()
	if err != nil {
		return err
	}
	if err := s.repo.CreateChallenge(ctx, email, kindVerifyLink,
		domain.HashSecret(s.cfg.SecretPepper, token), s.now().Add(domain.VerifyLinkTTL)); err != nil {
		return err
	}
	link := fmt.Sprintf("%s/verify-email?email=%s&token=%s", s.cfg.LinkBaseURL, url.QueryEscape(email), token)
	return s.mail.SendEmailVerification(ctx, email, link)
}

func (s *AccountService) MarkVerified(ctx context.Context, targetUserID string) error {
	return s.repo.SetEmailVerified(ctx, targetUserID, s.now())
}

func (s *AccountService) DeleteAccountFor(ctx context.Context, actor *webx.Principal, targetUserID string) error {
	err := s.repo.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return s.repo.SoftDeleteUserTx(ctx, tx, targetUserID, s.now())
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("account not found")
		}
		return err
	}
	if s.auditor != nil && actor != nil {
		s.auditor.Record(ctx, nil, actor, "account.deleted", "user", targetUserID,
			map[string]any{"via": "admin"})
	}
	return nil
}

func (s *SessionService) ListSessionsFor(ctx context.Context, targetUserID string) ([]SessionInfo, error) {
	return s.repo.ListUserSessions(ctx, targetUserID)
}

func (s *SessionService) RevokeSessionByIDFor(ctx context.Context, targetUserID, sessionID string) error {
	if err := s.repo.RevokeUserSessionByID(ctx, targetUserID, sessionID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("session not found")
		}
		return err
	}
	return nil
}

func (s *SessionService) RevokeAllSessionsFor(ctx context.Context, targetUserID string) error {
	return s.repo.RevokeAllUserSessions(ctx, targetUserID)
}

func (s *TokenService) ListPATsFor(ctx context.Context, targetUserID string) ([]PAT, error) {
	return s.repo.ListPATs(ctx, targetUserID)
}

func (s *TokenService) RevokePATFor(ctx context.Context, targetUserID, patID string) error {
	if err := s.repo.RevokePAT(ctx, targetUserID, patID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("token not found")
		}
		return err
	}
	return nil
}

// validateAdminCreateInput applies the shared provisioning rules for both
// AdminCreateUser and CreateFirstAdmin: email normalization/validation,
// password strength (domain.PasswordOK), display-name normalization and the
// password hash (argon2id PHC; plaintext is never stored).
func validateAdminCreateInput(rawEmail, displayName, initialPassword string) (email, name, hash string, err error) {
	email = domain.NormalizeEmail(rawEmail)
	if !domain.EmailOK(email) {
		return "", "", "", webx.NewValidation("invalid email")
	}
	if !domain.PasswordOK(initialPassword) {
		return "", "", "", webx.NewValidation("password too weak (need 10+ chars, 3 of 4 character kinds)")
	}
	name, ok := domain.NormalizeDisplayName(displayName)
	if !ok {
		return "", "", "", webx.NewValidation("display_name must be 1-100 characters after trim")
	}
	hash, err = HashPassword(initialPassword)
	if err != nil {
		return "", "", "", err
	}
	return email, name, hash, nil
}

// afterAdminCreate runs the post-commit half of an admin provisioning path:
// AfterRegister (ADR 0016: logged at ERROR, never un-creates the user) and
// the platform audit record when an actor principal is present.
func (s *AccountService) afterAdminCreate(ctx context.Context, actor *webx.Principal, email string, user User) {
	if s.identityHooks.AfterRegister != nil {
		if err := s.identityHooks.AfterRegister(ctx, user.ID); err != nil {
			slog.Error("identity: AfterRegister hook failed (admin create)", "err", err, "user_id", user.ID)
		}
	}
	if s.auditor != nil && actor != nil {
		s.auditor.Record(ctx, nil, actor, "admin.user_create", "user", user.ID,
			map[string]any{"email": email})
	}
}

// AdminCreateUser provisions a user from the admin surface (aifengkong #1):
// no email is sent, no session is established, and the signup gate does not
// apply — this is the no-SMTP / invite-only provisioning path self-service
// Register cannot express. The initial password is chosen by the caller
// (typically generated, shown to the admin exactly once); the framework only
// hashes and stores it. Fires OnRegisterTx transactionally so products can
// bind roles inside the same tx (a failed bind rolls the user back), then
// AfterRegister after commit — a provisioning failure there is logged at
// ERROR but never un-creates the user (ADR 0016).
func (s *AccountService) AdminCreateUser(ctx context.Context, actor *webx.Principal, rawEmail, displayName, initialPassword string) (User, error) {
	email, name, hash, err := validateAdminCreateInput(rawEmail, displayName, initialPassword)
	if err != nil {
		return User{}, err
	}
	var user User
	err = s.repo.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		user, e = s.repo.CreateUserWithPasswordTx(ctx, tx, email, hash, name)
		if e != nil {
			return e
		}
		// OnRegisterTx runs inside the tx on purpose: role binding in the
		// hook shares the create's atomicity (a failed bind rolls back the user).
		if s.identityHooks.OnRegisterTx != nil {
			return s.identityHooks.OnRegisterTx(ctx, tx, user.ID)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrDuplicate) {
			return User{}, webx.NewConflict("email already registered")
		}
		return User{}, err
	}
	s.afterAdminCreate(ctx, actor, email, user)
	return user, nil
}

// CreateFirstAdmin is the atomic zero-to-one platform-admin bootstrap used by
// offline provisioning (`app admin create --admin`): it creates the account
// and — only when no platform admin exists yet — promotes it inside the SAME
// transaction. Concurrent callers are serialized by the transaction-scoped
// advisory lock in CreateFirstAdminTx, so exactly one caller observes zero
// admins and is promoted; the others still create ordinary users
// (promoted=false) instead of failing (a racing provisioning command should
// not turn a healthy account into a 409). Duplicate email keeps
// AdminCreateUser's 409 mapping.
//
// Fires OnRegisterTx inside the transaction (error rolls back user +
// promotion), AfterRegister after commit (log-only) and audits
// admin.user_create when actor is non-nil.
func (s *AccountService) CreateFirstAdmin(ctx context.Context, actor *webx.Principal, rawEmail, displayName, initialPassword string) (User, bool, error) {
	email, name, hash, err := validateAdminCreateInput(rawEmail, displayName, initialPassword)
	if err != nil {
		return User{}, false, err
	}
	var (
		user     User
		promoted bool
	)
	err = s.repo.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		user, promoted, e = s.CreateFirstAdminTx(ctx, tx, email, hash, name)
		if e != nil {
			return e
		}
		if s.identityHooks.OnRegisterTx != nil {
			return s.identityHooks.OnRegisterTx(ctx, tx, user.ID)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrDuplicate) {
			return User{}, false, webx.NewConflict("email already registered")
		}
		return User{}, false, err
	}
	s.afterAdminCreate(ctx, actor, email, user)
	return user, promoted, nil
}

// EnsureAdminOutcome is the machine-distinguishable result of
// EnsurePlatformAdmin (used by the idempotent `app admin ensure` bootstrap).
type EnsureAdminOutcome string

const (
	// EnsureAdminCreated means the account did not exist, no platform admin
	// existed, and this call created and promoted it (the 0→1 bootstrap).
	EnsureAdminCreated EnsureAdminOutcome = "created_admin"
	// EnsureAdminAlreadyAdmin means the email already belongs to a platform
	// admin; nothing was changed.
	EnsureAdminAlreadyAdmin EnsureAdminOutcome = "existing_admin"
	// EnsureAdminExistingUser means the email already belongs to an ordinary
	// user; the account was not promoted and its password was not changed.
	EnsureAdminExistingUser EnsureAdminOutcome = "existing_user"
	// EnsureAdminOtherAdminExists means the email has no account, but another
	// platform admin already exists; nothing was created (never silently
	// provisions an ordinary account behind the caller's back).
	EnsureAdminOtherAdminExists EnsureAdminOutcome = "other_admin_exists"
)

// EnsurePlatformAdmin is the idempotent bootstrap behind `app admin ensure`:
// it guarantees the site has a platform admin for rawEmail without creating
// stray ordinary accounts. Unlike CreateFirstAdmin it never creates a user
// when another platform admin already exists, and unlike AdminCreateUser it
// treats an existing platform admin as success. It returns a distinct outcome
// for every state so callers can branch on a machine-readable value instead
// of parsing prose:
//
//   - no account + zero platform admins -> create + promote (created_admin)
//   - email is already a platform admin  -> no change (existing_admin)
//   - email is an ordinary user          -> no change (existing_user)
//   - email absent + admins exist        -> no create (other_admin_exists)
//
// Creation is serialized by the same pg_advisory_xact_lock as CreateFirstAdmin
// so concurrent ensures cannot both create admins. Existing-account outcomes
// do not validate or use the supplied password (the CLI still requires one so
// the command line stays uniform; it is hashed only when a create is needed).
// On create it fires OnRegisterTx inside the transaction and AfterRegister /
// audit after commit, exactly like CreateFirstAdmin.
func (s *AccountService) EnsurePlatformAdmin(ctx context.Context, actor *webx.Principal, rawEmail, displayName, initialPassword string) (User, EnsureAdminOutcome, error) {
	email := domain.NormalizeEmail(rawEmail)
	if !domain.EmailOK(email) {
		return User{}, "", webx.NewValidation("invalid email")
	}
	// Fast path for an existing account: classify without hashing/creating.
	if u, ok, err := s.repo.GetUserByEmail(ctx, email); err != nil {
		return User{}, "", err
	} else if ok {
		if u.IsPlatformAdmin {
			return u, EnsureAdminAlreadyAdmin, nil
		}
		return u, EnsureAdminExistingUser, nil
	}

	_, name, hash, err := validateAdminCreateInput(email, displayName, initialPassword)
	if err != nil {
		return User{}, "", err
	}
	var (
		user       User
		created    bool
		skipCreate bool
	)
	err = s.repo.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := s.repo.LockFirstAdminTx(ctx, tx); err != nil {
			return err
		}
		admins, err := s.repo.CountPlatformAdminsTx(ctx, tx)
		if err != nil {
			return err
		}
		if admins > 0 {
			skipCreate = true
			return nil
		}
		u, err := s.repo.CreateUserWithPasswordTx(ctx, tx, email, hash, name)
		if err != nil {
			return err
		}
		if err := s.repo.SetPlatformAdminTx(ctx, tx, u.ID); err != nil {
			return err
		}
		u.IsPlatformAdmin = true
		user = u
		created = true
		if s.identityHooks.OnRegisterTx != nil {
			return s.identityHooks.OnRegisterTx(ctx, tx, u.ID)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrDuplicate) {
			// The account appeared concurrently (e.g. registration or a racing
			// ensure): classify it without having created anything.
			u, ok, gerr := s.repo.GetUserByEmail(ctx, email)
			if gerr != nil {
				return User{}, "", gerr
			}
			if ok {
				if u.IsPlatformAdmin {
					return u, EnsureAdminAlreadyAdmin, nil
				}
				return u, EnsureAdminExistingUser, nil
			}
		}
		return User{}, "", err
	}
	if created {
		s.afterAdminCreate(ctx, actor, email, user)
		return user, EnsureAdminCreated, nil
	}
	if skipCreate {
		// Another admin exists; re-check the email in case a concurrent caller
		// created this exact account while we waited for the lock.
		u, ok, err := s.repo.GetUserByEmail(ctx, email)
		if err != nil {
			return User{}, "", err
		}
		if ok {
			if u.IsPlatformAdmin {
				return u, EnsureAdminAlreadyAdmin, nil
			}
			return u, EnsureAdminExistingUser, nil
		}
		return User{}, EnsureAdminOtherAdminExists, nil
	}
	return User{}, "", errors.New("identity: ensure platform admin produced no outcome")
}

// CreateFirstAdminTx is the transaction-scoped core of CreateFirstAdmin. The
// caller owns the transaction: inputs are already normalized/validated and
// passwordHash is already hashed; the caller also fires OnRegisterTx, maps
// ErrDuplicate and runs the post-commit hooks. It takes the advisory lock,
// counts platform admins, inserts the user and — when the count was zero —
// promotes that user in the same transaction; promoted reports whether this
// call performed the 0→1 promotion.
func (s *AccountService) CreateFirstAdminTx(ctx context.Context, tx pgx.Tx, email, passwordHash, displayName string) (User, bool, error) {
	if err := s.repo.LockFirstAdminTx(ctx, tx); err != nil {
		return User{}, false, err
	}
	admins, err := s.repo.CountPlatformAdminsTx(ctx, tx)
	if err != nil {
		return User{}, false, err
	}
	user, err := s.repo.CreateUserWithPasswordTx(ctx, tx, email, passwordHash, displayName)
	if err != nil {
		return User{}, false, err
	}
	promoted := admins == 0
	if promoted {
		if err := s.repo.SetPlatformAdminTx(ctx, tx, user.ID); err != nil {
			return User{}, false, err
		}
		user.IsPlatformAdmin = true
	}
	return user, promoted, nil
}

// AdminSetPassword sets a target user's password directly from the admin
// surface (aifengkong #2): hash + store + revoke every session of that user +
// audit. No email is involved (the enterprise intranet path); the new
// password is caller-generated and shown to the admin exactly once. Whether a
// platform-admin target may be reset is the caller's policy decision.
func (s *AccountService) AdminSetPassword(ctx context.Context, actor *webx.Principal, targetUserID, newPassword string) error {
	if _, err := s.repo.GetUser(ctx, targetUserID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("user not found")
		}
		return err
	}
	if !domain.PasswordOK(newPassword) {
		return webx.NewValidation("password too weak (need 10+ chars, 3 of 4 character kinds)")
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.repo.SetPasswordHash(ctx, targetUserID, hash, s.now()); err != nil {
		return err
	}
	if err := s.repo.RevokeAllUserSessions(ctx, targetUserID); err != nil {
		return err
	}
	if s.auditor != nil && actor != nil {
		s.auditor.Record(ctx, nil, actor, "admin.user_set_password", "user", targetUserID, nil)
	}
	return nil
}

// ListUsersByIDs batch-resolves users for display echo (aifengkong #7): the
// created_by audit-trail rendering every admin surface needs. Missing ids are
// skipped (a stale reference renders as absent, not as an error).
func (s *AccountService) ListUsersByIDs(ctx context.Context, ids []string) ([]User, error) {
	if len(ids) == 0 {
		return []User{}, nil
	}
	return s.repo.ListUsersByIDs(ctx, ids)
}

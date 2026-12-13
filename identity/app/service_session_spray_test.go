package app_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/webx"
)

// sprayRepo is fakeRepo with the SQL limiter's actual grouping. The shared
// fake counts failures globally (fine for the single-account tests, where
// every failure shares one (IP, account) pair); a spray crosses accounts, so
// these tests need failures counted per (ipHash, identity) and per ipHash the
// way login_attempt's (ip_hash, identity, created_at) index does.
type sprayRepo struct {
	*fakeRepo
	pair map[string]int
	ip   map[string]int
}

func newSprayRepo(users ...app.User) *sprayRepo {
	return &sprayRepo{fakeRepo: newFakeRepo(users...), pair: map[string]int{}, ip: map[string]int{}}
}

func (s *sprayRepo) RecordAttempt(_ context.Context, ipHash, identity string, success bool, _ time.Time) error {
	if !success {
		s.pair[ipHash+"\x00"+identity]++
		s.ip[ipHash]++
	}
	s.attemptLog = append(s.attemptLog, success)
	return nil
}

func (s *sprayRepo) CountRecentAttempts(_ context.Context, ipHash, identity string, _ time.Time) (int, error) {
	return s.pair[ipHash+"\x00"+identity], nil
}

func (s *sprayRepo) EarliestRecentAttempt(_ context.Context, ipHash, identity string, since time.Time) (time.Time, bool, error) {
	if s.pair[ipHash+"\x00"+identity] == 0 || frozen.Before(since) {
		return time.Time{}, false, nil
	}
	return frozen, true, nil
}

func (s *sprayRepo) CountRecentFailuresByIP(_ context.Context, ipHash string, _ time.Time) (int, error) {
	return s.ip[ipHash], nil
}

func (s *sprayRepo) EarliestRecentFailureByIP(_ context.Context, ipHash string, since time.Time) (time.Time, bool, error) {
	if s.ip[ipHash] == 0 || frozen.Before(since) {
		return time.Time{}, false, nil
	}
	return frozen, true, nil
}

var sprayEmails = []string{
	"a0@example.com", "a1@example.com", "a2@example.com",
	"a3@example.com", "a4@example.com", "a5@example.com",
}

// sprayUsersOnce hashes the spray fixtures exactly once for the whole file.
// Argon2id is deliberately expensive (~80ms a hash here), and every subtest
// builds its own fresh fake repo — re-deriving six hashes per subtest spent
// five seconds proving the same thing. The slice is shared read-only:
// newFakeRepo only copies the values into its maps.
var sprayUsersOnce = sync.OnceValue(func() []app.User {
	users := make([]app.User, 0, len(sprayEmails))
	for i, email := range sprayEmails {
		h, err := app.HashPassword("RightPassword123!" + string(rune('a'+i)))
		if err != nil {
			panic("hashing the spray fixture: " + err.Error())
		}
		users = append(users, app.User{ID: "u-" + email, Email: email, Status: "active", PasswordHash: h})
	}
	return users
})

func sprayUsers(t *testing.T) []app.User {
	t.Helper()
	return sprayUsersOnce()
}

// newSpraySvc builds the session service against the spray fake; maxPerIP is
// SessionConfig.MaxFailuresPerIP (0 = the historical no-ceiling behavior).
// Every call returns a fresh repo, so no counter outlives its subtest.
func newSpraySvc(t *testing.T, maxPerIP int) *app.SessionService {
	t.Helper()
	return app.NewSessionService(newSprayRepo(sprayUsers(t)...), &fakeMail{},
		app.SessionConfig{SecretPepper: "p", MaxFailuresPerIP: maxPerIP},
		time.Hour, 0, func() time.Time { return frozen })
}

func statusOf(t *testing.T, err error) *webx.Error {
	t.Helper()
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	return we
}

// attempt performs one password login and returns only its error.
func attempt(svc *app.SessionService, ipHash, email, password string) error {
	_, err := svc.LoginWithPassword(context.Background(), ipHash, "ua", email, password)
	return err
}

// The per-(IP, account) limiter stops one account being brute-forced from one
// address, but a spray — one password across many accounts — never crosses its
// threshold. That is the gap SessionConfig.MaxFailuresPerIP closes
// (zhanoo.com walkthrough, 2026-12-13: password login was the only door).
func TestLoginWithPassword_SprayAcrossAccounts(t *testing.T) {
	t.Run("no ceiling (the default): thirty failures across six accounts are all plain 401s", func(t *testing.T) {
		f := newSprayRepo(sprayUsers(t)...)
		svc := app.NewSessionService(f, &fakeMail{}, app.SessionConfig{SecretPepper: "p"},
			time.Hour, 0, func() time.Time { return frozen })

		for round := 0; round < 5; round++ {
			for _, email := range sprayEmails {
				we := statusOf(t, attempt(svc, "attacker-ip", email, "WrongPass123!"))
				assert.Equal(t, http.StatusUnauthorized, we.Status, "round %d %s", round, email)
			}
		}
		assert.Len(t, f.attemptLog, 30, "every spray attempt is recorded")
	})

	t.Run("ceiling: the failure past it is 429 with a retry hint, whichever account it names", func(t *testing.T) {
		f := newSprayRepo(sprayUsers(t)...)
		svc := app.NewSessionService(f, &fakeMail{}, app.SessionConfig{SecretPepper: "p", MaxFailuresPerIP: 20},
			time.Hour, 0, func() time.Time { return frozen })

		for i := 0; i < 20; i++ {
			email := sprayEmails[i%len(sprayEmails)]
			assert.Equal(t, http.StatusUnauthorized,
				statusOf(t, attempt(svc, "attacker-ip", email, "WrongPass123!")).Status,
				"failure %d (%s) is under the ceiling", i+1, email)
		}

		we := statusOf(t, attempt(svc, "attacker-ip", sprayEmails[2], "WrongPass123!"))
		assert.Equal(t, http.StatusTooManyRequests, we.Status)
		assert.Equal(t, webx.CodeRateLimited, we.Code)
		assert.Equal(t, 15*time.Minute, we.RetryAfter, "wait = window - age of the IP's oldest failure")
		assert.Len(t, f.attemptLog, 20, "an over-ceiling IP is answered without appending another row")
	})

	t.Run("the ceiling does not loosen the per-account limit, and the two 429s read identically", func(t *testing.T) {
		f := newSprayRepo(sprayUsers(t)...)
		svc := app.NewSessionService(f, &fakeMail{}, app.SessionConfig{SecretPepper: "p", MaxFailuresPerIP: 100},
			time.Hour, 0, func() time.Time { return frozen })

		var pairLimited *webx.Error
		for i := 0; i < 11; i++ {
			err := attempt(svc, "pair-ip", sprayEmails[0], "WrongPass123!")
			if i == 10 {
				pairLimited = statusOf(t, err)
			}
		}
		require.Equal(t, http.StatusTooManyRequests, pairLimited.Status,
			"ten failures on one account trip the per-(IP, account) limit long before a ceiling of 100")

		// Seed the per-IP counter directly instead of spraying 100 live
		// attempts: round-robin spraying stops recording rows at the
		// per-account limit (10 per pair, ~17 rounds over six accounts), so
		// the live path would never reach a ceiling of 100 — the comparison
		// would silently be pair-limit against pair-limit.
		f.ip["ceiling-ip"] = 100
		rowsBefore := len(f.attemptLog)
		ceilingLimited := statusOf(t, attempt(svc, "ceiling-ip", sprayEmails[0], "WrongPass123!"))
		require.Equal(t, http.StatusTooManyRequests, ceilingLimited.Status)
		assert.Equal(t, 0, f.pair["ceiling-ip\x00"+sprayEmails[0]],
			"the pair counter is empty: only the per-IP ceiling can have answered")
		assert.Len(t, f.attemptLog, rowsBefore, "the over-ceiling answer did not append a row")

		// Which limiter answered is not the caller's business: same status,
		// code, message and hint shape.
		assert.Equal(t, pairLimited.Status, ceilingLimited.Status)
		assert.Equal(t, pairLimited.Code, ceilingLimited.Code)
		assert.Equal(t, pairLimited.Message, ceilingLimited.Message)
		assert.Equal(t, pairLimited.RetryAfter, ceilingLimited.RetryAfter)
	})

	t.Run("another address is untouched: the ceiling is per IP fingerprint", func(t *testing.T) {
		svc := newSpraySvc(t, 5)
		for i := 0; i < 5; i++ {
			_ = attempt(svc, "attacker-ip", sprayEmails[i], "WrongPass123!")
		}
		require.Equal(t, http.StatusTooManyRequests,
			statusOf(t, attempt(svc, "attacker-ip", sprayEmails[0], "WrongPass123!")).Status)

		res, err := svc.LoginWithPassword(context.Background(), "victim-ip", "ua", sprayEmails[1], "RightPassword123!b")
		require.NoError(t, err, "a different address with the right password still logs in")
		assert.Equal(t, "sess-token", res.Token)
	})

	t.Run("an over-ceiling IP is 429 even on a malformed request, and records nothing", func(t *testing.T) {
		f := newSprayRepo(sprayUsers(t)...)
		svc := app.NewSessionService(f, &fakeMail{}, app.SessionConfig{SecretPepper: "p", MaxFailuresPerIP: 3},
			time.Hour, 0, func() time.Time { return frozen })
		for i := 0; i < 3; i++ {
			_ = attempt(svc, "attacker-ip", sprayEmails[i], "WrongPass123!")
		}
		require.Len(t, f.attemptLog, 3)

		// Below the ceiling this branch is a 400 and records a row; over it,
		// the ceiling answers first so the row-garbage path is closed too.
		assert.Equal(t, http.StatusTooManyRequests,
			statusOf(t, attempt(svc, "attacker-ip", "not-an-email", "")).Status)
		assert.Len(t, f.attemptLog, 3)
	})
}

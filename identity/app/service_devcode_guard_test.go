package app_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/webx"
)

// The universal dev code skips the challenge, but it must not skip the login
// attempt limiter: repeated wrong guesses (also recorded now, including when
// no challenge exists) lock the dev-code path like any other login door.
func TestVerifyCode_DevCodeRateLimited(t *testing.T) {
	f := newFakeRepo(seedUser("u1", "u1@example.com", false))
	svc := app.NewSessionService(f, &fakeMail{},
		app.SessionConfig{AllowSignup: true, SecretPepper: "p", DevCode: "999999"},
		time.Hour, 0, func() time.Time { return frozen })

	for i := 0; i < 10; i++ {
		_, err := svc.VerifyCode(t.Context(), "iph", "ua", "u1@example.com", "123456")
		require.Error(t, err)
	}
	_, err := svc.VerifyCode(t.Context(), "iph", "ua", "u1@example.com", "999999")
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 429, we.Status)
	assert.Equal(t, webx.CodeRateLimited, we.Code)
}

func TestVerifyCode_FailedAttemptRecordedWithoutChallenge(t *testing.T) {
	f := newFakeRepo(seedUser("u1", "u1@example.com", false))
	svc := app.NewSessionService(f, &fakeMail{}, app.SessionConfig{AllowSignup: true, SecretPepper: "p"},
		time.Hour, 0, func() time.Time { return frozen })

	_, err := svc.VerifyCode(t.Context(), "iph", "ua", "u1@example.com", "123456")
	require.Error(t, err)
	assert.Equal(t, 1, f.failedAttempts, "a failed code attempt without a pending challenge must still be recorded")
}

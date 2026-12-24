package settings

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStoreRepo is a hermetic storeRepo: the storage layer's validation,
// sealing, batching and error-isolation logic is testable without a database.
type fakeStoreRepo struct {
	rows        map[string]string
	getManyErr  error
	upsertErr   error
	getCalls    int
	getManyKeys [][]string
	allCalls    int
}

func newFakeStoreRepo(rows map[string]string) *fakeStoreRepo {
	if rows == nil {
		rows = map[string]string{}
	}
	return &fakeStoreRepo{rows: rows}
}

func (f *fakeStoreRepo) get(_ context.Context, key string) (string, bool, error) {
	f.getCalls++
	v, ok := f.rows[key]
	return v, ok, nil
}

func (f *fakeStoreRepo) getMany(_ context.Context, keys []string) (map[string]string, error) {
	f.getManyKeys = append(f.getManyKeys, append([]string(nil), keys...))
	if f.getManyErr != nil {
		return nil, f.getManyErr
	}
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := f.rows[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (f *fakeStoreRepo) all(_ context.Context) (map[string]string, error) {
	f.allCalls++
	out := make(map[string]string, len(f.rows))
	for k, v := range f.rows {
		out[k] = v
	}
	return out, nil
}

func (f *fakeStoreRepo) upsert(_ context.Context, key, value, _ string) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.rows[key] = value
	return nil
}

func (f *fakeStoreRepo) upsertMany(_ context.Context, kv map[string]string, _ string) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	for k, v := range kv {
		f.rows[k] = v
	}
	return nil
}

func TestEffectiveIsolationAndBatch(t *testing.T) {
	ctx := context.Background()

	t.Run("Effective stays strict on a poisoned sensitive row", func(t *testing.T) {
		repo := newFakeStoreRepo(map[string]string{KeySMTPPass: "sealed:v1:poison"})
		s := &Store{repo: repo} // no sealer: unseal fails
		_, err := s.Effective(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "read sensitive key smtp_pass")
	})

	t.Run("EffectiveValues reads only requested non-sensitive keys", func(t *testing.T) {
		repo := newFakeStoreRepo(map[string]string{
			KeySMTPPass:   "sealed:v1:poison",
			KeyBannerText: "hello",
		})
		s := &Store{repo: repo}
		vals, err := s.EffectiveValues(ctx, KeyBannerText, KeyRateLimitPerUserPerMin)
		require.NoError(t, err)
		assert.Equal(t, "hello", vals[KeyBannerText])
		assert.Equal(t, "0", vals[KeyRateLimitPerUserPerMin], "missing row resolves via default")
		assert.Empty(t, vals[KeySMTPPass], "unrelated sensitive key not requested")
		assert.Zero(t, repo.getCalls, "no per-key queries (N+1 fix)")
		require.Len(t, repo.getManyKeys, 1)
		assert.Equal(t, []string{KeyBannerText, KeyRateLimitPerUserPerMin}, repo.getManyKeys[0])
	})

	t.Run("EffectiveMasked never unseals and never fails on a poisoned row", func(t *testing.T) {
		repo := newFakeStoreRepo(map[string]string{
			KeySMTPPass: "sealed:v1:poison",
			KeySMTPHost: "smtp.example.com",
		})
		s := &Store{repo: repo}
		eff, err := s.EffectiveMasked(ctx)
		require.NoError(t, err, "a poisoned credential must not 500 the admin settings page")
		assert.Equal(t, MaskedValue, eff[KeySMTPPass], "configured sensitive key renders masked")
		assert.Equal(t, "smtp.example.com", eff[KeySMTPHost])
		assert.Equal(t, "1", eff[KeyAllowSignup], "missing row resolves via env/default")
		assert.Empty(t, eff[KeySMTPUser], "unset sensitive key stays empty")
		assert.Zero(t, repo.getCalls)
		assert.Len(t, repo.getManyKeys, 1, "one batch read for the whole effective map")
	})

	t.Run("EffectiveMasked treats env-only sensitive keys as configured", func(t *testing.T) {
		repo := newFakeStoreRepo(nil)
		s := &Store{repo: repo, env: func(k string) string {
			if k == "SMTP_PASS" {
				return "from-env"
			}
			return ""
		}}
		eff, err := s.EffectiveMasked(ctx)
		require.NoError(t, err)
		assert.Equal(t, MaskedValue, eff[KeySMTPPass], "env-provided credential is present without a DB row")
	})
}

func TestEffectiveValuesUnsealsRequestedSensitiveKey(t *testing.T) {
	ctx := context.Background()
	repo := newFakeStoreRepo(nil)
	s := (&Store{repo: repo}).WithSealer(mustSecrets(t, 'q'))
	require.NoError(t, s.Set(ctx, KeySMTPPass, " pass with spaces ", "ops"))
	assert.NotEqual(t, " pass with spaces ", repo.rows[KeySMTPPass], "stored sealed")
	assert.Contains(t, repo.rows[KeySMTPPass], "sealed:v1:")

	got, err := s.EffectiveKey(ctx, KeySMTPPass)
	require.NoError(t, err)
	assert.Equal(t, " pass with spaces ", got, "sensitive value passes through unseal verbatim (no Trimming)")

	vals, err := s.EffectiveValues(ctx, KeySMTPPass, KeyBannerText)
	require.NoError(t, err)
	assert.Equal(t, " pass with spaces ", vals[KeySMTPPass])
	assert.Equal(t, "", vals[KeyBannerText])
}

func TestSetValidatesNormalizesAndRefusesMasked(t *testing.T) {
	ctx := context.Background()
	repo := newFakeStoreRepo(nil)
	s := &Store{repo: repo}

	t.Run("unknown key rejected", func(t *testing.T) {
		err := s.Set(ctx, "not_a_key", "x", "ops")
		require.Error(t, err)
	})
	t.Run("invalid value rejected", func(t *testing.T) {
		err := s.Set(ctx, KeyAllowSignup, "true", "ops")
		require.Error(t, err)
		_, ok := repo.rows[KeyAllowSignup]
		assert.False(t, ok, "invalid value never lands in the table")
	})
	t.Run("value normalized before storing", func(t *testing.T) {
		require.NoError(t, s.Set(ctx, KeyAllowedDomains, " A.COM , b.org ", "ops"))
		assert.Equal(t, "a.com,b.org", repo.rows[KeyAllowedDomains])
		require.NoError(t, s.Set(ctx, KeySiteVerificationMeta, `<meta name="google-site-verification" content="abc" />`, "ops"))
		assert.Equal(t, "google-site-verification|abc", repo.rows[KeySiteVerificationMeta])
	})
	t.Run("MaskedValue refused for sensitive keys", func(t *testing.T) {
		sealed := (&Store{repo: repo}).WithSealer(mustSecrets(t, 'm'))
		err := sealed.Set(ctx, KeySMTPPass, MaskedValue, "ops")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrMaskedValue)
		_, ok := repo.rows[KeySMTPPass]
		assert.False(t, ok, "masked placeholder never overwrites a credential")
	})
	t.Run("SetMany is all-or-nothing before the transaction", func(t *testing.T) {
		err := s.SetMany(ctx, map[string]string{
			KeyBannerText: "ok",
			KeyBannerKind: "bogus",
		}, "ops")
		require.Error(t, err)
		_, ok := repo.rows[KeyBannerText]
		assert.False(t, ok, "a rejected batch writes nothing")
	})
}

func TestNormalizePreservesSensitiveWhitespace(t *testing.T) {
	assert.Equal(t, "  p@ss  ", Normalize(KeySMTPPass, "  p@ss  "), "smtp_pass keeps verbatim whitespace")
	assert.Equal(t, "  secret  ", Normalize(BillingChannelKeyPrefix+"waffo.secret_key", "  secret  "))
	assert.Equal(t, "trimmed", Normalize(KeyBannerText, " trimmed "))

	s := &Store{}
	require.NoError(t, s.RegisterKeys(KeySpec{Key: "resend_api_key", Sensitive: true}))
	assert.Equal(t, " re_key ", s.Normalize("resend_api_key", " re_key "), "registered sensitive key with nil Normalize is verbatim")
	assert.Equal(t, "x", s.Normalize(KeyBannerText, " x "))
}

func TestPublicKeysWhitelist(t *testing.T) {
	ctx := context.Background()
	repo := newFakeStoreRepo(map[string]string{
		KeyRateLimitAllowlist: "10.0.0.0/8",
		KeySMTPHost:           "smtp.internal",
		KeyShellNavHidden:     `["/admin"]`,
		KeyBannerText:         "hello",
		KeySMTPPass:           "sealed:v1:poison",
		"ga4_measurement_id":  "G-ABC123DEFG",
		"private_switch":      "on",
	})
	s := &Store{repo: repo}
	require.NoError(t, s.RegisterKeys(
		KeySpec{Key: "ga4_measurement_id", Public: true},
		KeySpec{Key: "private_switch"},
		KeySpec{Key: "resend_api_key", Sensitive: true},
	))

	pub := s.PublicKeys()
	assert.Contains(t, pub, KeyBannerText)
	assert.Contains(t, pub, KeyAllowSignup)
	assert.Contains(t, pub, "ga4_measurement_id")
	for _, k := range []string{
		KeyRateLimitPerUserPerMin, KeyRateLimitPerIPPerMin, KeyRateLimitAllowlist,
		KeySMTPHost, KeySMTPPort, KeySMTPUser, KeySMTPPass, KeySMTPFrom,
		KeySiteVerificationMeta, KeyShellNavHidden, "private_switch", "resend_api_key",
	} {
		assert.NotContains(t, pub, k, "private/internal key %s must not be public", k)
	}

	eff, err := s.PublicEffective(ctx)
	require.NoError(t, err, "poisoned smtp_pass row never fails the public read")
	assert.Equal(t, "hello", eff[KeyBannerText])
	assert.Equal(t, "G-ABC123DEFG", eff["ga4_measurement_id"])
	_, leaksSMTP := eff[KeySMTPHost]
	assert.False(t, leaksSMTP)
	_, leaksAllowlist := eff[KeyRateLimitAllowlist]
	assert.False(t, leaksAllowlist)
	_, leaksNav := eff[KeyShellNavHidden]
	assert.False(t, leaksNav)
	_, leaksPrivate := eff["private_switch"]
	assert.False(t, leaksPrivate)
	_, leaksSecret := eff[KeySMTPPass]
	assert.False(t, leaksSecret)
}

func TestRegisterKeysValidationTightened(t *testing.T) {
	t.Run("billing_channel namespace reserved message reachable", func(t *testing.T) {
		s := &Store{}
		err := s.RegisterKeys(KeySpec{Key: BillingChannelKeyPrefix + "x.y"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "namespace is reserved")
	})
	t.Run("Sensitive and Public mutually exclusive", func(t *testing.T) {
		s := &Store{}
		err := s.RegisterKeys(KeySpec{Key: "bad_key", Sensitive: true, Public: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})
}

func TestBillingChannelKeyValidationCharset(t *testing.T) {
	assert.NoError(t, Validate(BillingChannelKeyPrefix+"waffo.merchant_id", "x"))
	assert.NoError(t, Validate(BillingChannelKeyPrefix+"stripe.webhook-signing_key", "x"))
	for _, bad := range []string{
		"billing_channel.Waffo.key",
		"billing_channel.waffo.bad key",
		"billing_channel.waffo.bad\nkey",
		"billing_channel.1waffo.key",
		"billing_channel..key",
	} {
		assert.Error(t, Validate(bad, "x"), "key=%q", bad)
	}
}

func TestSiteVerificationMetaNormalizedOnEverySource(t *testing.T) {
	ctx := context.Background()

	t.Run("env paste form normalized", func(t *testing.T) {
		repo := newFakeStoreRepo(nil)
		s := &Store{repo: repo, env: func(k string) string {
			if k == "SITE_VERIFICATION_META" {
				return `<meta name="google-site-verification" content="tok123" />`
			}
			return ""
		}}
		assert.Equal(t, "google-site-verification|tok123", s.effectiveValue(KeySiteVerificationMeta, "", false))
		v, err := s.SiteVerificationMeta(ctx)
		require.NoError(t, err)
		assert.Equal(t, "google-site-verification|tok123", v)
	})

	t.Run("legacy raw DB row normalized on read", func(t *testing.T) {
		repo := newFakeStoreRepo(map[string]string{
			KeySiteVerificationMeta: `<meta name="bing-site-verification" content="abc">`,
		})
		s := &Store{repo: repo}
		v, err := s.SiteVerificationMeta(ctx)
		require.NoError(t, err)
		assert.Equal(t, "bing-site-verification|abc", v)
	})
}

func TestNewStoreEnvLookup(t *testing.T) {
	env := map[string]string{"ALLOW_SIGNUP": "false"}
	lookup := func(k string) string { return env[k] }

	bare := NewStore(nil)
	assert.Equal(t, "1", bare.effectiveValue(KeyAllowSignup, "", false), "NewStore without WithEnvLookup ignores env")

	withEnv := NewStore(nil).WithEnvLookup(lookup)
	assert.Equal(t, "0", withEnv.effectiveValue(KeyAllowSignup, "", false), "WithEnvLookup enables DB > env > Default")
}

func TestEffectiveValuesPropagatesRepoError(t *testing.T) {
	repo := newFakeStoreRepo(nil)
	repo.getManyErr = errors.New("db down")
	s := &Store{repo: repo}
	_, err := s.EffectiveValues(context.Background(), KeyBannerText)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db down")
	assert.True(t, strings.Contains(err.Error(), "db down"))
}

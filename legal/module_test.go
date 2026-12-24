package legal

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

// --- fakes -----------------------------------------------------------------

type fakeStore struct {
	registered int
	regErr     error
	eff        map[string]string
	effErr     error
	effKeyErr  error
	// defaults models settings.Store's registered-key no-row path: when set,
	// EffectiveValues/EffectiveKey fall back to the registered spec's Default
	// (env > Default) for keys with no eff entry — the fresh-database shape
	// the KeyBillingModel Default exists for. Zero value models a bare custom
	// store without that fallback (the reconciliation stays fail-closed there).
	defaults bool
	specs    map[string]KeySpec
}

func (f *fakeStore) RegisterKeys(specs ...KeySpec) error {
	if f.regErr != nil {
		return f.regErr
	}
	if f.specs == nil {
		f.specs = map[string]KeySpec{}
	}
	for _, s := range specs {
		f.specs[s.Key] = s
	}
	f.registered += len(specs)
	return nil
}

// EffectiveValues is the only batched read the legal module consumes now:
// the requested-key projection of eff, independent of effKeyErr; effErr
// models a genuine settings read outage for these keys.
func (f *fakeStore) EffectiveValues(_ context.Context, keys ...string) (map[string]string, error) {
	if f.effErr != nil {
		return nil, f.effErr
	}
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if f.eff != nil {
			if v, ok := f.eff[key]; ok {
				out[key] = v
				continue
			}
		}
		if f.defaults {
			if spec, ok := f.specs[key]; ok {
				out[key] = spec.Default
				continue
			}
		}
		out[key] = ""
	}
	return out, nil
}

// EffectiveKey mirrors settings.Store.EffectiveKey semantics for the fake:
// the single-key projection of eff, INDEPENDENT of effErr — a wholesale read
// failure (e.g. an unrelated sealed key without PLOYKIT_SEAL_KEY) must not
// fail the single-key read; that independence is the whole point of the
// boot-time reconciliation using EffectiveKey. effKeyErr models a genuine
// failure of the single-key read itself (DB down).
func (f *fakeStore) EffectiveKey(_ context.Context, key string) (string, error) {
	if f.effKeyErr != nil {
		return "", f.effKeyErr
	}
	if f.eff != nil {
		if v, ok := f.eff[key]; ok {
			return v, nil
		}
	}
	if f.defaults {
		if spec, ok := f.specs[key]; ok {
			return spec.Default, nil
		}
	}
	return "", nil
}

type fakeRepo struct {
	inserted      [][]Acceptance // only batches that actually inserted rows
	rows          []Acceptance   // authoritative table rows
	unacceptedErr error
	insertErr     error
}

func newFakeRepo(recorded ...string) *fakeRepo {
	r := &fakeRepo{}
	for _, k := range recorded {
		parts := strings.SplitN(k, "\x00", 2)
		if len(parts) != 2 {
			continue
		}
		// Wildcard user ("*") keeps the compact test helper shape: the
		// version is recorded for any user in this test.
		r.rows = append(r.rows, Acceptance{
			UserID:     "*",
			DocKey:     parts[0],
			DocVersion: parts[1],
			Method:     MethodSignup,
		})
	}
	return r
}

func (r *fakeRepo) find(userID, docKey, docVersion string) int {
	for i, row := range r.rows {
		if row.DocKey != docKey || row.DocVersion != docVersion {
			continue
		}
		if row.UserID == userID || row.UserID == "*" {
			return i
		}
	}
	return -1
}

func (r *fakeRepo) InsertAcceptances(_ context.Context, rows []Acceptance) (int64, error) {
	if r.insertErr != nil {
		return 0, r.insertErr
	}
	if len(rows) == 0 {
		return 0, nil
	}
	var added []Acceptance
	for _, row := range rows {
		if r.find(row.UserID, row.DocKey, row.DocVersion) >= 0 {
			continue // DO NOTHING: first evidence wins
		}
		row.AcceptedAt = time.Now()
		r.rows = append(r.rows, row)
		added = append(added, row)
	}
	if len(added) == 0 {
		return 0, nil
	}
	r.inserted = append(r.inserted, added)
	return int64(len(added)), nil
}

func (r *fakeRepo) UpsertReacceptance(_ context.Context, rows []Acceptance) (int64, error) {
	var changed int64
	for _, row := range rows {
		i := r.find(row.UserID, row.DocKey, row.DocVersion)
		if i < 0 {
			row.AcceptedAt = time.Now()
			r.rows = append(r.rows, row)
			changed++
			r.inserted = append(r.inserted, []Acceptance{row})
			continue
		}
		if r.rows[i].Method == MethodReaccept {
			continue // already explicit: silent no-op
		}
		// Upgrade implicit evidence to the explicit click's facts.
		row.AcceptedAt = time.Now()
		row.UserID = r.rows[i].UserID
		r.rows[i] = row
		changed++
		r.inserted = append(r.inserted, []Acceptance{row})
	}
	return changed, nil
}

func (r *fakeRepo) UnacceptedDocs(_ context.Context, userID string, docs []Doc) ([]Doc, error) {
	if r.unacceptedErr != nil {
		return nil, r.unacceptedErr
	}
	var missing []Doc
	for _, d := range docs {
		if r.find(userID, d.Key, d.Version) < 0 {
			missing = append(missing, d)
		}
	}
	return missing, nil
}

func (r *fakeRepo) AcceptancesByUser(_ context.Context, userID string) ([]Acceptance, error) {
	var out []Acceptance
	for _, row := range r.rows {
		if row.UserID == userID {
			out = append(out, row)
		}
	}
	return out, nil
}

type fakeAuditor struct {
	calls []map[string]any
}

func (f *fakeAuditor) Record(_ context.Context, _ *string, _ *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	f.calls = append(f.calls, map[string]any{
		"action": action, "resource_type": resourceType, "resource_id": resourceID, "meta": meta,
	})
}

// lazyPool builds a pool that never connects (pgx pools dial on first
// acquire): Wire only needs the handle for the repo it builds.
func lazyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "host=127.0.0.1 port=1 user=legal_heredic dbname=legal_heredic sslmode=disable")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// clientCtx builds a ctx exactly as the webx middleware would: IP resolved
// server-side plus the self-reported platform triple.
func clientCtx(t *testing.T) context.Context {
	t.Helper()
	var got context.Context
	h := webx.ClientMetadata()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Context()
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.20:4444"
	req.Header.Set(webx.HeaderClientPlatform, "web")
	req.Header.Set(webx.HeaderClientVersion, "1.0.0")
	req.Header.Set(webx.HeaderClientOS, "macos")
	h.ServeHTTP(httptest.NewRecorder(), req)
	require.NotNil(t, got)
	return got
}

func wiredForTest(t *testing.T, repo *fakeRepo, store *fakeStore, extra func(*Config)) *Module {
	t.Helper()
	resetDocs(t, validDoc("tos", BillingV1Subscription), validDoc("privacy", BillingV1Subscription))
	cfg := Config{Pool: lazyPool(t), Store: store, Log: nil}
	if extra != nil {
		extra(&cfg)
	}
	m, err := Wire(cfg)
	if err != nil {
		t.Helper()
		t.Fatalf("wire: %v", err)
	}
	m.repo = repo // hermetic repo swap after the wiring checks ran
	if cfg.Auditor != nil {
		m.service.auditor = cfg.Auditor
	}
	m.service.repo = repo
	return m
}

// --- Wire --------------------------------------------------------------------

func TestWire_RequiredFields(t *testing.T) {
	resetDocs(t)
	err := func() error {
		_, err := Wire(Config{Store: &fakeStore{}})
		return err
	}()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Pool")

	_, err = Wire(Config{Pool: lazyPool(t)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Store")
}

func TestWire_RegistersKeySpecs(t *testing.T) {
	resetDocs(t)
	store := &fakeStore{}
	_, err := Wire(Config{Pool: lazyPool(t), Store: store})
	require.NoError(t, err)
	assert.Equal(t, 6, store.registered, "the whole legal_* key group lands on the store")
}

func TestWire_RegisterKeysErrorPropagates(t *testing.T) {
	resetDocs(t)
	_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{regErr: errors.New("boom")}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "register settings keys")
}

func TestWire_BillingModelReconciliation(t *testing.T) {
	t.Run("match passes", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}})
		require.NoError(t, err)
	})
	t.Run("mismatch fails naming the doc", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{eff: map[string]string{KeyBillingModel: BillingV2Credits}}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mismatch")
		assert.Contains(t, err.Error(), `"tos"`)
		assert.Contains(t, err.Error(), BillingV1Subscription)
		assert.Contains(t, err.Error(), BillingV2Credits)
	})
	t.Run("unset with docs fails on a store without spec-default fallback", func(t *testing.T) {
		// A custom SettingsStore that resolves nothing for the key keeps the
		// fail-closed boot error (the SettingsStore interface does not require
		// Default semantics — settings.Store has them, bare fakes may not).
		resetDocs(t, validDoc("tos", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), KeyBillingModel)
		assert.Contains(t, err.Error(), "LEGAL_BILLING_MODEL")
	})
	// R3 (audit finding: example bare-start refusal): with the spec Default
	// (v1_subscription) registered on a settings.Store-shaped store, a fresh
	// database — no row, no env — boots clean. Out of the box the most common
	// model needs zero configuration.
	t.Run("fresh DB, no key, no env: Default v1_subscription reconciles clean", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV1Subscription), validDoc("privacy", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{defaults: true}})
		require.NoError(t, err, "spec Default fills the unset key; v1 docs match it")
	})
	t.Run("v3 docs still require the explicit override (Default is v1)", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV3Hybrid))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{defaults: true}})
		require.Error(t, err, "default v1_subscription vs a v3_hybrid doc is a mismatch, not a silent pass")
		assert.Contains(t, err.Error(), "mismatch")
		assert.Contains(t, err.Error(), KeyBillingModel)
	})
	t.Run("no docs registered: unset is fine", func(t *testing.T) {
		resetDocs(t)
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{}})
		require.NoError(t, err, "settings-only wiring (no RegisterDocs) has nothing to reconcile")
	})
	t.Run("single-key read failure fails the boot", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{effKeyErr: errors.New("db down")}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "billing-model reconciliation")
	})
	// Regression (shuijing live smoke, 2026-10-25): a stored sealed key with
	// no PLOYKIT_SEAL_KEY in the environment fails a wholesale read — the
	// reconciliation used to amplify that unrelated mailer credential into
	// refusing app startup. It must read the single key and boot fine.
	t.Run("wholesale read failure but single key readable boots", func(t *testing.T) {
		resetDocs(t, validDoc("tos", BillingV1Subscription))
		_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{
			effErr: errors.New("settings: read sensitive key resend_api_key: no sealer"),
			eff:    map[string]string{KeyBillingModel: BillingV1Subscription},
		}})
		require.NoError(t, err)
	})
}

// --- Identity startup warning -------------------------------------------------

// startupLog builds the slog handler the wiring warning is asserted against.
func startupLog(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// 空富化（entity/jurisdiction/contact 全空）→ 一条 Warn，但不阻断 Wire。
// 这是 field report 的核心：准备收钱的产品 /config 返回三个空串，启动期零信号。
func TestWire_WarnsOnUnfilledLegalIdentity(t *testing.T) {
	resetDocs(t, validDoc("tos", BillingV1Subscription))
	var buf bytes.Buffer
	_, err := Wire(Config{
		Pool:  lazyPool(t),
		Store: &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}},
		Log:   startupLog(&buf),
	})
	require.NoError(t, err, "空实体信息只告警，绝不让启动失败")

	out := buf.String()
	assert.Contains(t, out, "level=WARN")
	assert.Contains(t, out, "identity is still empty")
	for _, key := range []string{KeyEntityName, KeyJurisdiction, KeyContactEmail} {
		assert.Contains(t, out, key, "缺少的键应逐个点名")
	}
}

// 部分填写同样告警，且只点名仍然空着的键。
func TestWire_WarnsNamingOnlyTheEmptyKeys(t *testing.T) {
	resetDocs(t, validDoc("tos", BillingV1Subscription))
	var buf bytes.Buffer
	_, err := Wire(Config{
		Pool: lazyPool(t),
		Store: &fakeStore{eff: map[string]string{
			KeyBillingModel: BillingV1Subscription,
			KeyEntityName:   "Acme Pte. Ltd.", // 已填 → 不该出现在 missing 列表
		}},
		Log: startupLog(&buf),
	})
	require.NoError(t, err)
	out := buf.String()
	assert.Contains(t, out, "identity is still empty")
	assert.Contains(t, out, KeyJurisdiction)
	assert.Contains(t, out, KeyContactEmail)
	assert.NotContains(t, out, KeyEntityName, "已填的键不该被点名")
}

// 三个身份值全填 → 无 Warn。
func TestWire_NoWarnWhenLegalIdentityFilled(t *testing.T) {
	resetDocs(t, validDoc("tos", BillingV1Subscription))
	var buf bytes.Buffer
	_, err := Wire(Config{
		Pool: lazyPool(t),
		Store: &fakeStore{eff: map[string]string{
			KeyBillingModel: BillingV1Subscription,
			KeyEntityName:   "Acme Pte. Ltd.",
			KeyJurisdiction: "the laws of Singapore",
			KeyContactEmail: "legal@acme.test",
		}},
		Log: startupLog(&buf),
	})
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), "level=WARN", "身份值齐全时不该有告警: %s", buf.String())
}

// 未注册 docs → 纯 settings 接线没有合规文案要渲染，不告警。
func TestWire_NoIdentityWarnWithoutDocs(t *testing.T) {
	resetDocs(t)
	var buf bytes.Buffer
	_, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{}, Log: startupLog(&buf)})
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), "identity is still empty", "没注册 docs 就没有占位符可空")
}

// 单键读取失败只写自己的 Warn，函数本身无返回值——再大的读故障也不能
// 变成启动错误（EffectiveKey 的初衷：不放大无关故障）。
func TestWarnUnfilledLegalIdentity_ReadFailureNeverFails(t *testing.T) {
	resetDocs(t, validDoc("tos", BillingV1Subscription))
	var buf bytes.Buffer
	// 直接调用（不走 Wire）：Wire 的 billing-model 对账会在同一读上先行失败，
	// 这里只钉告警函数自己的非阻塞契约。
	warnUnfilledLegalIdentity(&fakeStore{effKeyErr: errors.New("db down")}, startupLog(&buf))
	out := buf.String()
	assert.Contains(t, out, "read setting")
	assert.Contains(t, out, "db down")
	assert.NotContains(t, out, "identity is still empty", "读失败不能被当成\"空值\"报同一条告警")
}

// --- Hooks -------------------------------------------------------------------

func TestHooks_AfterRegister(t *testing.T) {
	repo := newFakeRepo()
	m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)

	hooks := m.Hooks()
	require.NotNil(t, hooks.AfterRegister)
	require.NoError(t, hooks.AfterRegister(clientCtx(t), "u-1"))

	require.Len(t, repo.inserted, 1)
	rows := repo.inserted[0]
	require.Len(t, rows, 2, "one signup row per registered active doc")
	for _, row := range rows {
		assert.Equal(t, "u-1", row.UserID)
		assert.Equal(t, MethodSignup, row.Method)
		assert.Equal(t, "203.0.113.20", row.IP, "IP comes from the webx ctx carrier")
		assert.Equal(t, "web", row.ClientPlatform)
		assert.Equal(t, "1.0.0", row.ClientVersion)
		assert.Equal(t, "macos", row.ClientOS)
	}
	assert.Equal(t, "tos", rows[0].DocKey)
	assert.Equal(t, "privacy", rows[1].DocKey)

	// Re-fire (the identity contract re-runs AfterRegister on the next
	// login after a failure): the repo's DO-NOTHING semantics absorb it.
	require.NoError(t, hooks.AfterRegister(context.Background(), "u-1"))
}

func TestHooks_AfterRegister_NoDocs(t *testing.T) {
	resetDocs(t)
	repo := newFakeRepo()
	m, err := Wire(Config{Pool: lazyPool(t), Store: &fakeStore{}})
	require.NoError(t, err)
	m.repo = repo
	require.NoError(t, m.Hooks().AfterRegister(context.Background(), "u-1"))
	assert.Empty(t, repo.inserted, "no registered docs → no-op")
}

func TestHooks_AfterRegister_AdminProvisionedSkipsConsent(t *testing.T) {
	repo := newFakeRepo()
	m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
	adminCtx := webx.WithPrincipal(clientCtx(t), &webx.Principal{
		UserID: "admin-1", IsPlatformAdmin: true, Source: webx.SourceSession,
	})
	require.NoError(t, m.Hooks().AfterRegister(adminCtx, "new-user-2"))
	assert.Empty(t, repo.inserted, "an admin's IP/browser must not be recorded as the new user's signup consent")
}

func TestHooks_AfterRegister_SkipsFutureDocs(t *testing.T) {
	resetDocs(t, validDoc("tos", BillingV1Subscription))
	future := validDoc("tos_v2", BillingV1Subscription)
	future.EffectiveFrom = time.Now().Add(48 * time.Hour)
	registry.Lock()
	registry.docs = append(registry.docs, future)
	registry.Unlock()

	repo := newFakeRepo()
	m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
	require.NoError(t, m.Hooks().AfterRegister(context.Background(), "u-1"))
	require.Len(t, repo.inserted, 1)
	var keys []string
	for _, row := range repo.inserted[0] {
		keys = append(keys, row.DocKey)
	}
	assert.NotContains(t, keys, "tos_v2", "future-dated version is not accepted yet")
	assert.ElementsMatch(t, []string{"tos", "privacy"}, keys)
}

func TestHooks_AfterLogin(t *testing.T) {
	t.Run("backfills only unaccepted current versions", func(t *testing.T) {
		// tos 1.0 already recorded (any method counts); privacy missing.
		repo := newFakeRepo("tos\x001.0")
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)

		require.NoError(t, m.Hooks().AfterLogin(clientCtx(t), "u-2", "sess-1"))
		require.Len(t, repo.inserted, 1)
		rows := repo.inserted[0]
		require.Len(t, rows, 1, "one lookup, one batch write, only the gap")
		assert.Equal(t, "privacy", rows[0].DocKey)
		assert.Equal(t, MethodLoginImplicit, rows[0].Method)
		assert.Equal(t, "203.0.113.20", rows[0].IP)
	})
	t.Run("steady state: zero writes", func(t *testing.T) {
		repo := newFakeRepo("tos\x001.0", "privacy\x001.0")
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		require.NoError(t, m.Hooks().AfterLogin(context.Background(), "u-2", "sess-1"))
		assert.Empty(t, repo.inserted, "every current version recorded → no write on login")
	})
	t.Run("older version recorded: current still backfilled", func(t *testing.T) {
		repo := newFakeRepo("tos\x000.9")
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		require.NoError(t, m.Hooks().AfterLogin(context.Background(), "u-3", "sess-2"))
		require.Len(t, repo.inserted, 1)
		assert.Len(t, repo.inserted[0], 2, "the 0.9 row does not cover the 1.0 version")
	})
	t.Run("material change is never covered by implicit login consent", func(t *testing.T) {
		material := validDoc("tos", BillingV1Subscription)
		material.Version = "2.0"
		material.MaterialChange = true
		repo := newFakeRepo("tos\x001.0", "privacy\x001.0")
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		registry.Lock()
		registry.docs = []Doc{material, validDoc("privacy", BillingV1Subscription)}
		registry.Unlock()

		require.NoError(t, m.Hooks().AfterLogin(context.Background(), "u-5", "sess-4"))
		assert.Empty(t, repo.inserted, "a material-change version needs an explicit reaccept, not an implicit login row")
	})
	t.Run("future-dated docs are not backfilled", func(t *testing.T) {
		future := validDoc("tos", BillingV1Subscription)
		future.Version = "3.0"
		future.EffectiveFrom = time.Now().Add(24 * time.Hour)
		repo := newFakeRepo("privacy\x001.0")
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		registry.Lock()
		registry.docs = []Doc{future, validDoc("privacy", BillingV1Subscription)}
		registry.Unlock()

		require.NoError(t, m.Hooks().AfterLogin(context.Background(), "u-6", "sess-5"))
		assert.Empty(t, repo.inserted, "not-yet-effective version must not be presented as accepted")
	})
	t.Run("lookup error propagates for the caller's WARN log", func(t *testing.T) {
		repo := &fakeRepo{unacceptedErr: errors.New("db down")}
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		err := m.Hooks().AfterLogin(context.Background(), "u-4", "sess-3")
		require.Error(t, err)
	})
}

// --- Service -----------------------------------------------------------------

func TestService_Reaccept(t *testing.T) {
	t.Run("unknown doc key", func(t *testing.T) {
		repo := newFakeRepo()
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		err := m.Service().Reaccept(context.Background(), &webx.Principal{UserID: "u-9"}, "cookie-policy")
		require.Error(t, err)
		var e *webx.Error
		assert.ErrorAs(t, err, &e, "validation error shape")
		assert.Empty(t, repo.inserted)
	})
	t.Run("nil principal", func(t *testing.T) {
		m := wiredForTest(t, newFakeRepo(), &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		err := m.Service().Reaccept(context.Background(), nil, "tos")
		require.Error(t, err)
	})
	t.Run("PAT principal forbidden", func(t *testing.T) {
		m := wiredForTest(t, newFakeRepo(), &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		err := m.Service().Reaccept(context.Background(), &webx.Principal{UserID: "u-9", Source: webx.SourcePAT}, "tos")
		require.Error(t, err)
		var e *webx.Error
		require.ErrorAs(t, err, &e)
		assert.Equal(t, http.StatusForbidden, e.Status)
	})
	t.Run("future-dated version rejected", func(t *testing.T) {
		m := wiredForTest(t, newFakeRepo(), &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		registry.Lock()
		registry.docs[0].EffectiveFrom = time.Now().Add(48 * time.Hour)
		registry.Unlock()
		err := m.Service().Reaccept(context.Background(), &webx.Principal{UserID: "u-9"}, "tos")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not yet effective")
	})
	t.Run("happy path writes row + audit", func(t *testing.T) {
		repo := newFakeRepo()
		aud := &fakeAuditor{}
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, func(c *Config) {
			c.Auditor = aud
		})
		p := &webx.Principal{UserID: "u-9", Email: "u9@test.dev", Source: webx.SourceSession}
		changed, err := m.Service().ReacceptExplicit(clientCtx(t), p, "tos")
		require.NoError(t, err)
		assert.True(t, changed)

		rows := repo.rows
		require.Len(t, rows, 1)
		row := rows[0]
		assert.Equal(t, MethodReaccept, row.Method)
		assert.Equal(t, "tos", row.DocKey)
		assert.Equal(t, "1.0", row.DocVersion)

		require.Len(t, aud.calls, 1)
		call := aud.calls[0]
		assert.Equal(t, actionReaccept, call["action"])
		assert.Equal(t, resourceTypeDoc, call["resource_type"])
		assert.Equal(t, "tos", call["resource_id"])
		meta := call["meta"].(map[string]any)
		assert.Equal(t, "1.0", meta["doc_version"])
		assert.Equal(t, "203.0.113.20", meta["ip"])
	})
	t.Run("reaccepting an already explicit version is a silent no-op", func(t *testing.T) {
		repo := newFakeRepo()
		repo.rows = append(repo.rows, Acceptance{
			UserID: "u-9", DocKey: "tos", DocVersion: "1.0", Method: MethodReaccept, IP: "198.51.100.1",
		})
		aud := &fakeAuditor{}
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, func(c *Config) {
			c.Auditor = aud
		})
		changed, err := m.Service().ReacceptExplicit(clientCtx(t), &webx.Principal{UserID: "u-9"}, "tos")
		require.NoError(t, err)
		assert.False(t, changed)
		assert.Empty(t, aud.calls, "no evidence changed → no audit record")
		require.Len(t, repo.rows, 1)
		assert.Equal(t, "198.51.100.1", repo.rows[0].IP, "existing explicit evidence untouched")
	})
	t.Run("explicit reaccept upgrades an implicit row", func(t *testing.T) {
		repo := newFakeRepo()
		repo.rows = append(repo.rows, Acceptance{
			UserID: "u-9", DocKey: "tos", DocVersion: "1.0", Method: MethodLoginImplicit, IP: "192.0.2.10",
		})
		aud := &fakeAuditor{}
		m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, func(c *Config) {
			c.Auditor = aud
		})
		changed, err := m.Service().ReacceptExplicit(clientCtx(t), &webx.Principal{UserID: "u-9"}, "tos")
		require.NoError(t, err)
		assert.True(t, changed)
		require.Len(t, repo.rows, 1, "natural key keeps one row per version")
		row := repo.rows[0]
		assert.Equal(t, MethodReaccept, row.Method)
		assert.Equal(t, "203.0.113.20", row.IP, "explicit click's IP replaces the login IP")
		require.Len(t, aud.calls, 1, "audit reflects the evidence change")
		assert.Equal(t, actionReaccept, aud.calls[0]["action"])
	})
	t.Run("no auditor wired: no audit write, no panic", func(t *testing.T) {
		m := wiredForTest(t, newFakeRepo(), &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		require.NoError(t, m.Service().Reaccept(context.Background(), &webx.Principal{UserID: "u-9"}, "privacy"))
	})
}

func TestService_AcceptancesByUser(t *testing.T) {
	repo := newFakeRepo()
	repo.rows = append(repo.rows,
		Acceptance{UserID: "u-1", DocKey: "tos", DocVersion: "1.0", Method: MethodSignup},
		Acceptance{UserID: "u-2", DocKey: "tos", DocVersion: "1.0", Method: MethodSignup},
	)
	m := wiredForTest(t, repo, &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)

	_, err := m.Service().AcceptancesByUser(context.Background(), "not-a-uuid")
	require.Error(t, err, "identity user ids are UUIDs; garbage is rejected before the query")

	rows, err := m.Service().AcceptancesByUser(context.Background(), "6f9619ff-8bd0-4c3d-9b8b-0a1b2c3d4e5f")
	require.NoError(t, err)
	assert.Empty(t, rows, "no rows for this user")
}

// --- PublicConfig --------------------------------------------------------------

func TestPublicConfig(t *testing.T) {
	store := &fakeStore{eff: map[string]string{
		KeyEntityName:    "Acme Pte. Ltd.",
		KeyEntityAddress: "1 Example Street",
		KeyJurisdiction:  "the laws of Singapore",
		KeyContactEmail:  "legal@acme.test",
		KeyBillingModel:  BillingV1Subscription,
		KeyMinAge:        "16",
	}}
	m := wiredForTest(t, newFakeRepo(), store, func(c *Config) {
		c.ProcessorName = func() string { return "Waffo Pancake" }
		c.SiteURL = func() string { return "https://acme.test" }
	})

	out := m.PublicConfig(context.Background())
	assert.Equal(t, "Acme Pte. Ltd.", out.EntityName)
	assert.Equal(t, "1 Example Street", out.EntityAddress)
	assert.Equal(t, "the laws of Singapore", out.Jurisdiction)
	assert.Equal(t, "Waffo Pancake", out.ProcessorName, "live value from the callback, never a billing import")
	assert.Equal(t, "legal@acme.test", out.ContactEmail)
	assert.Equal(t, "16", out.MinAge)
	assert.Equal(t, BillingV1Subscription, out.BillingModel)
	assert.Equal(t, "https://acme.test", out.SiteURL)
	require.Len(t, out.Docs, 2)
	assert.Equal(t, PublicDoc{Key: "tos", Version: "1.0", EffectiveFrom: "2026-10-25"}, out.Docs[0])
	assert.Equal(t, "https://acme.test", m.SiteURL())

	ph := m.Placeholders(context.Background())
	assert.Equal(t, "Acme Pte. Ltd.", ph[KeyEntityName])
	assert.Equal(t, "Waffo Pancake", ph["payment_processor_name"])
	assert.Equal(t, "https://acme.test", ph["site_url"])
}

func TestPublicConfig_UnfilledAndDegraded(t *testing.T) {
	t.Run("unfilled keys stay empty strings", func(t *testing.T) {
		m := wiredForTest(t, newFakeRepo(), &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}, nil)
		out := m.PublicConfig(context.Background())
		assert.Empty(t, out.EntityName)
		assert.Empty(t, out.Jurisdiction)
		assert.Empty(t, out.ProcessorName)
		assert.Empty(t, out.ContactEmail)
		assert.NotEmpty(t, out.Docs, "docs publish regardless: versions are code constants")
	})
	t.Run("settings read failure: docs still publish, values degrade", func(t *testing.T) {
		// Wire's boot reconciliation needs a successful read; the outage
		// starts AFTER wiring, hitting only the per-request PublicConfig.
		store := &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}
		m := wiredForTest(t, newFakeRepo(), store, func(c *Config) {
			c.ProcessorName = func() string { return "Waffo Pancake" }
		})
		store.effErr = errors.New("db down")
		out := m.PublicConfig(context.Background())
		assert.Empty(t, out.EntityName)
		assert.Equal(t, "Waffo Pancake", out.ProcessorName, "independent source survives the settings outage")
		assert.Len(t, out.Docs, 2)
	})
	t.Run("future-dated docs are not published as current", func(t *testing.T) {
		future := validDoc("tos", BillingV1Subscription)
		future.Version = "2.0"
		future.EffectiveFrom = time.Now().Add(72 * time.Hour)
		resetDocs(t, validDoc("privacy", BillingV1Subscription), future)
		store := &fakeStore{eff: map[string]string{KeyBillingModel: BillingV1Subscription}}
		m, err := Wire(Config{Pool: lazyPool(t), Store: store})
		require.NoError(t, err)
		out := m.PublicConfig(context.Background())
		require.Len(t, out.Docs, 1)
		assert.Equal(t, "privacy", out.Docs[0].Key)
	})
	t.Run("no docs registered: empty list, not nil", func(t *testing.T) {
		resetDocs(t)
		store := &fakeStore{eff: map[string]string{}}
		m, err := Wire(Config{Pool: lazyPool(t), Store: store})
		require.NoError(t, err)
		out := m.PublicConfig(context.Background())
		require.NotNil(t, out.Docs)
		assert.Empty(t, out.Docs)
	})
}

func TestPublicConfig_EffectiveFromUTCDate(t *testing.T) {
	resetDocs(t, Doc{
		Key:           "tos",
		Version:       "2.0",
		EffectiveFrom: time.Date(2020, 1, 3, 1, 30, 0, 0, time.FixedZone("X", 8*3600)),
		BillingModel:  BillingV3Hybrid,
	})
	store := &fakeStore{eff: map[string]string{KeyBillingModel: BillingV3Hybrid}}
	m, err := Wire(Config{Pool: lazyPool(t), Store: store})
	require.NoError(t, err)
	out := m.PublicConfig(context.Background())
	require.Len(t, out.Docs, 1)
	assert.Equal(t, "2020-01-02", out.Docs[0].EffectiveFrom, "UTC date, not the local-zone timestamp (01:30 +08 = previous UTC day)")
}

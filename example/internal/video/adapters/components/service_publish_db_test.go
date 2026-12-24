package components

// Component publication and visual review against REAL PostgreSQL (delivery
// audits R-01 and R-02). The service doubles in the app package pin the
// service's own decisions; this file proves the database and storage
// semantics a fake cannot:
//
//   - a compile lands a DRAFT row whose artifact pair and evidence are real
//     objects in real storage, verified by the byte-level gate; nothing is
//     published until a human/Agent conclusion bound to that evidence lands;
//   - the guarded transition (SourceRepository.ReviewAndPublish) under real
//     row locks and concurrency: N concurrent compiles of one content land
//     exactly one row and one evidence set, every caller seeing the same id;
//   - a storage failure leaves a DRAFT row in the database — never published —
//     and the retry of the same content completes the work;
//   - a published row whose objects vanished is repaired by the next compile
//     without touching its stored verdict;
//   - the variant that was stuck is usable once recovered AND reviewed:
//     Replace refuses it while draft and accepts it after the visual review
//     (the project write goes through the real ProjectService.Mutate over the
//     same pool);
//   - review evidence keys are authorized by the owning variant row through
//     the real file-route ladder (AssetService.CanAccessKey).
//
// Storage is the real local backend (storagex.NewLocal) behind a Put-only
// fault injector, so every read-back verification reads real files.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// faultStore wraps a real object store and fails Put for keys ending with an
// armed suffix (a storage outage on one object class). Goroutine-safe.
type faultStore struct {
	storagex.Store
	mu      sync.Mutex
	failing map[string]error
}

func newFaultStore(t *testing.T) *faultStore {
	t.Helper()
	local, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	return &faultStore{Store: local, failing: map[string]error{}}
}

func (f *faultStore) Put(ctx context.Context, key, contentType string, r io.Reader) (storagex.Object, error) {
	f.mu.Lock()
	for suffix, err := range f.failing {
		if strings.HasSuffix(key, suffix) {
			f.mu.Unlock()
			return storagex.Object{}, err
		}
	}
	f.mu.Unlock()
	return f.Store.Put(ctx, key, contentType, r)
}

func (f *faultStore) arm(suffix string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing[suffix] = err
}

func (f *faultStore) heal() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = map[string]error{}
}

// stubCompiler returns one canned compile and counts calls (goroutine-safe).
type stubCompiler struct {
	mu       sync.Mutex
	calls    int
	compiled *videoapp.CompiledVariant
}

func (c *stubCompiler) Compile(context.Context, videoapp.ComponentSource, videoapp.StyleProfile,
	videoapp.Viewport, int) (*videoapp.CompiledVariant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.compiled, nil
}

func (c *stubCompiler) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// pgEvidenceReviewer is the EvidenceReviewer double over the REAL store: it
// writes real PNG evidence under the variant's tenant prefix and returns a
// report bound to it (the shape the production GoReviewer produces).
type pgEvidenceReviewer struct {
	store   storagex.Store
	mu      sync.Mutex
	calls   int
	offline bool
}

func (r *pgEvidenceReviewer) ReviewComponent(_ context.Context, ws string, v *videoapp.ComponentVariant) (*videoapp.ReviewReport, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	checks := videoapp.AggregateChecks(videoapp.ComponentSource{SourceHash: v.SourceHash}, *v, nil, nil)
	report := &videoapp.ReviewReport{
		SourceHash: v.SourceHash, VariantHash: v.VariantHash,
		Checks: checks, Images: map[string]string{}, ImageHashes: map[string]string{},
	}
	if r.offline {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{Code: "VISUAL_EVIDENCE_UNAVAILABLE", Status: videoapp.ReviewWarn, Message: "capture bridge offline"})
		report.Status = videoapp.AggregateStatus(report.Checks)
		return report, nil
	}
	prefix := videoapp.ReviewEvidencePrefix(ws, videoapp.EvidenceKindVariant, v.VariantHash)
	for i, name := range []string{"contact-sheet", "motion-strip", "key-00"} {
		pngBytes := gradientPNG(uint8(30 + i*40))
		if _, err := r.store.Put(context.Background(), prefix+name+".png", "image/png", bytes.NewReader(pngBytes)); err != nil {
			return nil, err
		}
		report.Images[name] = prefix + name + ".png"
		sum := sha256.Sum256(pngBytes)
		report.ImageHashes[name] = fmt.Sprintf("%x", sum[:])
	}
	report.EvidenceDigest = videoapp.EvidenceDigestOf(report.Images, report.ImageHashes)
	report.Status = videoapp.AggregateStatus(report.Checks)
	return report, nil
}

func (r *pgEvidenceReviewer) ReviewScene(context.Context, string, string, *videoapp.IR, *videoapp.SceneSpec) (*videoapp.ReviewReport, error) {
	return nil, errors.New("pgEvidenceReviewer: scene lane not used here")
}

func (r *pgEvidenceReviewer) ReviewRender(context.Context, string, string, string, float64) (*videoapp.ReviewReport, error) {
	return nil, errors.New("pgEvidenceReviewer: render lane not used here")
}

func (r *pgEvidenceReviewer) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// gradientPNG is a real, non-uniform PNG (the evidence gate decodes what it
// verifies).
func gradientPNG(tint uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{tint + uint8(x*9), tint + uint8(y*7), tint, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// memAuditor records action names (goroutine-safe); RecordTx commits with the
// business write like the production recorder.
type memAuditor struct {
	mu      sync.Mutex
	actions []string
}

func (a *memAuditor) Record(_ context.Context, _ *string, _, action, _, _ string, _ map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
}

func (a *memAuditor) RecordTx(_ context.Context, _ pgx.Tx, ws *string, userID, action, resourceType, resourceID string, meta map[string]any) error {
	a.Record(context.Background(), ws, userID, action, resourceType, resourceID, meta)
	return nil
}

func (a *memAuditor) recorded() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.actions...)
}

// wsMember grants membership in exactly one workspace.
type wsMember struct{ wsID, userID string }

func (m wsMember) IsMember(_ context.Context, wsID, _ string) (bool, error) {
	return wsID == m.wsID, nil
}

func (m wsMember) RoleOf(_ context.Context, wsID, _ string) (string, bool, error) {
	if wsID != m.wsID {
		return "", false, nil
	}
	return "member", true, nil
}

// nodeCompile builds the consistent node-bundle compile for one derived
// identity: the bundle's semantic + raw hashes ARE the reported twin and the
// manifest is the strict v9 document agreeing with them (the publish lane
// re-derives both and reads the pair back before a row may leave draft).
func nodeCompile(t *testing.T, derived videoapp.ComponentVariant, bundleDoc string, frameCount int) *videoapp.CompiledVariant {
	t.Helper()
	bundle := []byte(bundleDoc)
	semantic, err := videoapp.SemanticBundleHash(bundle)
	require.NoError(t, err)
	raw := fmt.Sprintf("%x", sha256.Sum256(bundle))
	manifestKey, bundleKey := videoapp.NodeBundleKeys(derived.WorkspaceID, semantic)
	manifest, err := json.Marshal(map[string]any{
		"manifestVersion":   "1",
		"consumerProfile":   videoapp.NodeConsumerProfileV9,
		"artifactProtocol":  "9",
		"manifestKey":       manifestKey,
		"bundleKey":         bundleKey,
		"bundleHash":        semantic,
		"bundleBytesSha256": raw,
		"nodeId":            "pg-fixture-node",
		"background":        "page",
		"viewport":          map[string]any{"width": derived.Viewport.Width, "height": derived.Viewport.Height},
		"frameRate":         map[string]any{"numerator": derived.FPS, "denominator": 1},
		"frameCount":        frameCount,
		"requirements":      []string{},
		"assets":            []string{},
		"fontFamilies":      []string{},
		"anchors":           []string{},
		"events":            map[string]any{},
	})
	require.NoError(t, err)
	return &videoapp.CompiledVariant{
		ArtifactKind:  videoapp.ArtifactKindNodeBundle,
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		BundleHash:    semantic,
		BundleSHA256:  raw,
		BundleBytes:   bundle,
		ManifestBytes: manifest,
		Events:        map[string]videoapp.NodeEventWindow{},
	}
}

// publishEnv is one real-PG component service wired to a fault-injecting
// real store, a counting compiler and the evidence reviewer.
type publishEnv struct {
	pool     *pgxpool.Pool
	repo     *PGStore
	store    *faultStore
	compiler *stubCompiler
	reviewer *pgEvidenceReviewer
	audit    *memAuditor
	svc      *videoapp.ComponentService
	p        *webx.Principal
}

func newPublishEnv(t *testing.T) *publishEnv {
	t.Helper()
	pool, _, _ := newComponentsEnv(t)
	userID, wsID := mkExtraWorkspace(t, pool)
	repo := NewPGStore(pool)
	env := &publishEnv{
		pool:     pool,
		repo:     repo,
		store:    newFaultStore(t),
		compiler: &stubCompiler{},
		reviewer: &pgEvidenceReviewer{},
		audit:    &memAuditor{},
		p:        &webx.Principal{UserID: userID, WorkspaceID: wsID, Source: webx.SourceSession},
	}
	env.reviewer.store = env.store
	env.svc = videoapp.NewComponentService(repo, env.compiler, env.store, env.audit).WithReviewer(env.reviewer)
	return env
}

// content is one compile request: a node source under a style at a viewport.
// styleName keeps identities distinct inside one workspace.
type content struct {
	source    videoapp.ComponentSource
	style     videoapp.StyleProfile
	vp        videoapp.Viewport
	derived   videoapp.ComponentVariant
	bundleDoc string
}

func (e *publishEnv) content(t *testing.T, styleName string, vp videoapp.Viewport) content {
	t.Helper()
	src := fixtureSource(e.p.WorkspaceID)
	src.Kind = videoapp.ComponentNode
	require.NoError(t, src.ComputeSourceHash())
	style := fixtureStyle(styleName)
	derived, err := videoapp.DeriveVariant(src, style, vp, 30)
	require.NoError(t, err)
	require.Equal(t, videoapp.ArtifactKindNodeBundle, derived.ArtifactKind)
	return content{
		source: src, style: style, vp: vp, derived: derived,
		bundleDoc: `{"artifact":{"protocolVersion":"9","variant":"` + styleName + `"}}`,
	}
}

// compile arms the compiler double for c and returns a service call bound to
// it (callable from any goroutine: it only returns errors).
func (e *publishEnv) compile(t *testing.T, c content, frameCount int) func() (*videoapp.ComponentVariant, error) {
	t.Helper()
	compiled := nodeCompile(t, c.derived, c.bundleDoc, frameCount)
	return func() (*videoapp.ComponentVariant, error) {
		e.compiler.mu.Lock()
		e.compiler.compiled = compiled
		e.compiler.mu.Unlock()
		return e.svc.CreateVariant(context.Background(), e.p, c.source, c.style, c.vp, 30)
	}
}

// dbRow reads the row straight from the store (database truth).
func (e *publishEnv) dbRow(t *testing.T, c content) *videoapp.ComponentVariant {
	t.Helper()
	row, err := e.repo.VariantByHash(context.Background(), e.p.WorkspaceID, c.derived.VariantHash)
	require.NoError(t, err)
	return row
}

// rowCount counts the identity's rows in the database.
func (e *publishEnv) rowCount(t *testing.T, c content) int {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM video_component_variant WHERE workspace_id = $1 AND variant_hash = $2`,
		e.p.WorkspaceID, c.derived.VariantHash).Scan(&n))
	return n
}

// evidenceDigest reads the evidence digest off a row's report.
func evidenceDigest(t *testing.T, v *videoapp.ComponentVariant) string {
	t.Helper()
	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(v.Review, &report))
	return report.EvidenceDigest
}

// visualPass submits a passing HUMAN review bound to the row's current
// evidence (override accepts an automated warn).
func (e *publishEnv) visualPass(v *videoapp.ComponentVariant, override string) (*videoapp.ComponentVariant, error) {
	return e.svc.SubmitVisualReview(context.Background(), e.p, v.ID, videoapp.VisualReviewInput{
		Decision:       "pass",
		Note:           "looked at the contact sheet and the motion strip: layout, text and motion are as intended",
		EvidenceDigest: evidenceDigestOf(v),
		OverrideReason: override,
	})
}

func evidenceDigestOf(v *videoapp.ComponentVariant) string {
	var report videoapp.ReviewReport
	_ = json.Unmarshal(v.Review, &report)
	return report.EvidenceDigest
}

// publish compiles c and passes its visual review — the way a row reaches
// `published` since the visual gate.
func (e *publishEnv) publish(t *testing.T, create func() (*videoapp.ComponentVariant, error)) *videoapp.ComponentVariant {
	t.Helper()
	draft, err := create()
	require.NoError(t, err)
	published, err := e.visualPass(draft, "")
	require.NoError(t, err)
	require.Equal(t, videoapp.VariantStatusPublished, published.Status)
	return published
}

// TestServiceCompileLandsDraftWithRealEvidence_RealPG: the healthy lane on
// real PostgreSQL — the database row is a DRAFT carrying a report whose
// evidence objects exist in real storage and pass the byte-level gate; the
// replay of the intact row neither recompiles nor re-photographs.
func TestServiceCompileLandsDraftWithRealEvidence_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)

	draft, err := create()
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, draft.Status, "a compile never publishes")
	row := env.dbRow(t, c)
	assert.Equal(t, draft.ID, row.ID)
	assert.Equal(t, 1, env.rowCount(t, c))
	assert.Error(t, videoapp.ReviewAllowsPublish(row.Review), "nothing may publish on a report nobody concluded on")

	// Artifact pair in real storage, hashing to the row.
	bundle, err := readAll(ctx, env.store, row.BundleKey)
	require.NoError(t, err)
	assert.Equal(t, row.BundleBytesSHA256, fmt.Sprintf("%x", sha256.Sum256(bundle)))
	// Evidence in real storage under the tenant prefix, passing the gate.
	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(row.Review, &report))
	assert.Equal(t, 3, len(report.Images))
	prefix := videoapp.ReviewEvidencePrefix(env.p.WorkspaceID, videoapp.EvidenceKindVariant, row.VariantHash)
	for name, key := range report.Images {
		assert.True(t, strings.HasPrefix(key, prefix), "evidence %s must sit under the variant's tenant prefix", name)
	}
	require.NoError(t, videoapp.VerifyEvidence(ctx, env.store, row))
	objects, err := env.store.List(ctx, prefix)
	require.NoError(t, err)
	assert.Len(t, objects, 3, "exactly the report's evidence objects exist under the prefix")
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated}, env.audit.recorded())

	// Replay of the intact draft: same row, evidence kept, nothing re-run.
	again, err := create()
	require.NoError(t, err)
	assert.Equal(t, row.ID, again.ID)
	assert.Equal(t, videoapp.VariantStatusDraft, again.Status)
	assert.Equal(t, string(row.Review), string(again.Review))
	assert.Equal(t, 1, env.reviewer.callCount())
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated}, env.audit.recorded())
}

// TestServiceVisualReviewPublishes_RealPG: the conclusion reaches the
// database row, is bound to the evidence digest, and the audit names the
// transition. A stale digest is a conflict; a failing conclusion rejects.
func TestServiceVisualReviewPublishes_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)
	draft, err := create()
	require.NoError(t, err)

	// A conclusion drawn on other evidence is stale and changes nothing.
	_, err = env.svc.SubmitVisualReview(ctx, env.p, draft.ID, videoapp.VisualReviewInput{
		Decision: "pass", Note: "looked", EvidenceDigest: strings.Repeat("ab", 32)})
	require.ErrorIs(t, err, videoapp.ErrReviewEvidenceStale)
	assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)

	published, err := env.visualPass(draft, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, published.Status)
	dbRow := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusPublished, dbRow.Status, "the database row is published")
	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(dbRow.Review, &report))
	require.NotNil(t, report.Visual)
	assert.Equal(t, videoapp.ReviewPass, report.Visual.Decision)
	assert.Equal(t, env.p.UserID, report.Visual.Actor)
	assert.Equal(t, evidenceDigest(t, draft), report.Visual.EvidenceDigest)
	assert.True(t, dbRow.VisuallyVerified())
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantPublished}, env.audit.recorded())

	// The verdict is final: resubmitting the SAME conclusion is an idempotent
	// replay (a double click is not a conflict); a different one is.
	replayed, err := env.visualPass(published, "")
	require.NoError(t, err)
	assert.Equal(t, string(published.Review), string(replayed.Review), "the first conclusion's timestamp is kept")
	_, err = env.svc.SubmitVisualReview(ctx, env.p, draft.ID, videoapp.VisualReviewInput{
		Decision: "pass", Note: "actually, on second thought", EvidenceDigest: evidenceDigest(t, published),
	})
	require.ErrorIs(t, err, videoapp.ErrVariantAlreadyReviewed)
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantPublished}, env.audit.recorded(),
		"a replay records nothing")

	// A failing conclusion on a fresh variant rejects it in the database.
	c2 := env.content(t, "midnight-fail", videoapp.Viewport{Width: 1080, Height: 1920})
	draft2, err := env.compile(t, c2, 90)()
	require.NoError(t, err)
	rejected, err := env.svc.SubmitVisualReview(ctx, env.p, draft2.ID, videoapp.VisualReviewInput{
		Decision: "fail", Note: "the title overflows the safe area", EvidenceDigest: evidenceDigest(t, draft2), Reviewer: "agent"})
	require.ErrorIs(t, err, videoapp.ErrVariantReviewFailed)
	assert.Equal(t, videoapp.VariantStatusRejected, rejected.Status)
	assert.Equal(t, videoapp.VariantStatusRejected, env.dbRow(t, c2).Status)
}

// TestServiceVisualReviewVerifiesRealEvidence_RealPG: the conclusion must be
// about evidence that is still whole in real storage.
func TestServiceVisualReviewVerifiesRealEvidence_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)

	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(draft.Review, &report))
	key := report.Images["contact-sheet"]

	// Substituted bytes: the object no longer hashes to the recorded ones.
	_, err = env.store.Put(ctx, key, "image/png", bytes.NewReader(gradientPNG(200)))
	require.NoError(t, err)
	_, err = env.visualPass(draft, "")
	require.Error(t, err)
	require.NotErrorIs(t, err, videoapp.ErrReviewEvidenceStale)
	assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)

	// Vanished object.
	require.NoError(t, env.store.Delete(ctx, key))
	_, err = env.visualPass(draft, "")
	require.Error(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)

	// Not an image at all.
	_, err = env.store.Put(ctx, key, "image/png", bytes.NewReader([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)))
	require.NoError(t, err)
	_, err = env.visualPass(draft, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decodable PNG")
	assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)
}

// TestServiceVisualReviewWarnOverride_RealPG: an automated warn publishes
// only with a written reason, persisted on the database row.
func TestServiceVisualReviewWarnOverride_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight-warn", videoapp.Viewport{Width: 1080, Height: 1920})
	compiled := nodeCompile(t, c.derived, c.bundleDoc, 90)
	compiled.Degraded = []string{"fonts.subset"}
	create := func() (*videoapp.ComponentVariant, error) {
		env.compiler.mu.Lock()
		env.compiler.compiled = compiled
		env.compiler.mu.Unlock()
		return env.svc.CreateVariant(context.Background(), env.p, c.source, c.style, c.vp, 30)
	}
	draft, err := create()
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, draft.Status)

	_, err = env.visualPass(draft, "")
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errors.As(err, &we) && we.Code == "E_VIDEO_REVIEW_OVERRIDE_REQUIRED", "%v", err)
	assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)

	published, err := env.visualPass(draft, "subset degradation accepted for this campaign")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, published.Status)
	assert.Equal(t, "subset degradation accepted for this campaign", env.dbRow(t, c).ReviewOverrideReason)
}

// TestServiceCreateVariant_StorageFailureLeavesDraft_RealPG is the audit's
// reproduced scenario: the object write fails AFTER the row exists. The
// database must hold a DRAFT row (never a published one), and the retry of the
// same content — the "replay" the old order could not repair — completes the
// work on that very row, which then needs (and accepts) its visual review.
func TestServiceCreateVariant_StorageFailureLeavesDraft_RealPG(t *testing.T) {
	cases := []struct {
		name   string
		suffix string
	}{
		{"bundle write fails", ".bundle.json"},
		{"manifest write fails", ".manifest.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newPublishEnv(t)
			c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
			create := env.compile(t, c, 90)
			env.store.arm(tc.suffix, errors.New("storage outage: disk full"))

			out, err := create()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "disk full")
			assert.Nil(t, out)
			row := env.dbRow(t, c)
			require.NotNil(t, row)
			assert.Equal(t, videoapp.VariantStatusDraft, row.Status,
				"the database must never report a variant whose objects do not exist")
			assert.Equal(t, 1, env.rowCount(t, c))
			assert.Equal(t, 0, env.reviewer.callCount(), "nothing is photographed before the artifacts verify")

			// The outage heals; the same content is submitted again.
			env.store.heal()
			draft, err := create()
			require.NoError(t, err)
			assert.Equal(t, videoapp.VariantStatusDraft, draft.Status)
			assert.Equal(t, row.ID, draft.ID, "the retry completes the SAME row")
			assert.Equal(t, 1, env.rowCount(t, c), "the retry must not fork an identity")
			require.NoError(t, videoapp.VerifyEvidence(context.Background(), env.store, env.dbRow(t, c)))
			assert.Equal(t, 2, env.compiler.callCount())

			published, err := env.visualPass(draft, "")
			require.NoError(t, err)
			assert.Equal(t, videoapp.VariantStatusPublished, env.dbRow(t, c).Status)
			for _, key := range []string{published.BundleKey, published.ManifestKey} {
				if _, err := readAll(context.Background(), env.store, key); err != nil {
					t.Fatalf("published row's object %s unreadable after recovery: %v", key, err)
				}
			}
			assert.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantPublished},
				env.audit.recorded())
		})
	}
}

// TestServiceCreateVariant_DamagedObjectsRepaired_RealPG: a published row
// whose manifest vanished from storage is repaired by the next compile of the
// same content — the database verdict is untouched.
func TestServiceCreateVariant_DamagedObjectsRepaired_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)

	first := env.publish(t, create)
	require.NoError(t, env.store.Delete(ctx, first.ManifestKey))

	second, err := create()
	require.NoError(t, err)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, videoapp.VariantStatusPublished, second.Status)
	assert.Equal(t, string(first.Review), string(second.Review), "the stored verdict is reused")
	manifest, err := readAll(ctx, env.store, second.ManifestKey)
	require.NoError(t, err, "the manifest is restored")
	assert.Contains(t, string(manifest), second.BundleHash)
	assert.Equal(t, 2, env.compiler.callCount())
	assert.Equal(t, 1, env.reviewer.callCount(), "a final row's evidence is not re-collected")
}

// TestServiceCreateVariant_ConcurrentReplay_RealPG: N goroutines compile the
// same content at once. The database ends with exactly ONE row and real
// storage with exactly ONE evidence set; every caller receives that row's id
// (the persistence section is serialized per identity and the guarded
// transition is idempotent under real row locks).
func TestServiceCreateVariant_ConcurrentReplay_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)

	const n = 12
	results := make([]*videoapp.ComponentVariant, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = create()
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		require.NoError(t, errs[i], "caller %d", i)
	}
	assert.Equal(t, 1, env.rowCount(t, c), "one content = one database row")
	row := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusDraft, row.Status)
	for i := 0; i < n; i++ {
		assert.Equal(t, row.ID, results[i].ID, "caller %d sees the stored row", i)
		assert.Equal(t, string(row.Review), string(results[i].Review), "caller %d sees the stored evidence", i)
	}
	assert.LessOrEqual(t, env.compiler.callCount(), n)
	assert.GreaterOrEqual(t, env.compiler.callCount(), 1)
	assert.Equal(t, 1, env.reviewer.callCount(), "the identity is photographed exactly once")
	objects, err := env.store.List(ctx, videoapp.ReviewEvidencePrefix(env.p.WorkspaceID, videoapp.EvidenceKindVariant, row.VariantHash))
	require.NoError(t, err)
	assert.Len(t, objects, 3)
	require.NoError(t, videoapp.VerifyEvidence(ctx, env.store, row))

	// A concurrent burst of visual reviews publishes the row exactly once.
	var wg2 sync.WaitGroup
	publishErrs := make([]error, n)
	for i := 0; i < n; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			_, publishErrs[i] = env.visualPass(row, "")
		}(i)
	}
	wg2.Wait()
	for i := 0; i < n; i++ {
		require.NoError(t, publishErrs[i], "reviewer %d", i)
	}
	assert.Equal(t, videoapp.VariantStatusPublished, env.dbRow(t, c).Status)
	published := 0
	for _, action := range env.audit.recorded() {
		if action == videoapp.AuditComponentVariantPublished {
			published++
		}
	}
	assert.Equal(t, 1, published, "one publish audit for one row, however many reviewers raced")
}

// TestServiceCreateVariant_RecoveredVariantIsReplaceable_RealPG: the variant
// that a storage outage left in draft is refused by Replace; once the replay
// lands its objects AND the visual review publishes it, the same Replace call
// swaps the project's node element onto it — the project write running through
// the real ProjectService.Mutate over the same pool.
func TestServiceCreateVariant_RecoveredVariantIsReplaceable_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	vp := videoapp.Viewport{Width: 960, Height: 540}

	// A healthy, reviewed incumbent variant B and a project whose hero node
	// shows it.
	incumbent := env.content(t, "ink-incumbent", vp)
	incumbentOut := env.publish(t, env.compile(t, incumbent, 90))
	require.Equal(t, videoapp.VariantStatusPublished, incumbentOut.Status)

	// The project write validates node keys through the registry-or-storage
	// contract, so the real service must see the same object store.
	projects := videoapp.NewProjectService(env.pool, videoapp.Ports{
		Membership: wsMember{wsID: env.p.WorkspaceID, userID: env.p.UserID},
		Audit:      env.audit,
		Store:      env.store,
	}, nil)
	env.svc.WithProjectMutator(projects)
	project, err := projects.Create(ctx, env.p, "replace-after-recovery")
	require.NoError(t, err)

	// Install the hero node element bound to the incumbent (same shape as the
	// plan's node fixture: 90 frames, window [0,90), 1920x1080 canvas).
	zero := 0
	nodeIR := &videoapp.IR{
		Meta:   videoapp.Meta{FPS: 30, Width: 1920, Height: 1080, DurationSec: 4},
		Script: "replace-after-recovery fixture",
		Beats:  &videoapp.BeatGrid{BPM: 120, Bars: 64, Moments: []videoapp.BeatMoment{}},
		Elements: []videoapp.Element{{
			ID: "hero", Type: videoapp.ElementNode,
			X: 0, Y: 0, W: vp.Width, H: vp.Height, Z: 1,
			Node: &videoapp.NodeRef{
				ManifestKey:       incumbentOut.ManifestKey,
				BundleKey:         incumbentOut.BundleKey,
				BundleHash:        incumbentOut.BundleHash,
				BundleBytesSHA256: incumbentOut.BundleBytesSHA256,
				AtFrame:           &zero,
				FrameCount:        90,
				FPS:               30,
				ViewportW:         vp.Width,
				ViewportH:         vp.Height,
			},
		}},
	}
	version, _, err := projects.Mutate(ctx, env.p, project.ID, nil, func(ir *videoapp.IR) error {
		*ir = *nodeIR
		return nil
	})
	require.NoError(t, err, "install the incumbent node element")

	// Variant A: the compile whose manifest write fails → draft.
	stuck := env.content(t, "midnight-stuck", vp)
	createStuck := env.compile(t, stuck, 90)
	env.store.arm(".manifest.json", errors.New("storage outage: disk full"))
	_, err = createStuck()
	require.Error(t, err)
	stuckRow := env.dbRow(t, stuck)
	require.Equal(t, videoapp.VariantStatusDraft, stuckRow.Status)

	_, err = env.svc.Replace(ctx, env.p, project.ID, "hero", stuckRow.ID, &version)
	require.Error(t, err, "a draft variant must not enter a project")
	assert.ErrorIs(t, err, videoapp.ErrVariantNotEmbeddable)
	afterRefusal, err := projects.Get(ctx, env.p, project.ID)
	require.NoError(t, err)
	assert.Equal(t, version, afterRefusal.Version, "the refused swap must not bump the project version")

	// Recovery, then the same Replace succeeds on the committed project row
	// once the visual review publishes the variant.
	env.store.heal()
	draft, err := createStuck()
	require.NoError(t, err)
	require.Equal(t, videoapp.VariantStatusDraft, draft.Status)
	_, err = env.svc.Replace(ctx, env.p, project.ID, "hero", stuckRow.ID, &version)
	assert.ErrorIs(t, err, videoapp.ErrVariantNotEmbeddable, "a reviewed-by-nobody variant is not embeddable")

	recovered, err := env.visualPass(draft, "")
	require.NoError(t, err)
	require.Equal(t, videoapp.VariantStatusPublished, recovered.Status)
	require.Equal(t, stuckRow.ID, recovered.ID)

	newVersion, err := env.svc.Replace(ctx, env.p, project.ID, "hero", stuckRow.ID, &version)
	require.NoError(t, err, "replace after recovery and review")
	assert.Equal(t, version+1, newVersion)
	after, err := projects.Get(ctx, env.p, project.ID)
	require.NoError(t, err)
	assert.Equal(t, newVersion, after.Version)
	require.Len(t, after.IR.Elements, 1)
	got := after.IR.Elements[0].Node
	require.NotNil(t, got)
	assert.Equal(t, recovered.ManifestKey, got.ManifestKey)
	assert.Equal(t, recovered.BundleKey, got.BundleKey)
	assert.Equal(t, recovered.BundleHash, got.BundleHash)
	assert.NotEqual(t, incumbentOut.BundleKey, got.BundleKey, "the node now names the recovered variant's own artifact")
}

// TestEvidenceKeysAuthorizedByOwningRow_RealPG (delivery audit R-15 #3): the
// file-route ladder serves review evidence to members of the workspace that
// owns the variant, and to nobody else — a tenant prefix alone was never a
// credential.
func TestEvidenceKeysAuthorizedByOwningRow_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	ctx := context.Background()
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)
	projects := videoapp.NewProjectService(env.pool, videoapp.Ports{
		Membership: wsMember{wsID: env.p.WorkspaceID, userID: env.p.UserID},
		Store:      env.store,
	}, nil)

	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(draft.Review, &report))
	for name, key := range report.Images {
		ok, err := projects.CanAccessKey(ctx, env.p, key)
		require.NoError(t, err)
		assert.True(t, ok, "the owning workspace must be served its evidence %s", name)
	}

	// Another workspace's member: the same key is a miss.
	_, otherWs := mkExtraWorkspace(t, env.pool)
	alien := &webx.Principal{UserID: env.p.UserID, WorkspaceID: otherWs, Source: webx.SourceSession}
	ok, err := projects.CanAccessKey(ctx, alien, report.Images["contact-sheet"])
	require.NoError(t, err)
	assert.False(t, ok, "evidence of another workspace must not be served")

	// An evidence key whose subject row does not exist in the caller's
	// workspace is a miss too (the prefix alone grants nothing).
	ghost := videoapp.ReviewEvidenceKey(env.p.WorkspaceID, videoapp.EvidenceKindVariant, strings.Repeat("ab", 32), "contact-sheet")
	ok, err = projects.CanAccessKey(ctx, env.p, ghost)
	require.NoError(t, err)
	assert.False(t, ok)

	// Project / render evidence follow the same rule through their rows.
	ghostProject := videoapp.ReviewEvidenceKey(env.p.WorkspaceID, videoapp.EvidenceKindProject, "00000000-0000-0000-0000-000000000000", "contact-sheet")
	ok, err = projects.CanAccessKey(ctx, env.p, ghostProject)
	require.NoError(t, err)
	assert.False(t, ok)
	malformed := videoapp.ReviewEvidenceKey(env.p.WorkspaceID, videoapp.EvidenceKindProject, "not-a-uuid", "contact-sheet")
	ok, err = projects.CanAccessKey(ctx, env.p, malformed)
	require.NoError(t, err)
	assert.False(t, ok)
}

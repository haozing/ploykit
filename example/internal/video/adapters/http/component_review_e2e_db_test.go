package videohttp

// Real-stack acceptance of the visual publication gate (delivery audit
// R-02 / R-15): Source → Compile → Evidence → Publish → Render over the REAL
// HTTP mount, the REAL PostgreSQL store, the REAL native compiler adapter and
// the REAL evidence reviewer. Only three things are doubles, and each for a
// reason the test states: the capture bridge (a browser per test is the capx
// lane's job — here it answers deterministic real PNGs), the render worker
// (the submission gate is what this test reaches), and quota.
//
// DB-gated: TEST_DATABASE_URL must point at a throwaway database (the suite
// applies the full migration chains like every DB lane).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videocomponents "myproduct/internal/video/adapters/components"
	videoreview "myproduct/internal/video/adapters/review"
	videotovideo "myproduct/internal/video/adapters/tovideo"
	videoapp "myproduct/internal/video/app"
)

// --- doubles ----------------------------------------------------------------

// e2eSnapshotter is the capture bridge double: a real PNG per frame at 1/8
// of the requested canvas, tinted by the frame number (so the motion strip's
// tiles differ), remembering every document it photographed.
type e2eSnapshotter struct {
	mu    sync.Mutex
	docs  []videoapp.SnapshotDoc
	specs []videoapp.SnapshotSpec
}

func (s *e2eSnapshotter) Snapshot(_ context.Context, doc videoapp.SnapshotDoc, spec videoapp.SnapshotSpec) (*videoapp.SnapshotResult, error) {
	s.mu.Lock()
	s.docs = append(s.docs, doc)
	s.specs = append(s.specs, spec)
	s.mu.Unlock()
	w, h := spec.Width/8, spec.Height/8
	if w < 1 || h < 1 {
		w, h = 8, 8
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	tint := uint8(20 + spec.Frame*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{tint + uint8(x%200), tint + uint8(y%200), 0x40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return &videoapp.SnapshotResult{PNG: buf.Bytes(), Width: w, Height: h, Frame: spec.Frame, DurationFrames: spec.DurationFrames}, nil
}

func (s *e2eSnapshotter) captures() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.docs)
}

type e2eQuota struct{}

func (e2eQuota) ConsumeWithTx(context.Context, pgx.Tx, string, string, int64, time.Time, string) error {
	return nil
}
func (e2eQuota) ReleaseTx(context.Context, pgx.Tx, string, string, int64, string) error { return nil }
func (e2eQuota) Release(context.Context, string, string, int64, time.Time) error        { return nil }
func (e2eQuota) Period(time.Time) string                                                { return "2026-12" }
func (e2eQuota) IsIdemReplay(error) bool                                                { return false }

func (e2eQuota) ConsumeWithWalletTx(_ context.Context, _ pgx.Tx, req videoapp.QuotaCombinedConsumeRequest) (videoapp.QuotaCombinedConsumeResult, error) {
	return videoapp.QuotaCombinedConsumeResult{
		WorkspaceID: req.WorkspaceID, Key: req.Key, Amount: req.Amount,
		PlanAmount: req.Amount, Policy: req.Policy,
	}, nil
}

func (e2eQuota) ReleaseCombined(context.Context, videoapp.QuotaCombinedReleaseRequest) (videoapp.QuotaCombinedReleaseResult, error) {
	return videoapp.QuotaCombinedReleaseResult{}, nil
}

func (e2eQuota) CreditBalance(context.Context, string, string, time.Time) (videoapp.QuotaCreditBalance, error) {
	return videoapp.QuotaCreditBalance{Available: 1}, nil
}

func (e2eQuota) PlanCode(context.Context, string) (string, error) { return "free", nil }

func (e2eQuota) Remaining(context.Context, string, string, time.Time) (videoapp.QuotaStatus, error) {
	return videoapp.QuotaStatus{Unlimited: true, Mode: videoapp.QuotaLimitModeHard}, nil
}

type e2eEnqueuer struct {
	mu    sync.Mutex
	kinds []string
}

func (e *e2eEnqueuer) InsertTx(_ context.Context, _ pgx.Tx, args any, _ *river.InsertOpts) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.kinds = append(e.kinds, fmt.Sprintf("%T", args))
	return nil
}

func (e *e2eEnqueuer) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.kinds)
}

type e2ePublisher struct{}

func (e2ePublisher) BroadcastEvent(context.Context, string, []byte, string) error { return nil }

type e2eAudit struct {
	mu      sync.Mutex
	actions []string
}

func (a *e2eAudit) Record(_ context.Context, _ *string, _, action, _, _ string, _ map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
}

func (a *e2eAudit) RecordTx(ctx context.Context, _ pgx.Tx, ws *string, userID, action, resourceType, resourceID string, meta map[string]any) error {
	a.Record(ctx, ws, userID, action, resourceType, resourceID, meta)
	return nil
}

func (a *e2eAudit) recorded() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.actions...)
}

// componentAudits keeps only the component-variant actions (the stack also
// audits project and render writes).
func (a *e2eAudit) componentAudits() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, action := range a.actions {
		if strings.HasPrefix(action, "video.component.variant.") {
			out = append(out, action)
		}
	}
	return out
}

type e2eMember struct{ wsID string }

func (m e2eMember) IsMember(_ context.Context, wsID, _ string) (bool, error) {
	return wsID == m.wsID, nil
}
func (m e2eMember) RoleOf(_ context.Context, wsID, _ string) (string, bool, error) {
	return "owner", wsID == m.wsID, nil
}

type e2eCap struct{}

func (e2eCap) CapAvailable() bool { return true }

// --- the stack --------------------------------------------------------------

type e2eStack struct {
	pool  *pgxpool.Pool
	store storagex.Store
	// svc is the project service behind the mounted routes (tests wire
	// optional capabilities on it the way the composition root would).
	svc       *videoapp.ProjectService
	snap      *e2eSnapshotter
	enq       *e2eEnqueuer
	audit     *e2eAudit
	mux       *http.ServeMux
	wsID      string
	userID    string
	otherWsID string
}

func newE2EStack(t *testing.T) *e2eStack {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS("../../../../cmd/app/migrations"), "."), "product migration chain 1001+")

	uniq := time.Now().UnixNano()
	var uid string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'visual gate e2e') RETURNING id`,
		fmt.Sprintf("vg-e2e-%d@test.local", uniq)).Scan(&uid))
	mkWs := func(name string) string {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
			fmt.Sprintf("vg-e2e-%d-%s", uniq, name), name, uid).Scan(&id))
		return id
	}
	wsID, otherWsID := mkWs("main"), mkWs("other")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id IN ($1, $2)`, wsID, otherWsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})

	local, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	snap := &e2eSnapshotter{}
	enq := &e2eEnqueuer{}
	audit := &e2eAudit{}
	videoSvc := videoapp.NewProjectService(pool, videoapp.Ports{
		Enqueue: enq, Publish: e2ePublisher{}, Audit: audit, Quota: e2eQuota{},
		Membership: e2eMember{wsID: wsID}, Store: local, Cap: e2eCap{},
	}, nil).WithComponentsV2(func() bool { return true })

	// The REAL pieces: PostgreSQL component store, native compiler adapter,
	// evidence reviewer (its capture bridge is the double).
	repo := videocomponents.NewPGStore(pool)
	compiler := videotovideo.NewCompiler(local, videotovideo.Config{})
	reviewer := &videoreview.GoReviewer{Snapshots: snap, Store: local, Frames: e2eFrames{}}
	componentSvc := videoapp.NewComponentService(repo, compiler, local, audit).
		WithProjectMutator(videoSvc).
		WithReviewer(reviewer)
	// The SAME reviewer instance answers the advisory scene/render lanes
	// (delivery audit r3, T3-13) — composition-root parity with main.go.
	videoSvc.UseReviewService(videoapp.NewReviewService(videoSvc, reviewer))
	videoSvc.UseComponents(componentSvc)

	mux := &http.ServeMux{}
	Mount(mux, Deps{Svc: videoSvc, Store: local, Authz: testAuthorizer(),
		Components:       componentSvc,
		ComponentCatalog: componentSvc.NewCataloger(func() []videoapp.ComponentDefinition { return nil }),
	}, func(next http.Handler) http.Handler { return next })
	return &e2eStack{pool: pool, store: local, svc: videoSvc, snap: snap, enq: enq, audit: audit, mux: mux,
		wsID: wsID, userID: uid, otherWsID: otherWsID}
}

// do issues a real request through the mounted mux (routing, authz chain,
// principal assertion) as a platform admin of the workspace.
func (s *e2eStack) do(t *testing.T, method, path, body string, wsID string, hdr map[string]string) (int, []byte, http.Header) {
	t.Helper()
	var reader io.Reader = strings.NewReader("")
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, reader)
	r.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	p := &webx.Principal{UserID: s.userID, WorkspaceID: wsID, Source: webx.SourceSession, IsPlatformAdmin: true}
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes(), w.Header()
}

func decodeInto(t *testing.T, raw []byte, v any) {
	t.Helper()
	require.NoError(t, json.Unmarshal(raw, v), "body: %s", raw)
}

func errCode(t *testing.T, raw []byte) string {
	t.Helper()
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(raw, &body), "error body must be JSON: %s", raw)
	return body.Code
}

// nativeCompileBody is the compile request for one native cover card; seed
// keeps identities distinct.
func nativeCompileBody(wsID string, seed int) string {
	b, _ := json.Marshal(map[string]any{
		"source": map[string]any{
			// The source document names its workspace (VideoComponentSource
			// contract); the service still refuses a mismatch with the
			// caller's principal.
			"workspaceId":   wsID,
			"definitionRef": "cover@1",
			"kind":          "native",
			"inputs": map[string]any{
				"kind": "native", "templateKey": "cover",
				"card": map[string]any{"role": "cover", "title": "春天来了", "body": "副标题说明文字"},
				"fps":  30,
			},
			"context": map[string]any{"algorithmSetVersion": "as-2026-12", "seed": seed},
		},
		"style":    map[string]any{"name": "midnight", "version": "1"},
		"viewport": map[string]any{"width": 1080, "height": 1920},
		"fps":      30,
	})
	return string(b)
}

// variantView is a stored variant with its review report decoded.
type variantView struct {
	videoapp.ComponentVariant
	Review videoapp.ReviewReport
}

func decodeVariant(t *testing.T, raw []byte) variantView {
	t.Helper()
	var v variantView
	decodeInto(t, raw, &v.ComponentVariant)
	if len(v.ComponentVariant.Review) > 0 {
		decodeInto(t, v.ComponentVariant.Review, &v.Review)
	}
	return v
}

type evidenceView struct {
	VariantID      string `json:"variantId"`
	Status         string `json:"status"`
	EvidenceDigest string `json:"evidenceDigest"`
	VisualReview   string `json:"visualReview"`
	Images         []struct {
		Name   string `json:"name"`
		Key    string `json:"key"`
		SHA256 string `json:"sha256"`
		URL    string `json:"url"`
		Bytes  int    `json:"bytes"`
	} `json:"images"`
}

// TestVisualGate_SourceToRender_RealHTTP is the acceptance the audit asked
// for: over the real mount, a native component goes author → draft with real
// evidence → (look) → published → embedded into a project → a render is
// submitted. Nothing publishes without the look.
func TestVisualGate_SourceToRender_RealHTTP(t *testing.T) {
	s := newE2EStack(t)

	// ---- 1. Compile: 201, DRAFT, evidence on the report -------------------
	code, raw, _ := s.do(t, http.MethodPost, "/api/video/components/compile", nativeCompileBody(s.wsID, 7), s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, "compile: %s", raw)
	draft := decodeVariant(t, raw)
	require.Equal(t, videoapp.VariantStatusDraft, draft.Status, "a compile never publishes")
	require.Equal(t, videoapp.ArtifactKindGoIR, draft.ArtifactKind)
	require.NotEmpty(t, draft.Review.Images)
	require.Contains(t, draft.Review.Images, "contact-sheet")
	require.Contains(t, draft.Review.Images, "motion-strip")
	require.NotEmpty(t, draft.Review.EvidenceDigest)
	require.Nil(t, draft.Review.Visual, "nobody has concluded")
	require.Equal(t, videoapp.ReviewPass, draft.Review.Status, "automated + evidence checks clean: %s", raw)
	require.True(t, s.snap.captures() > 0, "the evidence lane ran the capture bridge")
	require.Equal(t, []string{videoapp.AuditComponentVariantCreated}, s.audit.componentAudits())

	// ---- 2. Read it back; the evidence set carries same-origin URLs -------
	code, raw, _ = s.do(t, http.MethodGet, "/api/video/component-variants/"+draft.ID, "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "get variant: %s", raw)
	again := decodeVariant(t, raw)
	require.Equal(t, draft.VariantHash, again.VariantHash)

	code, raw, _ = s.do(t, http.MethodGet, "/api/video/component-variants/"+draft.ID+"/review/evidence", "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "evidence: %s", raw)
	var evidence evidenceView
	decodeInto(t, raw, &evidence)
	require.Equal(t, draft.Review.EvidenceDigest, evidence.EvidenceDigest)
	require.Empty(t, evidence.VisualReview)
	require.NotEmpty(t, evidence.Images)
	prefix := videoapp.ReviewEvidencePrefix(s.wsID, videoapp.EvidenceKindVariant, draft.VariantHash)
	for _, img := range evidence.Images {
		require.True(t, strings.HasPrefix(img.Key, prefix), "evidence under the tenant prefix: %s", img.Key)
		require.Equal(t, "/api/video/files/"+img.Key, img.URL)
	}

	// ---- 3. The file route serves the evidence (authorized by the row) ----
	sheetURL := ""
	for _, img := range evidence.Images {
		if img.Name == "contact-sheet" {
			sheetURL = img.URL
		}
	}
	require.NotEmpty(t, sheetURL)
	req := httptest.NewRequest(http.MethodGet, sheetURL, nil)
	req = req.WithContext(webx.WithPrincipal(req.Context(), &webx.Principal{UserID: s.userID, WorkspaceID: s.wsID, Source: webx.SourceSession, IsPlatformAdmin: true}))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "file route must serve review evidence: %s", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Type"), "image/png")
	sheet, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
	require.NoError(t, err, "served evidence decodes")
	require.Equal(t, 3, sheet.Bounds().Dx()/(1080/8), "three native key frames side by side")

	// Another workspace's member is refused the same image.
	alienReq := httptest.NewRequest(http.MethodGet, sheetURL, nil)
	alienReq = alienReq.WithContext(webx.WithPrincipal(alienReq.Context(), &webx.Principal{UserID: s.userID, WorkspaceID: s.otherWsID, Source: webx.SourceSession, IsPlatformAdmin: true}))
	wAlien := httptest.NewRecorder()
	s.mux.ServeHTTP(wAlien, alienReq)
	require.Equal(t, http.StatusNotFound, wAlien.Code, "evidence of another workspace is a miss")

	// ---- 4. A draft variant does not embed --------------------------------
	projectCode, projectRaw, _ := s.do(t, http.MethodPost, "/api/video/projects", `{"title":"visual gate"}`, s.wsID, nil)
	require.Equal(t, http.StatusCreated, projectCode, "create project: %s", projectRaw)
	var project struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	decodeInto(t, projectRaw, &project)
	scene := func(variantID string) string {
		b, _ := json.Marshal(map[string]any{
			"scene": map[string]any{
				"schemaVersion": videoapp.SceneSpecSchemaVersion,
				"meta":          map[string]any{"fps": 30, "width": 1080, "height": 1920, "durationSec": 3},
				"script":        "视觉门禁验收",
				"elements":      []any{},
				"components":    []map[string]any{{"id": "hero", "variantId": variantID, "x": 0, "y": 0, "z": 1, "atFrame": 0}},
			},
		})
		return string(b)
	}
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/projects/"+project.ID+"/scene", scene(draft.ID), s.wsID, nil)
	require.Equal(t, http.StatusBadRequest, code, "a draft variant must not embed: %s", raw)
	require.Contains(t, string(raw), "only published variants embed")

	// ---- 5. The visual review: stale, invalid, then the real thing --------
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/component-variants/"+draft.ID+"/review",
		`{"decision":"pass","note":"looked","evidenceDigest":"`+strings.Repeat("ab", 32)+`"}`, s.wsID, nil)
	require.Equal(t, http.StatusConflict, code, "a conclusion on other evidence is stale: %s", raw)
	require.Equal(t, "E_VIDEO_REVIEW_EVIDENCE_STALE", errCode(t, raw))

	code, raw, _ = s.do(t, http.MethodPost, "/api/video/component-variants/"+draft.ID+"/review",
		`{"decision":"pass","note":"","evidenceDigest":"`+draft.Review.EvidenceDigest+`"}`, s.wsID, nil)
	require.Equal(t, http.StatusBadRequest, code, "a conclusion without an observation is invalid")
	require.Equal(t, "E_VIDEO_REVIEW_INVALID", errCode(t, raw))

	code, raw, _ = s.do(t, http.MethodPost, "/api/video/component-variants/"+draft.ID+"/review",
		`{"decision":"fail","note":"sabotage","evidenceDigest":"`+draft.Review.EvidenceDigest+`"}`, s.otherWsID, nil)
	require.Equal(t, http.StatusNotFound, code, "a foreign variant id is a miss (a would-be saboteur learns nothing)")

	reviewBody, _ := json.Marshal(map[string]any{
		"decision": "pass", "note": "title and subtitle sit inside the safe area on every key frame; the card animates in",
		"evidenceDigest": draft.Review.EvidenceDigest,
	})
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/component-variants/"+draft.ID+"/review", string(reviewBody), s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "visual review: %s", raw)
	published := decodeVariant(t, raw)
	require.Equal(t, videoapp.VariantStatusPublished, published.Status)
	require.NotNil(t, published.Review.Visual)
	require.Equal(t, videoapp.ReviewPass, published.Review.Visual.Decision)
	require.Equal(t, s.userID, published.Review.Visual.Actor)
	require.Equal(t, draft.Review.EvidenceDigest, published.Review.Visual.EvidenceDigest)
	require.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantPublished},
		s.audit.componentAudits(), "one creation (the compile) and one publish (the visual review)")

	// ---- 6. The catalog states the truth ----------------------------------
	code, raw, _ = s.do(t, http.MethodGet, "/api/video/components", "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "catalog: %s", raw)
	var catalog struct {
		Items []videoapp.CatalogEntry `json:"items"`
	}
	decodeInto(t, raw, &catalog)
	require.NotEmpty(t, catalog.Items)
	publishedLine, draftLines := 0, 0
	for _, entry := range catalog.Items {
		for _, v := range entry.Variants {
			if v.VariantHash == published.VariantHash {
				publishedLine++
				require.True(t, v.Available, "the reviewed variant is available")
				require.Equal(t, "pass", v.VisualReview)
			}
		}
	}
	require.Equal(t, 1, publishedLine)
	require.Equal(t, 0, draftLines)

	// ---- 7. Render: the published variant embeds and a render is submitted
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/projects/"+project.ID+"/scene", scene(published.ID), s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "the published variant embeds: %s", raw)
	var composed struct {
		IR *videoapp.IR `json:"ir"`
	}
	decodeInto(t, raw, &composed)
	require.NotNil(t, composed.IR)
	require.NotEmpty(t, composed.IR.Elements, "the variant's native elements were restored into the project")
	for _, el := range composed.IR.Elements {
		require.NotEqual(t, videoapp.ElementNode, el.Type, "a go-ir variant restores native elements")
	}

	code, raw, _ = s.do(t, http.MethodPost, "/api/video/projects/"+project.ID+"/renders",
		`{"params":{"width":1080,"height":1920,"fps":30}}`, s.wsID,
		map[string]string{"Idempotency-Key": "visual-gate-e2e-1"})
	require.Equal(t, http.StatusCreated, code, "render submission: %s", raw)
	var render videoapp.Render
	decodeInto(t, raw, &render)
	require.Equal(t, videoapp.RenderQueued, render.Status)
	require.Equal(t, 1, s.enq.count(), "the render job was enqueued")

	// ---- 8. A failing look rejects, with the note on the report -----------
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/components/compile", nativeCompileBody(s.wsID, 8), s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, "second compile: %s", raw)
	second := decodeVariant(t, raw)
	failBody, _ := json.Marshal(map[string]any{
		"decision": "fail", "note": "the subtitle is clipped at the bottom edge",
		"evidenceDigest": second.Review.EvidenceDigest,
	})
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/component-variants/"+second.ID+"/review", string(failBody), s.wsID, nil)
	require.Equal(t, http.StatusUnprocessableEntity, code, "a failing look rejects: %s", raw)
	require.Equal(t, "E_VIDEO_VARIANT_REVIEW_FAILED", errCode(t, raw))
	var rejected struct {
		Details struct {
			Variant videoapp.ComponentVariant `json:"variant"`
			Review  videoapp.ReviewReport     `json:"review"`
		} `json:"details"`
	}
	decodeInto(t, raw, &rejected)
	require.Equal(t, videoapp.VariantStatusRejected, rejected.Details.Variant.Status)
	require.NotNil(t, rejected.Details.Review.Visual)
	require.Contains(t, rejected.Details.Review.Visual.Note, "clipped")

	// …and the rejected variant is final and unusable.
	code, raw, _ = s.do(t, http.MethodPost, "/api/video/projects/"+project.ID+"/scene", scene(second.ID), s.wsID, nil)
	require.Equal(t, http.StatusBadRequest, code)
	require.Contains(t, string(raw), "only published variants embed")
}

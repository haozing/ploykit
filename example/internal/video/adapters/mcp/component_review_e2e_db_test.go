package videomcp

// Real-transport acceptance of the visual publication gate on the MCP face
// (delivery audit R-02 / R-15): the Agent's loop Source → Compile → Evidence
// → Review → Publish → Render over the REAL MCP server/client transports, the
// REAL PostgreSQL store, the REAL native compiler adapter and the REAL
// evidence reviewer. The capture bridge and the render worker are doubles for
// the same reasons as in the HTTP acceptance (a browser and an encoder per
// test belong to the capx lane).
//
// DB-gated: TEST_DATABASE_URL must point at a throwaway database.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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

type mcpSnap struct{}

func (mcpSnap) Snapshot(_ context.Context, _ videoapp.SnapshotDoc, spec videoapp.SnapshotSpec) (*videoapp.SnapshotResult, error) {
	w, h := spec.Width/8, spec.Height/8
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	tint := uint8(20 + spec.Frame*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{tint, tint + uint8(x%200), tint + uint8(y%200), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return &videoapp.SnapshotResult{PNG: buf.Bytes(), Width: w, Height: h, Frame: spec.Frame, DurationFrames: spec.DurationFrames}, nil
}

type mcpQuota struct{}

func (mcpQuota) ConsumeWithTx(context.Context, pgx.Tx, string, string, int64, time.Time, string) error {
	return nil
}
func (mcpQuota) ReleaseTx(context.Context, pgx.Tx, string, string, int64, string) error { return nil }
func (mcpQuota) Release(context.Context, string, string, int64, time.Time) error        { return nil }
func (mcpQuota) Period(time.Time) string                                                { return "2026-12" }
func (mcpQuota) IsIdemReplay(error) bool                                                { return false }

func (mcpQuota) ConsumeWithWalletTx(_ context.Context, _ pgx.Tx, req videoapp.QuotaCombinedConsumeRequest) (videoapp.QuotaCombinedConsumeResult, error) {
	return videoapp.QuotaCombinedConsumeResult{
		WorkspaceID: req.WorkspaceID, Key: req.Key, Amount: req.Amount,
		PlanAmount: req.Amount, Policy: req.Policy,
	}, nil
}

func (mcpQuota) ReleaseCombined(context.Context, videoapp.QuotaCombinedReleaseRequest) (videoapp.QuotaCombinedReleaseResult, error) {
	return videoapp.QuotaCombinedReleaseResult{}, nil
}

func (mcpQuota) CreditBalance(context.Context, string, string, time.Time) (videoapp.QuotaCreditBalance, error) {
	return videoapp.QuotaCreditBalance{Available: 1}, nil
}

func (mcpQuota) PlanCode(context.Context, string) (string, error) { return "free", nil }

func (mcpQuota) Remaining(context.Context, string, string, time.Time) (videoapp.QuotaStatus, error) {
	return videoapp.QuotaStatus{Unlimited: true, Mode: videoapp.QuotaLimitModeHard}, nil
}

type mcpEnqueuer struct {
	mu    sync.Mutex
	kinds []string
}

func (e *mcpEnqueuer) InsertTx(_ context.Context, _ pgx.Tx, args any, _ *river.InsertOpts) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.kinds = append(e.kinds, fmt.Sprintf("%T", args))
	return nil
}

func (e *mcpEnqueuer) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.kinds)
}

type mcpPublisher struct{}

func (mcpPublisher) BroadcastEvent(context.Context, string, []byte, string) error { return nil }

type mcpAudit struct{}

func (mcpAudit) Record(context.Context, *string, string, string, string, string, map[string]any) {}
func (mcpAudit) RecordTx(context.Context, pgx.Tx, *string, string, string, string, string, map[string]any) error {
	return nil
}

type mcpMember struct{ wsID string }

func (m mcpMember) IsMember(_ context.Context, wsID, _ string) (bool, error) {
	return wsID == m.wsID, nil
}
func (m mcpMember) RoleOf(_ context.Context, wsID, _ string) (string, bool, error) {
	return "owner", wsID == m.wsID, nil
}

type mcpCap struct{}

func (mcpCap) CapAvailable() bool { return true }

// callToolAs runs one tool over the real in-memory MCP transports as p.
func callToolAs(t *testing.T, deps Deps, p *webx.Principal, name string, args map[string]any) (map[string]any, string, bool) {
	t.Helper()
	ctx := webx.WithPrincipal(context.Background(), p)
	ct, st := mcp.NewInMemoryTransports()
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	RegisterTools(s, deps)
	go func() { _ = s.Run(ctx, st) }() //nolint:errcheck
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotEmpty(t, res.Content)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	if res.IsError {
		return nil, text.Text, false
	}
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(text.Text), &out), "tool result must be JSON: %s", text.Text)
	return out, text.Text, true
}

// TestVisualGate_AgentLoop_RealMCP: an Agent compiles a native component,
// looks at the evidence, concludes, and the published variant renders.
func TestVisualGate_AgentLoop_RealMCP(t *testing.T) {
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
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'mcp visual gate') RETURNING id`,
		fmt.Sprintf("vg-mcp-%d@test.local", uniq)).Scan(&uid))
	var wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'main', $2) RETURNING id`,
		fmt.Sprintf("vg-mcp-%d", uniq), uid).Scan(&wsID))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})

	local, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	enq := &mcpEnqueuer{}
	videoSvc := videoapp.NewProjectService(pool, videoapp.Ports{
		Enqueue: enq, Publish: mcpPublisher{}, Audit: mcpAudit{}, Quota: mcpQuota{},
		Membership: mcpMember{wsID: wsID}, Store: local, Cap: mcpCap{},
	}, nil).WithComponentsV2(func() bool { return true })
	repo := videocomponents.NewPGStore(pool)
	componentSvc := videoapp.NewComponentService(repo, videotovideo.NewCompiler(local, videotovideo.Config{}), local, mcpAudit{}).
		WithProjectMutator(videoSvc).
		WithReviewer(&videoreview.GoReviewer{Snapshots: mcpSnap{}, Store: local})
	videoSvc.UseComponents(componentSvc)
	deps := Deps{
		Svc: videoSvc, Cap: mcpCap{}, Components: componentSvc, Store: local,
		ComponentCatalog: componentSvc.NewCataloger(func() []videoapp.ComponentDefinition { return nil }),
	}
	agent := &webx.Principal{
		UserID: uid, WorkspaceID: wsID, Source: webx.SourcePAT, IsPlatformAdmin: true,
		Scope: &webx.CredentialScope{Permissions: []string{ScopeRead, ScopeWrite, ScopeRender}},
	}

	// 1. Compile: a draft with its evidence and the digest to bind a
	//    conclusion to — the result says what to do next.
	source := map[string]any{
		"workspaceId": wsID, "definitionRef": "cover@1", "kind": "native",
		"inputs": map[string]any{
			"kind": "native", "templateKey": "cover",
			"card": map[string]any{"role": "cover", "title": "春天来了", "body": "副标题说明文字"},
			"fps":  30,
		},
		"context": map[string]any{"algorithmSetVersion": "as-2026-12", "seed": 11},
	}
	compiled, text, ok := callToolAs(t, deps, agent, "video_compile_component", map[string]any{
		"source": source, "style": map[string]any{"name": "midnight", "version": "1"},
		"viewport_w": 1080, "viewport_h": 1920, "fps": 30,
	})
	require.True(t, ok, "compile: %s", text)
	require.Equal(t, videoapp.VariantStatusDraft, compiled["status"], "a compile never publishes: %s", text)
	require.Equal(t, true, compiled["awaiting_review"], "the agent learns a look is owed")
	digest, _ := compiled["evidence_digest"].(string)
	require.NotEmpty(t, digest, "the digest a conclusion must be bound to")
	require.Contains(t, compiled["next"], "video_component_evidence")
	variant, _ := compiled["variant"].(map[string]any)
	variantID, _ := variant["id"].(string)
	require.NotEmpty(t, variantID)

	// 2. Look: the evidence comes back as real PNGs plus the digest.
	evidence, text, ok := callToolAs(t, deps, agent, "video_component_evidence", map[string]any{"variant_id": variantID})
	require.True(t, ok, "evidence: %s", text)
	require.Equal(t, digest, evidence["evidence_digest"])
	images, _ := evidence["images"].([]any)
	require.NotEmpty(t, images)
	names := map[string]bool{}
	for _, raw := range images {
		img, _ := raw.(map[string]any)
		name, _ := img["name"].(string)
		names[name] = true
		b64, _ := img["png_base64"].(string)
		require.NotEmpty(t, b64, "%s must carry PNG bytes", name)
	}
	require.True(t, names["contact-sheet"] && names["motion-strip"], "the look includes the contact sheet and the motion strip")

	// 3. A conclusion on other evidence is stale; a note is mandatory.
	_, text, ok = callToolAs(t, deps, agent, "video_review_component", map[string]any{
		"variant_id": variantID, "decision": "pass", "note": "looks right", "evidence_digest": strings.Repeat("ab", 32)})
	// MCP results carry the message (the model reads prose, not codes).
	require.False(t, ok)
	require.Contains(t, text, "does not match the variant's current evidence")
	_, text, ok = callToolAs(t, deps, agent, "video_review_component", map[string]any{
		"variant_id": variantID, "decision": "pass", "note": "", "evidence_digest": digest})
	require.False(t, ok)
	require.Contains(t, text, "note is required")

	// 4. Conclude on the evidence → published; the conclusion is the agent's.
	reviewed, text, ok := callToolAs(t, deps, agent, "video_review_component", map[string]any{
		"variant_id": variantID, "decision": "pass",
		"note":            "title and subtitle sit inside the safe area on every key frame; the card animates in",
		"evidence_digest": digest,
	})
	require.True(t, ok, "review: %s", text)
	require.Equal(t, videoapp.VariantStatusPublished, reviewed["status"])
	require.Equal(t, "pass", reviewed["visual_review"])
	require.Equal(t, false, reviewed["awaiting_review"])
	stored, _ := reviewed["variant"].(map[string]any)
	review, _ := stored["review"].(map[string]any)
	visual, _ := review["visual"].(map[string]any)
	require.Equal(t, videoapp.VisualReviewerAgent, visual["reviewer"], "an Agent's conclusion is recorded as the agent's")
	require.Equal(t, uid, visual["actor"])
	require.Equal(t, digest, visual["evidenceDigest"])

	// 5. The catalog states it: the reviewed variant is available.
	catalog, text, ok := callToolAs(t, deps, agent, "video_list_components", map[string]any{})
	require.True(t, ok, "catalog: %s", text)
	items, _ := catalog["items"].([]any)
	require.NotEmpty(t, items)
	found := false
	for _, raw := range items {
		entry, _ := raw.(map[string]any)
		variants, _ := entry["variants"].([]any)
		for _, v := range variants {
			line, _ := v.(map[string]any)
			if hash, _ := line["variantHash"].(string); hash == variant["variantHash"] {
				found = true
				require.Equal(t, true, line["available"])
				require.Equal(t, "pass", line["visualReview"])
			}
		}
	}
	require.True(t, found, "the reviewed variant appears in the catalog")

	// 6. Render: a project composed from the published variant renders.
	project, text, ok := callToolAs(t, deps, agent, "video_create_project", map[string]any{"title": "agent loop"})
	require.True(t, ok, "create project: %s", text)
	projectID, _ := project["id"].(string)
	sceneBytes, _ := json.Marshal(map[string]any{
		"schemaVersion": videoapp.SceneSpecSchemaVersion,
		"meta":          map[string]any{"fps": 30, "width": 1080, "height": 1920, "durationSec": 3},
		"script":        "Agent 视觉门禁验收",
		"elements":      []any{},
		"components":    []map[string]any{{"id": "hero", "variantId": variantID, "x": 0, "y": 0, "z": 1, "atFrame": 0}},
	})
	composed, text, ok := callToolAs(t, deps, agent, "video_plan_scene", map[string]any{
		"project_id": projectID, "scene": string(sceneBytes), "expected_version": 1})
	require.True(t, ok, "plan scene: %s", text)
	require.Equal(t, "synced", composed["source_status"])
	ir, _ := composed["ir"].(map[string]any)
	elements, _ := ir["elements"].([]any)
	require.NotEmpty(t, elements, "the variant's native elements were restored into the project")

	rendered, text, ok := callToolAs(t, deps, agent, "video_render", map[string]any{
		"project_id": projectID, "params": map[string]any{"width": 1080, "height": 1920, "fps": 30, "burn_subtitles": false},
		"request_id": "vg-mcp-1"})
	require.True(t, ok, "render: %s", text)
	require.Equal(t, videoapp.RenderQueued, rendered["status"])
	require.Equal(t, 1, enq.count(), "the render job was enqueued")
}

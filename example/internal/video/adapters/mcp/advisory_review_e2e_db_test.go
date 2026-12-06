package videomcp

// Advisory scene/render reviews over the REAL MCP transports (delivery audit
// r3, T3-13). The tools exist on the Agent face too — a scene review and a
// finished render's review must be askable and readable without an HTTP
// client, and the report must come back with its persisted identity.
//
// DB-gated: TEST_DATABASE_URL must point at a throwaway database. The capture
// bridge is the package's deterministic PNG double; the capx lane covers the
// real browser pixels.

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoreview "myproduct/internal/video/adapters/review"
	videoapp "myproduct/internal/video/app"
)

// mcpFrames is the encoded-output frame extractor double (deterministic,
// non-blank PNG per probe second).
type mcpFrames struct{}

func (mcpFrames) ExtractFrame(_ context.Context, _ string, sec float64) ([]byte, error) {
	w, h := 64, 64
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	tint := uint8(10 + int(sec*20))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{tint + uint8(x%120), tint + uint8(y%90), 0x60, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func TestAdvisoryReviews_RealMCP(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS("../../../../cmd/app/migrations"), "."))

	uniq := fmt.Sprintf("%d", os.Getpid())
	var uid string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'advisory mcp') RETURNING id`,
		fmt.Sprintf("advisory-mcp-%s@test.local", uniq)).Scan(&uid))
	var wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'advisory', $2) RETURNING id`,
		"advisory-mcp-"+uniq, uid).Scan(&wsID))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})

	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	svc := videoapp.NewProjectService(pool, videoapp.Ports{
		Membership: mcpMember{wsID: wsID}, Store: store, Audit: mcpAudit{},
	}, nil)
	svc.UseReviewService(videoapp.NewReviewService(svc,
		&videoreview.GoReviewer{Snapshots: mcpSnap{}, Store: store, Frames: mcpFrames{}}))
	deps := Deps{Svc: svc}
	// MCP tools are PAT-only: a browser session principal is rejected before
	// the handler (the same gate every other video_* tool rides).
	p := &webx.Principal{
		UserID: uid, WorkspaceID: wsID, Source: webx.SourcePAT, IsPlatformAdmin: true,
		Scope: &webx.CredentialScope{Permissions: []string{ScopeRead, ScopeWrite, ScopeRender}},
	}

	created, text, ok := callToolAs(t, deps, p, "video_create_project", map[string]any{"title": "mcp advisory"})
	require.True(t, ok, "create project: %s", text)
	projectID, _ := created["id"].(string)
	require.NotEmpty(t, projectID)

	scene, text, ok := callToolAs(t, deps, p, "video_review_scene", map[string]any{"project_id": projectID})
	require.True(t, ok, "review scene: %s", text)
	assert.Equal(t, videoapp.ReviewKindScene, scene["kind"])
	assert.Equal(t, string(videoapp.ReviewPass), scene["status"], "report: %v", scene["report"])
	assert.NotEmpty(t, scene["id"])
	assert.NotEmpty(t, scene["evidence_digest"])
	report, _ := scene["report"].(map[string]any)
	images, _ := report["images"].(map[string]any)
	sheet, _ := images["contact-sheet"].(string)
	assert.Contains(t, sheet, "video/"+wsID+"/review/projects/"+projectID+"/")

	latest, text, ok := callToolAs(t, deps, p, "video_get_scene_review", map[string]any{"project_id": projectID})
	require.True(t, ok, "get scene review: %s", text)
	assert.Equal(t, scene["id"], latest["id"], "readback returns the persisted report")

	// A queued render has nothing to photograph: the tool fails with the fact.
	var queuedID string
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, created_by)
		VALUES ($1,$2,$3,'queued','{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3}}'::jsonb,'tester')
		RETURNING id`, ids.NewV7().String(), projectID, wsID).Scan(&queuedID))
	_, text, ok = callToolAs(t, deps, p, "video_review_render", map[string]any{"render_id": queuedID})
	assert.False(t, ok)
	assert.Contains(t, text, "only a succeeded render")

	// A succeeded render is reviewable over the Agent face.
	outputKey := "video/" + wsID + "/renders/mcp/output.mp4"
	_, err = store.Put(ctx, outputKey, "video/mp4", bytes.NewReader([]byte("fake-mp4")))
	require.NoError(t, err)
	var renderID string
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, output_key, created_by)
		VALUES ($1,$2,$3,'succeeded','{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3}}'::jsonb,$4,'tester')
		RETURNING id`, ids.NewV7().String(), projectID, wsID, outputKey).Scan(&renderID))
	render, text, ok := callToolAs(t, deps, p, "video_review_render", map[string]any{"render_id": renderID})
	require.True(t, ok, "review render: %s", text)
	assert.Equal(t, videoapp.ReviewKindRender, render["kind"])
	assert.Equal(t, string(videoapp.ReviewPass), render["status"])
	renderReport, _ := render["report"].(map[string]any)
	renderImages, _ := renderReport["images"].(map[string]any)
	assert.Len(t, renderImages, 3, "early/middle/late frames: %v", renderImages)
	for name, key := range renderImages {
		assert.True(t, strings.Contains(key.(string), "video/"+wsID+"/review/renders/"+renderID+"/"), name)
	}

	got, text, ok := callToolAs(t, deps, p, "video_get_render_review", map[string]any{"render_id": renderID})
	require.True(t, ok, "get render review: %s", text)
	assert.Equal(t, render["id"], got["id"])
}

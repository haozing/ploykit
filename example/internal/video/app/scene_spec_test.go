package videoapp

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// productMigrationsDir 从 app 包相对指向产品迁移目录。
const productMigrationsDir = "../../../cmd/app/migrations"

// Adopt→Lower 往返：原生元素（content bag）与 legacy 节点嵌入（Raw 路径）
// 双双无损。
func TestAdoptIRRoundTrip(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Elements = append(ir.Elements, Element{
		ID: "sub", Type: "text", Text: "副标题", Color: "#9aa0a6", FontSize: 40,
		X: 60, Y: 1400, W: 900, H: 100, Z: 5,
	})
	spec, err := AdoptIR(ir)
	require.NoError(t, err)
	require.Equal(t, ir.Meta, spec.Meta)
	require.Len(t, spec.Elements, 1, "the validIRWithNode native element adopts")
	require.Len(t, spec.Components, 1, "the node element adopts as a component instance (Raw path)")
	require.NotNil(t, spec.Components[0].Raw, "lineage-less embed stays Raw")
	require.Empty(t, spec.Components[0].VariantID)

	lowered, err := lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.NoError(t, err)
	require.Equal(t, ir.Meta, lowered.Meta)
	require.Len(t, lowered.Elements, len(ir.Elements))
	byID := map[string]Element{}
	for i := range lowered.Elements {
		byID[lowered.Elements[i].ID] = lowered.Elements[i]
	}
	sub := byID["sub"]
	require.Equal(t, "副标题", sub.Text)
	require.Equal(t, "#9aa0a6", sub.Color)
	require.Equal(t, 40.0, sub.FontSize)
	require.Equal(t, 60.0, sub.X)
	// Node 嵌入原样回放。
	raw := byID[ir.Elements[0].ID]
	require.Equal(t, ElementNode, raw.Type)
	require.NotNil(t, raw.Node)
	require.Equal(t, ir.Elements[0].Node.BundleHash, raw.Node.BundleHash)
}

// Hash 稳定性：同 spec 两次哈希一致、Clone 不改哈希、内容变更改哈希。
func TestSceneSpecHashStability(t *testing.T) {
	spec := validSceneSpec()
	spec.Components[0].Raw = &NodeRef{ManifestKey: "video/ws/m.json", BundleKey: "video/ws/b.json",
		BundleHash: remediationNodeHash, BundleBytesSHA256: remediationNodeHash, FrameCount: 90, FPS: 30,
		ViewportW: 960, ViewportH: 540, AtFrame: intp(0)}
	h1 := spec.Hash()
	require.NotEmpty(t, h1)
	clone, err := spec.Clone()
	require.NoError(t, err)
	require.Equal(t, h1, clone.Hash(), "clone must re-hash identically")
	spec.Elements[0].Placement.X = 999
	require.NotEqual(t, h1, spec.Hash(), "manual placement edits must change the source identity")
}

// 风格降层：token 填未设字段、显式字段压过 token（Task 9 语义在 lowering 的落点）。
func TestLowerAppliesStyleThroughRoles(t *testing.T) {
	spec := validSceneSpec()
	spec.Elements = spec.Elements[:1] // 只留 title
	spec.Components = nil             // 本测不涉及组件降层
	style := midnightStyle()
	style.Node = NodeStyleRef{Name: "editorial-mcp", Version: "1"}
	spec.Style = &style
	lowered, err := lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.NoError(t, err)
	el := lowered.Elements[0]
	require.Equal(t, midnightStyle().Visual.Text, el.Color, "unset color inherits the title token")
	require.Equal(t, midnightStyle().Typography.Family, el.FontFamily, "unset family inherits typography token")
}

// draft 变体不可嵌入（lowering 层与 Replace 同一门）。
func TestLowerComponentRejectsDraftVariant(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	store.putManifest("video/ws/manifests/draft.json", "ws", remediationNodeHash, 90, 30,
		Viewport{Width: 960, Height: 540}, nil)
	repo := newFakeSourceRepo()
	v := variant("draft-v")
	v.Status = VariantStatusDraft
	v.WorkspaceID = "ws"
	repo.variants["ws|draft-hash"] = &v

	spec := validSceneSpec()
	spec.Components[0].VariantID = v.ID
	_, err := lowerSceneDefault(context.Background(), spec, repo, "ws", store)
	require.Error(t, err)
	require.Contains(t, err.Error(), "only published variants embed")
}

// 未发布变体清单检查已过；published 变体经 manifest 真值降低为节点元素。
func TestLowerComponentUsesManifestTruth(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	manifestKey, bundleKey := NodeBundleKeys("ws", remediationNodeHash)
	store.putManifest(manifestKey, "ws", remediationNodeHash, 90, 30,
		Viewport{Width: 960, Height: 540}, map[string]NodeEventWindow{"enter": {Start: 0, End: 12}})
	repo := newFakeSourceRepo()
	v := variant("pub-v")
	v.Status = VariantStatusPublished
	v.WorkspaceID = "ws"
	// P1-02: this fixture exercises the NodeRef/manifest lane, so the
	// artifact kind must say node-bundle explicitly (DeriveVariant stamped
	// go-ir from the native source; a kind-less row would fork wrongly).
	v.ArtifactKind = ArtifactKindNodeBundle
	v.IRSnapshot = nil
	v.ManifestKey = manifestKey
	v.BundleHash = remediationNodeHash
	v.BundleKey = bundleKey
	v.BundleBytesSHA256 = remediationNodeHash
	v.Events = map[string]NodeEventWindow{"enter": {Start: 0, End: 12}}
	repo.variants["ws|pub-hash"] = &v

	spec := validSceneSpec()
	spec.Components[0].VariantID = v.ID
	lowered, err := lowerSceneDefault(context.Background(), spec, repo, "ws", store)
	require.NoError(t, err)
	var node *Element
	for i := range lowered.Elements {
		if lowered.Elements[i].Type == ElementNode {
			node = &lowered.Elements[i]
		}
	}
	require.NotNil(t, node, "component lowers to a node element")
	require.Equal(t, 90, node.Node.FrameCount, "frameCount comes from the artifact manifest")
	require.Equal(t, 30, node.Node.FPS)
	require.Equal(t, v.ID, node.Node.VariantID)
	require.Equal(t, NodeEventWindow{Start: 0, End: 12}, node.Node.Events["enter"],
		"public events come from the variant row")
}

// ---- DB 车道（TEST_DATABASE_URL；skip 语义与 service_db_test 一致）-------

// plan Task 10 Step 1 原文测试：手动语义修改（Placement.X=333）在换肤
// Recompose 后存活，且 midnight 文字 token 应用到降层结果。
func TestRecomposePreservesSemanticManualEdits(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "scene 项目")
	require.NoError(t, err)

	repo, mstore := wireSceneSurface(t, e)
	spec := validSceneSpec()
	spec.Components[0].VariantID = seedPublishedVariant(repo, mstore, e.wsID, 90, 30)
	spec.Elements[0].Placement.X = 333 // 手动语义修改（initial compose 后）
	registerNodeAssetRows(t, e, ctx, pr.ID)
	style := midnightStyle()
	spec.Style = &style

	ir, err := e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(1))
	require.NoError(t, err)
	byID := map[string]Element{}
	for i := range ir.Elements {
		byID[ir.Elements[i].ID] = ir.Elements[i]
	}
	title := byID["title"]
	require.Equal(t, 333.0, title.X, "manual placement must survive")
	require.Equal(t, style.Visual.Text, title.Color, "midnight text token applied")

	requireStatus(t, e, ctx, pr.ID, SourceSynced)
	requireSourceHash(t, e, ctx, pr.ID, spec.Hash())
}

// plan Task 10 Step 1 原文测试：custom 状态下 Recompose 拒绝（先 Adopt）。
func TestRawIRChangeRequiresAdoptBeforeRecompose(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "custom 项目")
	require.NoError(t, err)
	repo, mstore := wireSceneSurface(t, e)

	spec := validSceneSpec()
	spec.Components[0].VariantID = seedPublishedVariant(repo, mstore, e.wsID, 90, 30)
	registerNodeAssetRows(t, e, ctx, pr.ID)
	_, err = e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(1))
	require.NoError(t, err, "synced project recomposes fine")

	// 一次 raw IR 修改（Mutate）→ 状态翻 custom。
	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, intp(2), func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID == "title" {
				ir.Elements[i].Color = "#123456"
			}
		}
		return nil
	})
	require.NoError(t, err)
	requireStatus(t, e, ctx, pr.ID, SourceCustom)

	_, err = e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(3))
	require.Error(t, err)
	require.ErrorIs(t, err, ErrSceneSourceConflict)

	// Adopt 当前 IR 为新作者真值 → synced → Recompose 重新可用，且不丢稿。
	adopted, err := e.svc.AdoptScene(ctx, e.principal(e.wsID), pr.ID, intp(3))
	require.NoError(t, err)
	require.NotEmpty(t, adopted.SourceHash)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	ir, err := e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, adopted, nil)
	require.NoError(t, err)
	byID := map[string]Element{}
	for i := range ir.Elements {
		byID[ir.Elements[i].ID] = ir.Elements[i]
	}
	require.Equal(t, "#123456", byID["title"].Color, "the hand edit is the new truth after adopt")
}

// legacy 项目一次性 Adopt 后可重编译；Adopt 不动 IR（version 不变）。
func TestAdoptScenePromotesLegacyOnce(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "legacy 项目")
	require.NoError(t, err)
	wireSceneSurface(t, e)
	requireStatus(t, e, ctx, pr.ID, SourceLegacy)

	spec, err := e.svc.AdoptScene(ctx, e.principal(e.wsID), pr.ID, intp(1))
	require.NoError(t, err)
	require.NotEmpty(t, spec.SourceHash)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	var version int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT version FROM video_project WHERE id=$1`, pr.ID).Scan(&version))
	require.Equal(t, 1, version, "adopt must not bump the IR version")
}

// wireSceneSurface 把 fake 变体仓库 + manifest 存储接到 ProjectService 的
// 场景降层面上（DB 车道专用；变体/清单都在 fake 里，DB 只存 project 行）。
func wireSceneSurface(t *testing.T, e *videoEnv) (*fakeSourceRepo, *fakeManifestStore) {
	t.Helper()
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	e.svc.UseComponents(NewComponentService(repo, nil, store, noopAudit{}))
	return repo, store
}

// seedPublishedVariant 在 fake 仓库里放一行 published 变体（manifest 真值
// frameCount/fps），返回可被 SceneSpec.ComponentInstance.VariantID 引用的 id。
func seedPublishedVariant(repo *fakeSourceRepo, store *fakeManifestStore, wsID string, frameCount, fps int) string {
	const id = "variant-hero"
	v := variant(id)
	v.Status = VariantStatusPublished
	v.WorkspaceID = wsID
	manifestKey, bundleKey := NodeBundleKeys(wsID, remediationNodeHash)
	v.ManifestKey = manifestKey
	v.BundleHash = remediationNodeHash
	v.BundleKey = bundleKey
	v.BundleBytesSHA256 = remediationNodeHash
	v.Viewport = Viewport{Width: 960, Height: 540}
	v.FPS = fps
	store.putManifest(v.ManifestKey, "ws", remediationNodeHash, frameCount, fps, v.Viewport, nil)
	repo.variants[wsID + "|" + id] = &v
	return id
}

func requireStatus(t *testing.T, e *videoEnv, ctx context.Context, projectID string, want SourceStatus) {
	t.Helper()
	var got string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT source_status FROM video_project WHERE id=$1`, projectID).Scan(&got))
	require.Equal(t, string(want), got)
}

func requireSourceHash(t *testing.T, e *videoEnv, ctx context.Context, projectID, want string) {
	t.Helper()
	var got string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT source_hash FROM video_project WHERE id=$1`, projectID).Scan(&got))
	require.Equal(t, want, got)
}

// TestMigration1013UpDownUp（Task 10）：真实 pgmigrate 引擎驱动的回滚路径。
// 独立 pgmigrate 车道（全词干标记）——与 newVideoEnv 的短键 applier 不可共
// 库（T4 裁定），用第二个 scratch 库单独跑。
func TestMigration1013UpDownUp(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS(productMigrationsDir), "."), "product migration chain 1001+")

	columnExists := func(name string) bool {
		var ok bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='video_project' AND column_name=$1)`,
			name).Scan(&ok))
		return ok
	}
	require.True(t, columnExists("scene_spec"))
	require.True(t, columnExists("source_hash"))
	require.True(t, columnExists("source_status"))

	// 旧行/新行默认就是 legacy 状态（迁移零改写既有数据）。
	var uid, wsID string
	uniq := time.Now().UnixNano()
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'scene migration test') RETURNING id`,
		fmt.Sprintf("scene-mig-%d@test.local", uniq)).Scan(&uid))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'scene-mig', $2) RETURNING id`,
		fmt.Sprintf("scene-mig-%d", uniq), uid).Scan(&wsID))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id=$1`, wsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, uid)
	})
	var projectID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO video_project (id, workspace_id, title, ir, created_by, updated_by)
		 VALUES (gen_random_uuid(), $1, 'mig', '{}'::jsonb, $2, $2) RETURNING id`,
		wsID, uid).Scan(&projectID))
	var status string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT source_status FROM video_project WHERE id=$1`, projectID).Scan(&status))
	require.Equal(t, "legacy", status)

	// Down 两档（1014 → 1013）→ 三列消失；Up → 回来（与 T4 同款真实引擎
	// 路径；链顶现在是 P1-03 的 1014 变体绑定列，§23.2 顺序 1014→1013）。
	migrator := pgmigrate.New(pool, os.DirFS(productMigrationsDir), ".")
	rolled, err := migrator.Down(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, []string{"1014_video_variant_bindings", "1013_video_scene_spec"}, rolled,
		"Down(2) rolls back 1014 then exactly 1013")
	require.False(t, columnExists("scene_spec"))
	require.False(t, columnExists("source_status"))
	applied, err := migrator.Up(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"1013_video_scene_spec", "1014_video_variant_bindings"}, applied)
	require.True(t, columnExists("scene_spec"))
	require.True(t, columnExists("source_status"))
}

// registerNodeAssetRows 把变体的 manifest/bundle 存储键登记成 video_asset
// 行（Recompose 的资产引用存在性门查的是 DB 登记，不只是存储字节）。
func registerNodeAssetRows(t *testing.T, e *videoEnv, ctx context.Context, projectID string) {
	t.Helper()
	manifestKey, bundleKey := NodeBundleKeys(e.wsID, remediationNodeHash)
	for _, key := range []string{manifestKey, bundleKey} {
		_, err := e.pool.Exec(ctx,
			`INSERT INTO video_asset (id, workspace_id, project_id, key, kind, bytes, sha256, content_type)
			 VALUES (gen_random_uuid(), $1, $2, $3, 'image', 10, $4, 'application/json')`,
			e.wsID, projectID, key, remediationNodeHash)
		require.NoError(t, err)
	}
}

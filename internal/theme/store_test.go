package theme

// ---- DB 集成测试（TEST_DATABASE_URL 门控；照 internal/projects 的测试样式：
// 无 TEST_DATABASE_URL 时 t.Skip）----
// 覆盖：themes 表（迁移 1017）方法全量——CreateUserTheme/GetForWorkspace
// 往返（spec jsonb 语义比较）、ListByWorkspace created_at DESC、匿名公开读
// 三态（ListPublished/GetPublic 只见 builtin+published，用户行不可见）、
// 租户隔离（跨工作区 GetFor/Delete/List/Count 一律拿不到，Get 裸取可见）、
// Delete 后 ErrNotFound、CountByWorkspace、种子幂等（二次 seed 不覆盖）、
// 列表读上限；Phase 2 增补三方法（SetProjectDoc 回写 / ListByStatus 管理面 /
// Promote 晋升三态与幂等）与 ListPublished 货架过滤（manifest='{}' 不占货架）。
// 种子扫描（scanSeedDir）是纯盘上逻辑，不走 DB 门控。
// 路由层集成测试（配额/上限/HTTP 面）见 routes_test.go，共用本文件的
// themeEnv / applyProductMigrations。

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

const testDSNEnv = "TEST_DATABASE_URL"

var prodMigrationRe = regexp.MustCompile(`^(\d{3,})_[a-z0-9_]+\.up\.sql$`)

// applyProductMigrations 与 internal/task / internal/projects 同款：冷库安全
// 地把产品迁移链 1001+ 逐个补上（幂等：已登记者跳过）。
func applyProductMigrations(ctx context.Context, t *testing.T, pool *pgxpool.Pool) error {
	t.Helper()
	const dir = "../../cmd/app/migrations"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && prodMigrationRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		version := prodMigrationRe.FindStringSubmatch(name)[1]
		var applied bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		script := fmt.Sprintf("BEGIN;\n%s\nINSERT INTO schema_migrations(version) VALUES ('%s');\nCOMMIT;", string(body), version)
		conn, err := pool.Acquire(ctx)
		if err != nil {
			return err
		}
		_, execErr := conn.Conn().PgConn().Exec(ctx, script).ReadAll()
		conn.Release()
		if execErr != nil {
			return fmt.Errorf("apply %s: %w", name, execErr)
		}
	}
	return nil
}

// themeEnv 是测试环境：库 + 两个独立工作区（A/B 租户互读对照）。
type themeEnv struct {
	pool  *pgxpool.Pool
	st    *DBStore
	wsA   uuid.UUID
	userA string
	wsB   uuid.UUID
	userB string
}

func newThemeEnv(t *testing.T) *themeEnv {
	t.Helper()
	dsn := os.Getenv(testDSNEnv)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "框架迁移链")
	require.NoError(t, applyProductMigrations(ctx, t, pool), "产品迁移链 1001+（含 1017 themes）")

	uniq := time.Now().UnixNano()
	var userA, userB, wsA, wsB string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'theme owner A') RETURNING id`,
		fmt.Sprintf("theme-a-%d@test.local", uniq)).Scan(&userA))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'theme owner B') RETURNING id`,
		fmt.Sprintf("theme-b-%d@test.local", uniq)).Scan(&userB))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'Theme Test A', $2) RETURNING id`,
		fmt.Sprintf("theme-a-%d", uniq), userA).Scan(&wsA))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'Theme Test B', $2) RETURNING id`,
		fmt.Sprintf("theme-b-%d", uniq), userB).Scan(&wsB))
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id IN ($1, $2)`, wsA, wsB) // 级联 themes 租户行
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id IN ($1, $2)`, userA, userB)
	})

	wsAID, err := uuid.Parse(wsA)
	require.NoError(t, err)
	wsBID, err := uuid.Parse(wsB)
	require.NoError(t, err)
	return &themeEnv{pool: pool, st: NewStore(pool), wsA: wsAID, userA: userA, wsB: wsBID, userB: userB}
}

// mkTheme 构造一个可落库的用户 Theme（完整合法 ThemeSpec；ID 照路由层口径
// ids.NewV7().String()；source/status 由 CreateUserTheme 钉死，这里只是内存
// 形状的先填）。
func mkTheme(wsID uuid.UUID, name string) *Theme {
	spec, err := json.Marshal(testSpec(name))
	if err != nil {
		panic(err) // testSpec 是纯数据结构，marshal 不可能失败
	}
	return &Theme{
		ID:          ids.NewV7().String(),
		WorkspaceID: &wsID,
		Source:      SourceUser,
		Status:      StatusReview,
		Name:        name,
		SourceText:  "一个" + name + "风格的小屋",
		Spec:        spec,
	}
}

// testSpec 构造一个落在文档上限内的完整合法 ThemeSpec（fake LLM 输出与
// store 往返共用）。
func testSpec(name string) ThemeSpec {
	sheets := make([]ThemeSheet, 0, SheetCount)
	for i, sp := range Layout() {
		items := make([]ThemeItem, 0, ItemsPerSheet)
		for j := 0; j < ItemsPerSheet; j++ {
			items = append(items, ThemeItem{
				DescEn:  fmt.Sprintf("%s %s item %d-%d", name, sp.ID, i+1, j+1),
				LabelZh: fmt.Sprintf("%s件%d%d", name, i+1, j+1),
			})
		}
		sheets = append(sheets, ThemeSheet{
			ID: sp.ID, Label: sp.Label, Class: sp.Class, Orientation: sp.Orientation, Items: items,
		})
	}
	return ThemeSpec{
		Version:          1,
		Name:             name,
		Keywords:         []string{"k1", "k2", "k3"},
		Mood:             "cozy and warm",
		SceneDomain:      "indoor_room",
		CharactersPolicy: "none",
		Style: ThemeStyle{
			StylePhrase: name + " storybook style, warm palette",
			PaletteText: "warm amber and cream",
			Materials:   []string{"paper", "ink"},
		},
		Brief:  name + " theme brief",
		Sheets: sheets,
	}
}

// TestCreateGetRoundTrip：落库 → 取回，标量与 spec 全字段语义比较（jsonb 归一化
// 键序/空白，故 JSONEq 不做字节比较）；source/status/workspace_id 由 store 钉死
// 并经 RETURNING 回填；Get 裸取（registry 通道）同行可见。
func TestCreateGetRoundTrip(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	th := mkTheme(e.wsA, "gingerbread")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
	assert.NotZero(t, th.CreatedAt, "created_at 由 DB 回填")
	assert.NotZero(t, th.UpdatedAt, "updated_at 由 DB 回填")
	assert.Equal(t, e.wsA, *th.WorkspaceID, "workspace_id 由 store 钉死回填")
	assert.Equal(t, SourceUser, th.Source)
	assert.Equal(t, StatusReview, th.Status, "用户行 status 恒为 review")

	got, err := e.st.GetForWorkspace(ctx, e.wsA, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, got.ID)
	require.NotNil(t, got.WorkspaceID)
	assert.Equal(t, e.wsA, *got.WorkspaceID)
	assert.Equal(t, "gingerbread", got.Name)
	assert.Equal(t, th.SourceText, got.SourceText)
	assert.Equal(t, SourceUser, got.Source)
	assert.Equal(t, StatusReview, got.Status)
	assert.JSONEq(t, string(th.Spec), string(got.Spec), "ThemeSpec jsonb 往返一致")
	assert.JSONEq(t, `{}`, string(got.Manifest), "用户行未给 manifest → store 补 '{}'（NOT NULL 列）")
	assert.Empty(t, got.ProjectDoc, "用户行未给 project_doc → NULL → nil")

	// Get 裸取通道：同一行可见（不做可见性过滤；dev 库 BYPASSRLS 下全见）。
	bare, err := e.st.Get(ctx, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, bare.ID)
	assert.Equal(t, SourceUser, bare.Source)
}

// TestListPublishedAnonymousVisibility：匿名公开读三态——只见
// (workspace_id IS NULL AND status='published')；用户行对公开读不可见；
// GetPublic 未命中 ErrNotFound。
func TestListPublishedAnonymousVisibility(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	var seedIDs []string
	t.Cleanup(func() {
		for _, id := range seedIDs {
			_, _ = e.pool.Exec(context.Background(), `DELETE FROM themes WHERE id = $1`, id)
		}
	})
	err := e.st.SeedBuiltin(ctx, []SeedTheme{
		{ID: "theme-pub-1-" + fmt.Sprint(time.Now().UnixNano()), Name: "Public One",
			Manifest: json.RawMessage(`{"v":1}`), ProjectDoc: json.RawMessage(`{"doc":1}`)},
		{ID: "theme-pub-2-" + fmt.Sprint(time.Now().UnixNano()), Name: "Public Two",
			Manifest: json.RawMessage(`{"v":2}`)},
	})
	require.NoError(t, err)

	// 密闭性（2026-11-10 P0 复盘）：共享 dev 库上 ListPublished 会混入服务器
	// 启动种的真实 builtin 行——本测试只认自己的 theme-pub- 前缀行（曾经把
	// 全部公开行收进 cleanup 删单，把运行中服务的种子行连带删光，T1 游客流
	// 测试以「货架全 404」暴露）。断言只针对自种行，不假设全局列表内容。
	pub, err := e.st.ListPublished(ctx)
	require.NoError(t, err)
	var mine []Theme
	for _, p := range pub {
		if strings.HasPrefix(p.ID, "theme-pub-") {
			assert.Nil(t, p.WorkspaceID, "公开行 workspace_id 为 NULL")
			assert.Equal(t, SourceBuiltin, p.Source)
			assert.Equal(t, StatusPublished, p.Status)
			seedIDs = append(seedIDs, p.ID)
			mine = append(mine, p)
		}
	}
	require.Len(t, mine, 2, "自种的两行都在公开列表")

	// GetPublic：公开行可取，形状齐（manifest/project_doc 直存直取）。
	first := mine[0]
	got, err := e.st.GetPublic(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, got.ID)
	assert.JSONEq(t, string(first.Manifest), string(got.Manifest))
	if first.ID == seedIDs[0] {
		assert.JSONEq(t, `{"doc":1}`, string(got.ProjectDoc), "种子 project_doc 往返")
	}

	// 用户私有行：创建后对公开读不可见（status=review + workspace 行）。
	th := mkTheme(e.wsA, "secret")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
	pubAfter, err := e.st.ListPublished(ctx)
	require.NoError(t, err)
	for _, p := range pubAfter {
		assert.NotEqual(t, th.ID, p.ID, "用户行不出现在公开列表")
	}
	_, err = e.st.GetPublic(ctx, th.ID)
	assert.ErrorIs(t, err, ErrNotFound, "GetPublic 用户行 → ErrNotFound")
	_, err = e.st.GetPublic(ctx, "no-such-theme")
	assert.ErrorIs(t, err, ErrNotFound, "GetPublic 未知 id → ErrNotFound")
}

// TestSeedIdempotent：二次 seed 不覆盖已有行（DB 即真源——重启不改写；
// 要重种子手动删行）。第二轮经 SeedBuiltinFromDir 全路径走（同 id 不同内容）。
func TestSeedIdempotent(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()
	id := "theme-idem-" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM themes WHERE id = $1`, id)
	})

	first := SeedTheme{ID: id, Name: "Original",
		Manifest:   json.RawMessage(`{"round":1,"kind":"original"}`),
		ProjectDoc: json.RawMessage(`{"round":1}`)}
	require.NoError(t, e.st.SeedBuiltin(ctx, []SeedTheme{first}))

	// 二轮：同 id，name/manifest/project_doc 全不同；经 seed.go 全路径。
	root := t.TempDir()
	sub := filepath.Join(root, id)
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "template.json"),
		[]byte(`{"id":"`+id+`","name":"Rewritten"}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "project.template.json"),
		[]byte(`{"round":2}`), 0o644))
	require.NoError(t, SeedBuiltinFromDir(ctx, e.st, root, nil))

	got, err := e.st.GetPublic(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "Original", got.Name, "二次 seed 不改写 name")
	assert.JSONEq(t, `{"round":1,"kind":"original"}`, string(got.Manifest), "二次 seed 不改写 manifest")
	assert.JSONEq(t, `{"round":1}`, string(got.ProjectDoc), "二次 seed 不改写 project_doc")
	assert.Nil(t, got.WorkspaceID)
	assert.Equal(t, SourceBuiltin, got.Source)
	assert.Equal(t, StatusPublished, got.Status)
}

// TestSeedBuiltinFromDirMissingDir：种子目录缺失 = 合法状态，info 返回 nil。
func TestSeedBuiltinFromDirMissingDir(t *testing.T) {
	e := newThemeEnv(t)
	require.NoError(t, SeedBuiltinFromDir(context.Background(), e.st,
		filepath.Join(t.TempDir(), "does-not-exist"), slog.Default()))
}

// TestScanSeedDir：纯盘上扫描逻辑（无 DB）——两文件齐才算种子、缺
// project_doc / 坏 template.json / 空 id / 重复 id 跳过、根目录散文件忽略、
// 目录缺失合法。
func TestScanSeedDir(t *testing.T) {
	log := slog.Default()
	root := t.TempDir()
	write := func(dir, file, body string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, file), []byte(body), 0o644))
	}
	write("alpha", "template.json", `{"id":"alpha","name":"Alpha Template"}`)
	write("alpha", "project.template.json", `{"doc":"alpha"}`)
	write("beta", "template.json", `{"id":"beta","name":"Beta NoDoc"}`) // 缺 project_doc → skip
	write("gamma", "template.json", `not-json`)                         // 坏 json → skip
	write("gamma", "project.template.json", `{}`)
	write("delta", "project.template.json", `{}`)                // 缺 template.json → skip
	write("epsilon", "template.json", `{"id":"","name":"NoID"}`) // 空 id → skip
	write("epsilon", "project.template.json", `{}`)
	write("zeta", "template.json", `{"id":"alpha","name":"Zeta Dup"}`) // 重复 id → skip
	write("zeta", "project.template.json", `{}`)
	require.NoError(t, os.WriteFile(filepath.Join(root, "loose.json"), []byte(`{}`), 0o644)) // 散文件忽略

	seeds, err := scanSeedDir(root, log)
	require.NoError(t, err)
	require.Len(t, seeds, 1, "只有 alpha 齐两文件且 id 唯一")
	assert.Equal(t, "alpha", seeds[0].ID)
	assert.Equal(t, "Alpha Template", seeds[0].Name)
	assert.JSONEq(t, `{"id":"alpha","name":"Alpha Template"}`, string(seeds[0].Manifest))
	assert.JSONEq(t, `{"doc":"alpha"}`, string(seeds[0].ProjectDoc))

	// 目录缺失 = 合法空集。
	seeds, err = scanSeedDir(filepath.Join(t.TempDir(), "nope"), log)
	require.NoError(t, err)
	assert.Empty(t, seeds)
}

// TestListOrderAndScope：created_at DESC（新主题在前；同刻按 uuidv7 id DESC
// 稳定定序）；B 工作区列表为空（不跨租户）。
func TestListOrderAndScope(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	first := mkTheme(e.wsA, "first")
	second := mkTheme(e.wsA, "second")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, first))
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, second))

	got, err := e.st.ListByWorkspace(ctx, e.wsA)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, second.ID, got[0].ID, "新主题在前")
	assert.Equal(t, first.ID, got[1].ID)

	gotB, err := e.st.ListByWorkspace(ctx, e.wsB)
	require.NoError(t, err)
	assert.Empty(t, gotB)
}

// TestTenantIsolation：A 建的主题，B 的 GetForWorkspace/DeleteForWorkspace
// 一律 ErrNotFound、ListByWorkspace/CountByWorkspace 一律空——workspace 谓词
// （代码层双保险）+ RLS 双闸都在位；Get 裸取通道按契约不做可见性过滤。
func TestTenantIsolation(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()
	th := mkTheme(e.wsA, "a-only")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))

	_, err := e.st.GetForWorkspace(ctx, e.wsB, th.ID)
	assert.ErrorIs(t, err, ErrNotFound, "B GetForWorkspace A 的主题 → ErrNotFound")
	assert.ErrorIs(t, e.st.DeleteForWorkspace(ctx, e.wsB, th.ID), ErrNotFound, "B 删 A 的主题 → ErrNotFound")

	gotB, err := e.st.ListByWorkspace(ctx, e.wsB)
	require.NoError(t, err)
	assert.Empty(t, gotB, "B 列表不含 A 的主题")
	nB, err := e.st.CountByWorkspace(ctx, e.wsB)
	require.NoError(t, err)
	assert.Equal(t, 0, nB)

	// A 侧完好无损（B 的失败操作没有越权副作用）。
	gotA, err := e.st.GetForWorkspace(ctx, e.wsA, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, gotA.ID)
}

// TestDeleteAndCount：删除 → GetForWorkspace ErrNotFound、count 递减、重复
// 删除 ErrNotFound。
func TestDeleteAndCount(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	var ids []string
	for i := 0; i < 3; i++ {
		th := mkTheme(e.wsA, fmt.Sprintf("t%d", i))
		require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
		ids = append(ids, th.ID)
	}
	n, err := e.st.CountByWorkspace(ctx, e.wsA)
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	require.NoError(t, e.st.DeleteForWorkspace(ctx, e.wsA, ids[0]))
	_, err = e.st.GetForWorkspace(ctx, e.wsA, ids[0])
	assert.ErrorIs(t, err, ErrNotFound)
	n, err = e.st.CountByWorkspace(ctx, e.wsA)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	assert.ErrorIs(t, e.st.DeleteForWorkspace(ctx, e.wsA, ids[0]), ErrNotFound, "重复删除 → ErrNotFound")
}

// TestListLimitDefensive：历史越限数据（> MaxThemesPerWS）也不撑爆列表响应
// （store 读上限；写入闸门在路由层）。
func TestListLimitDefensive(t *testing.T) {
	if testing.Short() {
		t.Skip("需要批量插入，-short 跳过")
	}
	e := newThemeEnv(t)
	ctx := context.Background()

	for i := 0; i < MaxThemesPerWS+3; i++ {
		th := mkTheme(e.wsA, fmt.Sprintf("bulk-%02d", i))
		require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
	}
	got, err := e.st.ListByWorkspace(ctx, e.wsA)
	require.NoError(t, err)
	assert.Len(t, got, MaxThemesPerWS, "列表读上限 = MaxThemesPerWS")
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	require.NoError(t, err)
	return id
}

// ---- Phase 2 增补三方法（契约 model.go「Phase 2/3 契约增补」）----

// TestSetProjectDoc：管线回写——未知 id → ErrNotFound；成功回写后 Get 裸取
// 可见且 updated_at 刷新；空文档（nil RawMessage）落 NULL 往返一致。
func TestSetProjectDoc(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	th := mkTheme(e.wsA, "writeback")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
	before, err := e.st.Get(ctx, th.ID)
	require.NoError(t, err)
	assert.Empty(t, before.ProjectDoc, "初始无文档")

	assert.ErrorIs(t, e.st.SetProjectDoc(ctx, "no-such-theme", json.RawMessage(`{"doc":1}`)),
		ErrNotFound, "未知 id → ErrNotFound")

	doc := json.RawMessage(`{"scene":{"assets":[]},"background":"#fff"}`)
	require.NoError(t, e.st.SetProjectDoc(ctx, th.ID, doc))

	got, err := e.st.Get(ctx, th.ID)
	require.NoError(t, err)
	assert.JSONEq(t, string(doc), string(got.ProjectDoc), "回写文档 jsonb 往返一致")
	assert.False(t, got.UpdatedAt.Before(before.UpdatedAt), "updated_at 被刷新")
	// 工作区行其余字段不被回写波及。
	assert.Equal(t, e.wsA, *got.WorkspaceID)
	assert.Equal(t, StatusReview, got.Status)
}

// TestPromoteLifecycle：晋升三态与幂等——未知 id → ErrNotFound；无文档行 →
// ErrNoProjectDoc；回写文档后晋升 → published + workspace_id=NULL + 文档保留；
// 已发布再 promote = 幂等成功。晋升行 workspace_id 已脱钩，测试显式清行。
func TestPromoteLifecycle(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	th := mkTheme(e.wsA, "promote-me")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, th))
	t.Cleanup(func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM themes WHERE id = $1`, th.ID)
	})

	_, err := e.st.Promote(ctx, "no-such-theme")
	assert.ErrorIs(t, err, ErrNotFound, "未知 id → ErrNotFound")

	_, err = e.st.Promote(ctx, th.ID)
	assert.ErrorIs(t, err, ErrNoProjectDoc, "无文档行 → ErrNoProjectDoc（非 404）")

	doc := json.RawMessage(`{"scene":{"assets":[]}}`)
	require.NoError(t, e.st.SetProjectDoc(ctx, th.ID, doc))
	got, err := e.st.Promote(ctx, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, got.ID)
	assert.Nil(t, got.WorkspaceID, "晋升后 workspace_id=NULL")
	assert.Equal(t, StatusPublished, got.Status)
	assert.Equal(t, SourceUser, got.Source)
	assert.JSONEq(t, string(doc), string(got.ProjectDoc), "晋升不动文档")

	// 幂等：已发布行再 promote → no-op 成功（同一行、同形状）。
	again, err := e.st.Promote(ctx, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, again.ID)
	assert.Equal(t, StatusPublished, again.Status)
	assert.Nil(t, again.WorkspaceID)

	// 晋升后可按 id 公开寻址（GetPublic 命中），但 manifest='{}' 不占货架
	// （货架过滤见 TestListPublishedShelfFilter）。
	pub, err := e.st.GetPublic(ctx, th.ID)
	require.NoError(t, err)
	assert.Equal(t, th.ID, pub.ID)
	// 原工作区通道已读不到（workspace_id 脱钩）。
	_, err = e.st.GetForWorkspace(ctx, e.wsA, th.ID)
	assert.ErrorIs(t, err, ErrNotFound, "晋升行不再属于原工作区")
}

// TestListByStatus：管理面列表——服务通道跨租户（A/B 工作区行都在列），
// updated_at DESC（最近改动在前），status 谓词精确过滤。
func TestListByStatus(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	var created []string
	t.Cleanup(func() {
		for _, id := range created {
			_, _ = e.pool.Exec(context.Background(), `DELETE FROM themes WHERE id = $1`, id)
		}
	})
	old := mkTheme(e.wsA, "old-review")
	newB := mkTheme(e.wsB, "new-review-b")
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsA, old))
	require.NoError(t, e.st.CreateUserTheme(ctx, e.wsB, newB))
	created = append(created, old.ID, newB.ID)
	// 推开 updated_at（同事务批量建的行 updated_at 可能同刻，DESC 平局靠 id）。
	require.NoError(t, e.st.SetProjectDoc(ctx, old.ID, json.RawMessage(`{"v":1}`)))

	review, err := e.st.ListByStatus(ctx, StatusReview)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(review), 2)
	idxOld, idxNew := -1, -1
	for i, r := range review {
		assert.Equal(t, StatusReview, r.Status, "status 谓词精确")
		switch r.ID {
		case old.ID:
			idxOld = i
			assert.Equal(t, e.wsA, *r.WorkspaceID, "A 工作区的 review 行进管理面（跨租户）")
		case newB.ID:
			idxNew = i
			assert.Equal(t, e.wsB, *r.WorkspaceID, "B 工作区的 review 行进管理面（跨租户）")
		}
	}
	require.GreaterOrEqual(t, idxOld, 0, "old review 行在列")
	require.GreaterOrEqual(t, idxNew, 0, "newB review 行在列")
	assert.Less(t, idxOld, idxNew, "updated_at DESC：回写过的 old 排在 newB 之前")
	assert.False(t, review[idxOld].UpdatedAt.Before(review[idxNew].UpdatedAt), "最近改动在前")

	// 其他 status 桶不含 review 行：published 桶里不见刚建的两行。
	pub, err := e.st.ListByStatus(ctx, StatusPublished)
	require.NoError(t, err)
	for _, p := range pub {
		assert.NotEqual(t, old.ID, p.ID)
		assert.NotEqual(t, newB.ID, p.ID)
	}

	// draft 桶为空集（本测试无 draft 行；空列表合法非 nil）。
	draft, err := e.st.ListByStatus(ctx, StatusDraft)
	require.NoError(t, err)
	assert.Empty(t, draft)
}

// TestListPublishedShelfFilter：货架语义——manifest='{}' 的 published 行可按
// id 寻址（GetPublic 命中）但不占货架（ListPublished 不出现）；带清单的行照常
// 上架。manifest 过滤只作用于货架，不改 GetPublic。
func TestListPublishedShelfFilter(t *testing.T) {
	e := newThemeEnv(t)
	ctx := context.Background()

	var shelfIDs, bareIDs []string
	t.Cleanup(func() {
		for _, id := range append(append([]string{}, shelfIDs...), bareIDs...) {
			_, _ = e.pool.Exec(context.Background(), `DELETE FROM themes WHERE id = $1`, id)
		}
	})
	suffix := fmt.Sprint(time.Now().UnixNano())
	// 空清单种子（SeedBuiltin 空 manifest 补 '{}'）：published + builtin，仍不占货架。
	bare := "theme-bare-" + suffix
	require.NoError(t, e.st.SeedBuiltin(ctx, []SeedTheme{
		{ID: bare, Name: "Bare Shelf-Exempt", Manifest: json.RawMessage(`{}`),
			ProjectDoc: json.RawMessage(`{"doc":1}`)},
	}))
	bareIDs = append(bareIDs, bare)
	shelf := "theme-shelf-" + suffix
	require.NoError(t, e.st.SeedBuiltin(ctx, []SeedTheme{
		{ID: shelf, Name: "Real Shelf", Manifest: json.RawMessage(`{"v":9}`)},
	}))
	shelfIDs = append(shelfIDs, shelf)

	pub, err := e.st.ListPublished(ctx)
	require.NoError(t, err)
	foundShelf, foundBare := false, false
	for _, p := range pub {
		switch p.ID {
		case shelf:
			foundShelf = true
		case bare:
			foundBare = true
		}
	}
	assert.True(t, foundShelf, "带清单的 published 行占货架")
	assert.False(t, foundBare, "manifest='{}' 行不占货架")

	// 不占货架 ≠ 不可寻址：GetPublic 仍命中（project_doc 端点数据源）。
	got, err := e.st.GetPublic(ctx, bare)
	require.NoError(t, err)
	assert.Equal(t, bare, got.ID)
	assert.JSONEq(t, `{"doc":1}`, string(got.ProjectDoc))
}

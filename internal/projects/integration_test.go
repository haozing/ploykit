package projects

// ---- DB 集成测试（TEST_DATABASE_URL 门控；照 internal/task 的测试样式：
// 无 TEST_DATABASE_URL 时 t.Skip，-short 惯例下整体跳过）----
// 覆盖：本人 CRUD 全链（含 doc 更新与往返）、同工作区他人 404、跨工作区
// 404、较大 doc 的 jsonb 落库往返。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/webx"
)

const testDSNEnv = "TEST_DATABASE_URL"

var prodMigrationRe = regexp.MustCompile(`^(\d{3,})_[a-z0-9_]+\.up\.sql$`)

// applyProductMigrations 与 internal/task 同款：冷库安全地把产品迁移链
// 1001+ 逐个补上（幂等：已登记者跳过）。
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

type projectsEnv struct {
	pool *pgxpool.Pool
	d    *Deps
	wsID string
	// userA 是 workspace owner；userB 是同工作区 member——云存档仅 owner
	// 本人可见，B 是「过了 wsMW 与 authz 门仍须 404」的关键对照组。
	userA, userB string
	muxA, muxB   *webx.Mux
}

func newProjectsEnv(t *testing.T) *projectsEnv {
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
	require.NoError(t, applyProductMigrations(ctx, t, pool), "产品迁移链 1001+")

	uniq := time.Now().UnixNano()
	var userA, userB string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'projects owner') RETURNING id`,
		fmt.Sprintf("proj-a-%d@test.local", uniq)).Scan(&userA))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'projects member') RETURNING id`,
		fmt.Sprintf("proj-b-%d@test.local", uniq)).Scan(&userB))
	var wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'Projects Test', $2) RETURNING id`,
		fmt.Sprintf("prj-%d", uniq), userA).Scan(&wsID))
	// A=owner，B=同工作区 member（works 成员模型同款插入）。
	_, err = pool.Exec(ctx,
		`INSERT INTO member (workspace_id, user_id, role, created_by) VALUES ($1, $2, 'owner', $2), ($1, $3, 'member', $2)`,
		wsID, userA, userB)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, wsID) // 级联 projects + member
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id IN ($1, $2)`, userA, userB)
	})

	d := &Deps{Pool: pool}
	mkMux := func(userID, role string) *webx.Mux {
		p := &webx.Principal{WorkspaceID: wsID, UserID: userID, Role: role, Source: webx.SourceSession}
		mux := webx.NewMux()
		Mount(mux, d, func(h http.Handler) http.Handler { return injectPrincipal(p)(h) })
		return mux
	}
	return &projectsEnv{pool: pool, d: d, wsID: wsID, userA: userA, userB: userB,
		muxA: mkMux(userA, "owner"), muxB: mkMux(userB, "member")}
}

// doJSON 走完整 mux 链（路由 + authz 门 + handler），body 为空串时不带 body。
func doJSON(t *testing.T, mux *webx.Mux, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func decodeMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m), "body=%s", body)
	return m
}

// TestIntegrationOwnerCRUD：本人全链——create → list（摘要不含 doc）→ get
// （doc 往返）→ PUT title/doc（幂等更新语义：未传字段保持原值）→ delete。
func TestIntegrationOwnerCRUD(t *testing.T) {
	e := newProjectsEnv(t)
	docV1 := `{"version":1,"canvas":{"width":1080,"height":1440},"stickers":[{"id":"s1"}]}`

	w := doJSON(t, e.muxA, "POST", "/api/v1/projects", `{"title":"我的小屋","doc":`+docV1+`}`)
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	created := decodeMap(t, w.Body.Bytes())
	id, _ := created["id"].(string)
	require.NotEmpty(t, id)
	require.NotPanics(t, func() { uuid.MustParse(id) })
	assert.Equal(t, "我的小屋", created["title"])
	// 写端点不回 doc（数 MB 回显纯浪费；详情端点可取回）。
	assert.NotContains(t, created, "doc")
	createdAt, _ := created["createdAt"].(string)
	require.NotEmpty(t, createdAt)

	// 列表：摘要面（id/title/updatedAt），不回 doc 全量。
	w = doJSON(t, e.muxA, "GET", "/api/v1/projects", "")
	require.Equal(t, http.StatusOK, w.Code)
	var lr listResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &lr))
	require.Len(t, lr.Projects, 1)
	assert.Equal(t, id, lr.Projects[0].ID)
	assert.Equal(t, "我的小屋", lr.Projects[0].Title)
	assert.Equal(t, 1, lr.Total)
	listEntry := decodeMap(t, w.Body.Bytes())
	entries, _ := listEntry["projects"].([]any)
	require.Len(t, entries, 1)
	assert.NotContains(t, entries[0], "doc", "列表不回 doc 全量")

	// 详情：doc 原样往返（jsonb 归一化键序，深比较）。
	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	detail := decodeMap(t, w.Body.Bytes())
	assert.Equal(t, id, detail["id"])
	var wantDoc, gotDoc any
	require.NoError(t, json.Unmarshal([]byte(docV1), &wantDoc))
	gotDocRaw, _ := json.Marshal(detail["doc"])
	require.NoError(t, json.Unmarshal(gotDocRaw, &gotDoc))
	assert.Equal(t, wantDoc, gotDoc, "doc 往返一致")

	// PUT title：未传的 doc 保持原值（幂等更新语义）。
	w = doJSON(t, e.muxA, "PUT", "/api/v1/projects/"+id, `{"title":"改名了"}`)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	renamed := decodeMap(t, w.Body.Bytes())
	assert.Equal(t, "改名了", renamed["title"])
	assert.NotContains(t, renamed, "doc")

	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	detail = decodeMap(t, w.Body.Bytes())
	assert.Equal(t, "改名了", detail["title"])
	gotDocRaw, _ = json.Marshal(detail["doc"])
	require.NoError(t, json.Unmarshal(gotDocRaw, &gotDoc))
	assert.Equal(t, wantDoc, gotDoc, "PUT title 后 doc 保持原值")

	// PUT doc：整体替换；title 保持。updated_at 随更新推进（不早于创建时刻）。
	docV2 := `{"version":2,"canvas":{"width":720,"height":960},"stickers":[]}`
	w = doJSON(t, e.muxA, "PUT", "/api/v1/projects/"+id, `{"doc":`+docV2+`}`)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	updAt, err := time.Parse(time.RFC3339, renamed["updatedAt"].(string))
	require.NoError(t, err)
	crtAt, err := time.Parse(time.RFC3339, renamed["createdAt"].(string))
	require.NoError(t, err)
	assert.False(t, updAt.Before(crtAt), "更新后 updated_at 不早于创建")

	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	detail = decodeMap(t, w.Body.Bytes())
	assert.Equal(t, "改名了", detail["title"], "PUT doc 后 title 保持")
	var wantDoc2 any
	require.NoError(t, json.Unmarshal([]byte(docV2), &wantDoc2))
	gotDocRaw, _ = json.Marshal(detail["doc"])
	require.NoError(t, json.Unmarshal(gotDocRaw, &gotDoc))
	assert.Equal(t, wantDoc2, gotDoc, "doc 整体替换生效")

	// DELETE：204；随后详情 404、列表归零。
	w = doJSON(t, e.muxA, "DELETE", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusNoContent, w.Code)

	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "PROJECT_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))

	w = doJSON(t, e.muxA, "GET", "/api/v1/projects", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &lr))
	assert.Equal(t, 0, lr.Total)
	assert.Empty(t, lr.Projects)
}

// TestIntegrationOthersSee404：同工作区他人（member，过了 wsMW 与 authz 门）
// 与跨工作区身份对他人项目一律 404 同口径；他人列表为空。
func TestIntegrationOthersSee404(t *testing.T) {
	e := newProjectsEnv(t)
	w := doJSON(t, e.muxA, "POST", "/api/v1/projects", `{"title":"A 的存档","doc":{"version":1}}`)
	require.Equal(t, http.StatusCreated, w.Code)
	id := jsonField(t, w.Body.Bytes(), "id")
	require.NotEmpty(t, id)

	// 同工作区 member B：读/写/删一律 404（owner 谓词，不泄露存在性）。
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/v1/projects/" + id, ""},
		{"PUT", "/api/v1/projects/" + id, `{"title":"B 偷改"}`},
		{"DELETE", "/api/v1/projects/" + id, ""},
	} {
		w := doJSON(t, e.muxB, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusNotFound, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "PROJECT_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
	}
	// B 的列表：空（B 自己没有项目，也看不到 A 的）。
	w = doJSON(t, e.muxB, "GET", "/api/v1/projects", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, float64(0), decodeMap(t, w.Body.Bytes())["total"])

	// 跨工作区身份（A 的用户、陌生 workspace）：workspace 谓词不匹配 → 404。
	strangerMux := webx.NewMux()
	stranger := &webx.Principal{WorkspaceID: uuid.NewString(), UserID: e.userA, Role: "owner", Source: webx.SourceSession}
	Mount(strangerMux, e.d, func(h http.Handler) http.Handler { return injectPrincipal(stranger)(h) })
	w = doJSON(t, strangerMux, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusNotFound, w.Code)

	// A 本人仍完好无损。
	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
}

// TestIntegrationLargeDocRoundTrip：数百 KB 级 doc 的 jsonb 落库与往返
// （5MB 上限拒绝面见无 DB 的 TestCreateDocTooLarge，这里只验落库通道）。
func TestIntegrationLargeDocRoundTrip(t *testing.T) {
	e := newProjectsEnv(t)
	mkDoc := func(n int) string {
		return fmt.Sprintf(`{"version":1,"pad":"%s"}`, strings.Repeat("x", n))
	}

	w := doJSON(t, e.muxA, "POST", "/api/v1/projects",
		`{"title":"大文档","doc":`+mkDoc(256*1024)+`}`)
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	id := jsonField(t, w.Body.Bytes(), "id")

	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	var detail struct {
		Doc struct {
			Pad string `json:"pad"`
		} `json:"doc"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &detail))
	assert.Len(t, detail.Doc.Pad, 256*1024)

	// 大 doc 更新替换同样成立。
	w = doJSON(t, e.muxA, "PUT", "/api/v1/projects/"+id,
		`{"doc":`+mkDoc(512*1024)+`}`)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	w = doJSON(t, e.muxA, "GET", "/api/v1/projects/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &detail))
	assert.Len(t, detail.Doc.Pad, 512*1024)
}

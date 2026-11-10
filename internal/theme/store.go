// store.go 是统一模板域 themes 表（迁移 1017）的存储层，实现 model.go 的
// Store 接口（Theme/Source/Status/ErrNotFound/契约均在 model.go，勿在此重复
// 声明）。可见性唯一规则（契约）：行可见 ⇔ (workspace_id IS NULL AND
// status='published') OR workspace_id = 当期工作区。
//
// 通道纪律（1010 双保险）：工作区读写一律走租户 GUC 通道（pg.TenantExec /
// pg.TenantScan / pg.WithTenant 设 app.workspace_id）且 SQL 显式带
// workspace_id 谓词——代码层双保险，不单点押注 RLS（dev 库角色 pk 是
// superuser+BYPASSRLS，迁移 1017 的 FORCE RLS 对其静默失效）。匿名公开读
// （ListPublished / GetPublic）与裸取（Get，registry/管理面）走无 GUC 的普通
// 连接通道（internal/works engagement 同款先例）；app.workspace_id() 在 GUC
// 未设时返回 NULL 不报错（1008 missing_ok 语义，迁移 1017 头注释核验），
// 严格部署下 RLS 会把该通道过滤到公开行——「裸取不过滤」语义在严格部署受此
// 约束（契约注释的已知边界，dev/BYPASSRLS 下全见）。**受同一约束的还有全部
// 服务通道方法（SetProjectDoc/ListByStatus/Promote）**：e2e 审计 T5 P1-2——
// 它们走无 GUC 普通通道且非 SECURITY DEFINER，NOBYPASSRLS 应用角色下会
// fail-closed（审核队列恒空、回写 0 行、promote 404）。dev 行为无差异；
// 切换严格部署前需照 1010 口径补 SECURITY DEFINER 函数（ADR 已记）。
//
// jsonb 三列（manifest/spec/project_doc）↔ json.RawMessage 直存直取：DB 侧
// jsonb 会归一化（键序/空白），文档等值比较用 JSONEq，不做字节比较。
// 每工作区存量上限 MaxThemesPerWS（spec.go）由路由层 CountByWorkspace 预检
// 强制，store 层只在列表读保留防御性 LIMIT。
package theme

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/pg"
)

// DBStore 是 themes 表的存储实现（无状态，pgxpool 之上；满足 model.go 的
// Store 接口）。
type DBStore struct {
	pool *pgxpool.Pool
}

// NewStore 装配存储。返回 *DBStore（隐式满足 Store 接口；main.go 装配与
// Registry 构造直接传用）。
func NewStore(pool *pgxpool.Pool) *DBStore { return &DBStore{pool: pool} }

// themeColumns 是行视图的统一列序（scanTheme 依赖该顺序）。
const themeColumns = `id, workspace_id, source, status, name, source_text,
	manifest, spec, project_doc, created_at, updated_at`

// listLimit 是工作区列表读上限（防御性：Create 闸门已把存量压在
// MaxThemesPerWS，这里保证历史越限数据也不撑爆响应）。
const listLimit = MaxThemesPerWS

// wsIdentity 构造租户通道身份。themes 的 RLS 策略只看 workspace GUC（1008
// 同款），user GUC 取零值不影响本表任何策略。
func wsIdentity(wsID uuid.UUID) pg.Identity {
	return pg.Identity{WorkspaceID: wsID}
}

// scanTheme 从一行扫描进 Theme。workspace_id 可空列扫进 *uuid.UUID（NULL 即
// 全局行）；source/status 经 string 中转进命名枚举；jsonb 三列经 []byte 中转
// 直存 RawMessage（NULL → nil，调用方以 len 判空）。
func scanTheme(scan func(dest ...any) error) (Theme, error) {
	var (
		t                    Theme
		wsID                 *uuid.UUID
		source, status       string
		manifest, spec, pdoc []byte
	)
	if err := scan(&t.ID, &wsID, &source, &status, &t.Name, &t.SourceText,
		&manifest, &spec, &pdoc, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return Theme{}, err
	}
	t.WorkspaceID = wsID
	t.Source = Source(source)
	t.Status = Status(status)
	t.Manifest = json.RawMessage(manifest)
	t.Spec = json.RawMessage(spec)
	t.ProjectDoc = json.RawMessage(pdoc)
	return t, nil
}

// SeedBuiltin 幂等种入内置模板（契约：ON CONFLICT (id) DO NOTHING——DB 即
// 真源，重启不改写已存在行；要重种子手动删行）。行形状钉死：workspace_id=
// NULL、source=builtin、status=published。服务通道（WithService，无 GUC）单
// 事务：builtin 行命中策略 WITH CHECK 第一支（workspace_id IS NULL AND
// status='published'），严格部署的 NOBYPASSRLS 应用角色也能种入。manifest 列
// NOT NULL，空字节补 '{}'（列默认值同形）。
func (s *DBStore) SeedBuiltin(ctx context.Context, seeds []SeedTheme) error {
	if len(seeds) == 0 {
		return nil
	}
	return pg.WithService(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		for _, sd := range seeds {
			manifest := sd.Manifest
			if len(manifest) == 0 {
				manifest = json.RawMessage("{}")
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO themes (id, workspace_id, source, status, name, source_text, manifest, project_doc)
				VALUES ($1, NULL, 'builtin', 'published', $2, '', $3::jsonb, $4::jsonb)
				ON CONFLICT (id) DO NOTHING`,
				sd.ID, sd.Name, []byte(manifest), []byte(sd.ProjectDoc)); err != nil {
				return fmt.Errorf("theme: seed builtin %s: %w", sd.ID, err)
			}
		}
		return nil
	})
}

// Get 裸取一行（registry/管理面用，不做可见性过滤——契约语义；无 GUC 普通通道，
// 见文件头注释的严格部署边界说明）。
func (s *DBStore) Get(ctx context.Context, id string) (Theme, error) {
	t, err := scanTheme(func(dest ...any) error {
		return s.pool.QueryRow(ctx,
			`SELECT `+themeColumns+` FROM themes WHERE id = $1`, id).Scan(dest...)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Theme{}, ErrNotFound
	}
	if err != nil {
		return Theme{}, err
	}
	return t, nil
}

// ListPublished 列出全局已发布且 manifest≠'{}' 的行（契约货架语义：无清单的
// 晋升主题可按 id 寻址但不占货架），created_at ASC（契约钉死；同刻按 id ASC
// 定序——uuidv7 自带时间序，平局裁决仍稳定）。
func (s *DBStore) ListPublished(ctx context.Context) ([]Theme, error) {
	return s.listPublic(ctx, `
		SELECT `+themeColumns+` FROM themes
		WHERE workspace_id IS NULL AND status = 'published'
		  AND manifest <> '{}'::jsonb
		ORDER BY created_at ASC, id ASC`)
}

// GetPublic 取一行当且仅当（workspace_id IS NULL AND status='published'）——
// 公开详情/project_doc 端点数据源；未命中 ErrNotFound。
func (s *DBStore) GetPublic(ctx context.Context, id string) (Theme, error) {
	t, err := scanTheme(func(dest ...any) error {
		return s.pool.QueryRow(ctx, `
			SELECT `+themeColumns+` FROM themes
			WHERE id = $1 AND workspace_id IS NULL AND status = 'published'`, id).
			Scan(dest...)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Theme{}, ErrNotFound
	}
	if err != nil {
		return Theme{}, err
	}
	return t, nil
}

// listPublic 是匿名通道的多行读取（无 GUC 普通连接；谓词由调用方 SQL 自带）。
func (s *DBStore) listPublic(ctx context.Context, sql string, args ...any) ([]Theme, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Theme{}
	for rows.Next() {
		t, err := scanTheme(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListByWorkspace 返回当前 workspace 的全部主题（租户通道 + 显式 workspace_id
// 谓词双保险），created_at DESC（新主题在前；同刻按 uuidv7 id DESC 定序）。
func (s *DBStore) ListByWorkspace(ctx context.Context, ws uuid.UUID) ([]Theme, error) {
	out := []Theme{}
	err := pg.WithTenant(ctx, s.pool, wsIdentity(ws), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+themeColumns+` FROM themes
			WHERE workspace_id = $1
			ORDER BY created_at DESC, id DESC
			LIMIT $2`, ws, listLimit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTheme(rows.Scan)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetForWorkspace 按 id 取当前 workspace 的主题（1010 双保险：租户 GUC 通道 +
// workspace_id 谓词；跨工作区读不到 → ErrNotFound，不泄露存在性）。
func (s *DBStore) GetForWorkspace(ctx context.Context, ws uuid.UUID, id string) (Theme, error) {
	t, err := scanTheme(func(dest ...any) error {
		return pg.TenantScan(ctx, s.pool, wsIdentity(ws), `
			SELECT `+themeColumns+` FROM themes
			WHERE id = $1 AND workspace_id = $2`,
			[]any{id, ws}, dest...)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Theme{}, ErrNotFound
	}
	if err != nil {
		return Theme{}, err
	}
	return t, nil
}

// CreateUserTheme 落库一个用户主题（租户通道事务）。t 的 ID/Name/SourceText/
// Spec/Manifest 由调用方填好（ID 照 sticker create 口径由调用方
// ids.NewV7().String() 生成）；workspace_id/source/status 由本方法钉死为
// ws / 'user' / 'review'（用户私有行的可见性只由 workspace_id 决定，status
// 恒为 review 待晋升语义，见 model.go）。created_at/updated_at 取 DB now()
// 经 RETURNING 回填；manifest 列 NOT NULL，空字节补 '{}'。spec/project_doc
// 可空（NULL ↔ nil RawMessage）。
func (s *DBStore) CreateUserTheme(ctx context.Context, ws uuid.UUID, t *Theme) error {
	manifest := t.Manifest
	if len(manifest) == 0 {
		manifest = json.RawMessage("{}")
	}
	var (
		wsBack          *uuid.UUID
		source, status  string
		manifestOut     []byte
		specOut, docOut []byte
	)
	err := pg.TenantScan(ctx, s.pool, wsIdentity(ws), `
		INSERT INTO themes (id, workspace_id, source, status, name, source_text, manifest, spec, project_doc)
		VALUES ($1, $2, 'user', 'review', $3, $4, $5::jsonb, $6::jsonb, $7::jsonb)
		RETURNING `+themeColumns,
		[]any{t.ID, ws, t.Name, t.SourceText, []byte(manifest), []byte(t.Spec), []byte(t.ProjectDoc)},
		&t.ID, &wsBack, &source, &status, &t.Name, &t.SourceText,
		&manifestOut, &specOut, &docOut, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return err
	}
	// 行形状回填（workspace_id/source/status 由 DB 侧钉死的值经 RETURNING 校验）。
	t.WorkspaceID = wsBack
	t.Source = Source(source)
	t.Status = Status(status)
	t.Manifest = json.RawMessage(manifestOut)
	t.Spec = json.RawMessage(specOut)
	t.ProjectDoc = json.RawMessage(docOut)
	return nil
}

// DeleteForWorkspace 删除当前 workspace 的主题（租户通道 + 谓词双保险）；
// 0 行影响 → ErrNotFound（同 GetForWorkspace 口径）。
func (s *DBStore) DeleteForWorkspace(ctx context.Context, ws uuid.UUID, id string) error {
	tag, err := pg.TenantExec(ctx, s.pool, wsIdentity(ws),
		`DELETE FROM themes WHERE id = $1 AND workspace_id = $2`, id, ws)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountByWorkspace 统计存量（路由层 create 的 MaxThemesPerWS 预检数据源）。
func (s *DBStore) CountByWorkspace(ctx context.Context, ws uuid.UUID) (int, error) {
	var n int
	err := pg.TenantScan(ctx, s.pool, wsIdentity(ws),
		`SELECT count(*) FROM themes WHERE workspace_id = $1`,
		[]any{ws}, &n)
	return n, err
}

// ---- Phase 2 增补（契约 model.go「Phase 2/3 契约增补」）----

// SetProjectDoc 回写编辑器文档（管线完成回写：worker 侧 BuildProjectDoc 成功后
// 经 ThemeDocSink 适配器落到这里）。服务通道（WithService，无 GUC 跨租户）：
// 管线任务的世界里没有「当期工作区」，行归属由 create 时的租户通道钉死，回写
// 只按主键定位。project_doc NULL ↔ 空字节直存直取（同三 jsonb 列口径）；
// updated_at 由本 UPDATE 刷新。0 行影响 = 行不存在 → ErrNotFound（与 Get 同
// 语义；/themes 行的删除只有租户通道 DeleteForWorkspace 一个入口，回写窗口内
// 行不会变成「存在但不可见」）。
func (s *DBStore) SetProjectDoc(ctx context.Context, id string, doc json.RawMessage) error {
	return pg.WithService(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		ct, err := tx.Exec(ctx, `
			UPDATE themes SET project_doc = $2::jsonb, updated_at = now()
			WHERE id = $1`, id, []byte(doc))
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ListByStatus 管理面列表（审核面 GET /api/v1/admin/themes 的数据源）：服务
// 通道跨租户（管理面授权语义在路由层 authz 门，数据面不设租户谓词），
// updated_at DESC（最近改动在前；同刻按 id DESC 定序，uuidv7 时间序平局裁决
// 仍稳定）。status 由路由层校验词表后透传。
func (s *DBStore) ListByStatus(ctx context.Context, status Status) ([]Theme, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+themeColumns+` FROM themes
		WHERE status = $1
		ORDER BY updated_at DESC, id DESC`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Theme{}
	for rows.Next() {
		t, err := scanTheme(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Promote 晋升（契约：UPDATE status='published', workspace_id=NULL WHERE id 且
// project_doc IS NOT NULL；幂等——已发布行再 promote 重放同一 UPDATE，值不变
// = no-op 成功）。0 行区分两种成因：行不存在 → ErrNotFound（404）、「行在但
// 无可发布文档」→ ErrNoProjectDoc（400 E_NO_PROJECT_DOC）——先裸取反查定位
// （Get 同通道，dev/BYPASSRLS 下全见；严格部署的已知边界见文件头注释）。
// 返回更新后的行（服务通道读回；ROW HEADER 三列经 RETURNING 校验回填）。
func (s *DBStore) Promote(ctx context.Context, id string) (Theme, error) {
	var (
		t              Theme
		wsBack         *uuid.UUID
		source, status string
		manifest       []byte
		spec, doc      []byte
	)
	err := pg.WithService(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE themes SET status = 'published', workspace_id = NULL, updated_at = now()
			WHERE id = $1 AND project_doc IS NOT NULL
			RETURNING `+themeColumns,
			id).
			Scan(&t.ID, &wsBack, &source, &status, &t.Name, &t.SourceText,
				&manifest, &spec, &doc, &t.CreatedAt, &t.UpdatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, gerr := s.Get(ctx, id); gerr != nil {
			if errors.Is(gerr, ErrNotFound) {
				return Theme{}, ErrNotFound
			}
			return Theme{}, gerr
		}
		return Theme{}, ErrNoProjectDoc
	}
	if err != nil {
		return Theme{}, err
	}
	t.WorkspaceID = wsBack
	t.Source = Source(source)
	t.Status = Status(status)
	t.Manifest = json.RawMessage(manifest)
	t.Spec = json.RawMessage(spec)
	t.ProjectDoc = json.RawMessage(doc)
	return t, nil
}

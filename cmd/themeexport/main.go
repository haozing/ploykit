package main

// themeexport 是 Phase 3 导出链（契约 internal/theme/model.go 尾段「Phase 3
// 导出链」；决策记录 docs/adr-themes-db-2026-11-10.md §迁移路线 Phase 3）：
// 把 themes 表已发布行（Store.ListPublished 货架集）导出为文件快照
// `<out>/<id>/template.json`（manifest 字节）与 `<out>/<id>/project.template.json`
// （project_doc 字节，非空才写），供 make build 的 prerender 一步在构建期消费
// （cmd/render dirTemplateSource 多根查找：快照目录优先、assets/templates 种子
// 回退）。预渲染模板数据由此与运行期 DB 同源，不再依赖种子文件的漂移窗口。
//
// 导出口径：只导 manifest≠'{}' 的行（= ListPublished 结果集；本命令再做一次
// 防御性过滤）。manifest='{}' 但 project_doc 非空的行**不导**——无清单主题没有
// 构建期消费方（dirTemplateSource 以 template.json 为准入，缺清单的行导出了也
// 会被 ValidateTemplate 拒掉），导出徒增快照噪音；这类行仍可按 id 经公开 API
// 寻址（货架语义与寻址语义分离，见 model.go ListPublished 契约注释）。
//
// 用法：DATABASE_URL=postgres://… go run ./cmd/themeexport [-out data/theme-export]
// DATABASE_URL 必需（不设默认值：导错库比拒绝构建更糟；Makefile build 步骤负责
// 提供本地回落，见 Makefile）。退出码：0 成功；2 参数/配置缺失；1 运行失败
// （连不上库 / ListPublished 失败 / 任一行写盘失败——快照是构建链输入，
// 半截快照宁可让构建立刻失败也不带病产出）。

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"myproduct/internal/theme"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	out := flag.String("out", "data/theme-export", "快照输出目录（每主题一个 <out>/<id>/ 子目录）")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "未知参数 %q\n", flag.Arg(0))
		os.Exit(2)
	}

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Error("DATABASE_URL 未设置：themeexport 直读 themes 表（真源），拒绝猜测连接目标。" +
			"本地构建用 make build（自带 dev 库回落），手动运行请显式传 DATABASE_URL")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolCtx, cancelPool := context.WithTimeout(ctx, 5*time.Second)
	defer cancelPool()
	pool, err := pgxpool.New(poolCtx, dsn)
	if err == nil {
		err = pool.Ping(poolCtx)
	}
	if err != nil {
		log.Error("数据库连接（themeexport 需要 dev DB 运行：make db-up 且迁移已应用）", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	n, err := export(ctx, theme.NewStore(pool), *out, log)

	if err != nil {
		log.Error("导出失败", "err", err)
		os.Exit(1)
	}
	log.Info("themeexport done", "out", *out, "themes", n)
}

// export 列出已发布行并逐行写快照，返回导出的主题数。幂等：同 id 重跑整目录
// 覆盖写（os.WriteFile 语义，不做 diff）。参数取具体类型 *theme.DBStore——本
// 命令只消费 ListPublished（Store 接口其余方法是并行开发中的 Phase 2 面，
// 构建链不依赖）。
func export(ctx context.Context, store *theme.DBStore, out string, log *slog.Logger) (int, error) {
	rows, err := store.ListPublished(ctx)
	if err != nil {
		return 0, fmt.Errorf("列出已发布主题: %w", err)
	}

	// stale 清理（e2e T5 P1-3：幂等覆盖不删除结果集之外的旧目录——下架主题
	// 的残留快照会让 prerender 继续产出 404 的落地页）。导出前先摘除 out 下
	// 不在本轮结果集内的主题目录；out 专用于快照，其余顶层条目不动。
	keep := map[string]bool{}
	for _, t := range rows {
		keep[t.ID] = true
	}
	if entries, err := os.ReadDir(out); err == nil {
		for _, e := range entries {
			if e.IsDir() && !keep[e.Name()] {
				if err := os.RemoveAll(filepath.Join(out, e.Name())); err != nil {
					return 0, fmt.Errorf("清理 stale 快照 %s: %w", e.Name(), err)
				}
				log.Warn("themeexport: stale 快照目录已清理（主题不在 published 结果集）", "id", e.Name())
			}
		}
	}

	written := 0
	for _, t := range rows {
		manifest := []byte(strings.TrimSpace(string(t.Manifest)))
		if len(manifest) == 0 || string(manifest) == "{}" {
			// 防御性再过滤（契约上 ListPublished 不给无清单行；给到就跳过并
			// 大声告警——DB 里出现这种 published 行本身就是待修的数据问题）。
			log.Warn("themeexport: 行跳过：manifest 为空（无清单主题无构建期消费方，见 model.go Phase 3 契约）", "id", t.ID)
			continue
		}
		dir := filepath.Join(out, t.ID)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return written, fmt.Errorf("建目录 %s: %w", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "template.json"), manifest, 0o644); err != nil {
			return written, fmt.Errorf("写 %s/template.json: %w", t.ID, err)
		}
		if len(t.ProjectDoc) == 0 {
			log.Warn("themeexport: project_doc 为空，未写 project.template.json（prerender 侧按 miss 降级）", "id", t.ID)
		} else if err := os.WriteFile(filepath.Join(dir, "project.template.json"), t.ProjectDoc, 0o644); err != nil {
			return written, fmt.Errorf("写 %s/project.template.json: %w", t.ID, err)
		}
		written++
	}
	return written, nil
}

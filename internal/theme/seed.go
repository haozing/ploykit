// seed.go —— 启动期内置模板种子：扫盘 <dir>/<id>/template.json +
// project.template.json，经 Store.SeedBuiltin 幂等种入 themes 表（迁移 1017）。
//
// 盘上目录不再是结构真源（model.go：结构化内容真源 = DB；二进制资产真源 =
// 盘上 assets/templates/<id>/），本文件只是**一次性种入通道**：DB 即真源，
// SeedBuiltin ON CONFLICT DO NOTHING——重启不改写已有行，要重种子手动删行。
//
// 种子判定的最小规则（不做全量 validateTemplate——那是旧文件注册器的职责，
// 新域由 DB 行 + registry 投影层把关）：
//   - 一个目录 = template.json + project.template.json 两文件齐才算一个种子；
//     缺任一（含缺 project_doc）→ log warn 跳过，绝不带病上架；
//   - 种子 ID/Name 取 template.json 的 id/name 字段（URL 全域 id 寻址的键，
//     与旧文件注册器同口径；目录名仅是资产摆放位置）；
//   - 根目录缺失 = 合法状态（运行时环境可无种子），log info 返回 nil。
package theme

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// seedMeta 是种子阶段从 template.json 解出的最小元数据（id/name）。其余字段
// 不解：Manifest 整文件字节原样落库（registry 层按需解析 faces）。
type seedMeta struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// SeedBuiltinFromDir 扫描 dir 下的模板目录并幂等种入内置模板。dir 缺失 =
// 合法空种子集（info 日志 + nil）；单个目录坏文件 warn 跳过，不拖垮整批。
func SeedBuiltinFromDir(ctx context.Context, s Store, dir string, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	seeds, err := scanSeedDir(dir, log)
	if err != nil {
		return err
	}
	if err := s.SeedBuiltin(ctx, seeds); err != nil {
		return fmt.Errorf("theme: seed builtin from %s: %w", dir, err)
	}
	log.Info("theme builtin seeds applied", "dir", dir, "seeds", len(seeds))
	return nil
}

// scanSeedDir 扫描 dir 下一级子目录，产出种子清单（稳定顺序：目录名排序）。
func scanSeedDir(dir string, log *slog.Logger) ([]SeedTheme, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			log.Info("theme seeds dir missing; seeding nothing", "dir", dir)
			return nil, nil
		}
		return nil, fmt.Errorf("theme: read seeds dir %s: %w", dir, err)
	}

	var out []SeedTheme
	seen := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue // 根目录散文件（style_cards.json 等）不是种子
		}
		sub := filepath.Join(dir, e.Name())

		manifest, err := os.ReadFile(filepath.Join(sub, "template.json"))
		if err != nil {
			log.Warn("theme seed skipped: template.json unreadable", "dir", sub, "err", err)
			continue
		}
		var meta seedMeta
		if err := json.Unmarshal(manifest, &meta); err != nil {
			log.Warn("theme seed skipped: template.json invalid", "dir", sub, "err", err)
			continue
		}
		if meta.ID == "" || meta.Name == "" {
			log.Warn("theme seed skipped: template.json id/name required",
				"dir", sub, "id", meta.ID, "name", meta.Name)
			continue
		}
		// draft 闸门（e2e T5 P1-1：旧文件注册器上架前校验 status，种子通道
		// 曾静默丢失——draft 目录若被种成 published 会「结构公开、壳图 404」
		// 半发布态）。种子只收 published（缺省视为 published 兼容旧资产）。
		if meta.Status != "" && meta.Status != "published" {
			log.Warn("theme seed skipped: non-published status",
				"dir", sub, "id", meta.ID, "status", meta.Status)
			continue
		}

		// 两文件齐才算一个种子：缺 project_doc 的目录跳过（builtin 行
		// project_doc 契约必填——编辑器深链无文档不可上架）。
		projectDoc, err := os.ReadFile(filepath.Join(sub, "project.template.json"))
		if err != nil {
			log.Warn("theme seed skipped: project.template.json unreadable (builtin requires it)",
				"dir", sub, "err", err)
			continue
		}

		if seen[meta.ID] {
			log.Warn("theme seed skipped: duplicate id", "id", meta.ID, "dir", sub)
			continue
		}
		seen[meta.ID] = true
		out = append(out, SeedTheme{
			ID:         meta.ID,
			Name:       meta.Name,
			Manifest:   json.RawMessage(manifest),
			ProjectDoc: json.RawMessage(projectDoc),
		})
	}
	return out, nil
}

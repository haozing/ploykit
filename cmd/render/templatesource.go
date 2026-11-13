package main

// dirTemplateSource 是 prerender CLI 专用的文件版 sticker.TemplateSource：
// 构建期无 DB 连接需求下的模板 JSON 文件源（Phase 3 导出链落地后为**多根查找**
// ——按 root 顺序逐根找 <root>/<id>/template.json，先命中先用）：
//
//	根 1：data/theme-export 快照（cmd/themeexport 从 themes 表导出的已发布行，
//	      与运行期 DB 数据同源——2026-11-10 模板真源迁 DB 后的构建期正道，
//	      docs/adr-themes-db-2026-11-10.md §迁移路线 Phase 3）；
//	根 2：assets/templates 种子（快照缺失该主题时回退；themeexport 未跑/某行
//	      未导出时构建仍可用——种子目录不存在同样是合法状态）。
//
// 快照只导 JSON（template.json/project.template.json），blob（shell.png/refs 等）
// 仍以 assets 为盘上真源——因此模板图纸参考图的解析候选按「每个根的同名模板
// 目录在前、根目录兜底」构造，快照根模板引用 assets/<id>/ blob 不误判缺文件。
// 目录不存在 = 合法（该根静默跳过；只有可读但读失败才告警）。
//
// 上架口径与旧 sticker 文件注册器一致：template.json 反序列化 + ValidateTemplate
// 校验，不合法（draft/坏 JSON/缺 projectDocBase/图纸定义坏）整目录跳过并大声
// 告警——prerender 产出的静态模板页集合必须与 DB 导出后的公开列表同集。

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"myproduct/internal/sticker"
)

type dirTemplateSource struct {
	roots []string // 查找根，按序优先（快照在前、assets 兜底）
	log   *slog.Logger

	once sync.Once
	tpls []sticker.Template
	// byID 是首个命中根的模板（跨根同 id = 高优先根遮蔽低优先根，设计行为
	// 不告警；同根两个目录声明同 id 才是数据错误，告警）。
	rootByID map[string]string
	byID     map[string]sticker.Template
}

func newDirTemplateSource(roots []string, log *slog.Logger) *dirTemplateSource {
	if log == nil {
		log = slog.Default()
	}
	return &dirTemplateSource{roots: append([]string(nil), roots...), log: log}
}

func (s *dirTemplateSource) load() {
	s.once.Do(func() {
		s.byID = map[string]sticker.Template{}
		s.rootByID = map[string]string{}
		for _, root := range s.roots {
			s.loadRoot(root)
		}
	})
}

// loadRoot 扫一个根目录。目录缺失静默返回（快照未导出 / 根未配置都是合法
// 构建形态）；其余读失败告警并跳过该根。
func (s *dirTemplateSource) loadRoot(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if !os.IsNotExist(err) {
			s.log.Warn("prerender: templates root unreadable; skipped", "root", root, "err", err)
		}
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dirName := e.Name()
		sub := filepath.Join(root, dirName)
		raw, err := os.ReadFile(filepath.Join(sub, "template.json"))
		if err != nil {
			s.log.Warn("prerender: template skipped: template.json unreadable", "path", sub, "err", err)
			continue
		}
		var tpl sticker.Template
		if err := json.Unmarshal(raw, &tpl); err != nil {
			s.log.Warn("prerender: template skipped: template.json invalid", "path", sub, "err", err)
			continue
		}
		// 参考图解析候选（ValidateTemplate refRoots，按序首个命中）：每个查找
		// 根的同名模板目录在前、根目录兜底——快照根模板的 refs（refs/x.png 相对
		// 模板目录写法）要能在 assets/<同名目录>/refs/ 找到 blob（快照只导 JSON，
		// blob 留盘 assets；单根时退化为原「模板目录在前、根兜底」两候选）。
		var refRoots []string
		for _, r := range s.roots {
			refRoots = append(refRoots, filepath.Join(r, dirName), r)
		}
		if err := sticker.ValidateTemplate(&tpl, refRoots...); err != nil {
			s.log.Warn("prerender: template skipped: invalid definition", "path", sub, "err", err)
			continue
		}
		if _, dup := s.byID[tpl.ID]; dup {
			if s.rootByID[tpl.ID] == root {
				s.log.Warn("prerender: template skipped: duplicate id", "root", root, "id", tpl.ID)
			}
			continue
		}
		s.tpls = append(s.tpls, tpl)
		s.byID[tpl.ID] = tpl
		s.rootByID[tpl.ID] = root
	}
}

func (s *dirTemplateSource) Get(id string) (sticker.Template, bool) {
	s.load()
	tpl, ok := s.byID[id]
	return tpl, ok
}

func (s *dirTemplateSource) List() []sticker.Template {
	s.load()
	return append([]sticker.Template(nil), s.tpls...)
}

// ProjectDocRaw 返回 projectDocBase 文档适配后的 ProjectDocBuilder 输入字节
// （prerender loader 不消费它，实现补全以完整满足端口契约）。多根：命中根
// 优先读，其余根按序兜底（文档与 template.json 同根导出，正常单根即命中）。
func (s *dirTemplateSource) ProjectDocRaw(id string) (json.RawMessage, bool) {
	tpl, ok := s.Get(id)
	if !ok {
		return nil, false
	}
	hit := s.rootByID[id]
	roots := make([]string, 0, len(s.roots))
	if hit != "" {
		roots = append(roots, hit)
	}
	for _, r := range s.roots {
		if r != hit {
			roots = append(roots, r)
		}
	}
	for _, root := range roots {
		raw, err := os.ReadFile(filepath.Join(root, id,
			filepath.Base(strings.TrimPrefix(tpl.ProjectDocBase, "/"))))
		if err != nil {
			continue
		}
		adapted, ok := sticker.AdaptProjectDocBase(raw)
		if !ok {
			s.log.Warn("prerender: projectDocBase shape unrecognized", "template", id)
			return nil, false
		}
		return json.RawMessage(adapted), true
	}
	s.log.Warn("prerender: projectDocBase unreadable", "template", id, "roots", roots)
	return nil, false
}

// ProjectDocAssets 贴纸清单（prerender 出模板落地页的 What's inside 网格用）：
// 读同一份 projectDocBase **原文**（不 adapt——adapt 有意丢 assets，见
// sticker.AdaptProjectDocBase 头注），多根查找同 ProjectDocRaw。
func (s *dirTemplateSource) ProjectDocAssets(id string) ([]sticker.ProjectDocAsset, bool) {
	tpl, ok := s.Get(id)
	if !ok {
		return nil, false
	}
	hit := s.rootByID[id]
	roots := make([]string, 0, len(s.roots))
	if hit != "" {
		roots = append(roots, hit)
	}
	for _, r := range s.roots {
		if r != hit {
			roots = append(roots, r)
		}
	}
	for _, root := range roots {
		raw, err := os.ReadFile(filepath.Join(root, id,
			filepath.Base(strings.TrimPrefix(tpl.ProjectDocBase, "/"))))
		if err != nil {
			continue
		}
		if assets, ok := sticker.ProjectDocAssets(raw); ok {
			return assets, true
		}
		return nil, false
	}
	return nil, false
}

// Package worksindex reads the static curated-works catalog that powers the
// marketing gallery pages (docs/12 §5.6 无后端过渡: official picks live as
// plain JSON under web/public/assets/works — index.json lists items, one
// <slug>/index.json per work reuses the export manifest's sticker list plus
// print metadata).
//
// Why it lives under cmd/internal: both binaries need it — cmd/app (runtime
// SSR loaders, reading the embedded frontend FS) and cmd/render (prerender,
// reading the source tree) — while example/internal/** belongs to the Go
// backend agent (the works DB domain in example/internal/works coexists with
// this package: static curated catalog for the prerendered marketing pages,
// DB domain for user-created works — docs/12 §5.6 → §5.2/§5.3).
//
// Degradation contract (task红线: 勿硬编码作品): a missing/empty catalog is
// NOT an error — List returns nil and the pages render their "Coming soon" /
// empty state; an unknown slug in Get returns notFound so the caller maps it
// to renderx.ErrPageNotFound (honest 404, no soft-404).
package worksindex

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"strings"
)

// Item is one entry of index.json (gallery list card + home featured card).
// JSON keys are camelCase and match the frontend contract in
// example/web/src/lib/works.ts field-for-field.
type Item struct {
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Author     string   `json:"author"`
	Tags       []string `json:"tags"`
	RemixCount int      `json:"remixCount"`
	Cover      string   `json:"cover"`
	TemplateID string   `json:"templateId,omitempty"`
}

type indexFile struct {
	Works []Item `json:"works"`
}

// Sticker is one wall entry of a work detail (manifest.stickers[] aligned).
type Sticker struct {
	Index      int    `json:"index"`
	Label      string `json:"label,omitempty"`
	Thumb      string `json:"thumb"`
	RenderMode string `json:"renderMode,omitempty"` // billboard | decal (decal = printed with backdrop)
	MountType  string `json:"mountType,omitempty"`
}

// Print carries the sizes/printing card data (export manifest print section).
type Print struct {
	BoardWidthsMm   []int    `json:"boardWidthsMm"` // 300/420/500/600 four-tier table
	PaperPrintRoute string   `json:"paperPrintRoute,omitempty"`
	WhiteEdgeMm     *float64 `json:"whiteEdgeMm,omitempty"`
	FactoryPDF      *bool    `json:"factoryPdf,omitempty"`
}

// Work is one <slug>/index.json (gallery detail page content).
type Work struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	// Description 是每页唯一的作品导语（2026-11-23 SEO 内容批）：详情页正文
	// 首段 + meta description 双用；缺省时页面回落到模板句（旧数据零改动）。
	Description   string   `json:"description,omitempty"`
	Author        string   `json:"author"`
	Tags          []string `json:"tags"`
	RemixCount    int      `json:"remixCount"`
	DerivedFrom   *string  `json:"derivedFrom"` // direct parent slug; null = original
	ProjectDocURL string   `json:"projectDocUrl"`
	// RemixTemplateID 是作品数据侧显式声明的 remix 基底模板 id（?template= 协议，
	// 2026-11-10 works remix 恢复）；空 = 前端按 projectDocUrl 形状降级判定。
	RemixTemplateID string    `json:"remixTemplateId,omitempty"`
	FullImage       string    `json:"fullImage"`
	ProductImage    string    `json:"productImage,omitempty"`
	Stickers        []Sticker `json:"stickers"`
	Print           *Print    `json:"print,omitempty"`
}

// Registry reads a works catalog from any fs.FS (disk dir via os.DirFS, or the
// embedded frontend FS at runtime). Zero-value unusable; use NewDir/NewFS.
type Registry struct {
	fsys fs.FS
	log  *slog.Logger
	// missingLogged keeps the "catalog missing" warning one-shot per process:
	// every page render would otherwise repeat it.
	missingLogged bool
}

// NewDir reads the catalog from a filesystem directory (prerender CLI: the
// source tree's web/public/assets/works).
func NewDir(dir string, log *slog.Logger) *Registry {
	return NewFS(os.DirFS(dir), log)
}

// NewFS reads the catalog from an fs.FS rooted AT the works directory
// (runtime: the embedded frontend dist subtree "assets/works").
func NewFS(fsys fs.FS, log *slog.Logger) *Registry {
	if log == nil {
		log = slog.Default()
	}
	return &Registry{fsys: fsys, log: log}
}

// List returns the catalog items; missing or empty catalog → nil (not an
// error — the gallery/home pages degrade to their empty state by contract).
func (r *Registry) List() []Item {
	data, err := fs.ReadFile(r.fsys, "index.json")
	if err != nil {
		if !r.missingLogged {
			r.missingLogged = true
			r.log.Warn("works 索引缺失（web/public/assets/works/index.json）——gallery/首页精选降级为空态", "err", err.Error())
		}
		return nil
	}
	var idx indexFile
	if err := json.Unmarshal(data, &idx); err != nil {
		// 坏数据大声失败（双层失败原则的第一层：日志；页面层拿到空态不炸渲染）。
		r.log.Warn("works 索引解析失败——gallery/首页精选降级为空态", "err", err.Error())
		return nil
	}
	out := make([]Item, 0, len(idx.Works))
	for _, w := range idx.Works {
		if strings.TrimSpace(w.Slug) == "" {
			continue // 无 slug 的条目无法成页，跳过而非炸整个列表
		}
		out = append(out, w)
	}
	return out
}

// Get returns one work by slug; found=false for a missing/invalid entry
// (caller → renderx.ErrPageNotFound → honest 404).
func (r *Registry) Get(slug string) (Work, bool) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\.") {
		return Work{}, false // slug 即目录名：拒绝路径片段
	}
	data, err := fs.ReadFile(r.fsys, slug+"/index.json")
	if err != nil {
		return Work{}, false
	}
	var w Work
	if err := json.Unmarshal(data, &w); err != nil {
		r.log.Warn("作品详情解析失败", "slug", slug, "err", err.Error())
		return Work{}, false
	}
	if w.Slug == "" {
		w.Slug = slug
	}
	if w.ProjectDocURL == "" {
		r.log.Warn("作品详情缺 projectDocUrl（remix CTA 不可用）", "slug", slug)
		return Work{}, false
	}
	return w, true
}

// DTO converts an Item/Work into the map shape the renderx Loader returns
// (props = loader return value, rendering.md §4.4). Marshalling through the
// json tags above keeps the Go→TS field contract in exactly one place.
func DTO(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}
	}
	return m
}

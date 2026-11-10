// registry.go 是统一模板域的注册表（model.go 的 Registry 契约实现，替代原
// sticker 文件版 TemplateRegistry，2026-11-10 架构重构）：Store 之上的模板
// 投影视图 + faces 解析缓存。faces/previewUrl 从 Theme.Manifest（template.json
// 形状）解析——json 字段名与槽位语义照抄 internal/sticker 的 template.json
// schema（faces:{left:{slots},right:{slots},floor:{slots}}，faces.*.slots int），
// HTTP DTO 输出形状与旧 GET /api/v1/templates 逐字段一致（id/name/previewUrl/
// faces；Manifest 是管线内消费字段，不出 HTTP 面——路由层投影拦截）。
//
// 线程安全：缓存 = RWMutex map，key = theme id，只缓存成功解析的正项（坏
// manifest 不缓存，每次重读零值兜底——上行修数后无需重启即生效）。
package theme

import (
	"context"
	"encoding/json"
	"sync"
)

// manifestView 是 registry 从 Manifest（template.json 形状）里关心的投影字段
// （json 字段名与 sticker 的 template.json schema 逐字一致：previewUrl /
// faces.<face>.slots；faces 键集合不设白名单——旧注册器校验三面齐全的闸门
// 在种子导入期，registry 只做忠实投影）。
type manifestView struct {
	PreviewURL string `json:"previewUrl"`
	Faces      map[string]struct {
		Slots int `json:"slots"`
	} `json:"faces"`
}

// Registry 是 DB 背书的模板注册表（model.go 契约：私有字段 = Store + faces
// 解析缓存）。store 为 nil 安全（契约测试可挂空壳）：Get/List/ProjectDocRaw
// 全部降级为 miss/空列表/false，绝不 panic。
type Registry struct {
	store Store

	mu    sync.RWMutex
	cache map[string]Template // key = theme id（解析后的投影，正项缓存）
}

// NewRegistry 构造。store 为nil安全（契约测试可挂空壳，路由校验面先行）。
func NewRegistry(s Store) *Registry {
	return &Registry{store: s, cache: map[string]Template{}}
}

// Get 任意行（含未发布——管线/装配内部用，不做可见性过滤）；未命中
// (Template{}, false)。存储错误与不存在同形 miss（签名无 error 位，与旧
// 文件注册器「坏文件跳过」的降级口径一致）。
func (r *Registry) Get(id string) (Template, bool) {
	if r == nil || r.store == nil {
		return Template{}, false
	}
	r.mu.RLock()
	t, ok := r.cache[id]
	r.mu.RUnlock()
	if ok {
		return t, true
	}
	th, err := r.store.Get(context.Background(), id)
	if err != nil {
		return Template{}, false
	}
	t = buildTemplate(th)
	r.put(id, t)
	return t, true
}

// List 全局已发布列表（ListPublished 的投影，稳定顺序 created_at ASC——
// 定序是 store 契约，这里不重排）。存储故障降级为空列表（旧文件注册器
// 「目录缺失 = 空列表」同口径）。List 顺带为命中的 id 预热解析缓存。
func (r *Registry) List() []Template {
	if r == nil || r.store == nil {
		return []Template{}
	}
	rows, err := r.store.ListPublished(context.Background())
	if err != nil {
		return []Template{}
	}
	out := make([]Template, 0, len(rows))
	for _, th := range rows {
		out = append(out, r.project(th))
	}
	return out
}

// ProjectDocRaw 取编辑器文档原文；不可见（非全局已发布 = Store.GetPublic
// 语义）→ ok=false。行可见但 project_doc 为空（坏种子）也按不可见处理——
// 编辑器拿到空文档无法工作，404 优于 200 空体。
func (r *Registry) ProjectDocRaw(id string) (json.RawMessage, bool) {
	if r == nil || r.store == nil {
		return nil, false
	}
	th, err := r.store.GetPublic(context.Background(), id)
	if err != nil || len(th.ProjectDoc) == 0 {
		return nil, false
	}
	return th.ProjectDoc, true
}

// project 返回行的投影视图：命中缓存复用，未命中解析并入缓存（并发双解析
// 无害，后写覆盖同值）。
func (r *Registry) project(th Theme) Template {
	r.mu.RLock()
	t, ok := r.cache[th.ID]
	r.mu.RUnlock()
	if ok {
		return t
	}
	t = buildTemplate(th)
	r.put(th.ID, t)
	return t
}

func (r *Registry) put(id string, t Template) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = map[string]Template{}
	}
	r.cache[id] = t
}

// buildTemplate 把一行 Theme 解析成投影视图。坏 manifest（非法 JSON/缺
// faces/previewUrl）零值兜底：faces 恒非 nil（JSON 输出 {} 而非 null）。
// 不在这里拒绝上架——可见性/质量闸门在种子导入期，registry 只做投影。
func buildTemplate(th Theme) Template {
	var mv manifestView
	_ = json.Unmarshal(th.Manifest, &mv)
	faces := make(map[string]TemplateFace, len(mv.Faces))
	for name, f := range mv.Faces {
		faces[name] = TemplateFace{Slots: f.Slots}
	}
	return Template{
		ID:         th.ID,
		Name:       th.Name,
		PreviewURL: mv.PreviewURL,
		Faces:      faces,
		Manifest:   th.Manifest,
	}
}

package main

// dirTemplateSource 多根查找用例（Phase 3 导出链，docs/adr-themes-db-2026-11-10.md）：
// 快照根优先、assets 根回退、缺目录合法、ProjectDocRaw 按命中根取、图纸参考图
// 跨根兜底（快照只导 JSON，blob 仍以 assets 为盘上真源）。

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testProjectDoc 是 AdaptProjectDocBase 认可的 Build 输入形状（顶层 background
// + 七点；适配器原样透传），最小化到两点即可过形状门。
const testProjectDoc = `{"background":"#fff","points":{"a":{"x":0,"y":0},"b":{"x":1,"y":1}}}`

// validTemplateJSON 是过 ValidateTemplate 结构门的最小 template.json（三面齐全、
// 非 draft、projectDocBase 非空；无 sheets = 无参考图盘查）。
func validTemplateJSON(id, name string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"projectDocBase":"/project.template.json",`+
		`"faces":{"left":{"slots":54},"right":{"slots":54},"floor":{"slots":54}}}`, id, name)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// seedThemeDir 在 root 下落一个完整主题目录（template.json + project.template.json）。
func seedThemeDir(t *testing.T, root, id, name, doc string) {
	t.Helper()
	mustWrite(t, filepath.Join(root, id, "template.json"), validTemplateJSON(id, name))
	mustWrite(t, filepath.Join(root, id, "project.template.json"), doc)
}

func TestDirTemplateSourceRootPriority(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "theme-export")
	assets := filepath.Join(t.TempDir(), "templates")
	// 同 id 双根：快照名/文档与 assets 不同，以命中内容辨源。
	seedThemeDir(t, snap, "tpl_a", "snap-name", `{"background":"#snap","points":{"a":{"x":0,"y":0}}}`)
	seedThemeDir(t, assets, "tpl_a", "assets-name", `{"background":"#assets","points":{"a":{"x":0,"y":0}}}`)
	seedThemeDir(t, assets, "tpl_b", "assets-only", testProjectDoc)

	s := newDirTemplateSource([]string{snap, assets}, nil)

	a, ok := s.Get("tpl_a")
	require.True(t, ok)
	assert.Equal(t, "snap-name", a.Name, "快照根必须先命中（快照优先、assets 回退）")

	b, ok := s.Get("tpl_b")
	require.True(t, ok, "仅 assets 根有的 id 仍可回退命中")
	assert.Equal(t, "assets-only", b.Name)

	assert.Len(t, s.List(), 2)
}

func TestDirTemplateSourceMissingRootsAreLegal(t *testing.T) {
	assets := filepath.Join(t.TempDir(), "templates")
	seedThemeDir(t, assets, "tpl_a", "n", testProjectDoc)

	// 快照目录不存在 = 合法（未跑 themeexport 的构建），该根静默跳过。
	s := newDirTemplateSource([]string{filepath.Join(t.TempDir(), "missing"), assets}, nil)
	_, ok := s.Get("tpl_a")
	assert.True(t, ok)

	// 双根全缺 = 空货架（Get miss、List 空列表），不 panic 不告警。
	empty := newDirTemplateSource([]string{
		filepath.Join(t.TempDir(), "no-snap"),
		filepath.Join(t.TempDir(), "no-assets"),
	}, nil)
	assert.Empty(t, empty.List())
	_, ok = empty.Get("tpl_a")
	assert.False(t, ok)
}

func TestDirTemplateSourceProjectDocHitRootFirst(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "theme-export")
	assets := filepath.Join(t.TempDir(), "templates")
	seedThemeDir(t, snap, "tpl_a", "snap", `{"background":"#snap","points":{"a":{"x":0,"y":0}}}`)
	seedThemeDir(t, assets, "tpl_a", "assets", testProjectDoc)
	seedThemeDir(t, assets, "tpl_b", "assets-only", testProjectDoc)

	s := newDirTemplateSource([]string{snap, assets}, nil)

	raw, ok := s.ProjectDocRaw("tpl_a")
	require.True(t, ok)
	assert.Contains(t, string(raw), `"#snap"`, "ProjectDocRaw 取命中根的文档，不被低优先根覆盖")

	raw, ok = s.ProjectDocRaw("tpl_b")
	require.True(t, ok, "命中根无文档时按序兜底其余根")
	assert.Contains(t, string(raw), `"background"`)

	_, ok = s.ProjectDocRaw("nope")
	assert.False(t, ok)
}

// templateWithSheet 是带一张图纸的 template.json（sheets 非空 = 触发参考图盘查）。
func templateWithSheet(id string, sheet string) string {
	return fmt.Sprintf(`{"id":%q,"name":"n","projectDocBase":"/project.template.json",`+
		`"faces":{"left":{"slots":54},"right":{"slots":54},"floor":{"slots":54}},"sheets":[%s]}`, id, sheet)
}

func TestDirTemplateSourceRefFallbackAcrossRoots(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "theme-export")
	assets := filepath.Join(t.TempDir(), "templates")
	// 生产形状：快照根模板只有 JSON，图纸参考图 blob 在 assets 根的同名模板目录
	// （refs/cabinet.png 相对模板目录写法，真源 assets/<id>/refs/）。解析候选按
	// 「每个根的同名目录在前、根目录兜底」构造，必须跨根找到，快照模板不能因
	// 快照根缺 blob 被整目录跳过（否则 room_shell_B 一类图纸化模板全丢页）。
	sheet := `{"id":"s1","class":"billboard","orientation":"center","count":1,` +
		`"items":["one"],"refs":["refs/ref.png"]}`
	mustWrite(t, filepath.Join(snap, "tpl_ref", "template.json"), templateWithSheet("tpl_ref", sheet))
	mustWrite(t, filepath.Join(assets, "tpl_ref", "template.json"),
		validTemplateJSON("tpl_ref", "assets-copy")) // 快照版遮蔽其内容
	mustWrite(t, filepath.Join(assets, "tpl_ref", "refs", "ref.png"), "png")

	s := newDirTemplateSource([]string{snap, assets}, nil)
	tpl, ok := s.Get("tpl_ref")
	require.True(t, ok, "参考图经跨根同名目录兜底，快照模板不应被跳过")
	assert.Equal(t, "tpl_ref", tpl.ID)

	// 反例：参考图任何根的同名目录/根目录都缺 → 校验拒绝整目录跳过。
	missingSheet := `{"id":"s1","class":"billboard","orientation":"center","count":1,` +
		`"items":["one"],"refs":["refs/missing.png"]}`
	mustWrite(t, filepath.Join(snap, "tpl_bad", "template.json"), templateWithSheet("tpl_bad", missingSheet))
	_, ok = s.Get("tpl_bad")
	assert.False(t, ok, "参考图全根缺文件 = 定义不完整，跳过并告警")
}

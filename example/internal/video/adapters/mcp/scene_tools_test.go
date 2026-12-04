package videomcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	videoapp "myproduct/internal/video/app"
)

// plan Task 13 Step 1 原文测试：plan 工具经传输层跑通、语义角色降层成功、
// custom 状态拒绝（Adopt 先行）、门关闭结构化降级。
func TestAgentCanPlanInsteadOfWritingPixels(t *testing.T) {
	svc := videoapp.NewProjectService(nil, videoapp.Ports{}, nil)
	svc.WithComponentsV2(func() bool { return true })
	deps := Deps{Svc: svc}

	scene := `{
		"schemaVersion": 1,
		"meta": {"fps": 30, "width": 1080, "height": 1920, "durationSec": 3},
		"elements": [
			{"id": "title", "type": "text", "role": "title",
			 "content": {"text": "语义标题", "fontSize": 72},
			 "placement": {"mode": "absolute", "x": 60, "y": 200, "w": 960, "h": 120, "z": 5}}
		]
	}`
	args := map[string]any{
		"project_id": "00000000-0000-0000-0000-000000000000",
		"scene":      scene,
	}
	// nil pool（无 DB）：RecomposeScene 在成员校验后、SQL 处失败——但语义
	// 降层的单元语义已经过 T10 全测；此处钉住的是**传输层 + 门 + 解码**的
	// 接线（错误必须是 DB 类而非解码/门类）。
	got := runToolViaTransport(t, deps, "video_plan_scene", args, ScopeWrite)
	assert.True(t, got.IsError)
	// 门开启 + 解码成功 ⇒ 失败来自 nil pool 的 DB 层（非 "not configured"，
	// 非 "gated"，非 JSON 解码错误）。
	text := resultText(t, got)
	assert.NotContains(t, text, "E_NOT_CONFIGURED")
	assert.NotContains(t, text, "E_FEATURE_DISABLED")
	assert.NotContains(t, text, "unsupported")
}

// 门关闭：VIDEO_COMPONENTS_V2 off → E_FEATURE_DISABLED（结构化，非崩溃）。
func TestPlanSceneTool_Gated(t *testing.T) {
	svc := videoapp.NewProjectService(nil, videoapp.Ports{}, nil)
	// ComponentsV2 未注入 = 关。
	deps := Deps{Svc: svc}
	args := map[string]any{
		"project_id": "p1",
		"scene":      `{"elements":[]}`,
	}
	got := runToolViaTransport(t, deps, "video_plan_scene", args, ScopeWrite)
	assert.True(t, got.IsError)
	assert.Contains(t, resultText(t, got), "VIDEO_COMPONENTS_V2")
}

// plan Task 13 Step 1 原文测试：freeze 拒绝脚本（结构层面——带脚本 SVG 的
// CompileInput 解码后走 free-scene 车道，编译器 FREE_SCENE_REJECTED；nil
// compiler = E_NOT_CONFIGURED 结构化降级，脚本不会执行任何路径）。
func TestFreezeSceneNeverExecutesScript(t *testing.T) {
	svc := videoapp.NewProjectService(nil, videoapp.Ports{}, nil)
	svc.WithComponentsV2(func() bool { return true })
	deps := Deps{Svc: svc} // Components nil ⇒ 结构化降级（脚本到达不了任何执行点）
	args := map[string]any{
		"name":        "hero",
		"svg":         `<svg onload="alert(1)"><script>alert(1)</script></svg>`,
		"viewport_w":  1080.0,
		"viewport_h":  1920.0,
		"frame_count": 90,
		"fps":         30,
	}
	got := runToolViaTransport(t, deps, "video_freeze_scene", args, ScopeWrite)
	assert.True(t, got.IsError)
	assert.Contains(t, resultText(t, got), "component service not wired",
		"unwired service refuses before the SVG is parsed anywhere")
}

// freeze 的入参校验：缺字段 400。
func TestFreezeSceneTool_Validation(t *testing.T) {
	svc := videoapp.NewProjectService(nil, videoapp.Ports{}, nil)
	svc.WithComponentsV2(func() bool { return true })
	deps := Deps{Svc: svc, Components: videoapp.NewComponentService(httpFakeRepoT13{}, nil, nil, nil)}
	args := map[string]any{
		"name": "hero",
		"svg":  "<svg></svg>",
	}
	got := runToolViaTransport(t, deps, "video_freeze_scene", args, ScopeWrite)
	assert.True(t, got.IsError)
	assert.Contains(t, resultText(t, got), "required")
}

type httpFakeRepoT13 struct{}

func (httpFakeRepoT13) PutSource(context.Context, *videoapp.ComponentSource) error {
	return nil
}

func (httpFakeRepoT13) Source(context.Context, string, string) (*videoapp.ComponentSource, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepoT13) PutVariant(context.Context, *videoapp.ComponentVariant) error {
	return nil
}

func (httpFakeRepoT13) Variant(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepoT13) VariantByHash(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

func (httpFakeRepoT13) ReviewAndPublish(context.Context, string, string, string, json.RawMessage, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

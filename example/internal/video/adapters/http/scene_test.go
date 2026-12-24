package videohttp

import (
	"testing"

	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 10 门禁序：功能门 503 先于一切（与 T6 的 nil-service→503 同构——
// 能力未接线不是成员判定的输入）；门开启后成员资格 403 才生效（在触达
// 任何 DB 状态之前拒绝）。
func TestSceneRoutes_Gate(t *testing.T) {
	gated := Deps{Svc: svc(false)}
	rec := run(gated.handleRecomposeScene, "POST", "/api/video/projects/p1/scene",
		`{"scene":{"elements":[]}}`, principal("ws", false), map[string]string{"id": "p1"})
	require.Equal(t, 503, rec.Code, "feature gate fires before membership")
	require.Contains(t, rec.Body.String(), "E_FEATURE_DISABLED")

	rec = run(gated.handleAdoptScene, "POST", "/api/video/projects/p1/scene/adopt",
		`{}`, principal("ws", false), map[string]string{"id": "p1"})
	require.Equal(t, 503, rec.Code)
	require.Contains(t, rec.Body.String(), "E_FEATURE_DISABLED")

	ungated := Deps{Svc: func() *videoapp.ProjectService {
		s := svc(false)
		s.WithComponentsV2(func() bool { return true })
		return s
	}()}
	rec = run(ungated.handleRecomposeScene, "POST", "/api/video/projects/p1/scene",
		`{"scene":{"elements":[]}}`, principal("other-ws", false), map[string]string{"id": "p1"})
	require.Equal(t, 403, rec.Code, "membership 403 fires once the gate is on")
	rec = run(ungated.handleAdoptScene, "POST", "/api/video/projects/p1/scene/adopt",
		`{}`, principal("other-ws", false), map[string]string{"id": "p1"})
	require.Equal(t, 403, rec.Code)
}

// 规范解码：缺 scene 字段是 400 校验错误（成员+门都通过的前提下不会走到
// DB——svc 的 pool 为 nil，任何 DB 访问都会 panic，这条断言同时证明解码
// 先于任何持久层触达）。
func TestSceneRoutes_MissingScene(t *testing.T) {
	d := Deps{Svc: func() *videoapp.ProjectService {
		s := svc(true)
		s.WithComponentsV2(func() bool { return true })
		return s
	}()}
	rec := run(d.handleRecomposeScene, "POST", "/api/video/projects/p1/scene",
		`{"expected_version":1}`, principal("ws", true), map[string]string{"id": "p1"})
	require.Equal(t, 400, rec.Code)
}

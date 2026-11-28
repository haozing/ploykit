//go:build capx

package l1

// 探针：宿主不变量缺口 G1 的运行证据（stage 0 已修复，期望已翻转为 REJECTED）。
//
// 修复前 ir.go validateElement 对 type=node 提前 return validateNodeRef(...)，
// 之后的元素级校验（transformOrigin / mixBlendMode / opacity / clip …）不再执行：
// 同一个非法值在 shape 被拒、在 node 放行。
//
// 修复后 node 先跑 validateNodeRef（节点专属：窗口/锚点/原生视口/FPS/哈希/绑定），
// 再继续执行公共元素校验。断言：同一非法值在 node 与 shape 上都必须 REJECTED，
// 且错误字段一致。若缺口回归，本测试立即失败。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func TestProbe_NodeElementSkipsStyleValidation(t *testing.T) {
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := auditLoadChar(t, store, loader, 0)

	type mutation struct {
		label string
		field string
		apply func(*videoapp.Element)
	}
	mutations := []mutation{
		{"transformOrigin garbage", "transformOrigin", func(el *videoapp.Element) { el.TransformOrigin = "not a percentage!!" }},
		{"mixBlendMode unknown", "mixBlendMode", func(el *videoapp.Element) { el.MixBlendMode = "screen-and-more" }},
		{"opacity 7 (out of range)", "opacity", func(el *videoapp.Element) { el.Opacity = 7 }},
	}

	for _, item := range mutations {
		nodeIR := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: 3},
			Script:        "probe node style",
			Elements:      []videoapp.Element{{ID: "target", Type: videoapp.ElementNode, X: 100, Y: 100, W: 240, H: 220, Node: ref}},
		}
		item.apply(&nodeIR.Elements[0])
		nodeErr := videoapp.Validate(nodeIR)

		shapeIR := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: 3},
			Script:        "probe shape style",
			Elements:      []videoapp.Element{{ID: "target", Type: videoapp.ElementShape, X: 100, Y: 100, W: 240, H: 220}},
		}
		item.apply(&shapeIR.Elements[0])
		shapeErr := videoapp.Validate(shapeIR)

		verdict := func(err error) string {
			if err != nil {
				return "REJECTED"
			}
			return "ACCEPTED"
		}
		t.Logf("%-28s node: %-8s shape: %-8s", item.label, verdict(nodeErr), verdict(shapeErr))
		if shapeErr != nil {
			t.Logf("    shape reason: %v", shapeErr)
		}
		if nodeErr != nil {
			t.Logf("    node reason: %v", nodeErr)
		}

		// 期望行为（stage 0 修复后翻转）：node 与 shape 对同一非法值都必须拒绝。
		require.Error(t, shapeErr, "%s: shape must reject", item.label)
		require.Error(t, nodeErr, "%s: node must reject the same invalid value", item.label)
		assert.Contains(t, nodeErr.Error(), item.field, "%s: node error names the offending field", item.label)
	}
}

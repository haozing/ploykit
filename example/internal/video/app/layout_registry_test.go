package videoapp

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// plan Task 11 Step 1 原文测试：新增元素/版式 = 注册，不改任何核心 switch。
func TestLayoutAndElementRegistrationAvoidCoreSwitchChanges(t *testing.T) {
	elements := NewElementRegistry()
	layouts := NewLayoutRegistry()
	require.NoError(t, elements.Register(TwoLineBadgeDefinition{}))
	require.NoError(t, layouts.Register(TwoColumnLayoutDefinition{}))
	elements.Seal()
	layouts.Seal()

	spec := validSceneSpecWithBadge("two-line-badge", "two-column")
	spec.Meta.Width, spec.Meta.Height = 1080, 1920
	ir, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)
	require.Len(t, ir.Elements, 2, "the badge lowers into two native lines")
	require.Equal(t, "title", ir.Elements[0].Role)
	require.Equal(t, "主行", ir.Elements[0].Text)
	require.Equal(t, "副行", ir.Elements[1].Text)
	// 两列布局把第二根线放到右半区（奇偶交替），badge 的第一行在左半区。
	require.Equal(t, 1080/4.0-480/2.0, ir.Elements[0].X)
}

// 注册表治理：seal 后注册拒绝；重复 ref 拒绝；未注册 kind/布局 fail-closed。
func TestRegistryGovernance(t *testing.T) {
	elements := NewElementRegistry()
	layouts := NewLayoutRegistry()
	require.NoError(t, elements.Register(TwoLineBadgeDefinition{}))
	elements.Seal()
	require.Error(t, elements.Register(TwoLineBadgeDefinition{}), "seal blocks re-registration")
	require.NoError(t, layouts.Register(TwoColumnLayoutDefinition{}), "unsealed registry accepts")
	layouts.Seal()
	require.Error(t, layouts.Register(TwoColumnLayoutDefinition{}), "sealed registry rejects")

	spec := validSceneSpecWithBadge("mystery-kind", "")
	_, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not registered")

	spec2 := validSceneSpec()
	spec2.Elements[0].Placement.Mode = "mystery-layout"
	_, err = LowerScene(context.Background(), spec2, elements, layouts, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not registered")
}

// LowerScene 顺序钉死：layout 先重排几何，style 再填未设字段（token 不覆盖
// 布局结果），最后 IR Validate 兜底（非法动画 easing 走到末段才拒绝）。
func TestLowerSceneOrder(t *testing.T) {
	elements := NewElementRegistry()
	layouts := NewLayoutRegistry()
	require.NoError(t, layouts.Register(TwoColumnLayoutDefinition{}))
	layouts.Seal()

	elements.Register(TwoLineBadgeDefinition{})
	spec := validSceneSpecWithBadge("two-line-badge", "two-column")
	spec.Meta.Width, spec.Meta.Height = 1080, 1920
	style := midnightStyle()
	spec.Style = &style

	ir, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)
	// Layout 已重排几何（列位计算），badge Lower 的显式颜色压过 token ——
	// 显式胜继承的语义在复合元素降低路径同样成立。
	require.Equal(t, 1080/4.0-480/2.0, ir.Elements[0].X, "layout stage must have run")
	require.Equal(t, "#FFFFFF", ir.Elements[0].Color, "explicit lowered color wins over tokens")

	// 末段校验：layout 改不了一条非法动画——validate 兜底拒绝。
	bad := validSceneSpecWithBadge("two-line-badge", "")
	bad.Elements[0].Motion = []ElementAnimation{{ID: "bad", Type: "fadeIn", DurationFrames: 5, Easing: "spring(3)"}}
	_, err = LowerScene(context.Background(), bad, elements, layouts, nil, "ws", nil)
	require.Error(t, err, "IR Validate is the last gate")
}


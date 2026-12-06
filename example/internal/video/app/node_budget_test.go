package videoapp

import (
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// plan Task 16 Step 1 原文测试：33 个节点必须拒（DefaultNodeBudgets
// MaxInstances=32）。
func TestProjectorRejectsAggregateNodeBudget(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	base := ir.Elements[0]
	ir.Elements = nil
	for i := 0; i < 33; i++ {
		el := base // 复制同一 NodeRef（fixture 复用）
		el.ID = "node-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		ir.Elements = append(ir.Elements, el)
	}
	err := CheckNodeBudget(ir, DefaultNodeBudgets)
	if err == nil {
		t.Fatal("33 nodes must fail")
	}
	if !strings.Contains(err.Error(), "instances") {
		t.Fatalf("error must name the budget axis: %v", err)
	}
	// 32 恰好过线。
	ir.Elements = ir.Elements[:32]
	if err := CheckNodeBudget(ir, DefaultNodeBudgets); err != nil {
		t.Fatalf("32 nodes must pass: %v", err)
	}
}

// R-10：时长不是元素数。旧实现按 "10 + FrameCount/10" 给每个 node 记元素，
// 12 个 4500 帧的循环被当成 5520 个元素拒掉；写入期的元素轴现在只数 IR
// 自己搭出来的 DOM，包内部的场景交给投影器（它手里才有已校验的 bundle）。
func TestNodeBudget_DurationIsNotChargedAsElements(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	base := ir.Elements[0]
	ir.Elements = nil
	for i := 0; i < 12; i++ {
		el := base
		el.ID = "heavy-" + string(rune('a'+i))
		el.Node.FrameCount = 4500
		ir.Elements = append(ir.Elements, el)
	}
	require.NoError(t, CheckNodeBudget(ir, DefaultNodeBudgets),
		"12 long loops are 12 mount points, not 5520 elements")
}

// 写入期的计数对 IR 能决定的部分是精确的：文档骨架 + 每个元素自己的
// DOM + 效果宿主；差一个就拒。
func TestNodeBudget_WriteTimeCountIsExactForTheIR(t *testing.T) {
	ir := validIR()
	ir.Elements = []Element{
		// 1 + 3 word spans + 1 clip wrapper
		{ID: "t", Type: ElementText, Text: "one two three", TextReveal: &TextReveal{Style: "rise"}, Clip: &Clip{W: 10, H: 10}},
		// 1
		{ID: "s", Type: ElementShape},
	}
	ir.Effects = []Effect{{ID: "fx", Type: "counter", AtFrame: intp(0)}} // 1 host div
	exact := documentChromeDOM + 5 + 1 + 1
	b := DefaultNodeBudgets
	b.MaxElements = exact
	require.NoError(t, CheckNodeBudget(ir, b))
	b.MaxElements = exact - 1
	err := CheckNodeBudget(ir, b)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, "E_VIDEO_NODE_BUDGET_EXCEEDED", we.Code)
	assert.Contains(t, we.Message, "elements")
}

// 零节点 IR 全过（预算只管节点图）。
func TestNodeBudgetNonNodeIRPasses(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Elements = []Element{
		{ID: "t", Type: "text", Text: "预算外", X: 0, Y: 0, W: 100, H: 50, Z: 1},
		{ID: "s", Type: "shape", X: 0, Y: 0, W: 100, H: 50, Z: 1},
	}
	if err := CheckNodeBudget(ir, DefaultNodeBudgets); err != nil {
		t.Fatalf("non-node IR must pass: %v", err)
	}
}

package videoapp

import (
	"strings"
	"testing"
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

// 元素预算：重 bundle（大 FrameCount）累计超 5000 拒。
func TestNodeBudgetElementsAxis(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	base := ir.Elements[0]
	ir.Elements = nil
	// 每节点计 10 + FrameCount/10 → 4500/10+10 = 460/节点；12 个 = 5520 > 5000。
	for i := 0; i < 12; i++ {
		el := base
		el.ID = "heavy-" + string(rune('a'+i))
		el.Node.FrameCount = 4500
		ir.Elements = append(ir.Elements, el)
	}
	err := CheckNodeBudget(ir, DefaultNodeBudgets)
	if err == nil {
		t.Fatal("5520 declared elements must fail")
	}
	if !strings.Contains(err.Error(), "elements") {
		t.Fatalf("error must name the elements axis: %v", err)
	}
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

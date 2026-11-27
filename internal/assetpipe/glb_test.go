package assetpipe

import (
	"os"
	"testing"
)

// realGLBPath 是混元真实生成的模型（fossil_shelf，31MB，1498530 索引 / 284418 顶点）。
const realGLBPath = "../../tmp/pipeline-v2/runs/d-real/d/fossil_shelf.glb"

// 解析真实 GLB：三角形数、包围盒、贴图字节都要符合混元导出的实测值。
func TestParseGLBReal(t *testing.T) {
	data, err := os.ReadFile(realGLBPath)
	if err != nil {
		t.Skipf("真实 GLB 不可读，跳过: %v", err)
	}
	m, err := ParseGLB(data)
	if err != nil {
		t.Fatal(err)
	}
	// 实测：indices count=1498530 → 499510 三角形；顶点 284418。
	wantTris := 1498530 / 3 // 499510
	if len(m.Tris) != wantTris {
		t.Errorf("三角形数 = %d, want %d", len(m.Tris), wantTris)
	}
	if !m.started {
		t.Fatal("包围盒未初始化")
	}
	// 包围盒应合理：不为空、单轴跨度有限（房间道具尺度，归一前由混元决定）。
	for a := 0; a < 3; a++ {
		if m.Max[a] <= m.Min[a] {
			t.Errorf("包围盒轴 %d 退化: min=%v max=%v", a, m.Min[a], m.Max[a])
		}
		span := m.Max[a] - m.Min[a]
		if span > 1000 {
			t.Errorf("包围盒轴 %d 跨度异常大 %v（单位可能是米级道具，不应上千）", a, span)
		}
	}
	// 节点绕 X 旋转 90°：混元导出模型竖直轴应是 Y（应用变换后）。
	spanY := m.Max[1] - m.Min[1]
	spanX := m.Max[0] - m.Min[0]
	spanZ := m.Max[2] - m.Min[2]
	t.Logf("包围盒: X=%.3f Y=%.3f Z=%.3f", spanX, spanY, spanZ)
	// 贴图应有 ~20MB 的 PNG 字节。
	if len(m.Tex) == 0 {
		t.Fatal("贴图字节为空")
	}
	if len(m.Tex) < 1024*1024 {
		t.Errorf("贴图字节异常小: %d", len(m.Tex))
	}
}

// 节点旋转必须被应用（不应用模型是躺的）。注意：混元烘焙进顶点的竖直朝向
// **逐批漂移**——老批次 fossil 应用四元数后是 Z-up（跨度最长轴），现行批次
// （candy 12 件 2026-11-26）是 Y-up。 UpAxis() 的最长轴启发式对宽扁物体
// （展柜/托盘/多罐一排）必选错轴（把横轴当竖轴），不能当竖直轴用；渲染前
// 的竖直轴处理见 render.go E1Options.UpAxis（缺省不旋转）。
func TestParseGLBAppliesNodeRotation(t *testing.T) {
	data, err := os.ReadFile(realGLBPath)
	if err != nil {
		t.Skipf("真实 GLB 不可读，跳过: %v", err)
	}
	m, err := ParseGLB(data)
	if err != nil {
		t.Fatal(err)
	}
	spanX := m.Max[0] - m.Min[0]
	spanY := m.Max[1] - m.Min[1]
	spanZ := m.Max[2] - m.Min[2]
	if m.UpAxis() != 2 {
		t.Errorf("竖直轴应为 Z（混元实测）: X=%.3f Y=%.3f Z=%.3f", spanX, spanY, spanZ)
	}
	// NormalizeUp 后 Y 应成为最长轴。
	if m.NormalizeUpAxis(m.UpAxis()) != true {
		t.Error("Z-up 模型应发生旋转")
	}
	if up := m.UpAxis(); up != 1 {
		t.Errorf("NormalizeUp 后竖直轴应 = Y, got %d", up)
	}
}

// 非 GLB 字节应报错。
func TestParseGLBBadMagic(t *testing.T) {
	if _, err := ParseGLB([]byte("not a glb file at all")); err == nil {
		t.Error("坏 magic 应报错")
	}
}

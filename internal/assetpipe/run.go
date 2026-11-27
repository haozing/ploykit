package assetpipe

import (
	"fmt"
	"os"
	"path/filepath"
)

// Step 是流程步骤标识，用作产物文件名前缀，保证不同步骤的产物不互相覆盖。
type Step string

// 流程步骤（与规划文档 §3 的编号一一对应；不含需要人工/外部系统的 B0 盘点）。
const (
	StepA1 Step = "a1" // 白模截图
	StepA2 Step = "a2" // 风格底图
	StepA3 Step = "a3" // 满摆场景
	StepB0 Step = "b0" // agent/人工盘点（产物 scene-manifest.json）
	StepB1 Step = "b1" // 场景 → 白底宫格
	StepC  Step = "c"  // 切件
	StepD  Step = "d"  // 图生 3D
	StepE1 Step = "e1" // 统一机位渲染
	StepE2 Step = "e2" // 拼图
	StepF1 Step = "f1" // 宫格风格化
	StepF2 Step = "f2" // 带蒙版切件
	StepG  Step = "g"  // 装配主题包（成品件 + template/project 文档）
)

// Run 是一次流程运行的工作目录：一个主题一个目录，所有步骤的产物与断点
// 清单都落在这里（规划文档「每次测试一个 run，互不覆盖」）。
type Run struct {
	// Dir 是 run 根目录（绝对路径或相对仓库根）。
	Dir string
}

// NewRun 返回指向 dir 的 Run；目录由各步骤按需创建。
func NewRun(dir string) *Run { return &Run{Dir: dir} }

// Path 返回 run 目录下的文件路径。
func (r *Run) Path(elem ...string) string {
	return filepath.Join(append([]string{r.Dir}, elem...)...)
}

// StepDir 返回某步骤的子目录并创建它。
func (r *Run) StepDir(step Step) (string, error) {
	d := r.Path(string(step))
	if err := os.MkdirAll(d, 0o755); err != nil {
		return "", fmt.Errorf("assetpipe: 创建步骤目录失败: %w", err)
	}
	return d, nil
}

// TasksManifest 返回 hiapi 断点续跑清单路径（提交即落 taskId，重启不重复
// 计费——复用线上 hiapi 客户端的既有能力）。
func (r *Run) TasksManifest() string { return r.Path("hiapi_tasks.json") }

// sceneprobe 是"白膜场景角度 Oracle"探针：
// 以空屋壳为 i2i 底图，prompt 只给"什么位置放什么"，不写任何角度词，
// 观察模型在房间透视上下文里对每类物品的自然画法（docs/09 参考链路线对比）。
// 判定清单：左墙柜=正面+右侧面+顶面？画框平行左墙？右墙镜像？地面小件=
// 通用 3/4？地毯=正俯视菱形？物品互相分离？白膜是否真白？
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"myproduct/internal/pipeline"
	"myproduct/internal/providers/hiapi"
)

func main() {
	outDir := `D:/code/tool-site/probe-out/scene1`
	refPath := `D:/code/layerscape/tmp/room_shell_i2i/room_shell_i2i_v1.png`
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}
	client, err := hiapi.NewFromEnv(filepath.Join(outDir, "hiapi_tasks.json"))
	if err != nil {
		panic(err)
	}
	svc := pipeline.NewSheetService(client)
	svc.WorkDir = outDir
	svc.Aspect = "4:3" // 壳图 1152×864

	// 刻意不写任何角度/透视词汇——房间底图自带投影，观察模型自由发挥。
	prompt := "Furnish the room shown in the reference image. Keep the room itself " +
		"exactly as it is: same wooden walls, same wooden floor, same camera view. " +
		"Add furnishings: on the left wall, one wooden cabinet standing against the wall " +
		"and one rectangular picture frame hanging on the wall above it; on the right " +
		"wall, one wooden writing desk with drawers standing against the wall and one " +
		"round wall clock hanging on it; on the floor, one potted plant, one woven " +
		"basket and one teddy bear standing freely, plus one rectangular rug with a " +
		"border lying flat on the floorboards. " +
		"Draw every piece of furniture and every decoration as a plain white clay model: " +
		"untextured, soft off-white and warm gray materials only, clean thin outlines, " +
		"gentle shading. " +
		"Keep generous clear space between all furnishings so each one stays fully " +
		"visible and easy to tell apart. The rug lies flat following the floorboards."

	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	start := time.Now()
	sheetPath, err := svc.GenerateSheet(ctx, prompt, []string{refPath}, "probe-scene-clay-v2")
	if err != nil {
		fmt.Println("GENERATE_ERR:", err)
		os.Exit(1)
	}
	fmt.Println("scene:", sheetPath, "elapsed:", time.Since(start))
	fmt.Println("PROBE_DONE")
}

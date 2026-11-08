// sheetprobe 是一次性真通道探针（docs/09 参考链 A/B 前哨）：
// 1 参考图（gen_af_0 五斗柜）+ 1 张 3×2 六件宫格 → GenerateSheet → CutSheet。
// 产物落 probe-out/sheet1/，供人眼评估：件数准确率 / 趋同度 / 角度一致性 / 粘连。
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
	outDir := `D:/code/tool-site/probe-out/sheet-walldecor`
	refAngle := `D:/code/tool-site/probe-out/scene1/refs_final/frame_wall_left.png` // 白膜角度基准
	refStyle := `D:/code/layerscape/apps/editor/public/sprites/gen/gen_ad_0.png`   // 验收彩图（风格+角度双锁）
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}
	client, err := hiapi.NewFromEnv(filepath.Join(outDir, "hiapi_tasks.json"))
	if err != nil {
		panic(err)
	}
	svc := pipeline.NewSheetService(client)
	svc.WorkDir = outDir

	items := []string{
		"rectangular landscape painting in wooden frame",
		"round wall clock with roman numerals",
		"arched wall mirror",
		"woven wall tapestry with pattern",
		"small wall shelf holding a tiny plant",
		"round leafy wreath",
	}
	prompt, err := pipeline.BuildSheetPrompt(items, 3, 2)
	if err != nil {
		panic(err)
	}
	// 双参考锚定（正面措辞）：第一张（白膜）定义等轴测透视角度，第二张定义
	// 画风与挂画形态；每件都按"挂在左墙上的预斜视角"绘制。
	prompt += " The first reference image defines the perspective angle of objects " +
		"hanging on the left wall; the second reference image defines the drawing " +
		"style. Draw every object as if hanging flat on the left wall."

	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	start := time.Now()
	sheetPath, err := svc.GenerateSheet(ctx, prompt, []string{refAngle, refStyle}, "probe-sheet-walldecor-v1")
	if err != nil {
		fmt.Println("GENERATE_ERR:", err)
		os.Exit(1)
	}
	fmt.Println("sheet:", sheetPath, "elapsed:", time.Since(start))

	cuts, cutErr := svc.CutSheet(sheetPath, 6)
	if cutErr != nil {
		fmt.Printf("CUT_MISMATCH: %v (salvage=%d 件)\n", cutErr, len(cuts))
	}
	for i, c := range cuts {
		dst := filepath.Join(outDir, fmt.Sprintf("sticker-%d.png", i+1))
		if werr := os.WriteFile(dst, c.PNG, 0o644); werr != nil {
			panic(werr)
		}
		fmt.Printf("sticker-%d: %s (wpx=%d)\n", i+1, dst, c.Wpx)
	}
	fmt.Println("PROBE_DONE cuts=", len(cuts))
}

// llmprobe 是 I2 通道实测探针（一次性工具，非生产代码，不参与服务装配）。
// 三个子命令对应 I2 预算内的三次实测：
//
//	-probe text   DeepSeek 纯文本 JSON 探测（1 次调用，S1 规划通道验证）
//	-probe vision DeepSeek 视觉 JSON 探测（1 次调用，S5 识图通道验证）
//	-probe shell  hiapi i2i 白膜壳资产生成（1 次调用，room_shell_B 壳资产）
//
// 原始返回/运行记录落盘 -out 目录（默认 tmp/llm-probe），任何输出不含密钥。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"time"

	"myproduct/internal/providers/hiapi"
	"myproduct/internal/providers/llm"
)

// rawJSON 捕获 ChatJSON 解析前的原始 JSON 字节（记录"原始返回"用）。
type rawJSON struct{ raw []byte }

func (r *rawJSON) UnmarshalJSON(b []byte) error {
	if len(b) == 0 {
		return fmt.Errorf("空 JSON")
	}
	r.raw = b
	return nil
}

func main() {
	probe := flag.String("probe", "text", "text|vision|shell")
	outDir := flag.String("out", `D:/code/tool-site/tmp/llm-probe`, "产物输出目录")
	roll := flag.Int("roll", 1, "shell 子命令：roll 序号（重 roll 用 2，换 manifest 键）")
	rawName := flag.String("raw", "vision-probe-raw.json", "vision 子命令：原始返回落盘文件名")
	flag.Parse()
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		panic(err)
	}
	var err error
	switch *probe {
	case "text":
		err = probeText(*outDir)
	case "vision":
		err = probeVision(*outDir, *rawName)
	case "shell":
		err = probeShell(*outDir, *roll)
	default:
		err = fmt.Errorf("未知 probe %q", *probe)
	}
	if err != nil {
		fmt.Println("PROBE_ERR:", err)
		os.Exit(1)
	}
	fmt.Println("PROBE_DONE")
}

// ---------- text：DeepSeek 纯文本探测（1 次调用） ----------

type planOut struct {
	Items []struct {
		DescEN  string `json:"desc_en"`
		LabelZH string `json:"label_zh"`
	} `json:"items"`
}

func probeText(outDir string) error {
	cl, err := llm.NewFromEnv()
	if err != nil {
		return err
	}
	var cap rawJSON
	start := time.Now()
	err = cl.ChatJSON(context.Background(), llm.ChatRequest{
		System: "你是 JSON 规划器，只输出 JSON",
		User:   "给一个 3 件海洋风物品清单，schema:{items:[{desc_en,label_zh}]}",
	}, &cap)
	elapsed := time.Since(start)
	if err != nil {
		return fmt.Errorf("文本探测失败: %w", err)
	}
	rawPath := filepath.Join(outDir, "text-probe-raw.json")
	if err := os.WriteFile(rawPath, cap.raw, 0o644); err != nil {
		return err
	}
	var plan planOut
	if err := json.Unmarshal(cap.raw, &plan); err != nil {
		return fmt.Errorf("schema 解析失败: %w", err)
	}
	fmt.Printf("text probe: elapsed=%s raw=%s items=%d\n", elapsed, rawPath, len(plan.Items))
	for i, it := range plan.Items {
		fmt.Printf("  [%d] label_zh=%q desc_en=%q\n", i, it.LabelZH, it.DescEN)
	}
	return nil
}

// ---------- vision：DeepSeek 视觉探测（1 次调用） ----------

type visionOut struct {
	Items []struct {
		Idx        int      `json:"idx"`
		LabelZH    string   `json:"label_zh"`
		DescEN     string   `json:"desc_en"`
		Confidence *float64 `json:"confidence"` // 指针：验证字段确实返回
	} `json:"items"`
}

func probeVision(outDir, rawName string) error {
	cl, err := llm.NewFromEnv()
	if err != nil {
		return err
	}
	png, err := os.ReadFile(`D:/code/tool-site/probe-out/scene1/scene-v2.png`)
	if err != nil {
		return fmt.Errorf("读宫格图失败: %w", err)
	}
	var cap rawJSON
	start := time.Now()
	err = cl.ChatJSON(context.Background(), llm.ChatRequest{
		System: "你是 JSON 识图器，只输出 JSON",
		User: "这是 3列×2行 宫格，按阅读序列出每件物品，" +
			"输出 {\"items\":[{\"idx\":1,\"label_zh\":\"…\",\"desc_en\":\"…\",\"confidence\":0.9}]}，" +
			"顶层必须是含 items 键的对象，不要输出裸数组。",
		Images: []llm.ImagePart{{PNG: png}},
	}, &cap)
	elapsed := time.Since(start)
	if err != nil {
		return fmt.Errorf("视觉探测失败: %w", err)
	}
	rawPath := filepath.Join(outDir, rawName)
	if err := os.WriteFile(rawPath, cap.raw, 0o644); err != nil {
		return err
	}
	var out visionOut
	if err := json.Unmarshal(cap.raw, &out); err != nil {
		return fmt.Errorf("schema 解析失败: %w", err)
	}
	confOK, confSum := 0, 0.0
	for _, it := range out.Items {
		if it.Confidence != nil {
			confOK++
			confSum += *it.Confidence
		}
	}
	fmt.Printf("vision probe: elapsed=%s raw=%s pngBytes=%d items=%d confPresent=%d\n",
		elapsed, rawPath, len(png), len(out.Items), confOK)
	if confOK > 0 {
		fmt.Printf("  confidence 均值=%.2f\n", confSum/float64(confOK))
	}
	for _, it := range out.Items {
		c := "<nil>"
		if it.Confidence != nil {
			c = fmt.Sprintf("%.2f", *it.Confidence)
		}
		fmt.Printf("  [idx=%d] label_zh=%q desc_en=%q conf=%s\n", it.Idx, it.LabelZH, it.DescEN, c)
	}
	return nil
}

// ---------- shell：hiapi i2i 白膜壳（恰好 1 次提交/roll） ----------

const shellPrompt = "Repaint this exact room as a plain white clay model: all wooden walls, " +
	"floorboards and trim replaced with untextured soft off-white and warm gray clay materials, " +
	"clean thin outlines, gentle shading, identical structure, camera view and dimensions, " +
	"no objects, no decorations."

func probeShell(outDir string, roll int) error {
	refPath := `D:/code/layerscape/tmp/room_shell_i2i/room_shell_i2i_v1.png`
	client, err := hiapi.NewFromEnv(filepath.Join(outDir, "hiapi_tasks.json"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Minute)
	defer cancel()

	key := fmt.Sprintf("room-shell-B-white-r%d", roll)
	start := time.Now()
	taskID, err := client.EnsureTask(ctx, key, hiapi.KindI2I, shellPrompt,
		[]string{refPath}, "4:3", "transparent", "")
	if err != nil {
		return fmt.Errorf("提交失败: %w", err)
	}
	fmt.Printf("shell roll%d: taskId=%s submitted elapsed=%s\n", roll, taskID, time.Since(start))

	task, err := client.Wait(ctx, taskID, hiapi.PollTimeout, hiapi.PollInterval)
	if err != nil {
		return fmt.Errorf("等待失败(%s): %w", taskID, err)
	}
	waitElapsed := time.Since(start)
	if task.OutputURL == "" {
		return fmt.Errorf("任务 %s 成功但缺结果 URL", taskID)
	}
	dst := filepath.Join(outDir, fmt.Sprintf("shell_white_r%d.png", roll))
	if err := client.Download(ctx, task.OutputURL, dst); err != nil {
		return fmt.Errorf("下载失败: %w", err)
	}

	w, h, stats, err := pngStats(dst)
	if err != nil {
		return err
	}
	fmt.Printf("shell roll%d: status=%s totalElapsed=%s file=%s dims=%dx%d\n",
		roll, task.Status, waitElapsed, dst, w, h)
	fmt.Printf("  stats: opaquePct=%.1f transparentPct=%.1f nearWhitePct=%.1f meanRGB=(%d,%d,%d)\n",
		stats.OpaquePct, stats.TransparentPct, stats.NearWhitePct, stats.MeanR, stats.MeanG, stats.MeanB)

	// 运行记录（不含任何密钥；URL 为服务端公开结果地址）。
	rec, _ := json.MarshalIndent(map[string]any{
		"roll": roll, "task_id": taskID, "elapsed": waitElapsed.String(),
		"dims": fmt.Sprintf("%dx%d", w, h), "file": dst,
		"stats": stats, "aspect": "4:3", "background": "transparent",
	}, "", "  ")
	return os.WriteFile(filepath.Join(outDir, fmt.Sprintf("shell-run-r%d.json", roll)), rec, 0o644)
}

type pngStat struct {
	OpaquePct           float64 `json:"opaque_pct"`
	TransparentPct      float64 `json:"transparent_pct"`
	NearWhitePct        float64 `json:"near_white_pct"`
	MeanR, MeanG, MeanB int     `json:"-"`
}

// pngStats 尺寸 + 白膜观感粗检：不透明占比、近白（RGB 全 ≥200）占比、不透明像素均值色。
func pngStats(path string) (int, int, pngStat, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, pngStat{}, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return 0, 0, pngStat{}, fmt.Errorf("解码 PNG 失败: %w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var n, opaque, nearWhite int64
	var sr, sg, sb int64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := img.At(x, y).RGBA()
			n++
			if a < 0x8000 {
				continue
			}
			opaque++
			r8, g8, b8 := int(r>>8), int(g>>8), int(bb>>8)
			sr += int64(r8)
			sg += int64(g8)
			sb += int64(b8)
			if r8 >= 200 && g8 >= 200 && b8 >= 200 {
				nearWhite++
			}
		}
	}
	st := pngStat{MeanR: -1}
	if opaque > 0 {
		st = pngStat{
			OpaquePct:      float64(opaque) / float64(n) * 100,
			TransparentPct: 100 - float64(opaque)/float64(n)*100,
			NearWhitePct:   float64(nearWhite) / float64(opaque) * 100,
			MeanR:          int(sr / int64(opaque)),
			MeanG:          int(sg / int64(opaque)),
			MeanB:          int(sb / int64(opaque)),
		}
	}
	return w, h, st, nil
}

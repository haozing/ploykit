package main

// assetpipe 是造景贴纸资产生产线 v2 的命令行入口（流程定义见
// internal/assetpipe 包注释与 docs/plan-sticker-asset-pipeline-2026-11-24.md）。
//
// 用法（从仓库根运行；-run 是本次运行目录，每主题一个。flag 写在步骤名之前或
// 之后都可以）：
//
//	go run ./cmd/assetpipe -run tmp/pipeline-v2/runs/candy -theme tmp/pipeline-v2/themes/candy_sweet_shop.json a3
//
// 步骤（顺序即依赖顺序）：
//
//	a1                 渲染参数化白模（纯算法）
//	a2                 白模 → 风格底图（1 次 i2i）
//	a3                 风格底图 + 主题描述 → 满摆场景（1 次 i2i；不给物品清单，摆什么由 AI 决定）
//	B0（手工/agent）     看 a3/scene.png 逐件认出有什么 → 写 b0/scene-manifest.json
//	                   （这步不在代码里：场景里有哪些件由看图认出来，没有预写清单）
//	b0-groups [-scene-w W]       读盘点清单 → 按动作汇总 + 件数核对 + 每张该提哪几件
//	b1 -n <k> -items <id,id,…>   从场景取出盘点清单里的指定件 → 白底宫格（1 次 i2i）
//	c   -sheet <png> [-expect N]  宫格 → 逐件透明 PNG
//	d   -seeds <dir> -ids <id,…> 逐件图生 3D（腾讯混元生3D；key 读环境变量 TC3D_API_KEY）
//	    [-face N] [-format GLB] [-gentype Normal]
//	    可选生成参数，零值 = 服务端默认。实测（2026-11-26）：默认 50 万面单件
//	    GLB ≈31–36MB；-face 可减面 [3000,1500000]；-format GLB 只下 GLB（省一个 zip）。
//	d-probe -seed <png> [-poll]    接入用：提交一件并打印 submit/query 的原始响应
//	                               （**消耗一次生成**；用来校正解析里「未实测」的字段）
//	e2  -items <dir>              N 件透明 PNG → 白底宫格 + 每件蒙版（e2/masks/）
//	f1  -sheet <png> -style <img> -n <k>   3D 拼图 → 风格化宫格（1 次 i2i）
//	f2  -styled <png> -masks <e2/masks>     风格化宫格 → 逐件透明 PNG + 三指标
//
// b0/scene-manifest.json 的格式见 internal/assetpipe.SceneItem：
//
//	{"theme":"candy_sweet_shop","items":[
//	  {"id":"gumball_machine","desc":"a red gumball machine","bbox":[x,y,w,h],
//	   "is_universal":false,"is_flat":false,"action":"extract"},
//	  {"id":"shop_sign","desc":"a hanging wooden shop sign","bbox":[x,y,w,h],
//	   "is_universal":false,"is_flat":true,"plane":"wall","action":"extract_flat"}]}
//
// action：reuse（通用库已有，不提取）/ variant（通用原型+变体，走 3D）/
// extract（新立体件，走 3D）/ extract_flat（平面件，不走 3D）/ ignore。
//
// AI 步骤（a2/a3/b1/f1）需要环境变量 HIAPI_API_KEY；d/d-probe 需要 TC3D_API_KEY；产物已存在则跳过（幂等，
// 断点续跑，重启不重复计费）。退出码：0 成功；2 参数错误；1 运行失败。

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"myproduct/internal/assetpipe"
)

func main() {
	err := run()
	if errors.Is(err, errHelp) {
		// 用户主动要帮助，不是犯错：打印用法，退出 0。
		fmt.Println(usageText())
		return
	}
	if err != nil {
		var usage *usageError
		if errors.As(err, &usage) {
			fmt.Fprintf(os.Stderr, "参数错误: %v\n\n%s\n", err, usageText())
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "失败:", err)
		os.Exit(1)
	}
}

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usageErrf(format string, a ...any) error {
	return &usageError{msg: fmt.Sprintf(format, a...)}
}

func usageText() string {
	return `用法: assetpipe -run <dir> [-theme <json>] <step> [参数]   （flag 写在步骤名前后均可）
步骤:
  a1                          渲染参数化白模
  a2                          白模 → 风格底图
  a3                          风格底图 + 清单 → 满摆场景
  b1 -n <k> -items <id,…>     场景 → 白底宫格（第 k 张）
  b0-groups [-scene-w W]      读 b0/scene-manifest.json → 按动作汇总 + 件数核对 + 每张该提哪几件
  c   -sheet <png> [-expect N] 宫格 → 逐件透明 PNG
  d   -seeds <dir> -ids <id,…> [-face N] [-format GLB] [-gentype Normal]  逐件图生 3D
  d-probe -seed <png> [-poll]    提交一件并打印原始响应（消耗一次生成）
  e2  -items <dir>            N 件透明 PNG → e2/sheet.png + e2/masks/
  f1  -sheet <png> -style <img> -n <k>   3D 拼图 → 风格化宫格
  f2  -styled <png> -masks <e2/masks>    风格化宫格 → 逐件透明 PNG + 三指标`
}

// errHelp 表示用户请求了帮助（-h / -help），不是错误。
var errHelp = errors.New("help requested")

func run() error {
	// 参数顺序随意：flag 写在步骤名之前或之后都可以。
	//
	// 做法是**一个** flagset 注册全部 flag，解析两遍：Go 的 flag 包遇到第一个
	// 非 flag 参数（步骤名）就停，所以第一遍吃掉步骤名之前的 flag；步骤名之后
	// 的参数再喂给同一个 flagset 解析一遍。两遍都认识所有 flag，顺序就无所谓了。
	fs := flag.NewFlagSet("assetpipe", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // 错误由这里统一报，不让 flag 包自己打印 Usage
	runDir := fs.String("run", "", "本次运行目录（必填）")
	themePath := fs.String("theme", "", "主题定义 JSON")
	n := fs.Int("n", 0, "宫格序号")
	items := fs.String("items", "", "物品：b1 用逗号分隔的 id；e2 用目录路径")
	sheet := fs.String("sheet", "", "宫格图路径")
	expect := fs.Int("expect", 0, "期望件数（c 步；0 = 不校验）")
	style := fs.String("style", "", "风格参考图路径")
	styled := fs.String("styled", "", "风格化宫格路径")
	masks := fs.String("masks", "", "蒙版目录路径")
	sceneW := fs.Int("scene-w", 0, "场景宽度像素（b0-groups 推尺寸档用；0 = 自动读场景图）")
	ids := fs.String("ids", "", "物品 id 列表（d 步用）")
	seeds := fs.String("seeds", "", "种子图目录（d 步用）")
	seed := fs.String("seed", "", "单张种子图（d-probe 用）")
	name := fs.String("name", "", "批次名（e2/f1/f2 同 run 多批用不同名区分）")
	poll := fs.Bool("poll", false, "d-probe 是否轮询到终态（会等生成完成）")
	interval := fs.Duration("interval", 8*time.Second, "d-probe 轮询间隔")
	timeout := fs.Duration("timeout", 10*time.Minute, "d-probe 轮询总时限")
	// d / d-probe 的可选生成参数（零值 = 不发，走服务端默认）。范围见 HunyuanConfig。
	face := fs.Int("face", 0, "面数 [3000, 1500000]（0 = 服务端默认 50 万）")
	upFlag := fs.String("up", "y", "E1 竖直轴覆盖 y/x/z（缺省 y=不旋转；宽扁件勿用 auto）")
	retry := fs.Int("retry", 0, "重试轮次（>0 给提示词加变体后缀强制新任务，产物另存 -rN）")
	pack := fs.String("pack", "", "g 步产品包 id（缺省 room_shell_<主题id>；= DB 种子 id = 目录名）")
	gstatus := fs.String("status", "draft", "g 步包发布态 draft/published（试点用 draft，晋升改 published）")
	format := fs.String("format", "", "输出格式 OBJ/GLB/STL/FBX/USDZ（空 = 默认 OBJ+GLB 两份）")
	gentype := fs.String("gentype", "", "生成类型 Normal/LowPoly/Geometry/Sketch（空 = Normal）")

	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return errHelp
		}
		return &usageError{msg: err.Error()}
	}
	if fs.NArg() < 1 {
		if *runDir == "" {
			return usageErrf("缺少步骤名（且 -run 必填）")
		}
		return usageErrf("缺少步骤名")
	}
	step := fs.Arg(0)
	// 第二遍：步骤名之后的参数。
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return errHelp
		}
		return &usageError{msg: fmt.Sprintf("步骤 %s: %v", step, err)}
	}
	if *runDir == "" {
		return usageErrf("-run 必填")
	}
	if fs.NArg() != 0 {
		return usageErrf("步骤 %s 有多余参数 %q（写错步骤名？可用步骤见 -h）", step, fs.Arg(0))
	}
	run := assetpipe.NewRun(*runDir)

	// Ctrl-C 时让通道请求及时退出。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// 单次生成最长等 10 分钟（通道轮询上限），给整步留 15 分钟。
	// 总时限按件数放宽：混元一件实测 3 分钟左右，但排队波动大（实测有件
	// 超过 15 分钟）。12 件给 2 小时；单件内部另有轮询超时兜底。
	ctx, cancel := context.WithTimeout(ctx, 120*time.Minute)
	defer cancel()

	switch step {
	case "a1":
		p, err := run.StepA1(assetpipe.DefaultShell())
		if err != nil {
			return err
		}
		fmt.Println("a1 →", p)
		return nil

	case "a2":
		th, err := loadTheme(*themePath)
		if err != nil {
			return err
		}
		white := run.PathFor(assetpipe.StepA1, "shell-white.png")
		if !assetpipe.Exists(white) {
			return usageErrf("a1 产物不存在: %s（先跑 a1）", white)
		}
		client, err := aiClient(run, step)
		if err != nil {
			return err
		}
		p, err := run.StepA2(ctx, client, th, white)
		if err != nil {
			return err
		}
		fmt.Println("a2 →", p)
		return nil

	case "a3":
		th, err := loadTheme(*themePath)
		if err != nil {
			return err
		}
		styledShell := run.PathFor(assetpipe.StepA2, "shell-styled.png")
		if !assetpipe.Exists(styledShell) {
			return usageErrf("a2 产物不存在: %s（先跑 a2）", styledShell)
		}
		client, err := aiClient(run, step)
		if err != nil {
			return err
		}
		p, err := run.StepA3(ctx, client, th, styledShell)
		if err != nil {
			return err
		}
		fmt.Println("a3 →", p)
		fmt.Println("下一步：B0 盘点（看图逐件判定 reuse/variant/extract/extract_flat），产出 scene-manifest.json")
		return nil

	case "b1":
		if *n <= 0 {
			return usageErrf("b1 需要 -n <宫格序号>")
		}
		if *items == "" {
			return usageErrf("b1 需要 -items <id,id,…>")
		}
		scene := run.PathFor(assetpipe.StepA3, "scene.png")
		if !assetpipe.Exists(scene) {
			return usageErrf("a3 产物不存在: %s（先跑 a3）", scene)
		}
		// 取哪几件来自 **B0 盘点清单**（看图认出来的），不是事先写的主题清单。
		man, err := assetpipe.LoadSceneManifest(run.PathFor(assetpipe.StepB0, "scene-manifest.json"))
		if err != nil {
			return fmt.Errorf("b1 需要盘点清单 b0/scene-manifest.json（先做 B0 盘点）: %w", err)
		}
		group, err := pickItems(man, *items)
		if err != nil {
			return err
		}
		client, err := aiClient(run, step)
		if err != nil {
			return err
		}
		p, err := run.StepB1(ctx, client, scene, *n, group)
		if err != nil {
			return err
		}
		fmt.Printf("b1 → %s（%d 件）\n", p, len(group))
		return nil

	case "b0-groups":
		// 读 B0 盘点清单（看图认出来的件），算出每张宫格该提哪几件。
		th, err := loadTheme(*themePath)
		if err != nil {
			return err
		}
		man, err := assetpipe.LoadSceneManifest(run.PathFor(assetpipe.StepB0, "scene-manifest.json"))
		if err != nil {
			return fmt.Errorf("b0-groups 需要盘点清单 b0/scene-manifest.json（先做 B0 盘点）: %w", err)
		}
		w := *sceneW
		if w <= 0 {
			if scene, err := assetpipe.LoadImage(run.PathFor(assetpipe.StepA3, "scene.png")); err == nil {
				w = scene.Rect.Dx()
			} else {
				return usageErrf("b0-groups 无法读场景宽度，请用 -scene-w 指定")
			}
		}

		// 按动作汇总：盘点出了一件之后各自怎么处理。
		nReuse, n3D, nFlat, nIgnore := 0, 0, 0, 0
		for _, it := range man.Items {
			switch {
			case it.Action == assetpipe.ActionReuse:
				nReuse++
			case it.Needs3D():
				n3D++
			case it.Action == assetpipe.ActionExtractFlat:
				nFlat++
			case it.Action == assetpipe.ActionIgnore:
				nIgnore++
			}
		}
		actual, diff := man.CountCheck(th.Count())
		fmt.Printf("主题 %s：场景里认出 %d 件", th.ID, actual)
		switch {
		case diff == 0:
			fmt.Println("（与期望件数吻合）")
		case diff > 0:
			fmt.Printf("（比期望 %d 件多 %d 件——场景偏满，或盘点有重复认）\n", th.Count(), diff)
		default:
			fmt.Printf("（比期望 %d 件少 %d 件——场景偏空，或盘点漏看了）\n", th.Count(), -diff)
		}
		fmt.Printf("  复用通用库 %d 件 · 新做 3D %d 件 · 平面直用 %d 件 · 忽略 %d 件\n", nReuse, n3D, nFlat, nIgnore)

		groups := man.ExtractGroups(w)
		fmt.Printf("进宫格 %d 件，分 %d 张：\n", countGrid(man), len(groups))
		for k, g := range groups {
			parts := make([]string, len(g))
			for i, it := range g {
				parts[i] = it.ID
			}
			// 行列布局与 B1 提示词用同一个函数，保证「计划」和「实际发给 AI 的」一致。
			cols, rows := assetpipe.GridFor(len(g))
			fmt.Printf("  第 %d 张（%d×%d，%d 件）: %s\n", k+1, cols, rows, len(g), strings.Join(parts, ", "))
		}
		return nil

	case "d-probe":
		// 接入用：提交一件，把 submit / query 的**原始响应**打出来。
		//
		// 官方 OpenAI 兼容文档没给 query 的响应示例（状态枚举、模型 URL 的字段名）。
		// 跑一次这个就知道真实形状，再去校正 internal/assetpipe/hunyuan.go 的
		// ParseSubmit / ParseQuery，把「未实测」的标记去掉。
		//
		// **会消耗一次生成**（按件计费）。只给 -seed 时只提交并打印，不下载。
		if *seed == "" {
			return usageErrf("d-probe 需要 -seed <png>")
		}
		// 先验证本地、免费的（种子图存在、能解码），再要 key——否则文件路径写错
		// 却报「需要 TC3D_API_KEY」，把人引向错误的方向。
		img, err := assetpipe.LoadImage(*seed)
		if err != nil {
			return err
		}
		gen, err := newHunyuan(*face, *format, *gentype)
		if err != nil {
			return err
		}
		b64, err := assetpipe.EncodeSeedJPEG(img)
		if err != nil {
			return err
		}
		jobID, raw, err := gen.SubmitRaw(ctx, b64)
		fmt.Printf("== submit ==\nJobId: %s\n响应原文: %s\n", jobID, raw)
		if err != nil {
			// 出错也要把原文打出来——探测工具最该显示的就是被拒绝时接口说了什么。
			fmt.Printf("解析为: %v\n", err)
			return err
		}
		fmt.Println()
		if *poll {
			deadline := time.Now().Add(*timeout)
			for {
				job, raw, err := gen.QueryRaw(ctx, jobID)
				// **先打印原文再处理错误**：出错时的响应正是需要看的东西，不能吞掉。
				if err != nil {
					fmt.Printf("== query ==\n响应原文: %s\n解析为: %v\n", raw, err)
					return err
				}
				fmt.Printf("== query ==\nStatus: %q  终态=%v  成功=%v  消耗额度: %d\n",
					job.Status, assetpipe.IsTerminal(job.Status), assetpipe.IsSuccess(job.Status), job.CreditsConsumed)
				for _, f := range job.Files {
					fmt.Printf("  文件 Type=%s  文件名=%s\n", f.Type, filepath.Base(strings.SplitN(f.Url, "?", 2)[0]))
				}
				fmt.Printf("响应原文: %s\n", raw)
				if assetpipe.IsTerminal(job.Status) || !time.Now().Before(deadline) {
					break
				}
				fmt.Println("  …继续轮询")
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(*interval):
				}
			}
		}
		return nil

	case "d":
		if *seeds == "" || *ids == "" {
			return usageErrf("d 需要 -seeds <dir> -ids <id,…>")
		}
		idList := strings.Split(*ids, ",")
		seedPaths := make([]string, 0, len(idList))
		for _, id := range idList {
			id = strings.TrimSpace(id)
			p := filepath.Join(*seeds, id+".png")
			if !assetpipe.Exists(p) {
				return usageErrf("种子图不存在: %s", p)
			}
			seedPaths = append(seedPaths, p)
		}
		// 供应商：腾讯混元生3D（key 从环境变量 TC3D_API_KEY 读）。
		gen, err := newHunyuan(*face, *format, *gentype)
		if err != nil {
			return err
		}
		recs, err := run.StepD(ctx, gen, seedPaths, idList)
		if err != nil {
			return err
		}
		fmt.Printf("d → %d 个模型（%s）\n", len(recs), gen.Name())
		return nil

	case "c":
		if *sheet == "" {
			return usageErrf("c 需要 -sheet <png>")
		}
		src, err := assetpipe.LoadImage(*sheet)
		if err != nil {
			return err
		}
		cut, err := assetpipe.CutSheet(src, assetpipe.CutSheetOptions{Expected: *expect})
		mismatch := errors.Is(err, cutoutCountMismatch)
		if err != nil && !mismatch {
			return err
		}
		outDir := filepath.Join(run.Dir, string(assetpipe.StepC), stems(*sheet))

		// -ids 模式：按宫格几何格位给切件命名（ids 按该张的清单序给）。
		// 阅读序不可信——SortReadingOrder 按 Min.Y 排，顶排 Y 相近就翻串
		//（2026-11-26 candy run 实际发生 3 对互换，2 个立体件被错当平面件
		// 漏了 3D 生成）。格位 k = 清单第 k 件（B1 提示词按格位点名、AI 照
		// 格位画），格位由外接框中心决定。
		if *ids != "" {
			idList := strings.Split(*ids, ",")
			for i := range idList {
				idList[i] = strings.TrimSpace(idList[i])
			}
			if len(idList) != len(cut) {
				return usageErrf("-ids %d 个与切出件数 %d 不一致", len(idList), len(cut))
			}
			seen := map[string]bool{}
			for _, id := range idList {
				if id == "" || seen[id] {
					return usageErrf("-ids 有空值或重复: %v", idList)
				}
				seen[id] = true
			}
			cols, rows := assetpipe.GridFor(len(cut))
			order := assetpipe.CellOrder(cut, cols, rows, src.Rect.Dx(), src.Rect.Dy())
			cellHit := map[int]bool{}
			for _, cell := range order {
				if cellHit[cell] {
					return fmt.Errorf("格位映射有重复（切件可能溢出格位或误检），需人工复核: %v", order)
				}
				cellHit[cell] = true
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return err
			}
			for i, it := range cut {
				dst := filepath.Join(outDir, idList[order[i]]+".png")
				if err := assetpipe.WritePNG(dst, it.Image); err != nil {
					return err
				}
				fmt.Printf("  阅读序 %d（%dx%d）→ 格位 %d → %s\n",
					i, it.Image.Rect.Dx(), it.Image.Rect.Dy(), order[i], idList[order[i]])
			}
			fmt.Printf("c → %d 件（按格位命名）→ %s\n", len(cut), outDir)
			if mismatch {
				return fmt.Errorf("件数不符（期望 %d，切出 %d）——检查宫格是否有漏画/粘连", *expect, len(cut))
			}
			return nil
		}

		paths, err := assetpipe.WriteCutItems(cut, outDir, "item")
		if err != nil {
			return err
		}
		for i, it := range cut {
			fmt.Printf("  item-%d  %dx%d\n", i, it.Image.Rect.Dx(), it.Image.Rect.Dy())
		}
		fmt.Printf("c → %d 件 → %s\n", len(paths), outDir)
		if mismatch {
			return fmt.Errorf("件数不符（期望 %d，切出 %d）——检查宫格是否有漏画/粘连", *expect, len(cut))
		}
		return nil

	case "e1":
		// 统一机位渲染：读 d/models.json，把每个模型的 canonical render 渲到
		// e1/<id>.png（1024² 透明底）。已存在且非空的跳过（断点续跑）；
		// -ids 可只渲子集（如补生成后的两件）。
		// -up 竖直轴覆盖（缺省 y=不旋转）：混元现行批次应用节点四元数后已正立，
		// 千万别用 auto——最长轴启发式对宽扁件（展柜/托盘/多罐）必转倒
		//（2026-11-26 candy run 5/12 件转错重跑）。个别老批次模型烘焙朝向不同，
		// 目检后把该件的 up 写进 models.json（记录级覆盖优先于 flag）。
		recs, err := assetpipe.LoadModels(run.PathFor(assetpipe.StepD, "models.json"))
		if err != nil {
			return fmt.Errorf("e1 需要 d/models.json（先跑 d）: %w", err)
		}
		want := map[string]bool{}
		if *ids != "" {
			for _, id := range strings.Split(*ids, ",") {
				want[strings.TrimSpace(id)] = true
			}
		}
		outDir, err := run.StepDir(assetpipe.StepE1)
		if err != nil {
			return err
		}
		n := 0
		var failed []string
		for _, rec := range recs {
			if len(want) > 0 && !want[rec.ID] {
				continue
			}
			dst := filepath.Join(outDir, rec.ID+".png")
			if assetpipe.Exists(dst) {
				continue
			}
			up := rec.Up
			if up == "" {
				up = *upFlag
			}
			if err := assetpipe.RenderGLBFile(rec.Model, dst, assetpipe.E1Options{UpAxis: up}); err != nil {
				failed = append(failed, rec.ID+"（"+err.Error()+"）")
				continue
			}
			fmt.Println("  e1 →", dst)
			n++
		}
		fmt.Printf("e1 → 新渲 %d 件 → %s\n", n, outDir)
		if len(failed) > 0 {
			return fmt.Errorf("e1 %d 件失败: %s", len(failed), strings.Join(failed, "; "))
		}
		return nil

	case "e2":
		if *items == "" {
			return usageErrf("e2 需要 -items <dir>")
		}
		imgs, names, err := assetpipe.LoadItemDir(*items)
		if err != nil {
			return err
		}
		res, err := assetpipe.ComposeSheet(imgs, assetpipe.ComposeOptions{})
		if err != nil {
			return err
		}
		// 蒙版放独立子目录 masks/：f2 的 -masks 会读目录下所有 PNG，
		// 不能和 sheet.png 混放（否则会把 sheet 也当成第 7 个蒙版）。
		// -name 区分同 run 内的多张拼图（如两批各 6 件）。
		if *name == "" {
			return usageErrf("e2 需要 -name <批次名>（同 run 多批用不同名区分）")
		}
		dir := filepath.Join(run.Dir, string(assetpipe.StepE2), *name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		maskDir := filepath.Join(dir, "masks")
		if err := os.MkdirAll(maskDir, 0o755); err != nil {
			return err
		}
		sheetPath := filepath.Join(dir, "sheet.png")
		if err := assetpipe.WritePNG(sheetPath, res.Sheet); err != nil {
			return err
		}
		for i, c := range res.Cells {
			if err := assetpipe.WritePNG(filepath.Join(maskDir, fmt.Sprintf("cell-%02d.png", i)), c); err != nil {
				return err
			}
		}
		fmt.Printf("e2 → %s（%d 件: %s）\n蒙版 → %s\n", sheetPath, len(imgs), strings.Join(names, ", "), maskDir)
		return nil

	case "f1":
		th, err := loadTheme(*themePath)
		if err != nil {
			return err
		}
		if *sheet == "" || *style == "" || *n <= 0 {
			return usageErrf("f1 需要 -sheet <png> -style <img> -n <k>")
		}
		client, err := aiClient(run, step)
		if err != nil {
			return err
		}
		p, err := run.StepF1(ctx, client, th, *sheet, *style, *n, *retry)
		if err != nil {
			return err
		}
		fmt.Println("f1 →", p)
		return nil

	case "f2":
		if *styled == "" || *masks == "" {
			return usageErrf("f2 需要 -styled <png> -masks <dir>")
		}
		styledImg, err := assetpipe.LoadImage(*styled)
		if err != nil {
			return err
		}
		maskImgs, _, err := assetpipe.LoadItemDir(*masks)
		if err != nil {
			return err
		}
		out, err := assetpipe.CutStyled(styledImg, maskImgs, assetpipe.StyledOptions{})
		if err != nil {
			return err
		}
		// -name 区分同 run 的多张拼图（两批都写 f2/item-NN.png 会互覆——与 e2 同坑）。
		if *name == "" {
			return usageErrf("f2 需要 -name <批次名>（同 run 多批用不同名区分）")
		}
		dir, err := run.StepDir(assetpipe.StepF2)
		if err != nil {
			return err
		}
		dir = filepath.Join(dir, *name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		failed := false
		for _, it := range out {
			m := it.Metrics
			ok := m.Coverage >= 0.95 && m.Spill <= 0.05 && m.Holes <= 0.05
			if !ok {
				failed = true
			}
			p := filepath.Join(dir, fmt.Sprintf("item-%02d.png", it.Index))
			if err := assetpipe.WritePNG(p, it.Image); err != nil {
				return err
			}
			fmt.Printf("  item-%d  k=%.2f  覆盖=%.3f  溢出=%.3f  漏底=%.2f%%  %s\n",
				it.Index, m.Scale, m.Coverage, m.Spill, m.Holes*100, verdict(ok))
		}
		if failed {
			return fmt.Errorf("有件未达验收线（覆盖≥0.95 / 溢出≤0.05 / 漏底≤5%%）")
		}
		fmt.Printf("f2 → %d 件 → %s\n", len(out), dir)
		return nil

	case "g":
		// 装配主题包到产品树：读 b0/g/a1/a2/a3 产物 → assets/templates/<pack>/
		// （template.json + project.template.json + pack 件 + shell/scene 图）。
		th, err := loadTheme(*themePath)
		if err != nil {
			return err
		}
		packID := *pack
		if packID == "" {
			packID = "room_shell_" + th.ID
		}
		outDir := filepath.Join("assets", "templates", packID)
		if err := run.StepG(th, packID, outDir, "/templates/"+packID, *gstatus); err != nil {
			return err
		}
		fmt.Println("g →", outDir)
		return nil

	default:
		return usageErrf("未知步骤 %q", step)
	}
}

func verdict(ok bool) string {
	if ok {
		return "OK"
	}
	return "未达验收线"
}

// cutoutCountMismatch 是 c 步件数不符的哨兵（保持 assetpipe 不导出 cutout 包）。
var cutoutCountMismatch = assetpipe.ErrCountMismatch

func loadTheme(path string) (*assetpipe.Theme, error) {
	if path == "" {
		return nil, usageErrf("该步骤需要 -theme <json>")
	}
	return assetpipe.LoadTheme(path)
}

func aiClient(run *assetpipe.Run, step string) (*assetpipe.AIClient, error) {
	c, err := run.NewAIClient()
	if err != nil {
		return nil, fmt.Errorf("步骤 %s 需要 AI 通道: %w", step, err)
	}
	return c, nil
}

// newHunyuan 构造混元生成器：key 读环境变量 TC3D_API_KEY，可选参数原样传入
// （零值 = 不发，走服务端默认）。参数范围不合法时在发请求前就报错。
// d 与 d-probe 共用这个函数——探测时用的参数和正式生成的一致。
func newHunyuan(face int, format, gentype string) (*assetpipe.Hunyuan3D, error) {
	key := strings.TrimSpace(os.Getenv("TC3D_API_KEY"))
	if key == "" {
		return nil, fmt.Errorf("图生 3D 需要环境变量 TC3D_API_KEY（腾讯混元生3D 的 API key）")
	}
	cfg := assetpipe.HunyuanConfig{APIKey: key, FaceCount: face, ResultFormat: format, GenerateType: gentype}
	if err := cfg.Validate(); err != nil {
		return nil, &usageError{msg: err.Error()}
	}
	return assetpipe.NewHunyuan3D(cfg), nil
}

// pickItems 按 id 从 **B0 盘点清单**取件，保持给定顺序。
//
// 取的是看图认出来的件（Desc/IsFlat/Plane 都来自盘点），不是事先写的清单。
func pickItems(man *assetpipe.SceneManifest, ids string) ([]assetpipe.SceneItem, error) {
	var out []assetpipe.SceneItem
	for _, id := range strings.Split(ids, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		var found *assetpipe.SceneItem
		for i := range man.Items {
			if man.Items[i].ID == id {
				found = &man.Items[i]
				break
			}
		}
		if found == nil {
			return nil, usageErrf("盘点清单里没有物品 %q", id)
		}
		if !found.GoesToGrid() {
			return nil, usageErrf("物品 %s 的 action 是 %s，不进宫格（只有 extract/variant/extract_flat 进）", id, found.Action)
		}
		out = append(out, *found)
	}
	if len(out) == 0 {
		return nil, usageErrf("-items 没有有效 id")
	}
	return out, nil
}

func stems(p string) string {
	b := filepath.Base(p)
	if i := strings.LastIndex(b, "."); i > 0 {
		return b[:i]
	}
	return b
}

// countGrid 数出要进宫格的件数。
func countGrid(m *assetpipe.SceneManifest) int {
	n := 0
	for _, it := range m.Items {
		if it.GoesToGrid() {
			n++
		}
	}
	return n
}

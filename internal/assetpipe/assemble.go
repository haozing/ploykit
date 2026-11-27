package assetpipe

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"myproduct/internal/pipeline/projectdoc"
)

// G 步：把 run 产物装配成产品主题包（assets/templates/<packID>/）。
//
// 输入（run 内）：b0/scene-manifest.json（含 face）、g/<id>.png 成品件、
// a2/shell-styled.png（风格底图 → shell + shell-1448 两档）、a3/scene.png（满摆场景）。
// **A1 白模不进任何产品文件**——它是几何基准（七点来源）与 i2i 垫图，纯色面
// 渲染大屏/导出会很刺眼（2026-11-27 线上事故）。
// 输出（产品树）：template.json（faces+sheets 的 Manifest DTO）、
// project.template.json（projectdoc.Build 组装的编辑器文档）、shell/scene/pack 图。
//
// 关键换算：
//   - 七点几何 = A1 关键点缩放到 A2 像素空间（i2i 保形，同一房间）；
//   - wpx = B0 的 bbox 宽按「件宽/房间宽」比例换算到编辑器画布（见 StepG ②）；
//   - face（wall_left/wall_right/center/flat_top）→ 图纸 sheet 分组，face 值
//     同时是 manifest.stickers[].face（projectdoc 图纸化契约）。

const (
	// canvasW 是编辑器设计画布的固定宽（projectdoc canvasTargetW 同值——
	// 「房间裁切区等比满屏、宽恒 960」契约，两侧必须一致）。
	canvasW = 960
	// minWpx 是 wpx 下限（画布 px）：B0 bbox 忠实于场景比例，小件（花瓶/糖罐）
	// 按比例只有 ~59px——在货架缩略图与画布里都点不中、看不清。线上 13 套件件
	// ~200px（同质件统一手感）。90 约为线上的一半：小件仍明显小于大件（层级
	// 保住），又足够大好操作。这是手感值，看了实际效果可调。
	minWpx     = 90
	cropMargin = 6.0 // 裁切区外侧余量（源像素）：吸收墙外缘 2px 描边与抗锯齿
	// legacyFaceSlots 是 faces.slots 兼容字段的线上惯用值
	//（= internal/sticker/engine.go DefaultSlots；13 套已上线包一律 18）。
	legacyFaceSlots = 18
)

// GSheets 是装配用的图纸分组（与线上 template.json 的 sheets 同构）。
type GSheets struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Class       string   `json:"class"`
	Orientation string   `json:"orientation"`
	Items       []string `json:"items"`
	Count       int      `json:"count"`
}

// faceSheet 把 face 映射到图纸分组（class/orientation 语义与 farm 等已上线包一致）。
func faceSheet(face string) (id, label, class, orientation string, ok bool) {
	switch face {
	case "wall_left":
		return "wall_left_decor", "A面墙饰与挂件", "wall_decor", "wall_left", true
	case "wall_right":
		return "wall_right_decor", "B面墙饰与挂件", "wall_decor", "wall_right", true
	case "flat_top":
		return "rug_floor", "地面贴饰", "rug_floor", "flat_top", true
	case "", "center":
		return "free_standing", "落地陈设", "billboard", "center", true
	default:
		return "", "", "", "", false
	}
}

// packPiece 是 pack 里的成品件（piece-NN ↔ 语义 id 的映射）。
type packPiece struct {
	Piece string `json:"piece"` // piece-01…
	ID    string `json:"id"`    // 语义 id（b0/g 的叫法）
	Desc  string `json:"desc"`
	Src   string `json:"-"` // run 内成品路径（不序列化进 index.json）
}

// StepG 装配主题包，写到 outDir（产品树 assets/templates/<packID>/）。
// th 是主题定义；assetBase 是线上静态前缀（如 /templates/room_shell_candy）；
// status 是包的发布态（试点用 draft，晋升时改 published 再重跑）。
func (r *Run) StepG(th *Theme, packID, outDir, assetBase, status string) error {
	man, err := LoadSceneManifest(r.PathFor(StepB0, "scene-manifest.json"))
	if err != nil {
		return fmt.Errorf("assetpipe: G 步读盘点清单失败: %w", err)
	}

	// ① 七点几何：A1 关键点 → A2 像素空间。
	a2Path := r.PathFor(StepA2, "shell-styled.png")
	a2, err := LoadImage(a2Path)
	if err != nil {
		return fmt.Errorf("assetpipe: G 步读 A2 失败: %w", err)
	}
	sx := float64(a2.Rect.Dx()) / float64(ShellWidth)
	sy := float64(a2.Rect.Dy()) / float64(ShellHeight)
	pts := BuildShellPoints(DefaultShell())
	// projectdoc 契约的点形 {"x":..,"y":..}（数组形会被它的 xy 拒收）。
	seven := map[string]xy{
		"pInnerTop":         scaled(pts.Iu, sx, sy),
		"pInnerBottom":      scaled(pts.I, sx, sy),
		"pOuterLeftTop":     scaled(pts.ConvLu, sx, sy),
		"pOuterLeftBottom":  scaled(pts.ConvL, sx, sy),
		"pOuterRightTop":    scaled(pts.ConvRu, sx, sy),
		"pOuterRightBottom": scaled(pts.ConvR, sx, sy),
		"pNearCenter":       scaled(pts.FA, sx, sy),
	}

	// ② 逐件装配：face 分组 + wpx（场景比例）+ label。
	//
	// wpx 语义 = 编辑器「默认显示宽」（设计 px，画布恒 960 宽）。B0 的 bbox 宽
	// 是件在 A3 场景里占的像素宽。A3 与 A1 白模同构图（房间占同一比例），所以
	//「件宽 / 房间地面宽」这个比值在场景与画布两个空间里相等：
	//
	//	bboxW / (A3宽 × RoomWidthRef)  =  wpx / 960
	//
	// RoomWidthRef = (wL+wR)/ShellWidth 是白模里地面宽占画布宽的比例（见
	// manifest.go，与 B0 的尺寸档判定同一个基准）。
	//
	// ⚠️ 这里**不自己乘 960**：bbox 与七点同处 A3 像素空间，projectdoc.Build
	// 重标定时会把七点和 wpx 一起乘同一个 k = 960/cropW（它的契约：输入 wpx
	// 在背景图原始像素空间）。StepG 再乘一次 = 双重缩放（实测 250→350，多出
	// 的正是 k）。所以这里只做「太小兜底」，换算交给 Build——wpx 与七点同坐标系。
	// 下限按 A3 空间折算：画布 minWpx ÷ (960 / 房间宽)。
	//
	// 为什么需要下限：B0 的 bbox 是 AI 场景里的真实比例，小件（糖罐 50、花瓶
	// 50 A3px → 画布 59）忠实于「它比展柜小」，但 59px 在货架/画布里点不中、
	// 看不清。下限只托底不压扁大件——比例信息对大件原样保留。
	//
	// 下限的逆换算用与 Build **同一个 k**（k = 960/cropW，crop 在这里就能算——
	// 它只依赖七点）：最终 wpx = round(wpxA3 × k) ≥ minWpx ⇔ wpxA3 ≥ minWpx/k。
	// 用别的基准（如「房间宽」）逆推会差舍入余量（实测差 1px：91 vs 90）。
	//
	// 裁切区必须包含 **IBu（墙外缘顶）**：七点的 pInnerTop 是墙**内缘**顶，白模
	// 墙有厚度（WallT=18），外缘顶比内缘顶高 19px（1448 空间）——只按七点裁会把
	// 两面墙顶带交汇的尖角整块切掉（2026-11-27 用户报障「上方少了一个角」，实测
	// A2 内容最上沿 y=65 而裁切从 78.8 起，被切 13.8px）。外侧再留 cropMargin
	// 吸收墙缘 2px 描边与外扩抗锯齿（线上 farm 包约 6px 余量）。
	crop := roomCrop(seven, cropMargin, a2.Rect.Dx(), a2.Rect.Dy(),
		scaled(pts.FAb, sx, sy), scaled(pts.IBu, sx, sy))
	buildK := float64(canvasW) / crop[2]        // A3 像素 → 画布 px（= Build 的 k）
	wpxFloor := int(math.Ceil(minWpx / buildK)) // 画布下限 → A3 空间
	if wpxFloor < 1 {
		wpxFloor = 1
	}

	bySheet := map[string]*GSheets{}
	var stickers []map[string]any
	var pieces []packPiece
	var missing []string
	for _, it := range man.Items {
		if it.Action == ActionReuse || it.Action == ActionIgnore {
			continue // 复用件取自通用库、ignore 件不进包
		}
		src := r.PathFor(StepG, it.ID+".png")
		if !existsNonEmpty(src) {
			missing = append(missing, it.ID)
			continue
		}
		sid, slabel, sclass, sorient, ok := faceSheet(it.Face)
		if !ok {
			return fmt.Errorf("assetpipe: G 步 %s 的 face %q 非法（wall_left/wall_right/center/flat_top）", it.ID, it.Face)
		}
		g, ok := bySheet[sid]
		if !ok {
			g = &GSheets{ID: sid, Label: slabel, Class: sclass, Orientation: sorient}
			bySheet[sid] = g
		}
		g.Items = append(g.Items, it.Desc)
		g.Count++
		wpx := it.BBox[2]
		if wpx < wpxFloor {
			wpx = wpxFloor
		}
		label := it.Label
		if label == "" {
			label = it.ID // 未起短名时回退 id（上架前应补上）
		}
		rm, mt := "billboard", ""
		if it.IsFlat && it.Plane == "floor" {
			rm, mt = "decal", "floor"
		}
		// 产品约定（v1 13 套 + 全部工装）：pack 文件名 piece-NN（produce.py 的
		// build_export_preview/print-sheet 都按 piece-*.webp glob），语义名放
		// label；piece-NN ↔ 语义 id 的映射落 run 的 g/pack-index.json（不进产品树）。
		n := len(stickers) + 1
		piece := fmt.Sprintf("piece-%02d", n)
		stickers = append(stickers, map[string]any{
			"id": piece, "face": sid, "index": len(stickers), "status": "ok",
			"file": assetBase + "/pack/" + piece + ".webp",
			"wpx":  wpx, "label": label,
			"renderMode": rm, "mountType": mt,
		})
		pieces = append(pieces, packPiece{Piece: piece, ID: it.ID, Desc: it.Desc, Src: src})
	}
	if len(missing) > 0 {
		return fmt.Errorf("assetpipe: G 步 %d 件缺成品（先跑完 C/D/E/F）: %s",
			len(missing), strings.Join(missing, ", "))
	}

	// ④ 落图：pack 件（Go 只产 PNG；.webp 由包装脚本转码，见 tmp/pipeline-v2/
	// scripts/package_theme.py——伺服面只有 .webp，PNG 是中间态，转完即删）。
	packDir := filepath.Join(outDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		return err
	}
	for _, pc := range pieces {
		if err := copyFile(pc.Src, filepath.Join(packDir, pc.Piece+".png")); err != nil {
			return err
		}
	}
	if err := copyFile(a2Path, filepath.Join(outDir, "shell.png")); err != nil {
		return err
	}
	if err := copyFile(r.PathFor(StepA3, "scene.png"), filepath.Join(outDir, "scene.png")); err != nil {
		return err
	}
	// 2× 壳图源 = **A2 风格壳等比放大到 1448×1086**（A2 是 1152×864，同比 1.2569）。
	//
	// ⚠️ 绝不能拿 A1 白模当 2× 源：A1 是参数化白模（纯色面 + 描边），而编辑器
	// 在大屏（设备像素宽超阈值）和**导出两处出口**都会优先加载 shell-1448——
	// 2026-11-27 线上事故：candy 的 shell-1448 装的是 A1 白模，编辑器画布与
	// 导出预览都渲染成蓝/橙/绿纯色房间（色数 351≈A1 的 344，A2 是 1116）。
	// 线上 13 套的 shell-1448 都是风格化壳（art 数 1000+ / 或与 1152 同设计）。
	hiShell := ScaleTo(a2, ShellWidth, ShellHeight)
	if err := WritePNG(filepath.Join(outDir, "shell-1448.png"), hiShell); err != nil {
		return err
	}
	// piece-NN ↔ 语义 id/描述 的溯源映射：落 **run 目录**（g/pack-index.json），
	// 不进产品树。原因：sync-templates 对 pack/ 是递归全拷、不看扩展名——放
	// pack/index.json 会把内部映射发布到伺服面，且 13 套线上包的 pack/ 里只有
	// piece-NN.webp（结构必须一致）。工装消费 piece-NN，人靠这份映射找回语义名。
	idx, err := json.MarshalIndent(map[string]any{
		"packID": packID, "pieces": pieces,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Path(string(StepG)), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(r.PathFor(StepG, "pack-index.json"), append(idx, '\n'), 0o644); err != nil {
		return err
	}

	// ⑤ 图纸分组按固定序输出（wall_left → wall_right → free_standing → rug_floor）。
	order := []string{"wall_left_decor", "wall_right_decor", "free_standing", "rug_floor"}
	sheets := make([]*GSheets, 0, len(bySheet))
	for _, id := range order {
		if g, ok := bySheet[id]; ok {
			sheets = append(sheets, g)
		}
	}

	// ⑥ template.json（Manifest DTO，themes 表 manifest 列）。
	// 产品包 id = 目录名 = DB 种子 id（seed 扫 assets/templates/<id>/），
	// 与管线内部主题 id（th.ID）解耦——包 id 用 room_shell_ 前缀与现有包对齐。
	// previewUrl/projectDocBase 指伺服面文件（.webp / .json 与 13 套线上包同形）。
	// faces.slots 是**兼容字段**：只在「无 sheets 的旧三面模式」被读
	//（internal/sticker/engine.go buildGenPlan）；有 sheets 时张数事实源 =
	// sheets[].count。线上 13 套一律写 18（= engine.DefaultSlots），照此对齐，
	// 不要写主题目标件数（30 与实际 17 件对不上，也没有消费者）。
	manifestDTO := map[string]any{
		"id":             packID,
		"name":           th.Name,
		"status":         status,
		"previewUrl":     assetBase + "/shell.webp",
		"projectDocBase": assetBase + "/project.template.json",
		"faces": map[string]any{
			"left":  map[string]any{"slots": legacyFaceSlots},
			"right": map[string]any{"slots": legacyFaceSlots},
			"floor": map[string]any{"slots": legacyFaceSlots},
		},
		"sheets": sheets,
	}
	dto, err := json.MarshalIndent(manifestDTO, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "template.json"), append(dto, '\n'), 0o644); err != nil {
		return err
	}

	// ⑦ projectdoc.Build：模板（背景+七点）+ 货架清单 → 编辑器文档。
	// 裁切区含地台立面（FAb）——完整房间到地台底；pNearCenter 仍是 FA（地板
	// 表面点），地台是视觉不是可摆面。
	//
	// background 语义 = 「旧绘制的目标矩形」：Build 按 sOld=bg.H/crop.H 反推旧
	// 缩放。给 bg = crop 矩形自身（即「裁切区 1:1 绘制」），sOld 恒 = 1、
	// dx/dy = crop 原点，重标定退化为干净的 (p-crop原点)×960/cropW——不依赖
	// 输入图的自然尺寸。
	// （crop 已在 ② 前算好——wpx 下限的逆换算要用同一个 k。）
	buildTemplate := map[string]any{
		"id": packID,
		"background": map[string]any{
			// src 指伺服面文件（.webp；前端 normalizeTemplateSrc 也会把 /templates/
			// 下的 .png 归一成 .webp，但 DB 里的 project_doc 应直接是对的）。
			"src": assetBase + "/shell.webp",
			"x":   crop[0], "y": crop[1],
			"w": crop[2], "h": crop[3],
			"crop": crop,
		},
		"points": seven,
	}
	bt, err := json.Marshal(buildTemplate)
	if err != nil {
		return err
	}
	bm, err := json.Marshal(map[string]any{
		"taskId": packID, "templateId": packID, "status": "ok",
		"stickers": stickers,
	})
	if err != nil {
		return err
	}
	doc, err := projectdoc.Build(bm, bt)
	if err != nil {
		return fmt.Errorf("assetpipe: G 步 ProjectDoc 组装失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "project.template.json"), append(doc, '\n'), 0o644); err != nil {
		return err
	}

	fmt.Printf("g → %s（%d 件 pack + shell/scene + template.json + project.template.json，status=%s）\n",
		outDir, len(stickers), status)
	return nil
}

// roomCrop 由七点外接矩形算房间裁切区（源图像素空间，返回 [x, y, w, h]）。
//
// extra 是额外入框的点：**IBu（墙外缘顶）** 必须在——七点的 pInnerTop 只是墙
// 内缘顶，墙有厚度，外缘顶更高，漏了就把墙顶带尖角切掉；**FAb（地台底）** 同理
// （地台立面要完整）。margin 是外扩余量，clamp 到源图边界内（越界裁切会让编辑器
// 画到透明区）。
func roomCrop(seven map[string]xy, margin float64, imgW, imgH int, extra ...xy) []float64 {
	x0, y0 := 1e09, 1e09
	x1, y1 := -1e09, -1e09
	for _, p := range seven {
		x0 = math.Min(x0, p.X)
		y0 = math.Min(y0, p.Y)
		x1 = math.Max(x1, p.X)
		y1 = math.Max(y1, p.Y)
	}
	for _, p := range extra {
		x0 = math.Min(x0, p.X)
		y0 = math.Min(y0, p.Y)
		x1 = math.Max(x1, p.X)
		y1 = math.Max(y1, p.Y)
	}
	x0, y0 = x0-margin, y0-margin
	x1, y1 = x1+margin, y1+margin
	// clamp 到源图（越界无意义，编辑器会把边外画成透明）。
	if imgW > 0 && imgH > 0 {
		x0 = math.Max(0, x0)
		y0 = math.Max(0, y0)
		x1 = math.Min(float64(imgW), x1)
		y1 = math.Min(float64(imgH), y1)
	} else if y0 < 0 {
		y0 = 0 // 兜底：墙顶出画时贴顶
	}
	// crop 契约是 [x, y, w, h]（与线上包一致：57+1038≤1152 可验证），不是 [x0,y0,x1,y1]。
	return []float64{round1(x0), round1(y0), round1(x1 - x0), round1(y1 - y0)}
}

// xy 是 projectdoc 契约的二维点。
type xy struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func scaled(p Pt, sx, sy float64) xy {
	return xy{X: round1(p.X * sx), Y: round1(p.Y * sy)}
}

func round1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

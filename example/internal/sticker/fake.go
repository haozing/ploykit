package sticker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// 开发/联调阶段的端口占位实现（TODO(integrate): 换 internal/pipeline +
// internal/providers/hiapi 的真实现——适配器只需把 pipeline/cutout、
// pipeline/projectdoc、providers/hiapi 包一层凑到本域三个端口即可）。
// fake 全链路可用：真发宫格 PNG 临时文件、按期望件数切件、组装极简 ProjectDoc，
// 让「选模板 → 生成 → 54 件上架 → 编辑器消费」在无外网/无 key 的环境里可演示。

// FakeSheetGenerator 每次调用产出一张 512px 占位宫格 PNG 临时文件。
// FailFirst 控制前 N 次调用返回错误（联调失败路径/熔断测试用）。
type FakeSheetGenerator struct {
	Dir       string // 临时文件目录；空则每次 os.MkdirTemp
	FailFirst int32  // 前 N 次调用失败
	calls     atomic.Int32
	keys      Keys // 记录每次调用的 dedupeKey（断点续跑键测试断言用）
}

// Keys 记录 FakeSheetGenerator 收到的 dedupeKey 序列（并发安全）。
type Keys struct {
	mu sync.Mutex
	v  []string
}

// Add 追加一个键。
func (k *Keys) Add(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.v = append(k.v, key)
}

// All 返回键序列快照。
func (k *Keys) All() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string{}, k.v...)
}

// Calls 返回累计调用次数（测试熔断预算断言用）。
func (f *FakeSheetGenerator) Calls() int { return int(f.calls.Load()) }

// DedupeKeys 返回收到的 dedupeKey 序列（测试「重 roll 传新键」断言用）。
func (f *FakeSheetGenerator) DedupeKeys() []string { return f.keys.All() }

func (f *FakeSheetGenerator) GenerateSheet(_ context.Context, _ string, _ []string, dedupeKey string) (string, error) {
	f.keys.Add(dedupeKey)
	n := f.calls.Add(1)
	if f.FailFirst > 0 && n <= f.FailFirst {
		return "", fmt.Errorf("fake: injected generation failure #%d", n)
	}
	dir := f.Dir
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", "sticker-fake-*"); err != nil {
			return "", err
		}
	}
	name := fmt.Sprintf("sheet-%d.png", n)
	if dedupeKey != "" {
		// 键进文件名（安全字符替换），让下游（cutter 假件/测试）能从路径
		// 反查这次调用对应哪个断点键。
		name = "key-" + strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
				return r
			default:
				return '_'
			}
		}, dedupeKey) + "-" + name
	}
	path := filepath.Join(dir, name)
	if err := writeFakeSheetPNG(path); err != nil {
		return "", err
	}
	return path, nil
}

// FakeStickerCutter 每张宫格按 expected 件切出纯色占位贴纸（64×64 透明 PNG）。
// MismatchFirst 控制前 N 张返回 ErrCountMismatch（少给一件，联调 count_mismatch）。
type FakeStickerCutter struct {
	MismatchFirst int32 // 前 N 张件数不符
	calls         atomic.Int32
}

func (f *FakeStickerCutter) CutSheet(pngPath string, expected int) ([]CutSticker, error) {
	n := f.calls.Add(1)
	got := expected
	var err error
	if f.MismatchFirst > 0 && n <= f.MismatchFirst {
		got = expected - 1
		err = ErrCountMismatch
	}
	out := make([]CutSticker, got)
	for i := range out {
		png, wpx, err := fakeStickerPNG(i + 1)
		if err != nil {
			return nil, err
		}
		out[i] = CutSticker{PNG: png, Wpx: wpx}
	}
	return out, err
}

// FakeProjectDocBuilder 产出符合编辑器契约（apps/editor/src/project.ts
// normalizeProject）的真形状 ProjectDoc 占位（审计 P1-6 契约化）：
//   - background 五项必填（src/x/y/w/h 有限数）——占位壳图矩形；
//   - scene 七点几何齐全（Scene JSON v3：schemaVersion + perspective + 七点 +
//     空 items/recycleBin）；
//   - assets 仅含 manifest ok 件：id 唯一、src 引用贴纸域内路由 URL、
//     renderMode 以 manifest 显式值为准（图纸模式按 sheet.Class 映射；缺省
//     floor→decal），decal 必带 w/h + mountType，label 透传（空省略）。
//
// 模板入参在 fake 里不消费（真实现 = pipeline/projectdoc.Build，用
// projectDocBase 指向的 project.template.json 提供壳图与七点）。
type FakeProjectDocBuilder struct{}

// fakeScenePoints 是七点几何的占位值（Scene JSON v3 形状 {x,y}，形状合法即可，
// 编辑器按此摆相机）。
func fakeScenePoints() map[string]xyPoint {
	return map[string]xyPoint{
		"pInnerTop":         {X: 537.5, Y: -8.6},
		"pInnerBottom":      {X: 539.6, Y: 238.3},
		"pOuterLeftTop":     {X: 219.8, Y: 161.0},
		"pOuterLeftBottom":  {X: 220.9, Y: 475.5},
		"pOuterRightTop":    {X: 1060.2, Y: 147.0},
		"pOuterRightBottom": {X: 1060.2, Y: 445.4},
		"pNearCenter":       {X: 703.9, Y: 711.6},
	}
}

func (FakeProjectDocBuilder) BuildProjectDoc(manifestJSON, _ []byte) ([]byte, error) {
	var m manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return nil, err
	}
	assets := make([]map[string]any, 0, len(m.Stickers))
	for _, s := range m.Stickers {
		if s.Status != StickerOK || s.File == "" {
			continue // missing 件不进货架（与 pipeline/projectdoc.Build 同口径）
		}
		a := map[string]any{
			"id":      s.ID,
			"src":     s.File,
			"wpx":     s.Wpx,
			"anchorX": s.Anchor[0],
			"anchorY": s.Anchor[1],
		}
		// renderMode：manifest 显式给出（图纸模式按 sheet.Class 映射）优先；
		// 缺省按 face 映射（floor → decal）。与真实现同口径，契约不分叉。
		rm := s.RenderMode
		if rm != "billboard" && rm != "decal" {
			if s.Face == FaceFloor {
				rm = "decal"
			} else {
				rm = "billboard"
			}
		}
		a["renderMode"] = rm
		if rm == "decal" {
			// decal 契约：w/h 必填（UV 域基准尺寸；manifest 给出优先）+
			// mountType 面白名单。
			w, h := s.W, s.H
			if w <= 0 {
				w = 0.30
			}
			if h <= 0 {
				h = 0.30
			}
			a["w"] = w
			a["h"] = h
			mt := s.MountType
			switch mt {
			case "wall", "wall_decor", "wall_art":
				mt = "wall"
			case "floor", "any":
			case "":
				mt = "floor"
			default:
				mt = "floor"
			}
			a["mountType"] = mt
		}
		if s.Label != "" {
			a["label"] = s.Label
		}
		assets = append(assets, a)
	}
	points := map[string]xyPoint{}
	for k, v := range fakeScenePoints() {
		points[k] = v
	}
	doc := map[string]any{
		"background": map[string]any{
			"src": "/templates/room_shell_B/shell.png",
			"x":   0.0, "y": 0.0, "w": 1280.0, "h": 720.0,
		},
		"assets": assets,
		"scene": map[string]any{
			"schemaVersion": 3,
			"scene": map[string]any{
				"id":             "sc_" + m.TaskID,
				"projectionMode": "perspective",
				"geometry":       map[string]any{"points": points},
				"items":          []any{},
				"recycleBin":     map[string]any{"entries": []any{}},
			},
		},
	}
	return json.Marshal(doc)
}

func writeFakeSheetPNG(path string) error {
	img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for x := 0; x < 512; x++ {
		for y := 0; y < 512; y++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 240, G: 234, B: 220, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func fakeStickerPNG(seed int) ([]byte, int, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			inside := x > 8 && x < 55 && y > 8 && y < 55
			a := uint8(0)
			if inside {
				a = 255
			}
			shade := uint8(160 + seed*20)
			img.SetNRGBA(x, y, color.NRGBA{R: shade, G: 120, B: 90, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), 64, nil
}

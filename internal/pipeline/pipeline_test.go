package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"myproduct/internal/pipeline/cutout"
	"myproduct/internal/providers/hiapi"
)

// fakeHiapi 端到端 fake：POST /v1/tasks → taskId；GET /v1/tasks/{id} → 一次
// running 后 success + 结果 URL；GET /file.png → 程序化宫格 PNG。
type fakeHiapi struct {
	mu       sync.Mutex
	srv      *httptest.Server
	submits  int
	polls    int
	sheetPNG []byte
}

func newFakeHiapi(t *testing.T, sheet *image.NRGBA) *fakeHiapi {
	t.Helper()
	f := &fakeHiapi{}
	var buf bytes.Buffer
	if sheet != nil {
		if err := png.Encode(&buf, sheet); err != nil {
			t.Fatal(err)
		}
	}
	f.sheetPNG = buf.Bytes()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.submits++
		n := f.submits
		f.mu.Unlock()
		w.WriteHeader(200)
		_, _ = w.Write([]byte(fmt.Sprintf(`{"data":{"taskId":"fake-task-%d"}}`, n)))
	})
	mux.HandleFunc("GET /v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.polls++
		n := f.polls
		f.mu.Unlock()
		if n < 2 {
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":{"status":"running"}}`))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(fmt.Sprintf(`{"data":{"status":"success","output":[{"url":"%s/file.png"}]}}`, f.srv.URL)))
	})
	mux.HandleFunc("GET /file.png", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write(f.sheetPNG)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// newFakeClient 快速 fake 客户端（pace/重试间隔缩短，仅测逻辑）。
func newFakeClient(t *testing.T, f *fakeHiapi, manifestPath string) *hiapi.Client {
	t.Helper()
	return hiapi.NewClient(hiapi.Config{
		APIKey:       "k",
		BaseURL:      f.srv.URL + "/v1/tasks",
		Pace:         time.Millisecond,
		RetryDelay:   time.Millisecond,
		ManifestPath: manifestPath,
	})
}

// fastSheetService 测试用服务：轮询节奏缩短（生产缺省 10s/600s）。
func fastSheetService(c *hiapi.Client, workDir string) SheetService {
	return SheetService{Client: c, WorkDir: workDir,
		PollInterval: time.Millisecond, PollTimeout: 5 * time.Second}
}

// fillCell 宫格 fixture 用实心矩形。
func fillCell(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

// 四件宫格 fixture（2×2，互不接触）。
func sheetFixture() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	fillCell(img, 8, 8, 52, 36, color.NRGBA{R: 200, G: 100, B: 50, A: 254})
	fillCell(img, 76, 8, 120, 52, color.NRGBA{R: 60, G: 120, B: 200, A: 254})
	fillCell(img, 10, 68, 44, 116, color.NRGBA{R: 90, G: 160, B: 90, A: 254})
	fillCell(img, 72, 76, 112, 108, color.NRGBA{R: 180, G: 60, B: 160, A: 254})
	return img
}

// 三域宫格 fixture：上排两格粘连（共享 x=52 边 → 8 邻接连通），加底部两件
// → 4 件期望只切出 3 个连通域（审计 P0-2 salvage 探针场景）。
func sheetFixtureMerged() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	fillCell(img, 8, 8, 52, 36, color.NRGBA{R: 200, G: 100, B: 50, A: 254})
	fillCell(img, 52, 8, 96, 36, color.NRGBA{R: 60, G: 120, B: 200, A: 254})
	fillCell(img, 10, 68, 44, 116, color.NRGBA{R: 90, G: 160, B: 90, A: 254})
	fillCell(img, 72, 76, 112, 108, color.NRGBA{R: 180, G: 60, B: 160, A: 254})
	return img
}

// GenerateSheet 全链：提交（i2i）→ 轮询 → 下载落盘；重跑复用 manifest（断点续跑）。
func TestGenerateSheetEndToEnd(t *testing.T) {
	f := newFakeHiapi(t, sheetFixture())
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	svc := fastSheetService(newFakeClient(t, f, manifest), dir)
	promptText, err := BuildSheetPrompt([]string{"wall clock", "fern"}, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 参考图必须是真实存在的本地文件（→ data URI）。
	ref := filepath.Join(dir, "ref.png")
	if err := os.WriteFile(ref, []byte("fakepngbytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := svc.GenerateSheet(context.Background(), promptText, []string{ref}, "")
	if err != nil {
		t.Fatalf("GenerateSheet: %v", err)
	}
	if !strings.HasPrefix(filepath.Base(path), "sheet-fake-task-1") {
		t.Fatalf("落盘名 = %q", path)
	}
	// 文件可解码且为宫格尺寸。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("产物非 PNG: %v", err)
	}
	if img.Bounds().Dx() != 128 {
		t.Fatalf("产物尺寸 = %v", img.Bounds())
	}
	// i2i 提交了一次。
	f.mu.Lock()
	n := f.submits
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("提交数 = %d", n)
	}

	// 同 prompt+参考图重跑（空 dedupeKey = 旧 hash(prompt+refs) 键）→ manifest
	// 断点续跑，不再提交。
	if _, err := svc.GenerateSheet(context.Background(), promptText, []string{ref}, ""); err != nil {
		t.Fatalf("重跑: %v", err)
	}
	f.mu.Lock()
	if f.submits != 1 {
		f.mu.Unlock()
		t.Fatalf("断点续跑后提交数 = %d, want 1", f.submits)
	}
	f.mu.Unlock()
	// 无参考图 → t2i 键不同 → 新提交。
	if _, err := svc.GenerateSheet(context.Background(), promptText, nil, ""); err != nil {
		t.Fatalf("t2i 提交: %v", err)
	}
	f.mu.Lock()
	if f.submits != 2 {
		f.mu.Unlock()
		t.Fatalf("t2i 应新提交: submits=%d", f.submits)
	}
	f.mu.Unlock()
}

// P0-2①：dedupeKey 语义——同 key 复用同 taskId（断点续跑语义不变）；换 key
// 重 roll 强制新提交（不复用旧废图）；空串退回旧 hash(prompt+refs) 键。
func TestGenerateSheetDedupeKey(t *testing.T) {
	f := newFakeHiapi(t, sheetFixture())
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	svc := fastSheetService(newFakeClient(t, f, manifest), dir)
	ctx := context.Background()

	p1, err := svc.GenerateSheet(ctx, "prompt-a", nil, "face-left-s1")
	if err != nil {
		t.Fatal(err)
	}
	// 同 dedupeKey（即使 prompt 不同）→ 复用同任务，落盘同一路径。
	p2, err := svc.GenerateSheet(ctx, "prompt-b", nil, "face-left-s1")
	if err != nil {
		t.Fatal(err)
	}
	if p1 != p2 {
		t.Fatalf("同 dedupeKey 应复用同任务: %q vs %q", p1, p2)
	}
	// 换 dedupeKey → 重 roll 新提交，落盘新文件（不再拿回同一张废图）。
	p3, err := svc.GenerateSheet(ctx, "prompt-a", nil, "face-left-s2")
	if err != nil {
		t.Fatal(err)
	}
	if p3 == p1 {
		t.Fatalf("换 dedupeKey 应新提交: %q", p3)
	}
	// 空 dedupeKey → 退回旧 hash(prompt+refs) 键：同参重跑复用。
	p4, err := svc.GenerateSheet(ctx, "prompt-c", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p5, err := svc.GenerateSheet(ctx, "prompt-c", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if p4 != p5 {
		t.Fatalf("空键同参重跑应复用: %q vs %q", p4, p5)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// 提交数 = 3：s1 复用 0 次 + s2 新提 1 次 + 空键新提 1 次。
	if f.submits != 3 {
		t.Fatalf("提交数 = %d, want 3", f.submits)
	}
}

// CutSheet 全链：宫格 PNG → 4 件贴纸；件数不符 → ErrCountMismatch。
func TestCutSheetEndToEnd(t *testing.T) {
	f := newFakeHiapi(t, sheetFixture())
	dir := t.TempDir()
	svc := fastSheetService(newFakeClient(t, f, ""), dir)
	path, err := svc.GenerateSheet(context.Background(), "four objects", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	cuts, err := svc.CutSheet(path, 4)
	if err != nil {
		t.Fatalf("CutSheet: %v", err)
	}
	if len(cuts) != 4 {
		t.Fatalf("cuts = %d", len(cuts))
	}
	for i, c := range cuts {
		img, err := png.Decode(bytes.NewReader(c.PNG))
		if err != nil {
			t.Fatalf("cuts[%d] 非 PNG: %v", i, err)
		}
		if img.Bounds().Dx() < 10 {
			t.Fatalf("cuts[%d] 尺寸异常 = %v", i, img.Bounds())
		}
		if c.Wpx < cutout.WpxMin || c.Wpx > cutout.WpxMax {
			t.Fatalf("cuts[%d].Wpx = %d", i, c.Wpx)
		}
	}
	// 期望件数不符 → 该张重 roll 信号；已切出的 4 件合法件随错误 salvage 返回。
	if cuts, err := svc.CutSheet(path, 6); !errors.Is(err, ErrCountMismatch) || len(cuts) != 4 {
		t.Fatalf("应 ErrCountMismatch + 4 件 salvage: cuts=%d err=%v", len(cuts), err)
	}
}

// CutSheet salvage（审计 P0-2：一张粘连不再拖垮整张）：4 件期望、上排两格
// 粘连成 3 域 → 返回 3 件已切合法件 + errors.Is(err, ErrCountMismatch)=true；
// 全透明废图（0 域）→ nil 件 + 错误。
func TestCutSheetSalvageOnMismatch(t *testing.T) {
	f := newFakeHiapi(t, sheetFixtureMerged())
	dir := t.TempDir()
	svc := fastSheetService(newFakeClient(t, f, ""), dir)
	path, err := svc.GenerateSheet(context.Background(), "four objects", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	cuts, err := svc.CutSheet(path, 4)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("应 ErrCountMismatch: %v", err)
	}
	var cm *cutout.CountMismatchError
	if !errors.As(err, &cm) || cm.Got != 3 || cm.Want != 4 {
		t.Fatalf("结构化错误 = %v", err)
	}
	if len(cuts) != 3 {
		t.Fatalf("salvage 应返回 3 件已切合法件, got %d", len(cuts))
	}
	for i, c := range cuts {
		img, err := png.Decode(bytes.NewReader(c.PNG))
		if err != nil {
			t.Fatalf("cuts[%d] 非 PNG: %v", i, err)
		}
		if img.Bounds().Dx() < 10 {
			t.Fatalf("cuts[%d] 尺寸异常 = %v", i, img.Bounds())
		}
	}
	// 全透明废图 → 无可用产出：nil 件 + ErrCountMismatch。
	blank := filepath.Join(dir, "blank.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blank, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if cuts, err := svc.CutSheet(blank, 4); !errors.Is(err, ErrCountMismatch) || cuts != nil {
		t.Fatalf("全透明废图应 nil 件+错误: cuts=%d err=%v", len(cuts), err)
	}
}

// BuildProjectDoc：抠图产物 manifest + 模板 → 可 applyProject 的 JSON。
func TestBuildProjectDocEndToEnd(t *testing.T) {
	f := newFakeHiapi(t, sheetFixture())
	dir := t.TempDir()
	svc := fastSheetService(newFakeClient(t, f, ""), dir)
	path, err := svc.GenerateSheet(context.Background(), "four objects", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	cuts, err := svc.CutSheet(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	faces := []string{"left", "left", "left", "floor"}
	var sb strings.Builder
	sb.WriteString(`{"taskId":"01JT","templateId":"room_shell_B","status":"done","stickers":[`)
	for i, c := range cuts {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(fmt.Sprintf(`{"id":"%s-0%d","face":"%s","index":%d,"status":"ok","wpx":%d,`+
			`"file":"/uploads/gen/01JT/stickers/%s-0%d.png"}`, faces[i], i+1, faces[i], i+1, c.Wpx, faces[i], i+1))
	}
	sb.WriteString(`]}`)

	tpl := `{
		"id":"room_shell_B",
		"background":{"src":"/templates/room_shell_B/shell.png","x":0,"y":0,"w":1280,"h":720,"crop":[93.6,24,951.6,805]},
		"points":{
			"pInnerTop":{"x":537.5,"y":-8.6},"pInnerBottom":{"x":539.6,"y":238.3},
			"pOuterLeftTop":{"x":219.8,"y":161},"pOuterLeftBottom":{"x":220.9,"y":475.5},
			"pOuterRightTop":{"x":1060.2,"y":147},"pOuterRightBottom":{"x":1060.2,"y":445.4},
			"pNearCenter":{"x":703.9,"y":711.6}}}`

	pds := ProjectDocService{}
	doc, err := pds.BuildProjectDoc([]byte(sb.String()), []byte(tpl))
	if err != nil {
		t.Fatalf("BuildProjectDoc: %v", err)
	}
	s := string(doc)
	// 4 件全上架；floor 件映射 decal + mountType floor。
	if !strings.Contains(s, `"id":"left-01"`) || !strings.Contains(s, `"id":"floor-04"`) {
		t.Fatalf("资产缺失: %s", s)
	}
	if !strings.Contains(s, `"renderMode":"decal","mountType":"floor"`) {
		t.Fatalf("floor 件应映射 decal: %s", s)
	}
	if !strings.Contains(s, `"schemaVersion":4`) || !strings.Contains(s, `"pNearCenter"`) {
		t.Fatalf("scene 不符: %s", s)
	}
	// 空输入 → ErrInvalid。
	if _, err := pds.BuildProjectDoc(nil, []byte(tpl)); err == nil {
		t.Fatal("空 manifest 应报错")
	}
	if _, err := pds.BuildProjectDoc([]byte(sb.String()), nil); err == nil {
		t.Fatal("空模板应报错")
	}
}

// 提交持续失败（404 文本响应 → 非 JSON）→ 重试 6 次后上抛。
func TestGenerateSheetSubmitFailure(t *testing.T) {
	f := newFakeHiapi(t, sheetFixture())
	c := hiapi.NewClient(hiapi.Config{
		APIKey: "k", BaseURL: f.srv.URL + "/v1/none",
		Pace: time.Millisecond, RetryDelay: time.Millisecond,
	})
	svc := fastSheetService(c, t.TempDir())
	if _, err := svc.GenerateSheet(context.Background(), "p", nil, ""); err == nil {
		t.Fatal("持续失败应报错")
	}
}

// Client 未注入 → 大声失败。
func TestGenerateSheetNoClient(t *testing.T) {
	svc := SheetService{}
	if _, err := svc.GenerateSheet(context.Background(), "p", nil, ""); err == nil {
		t.Fatal("无 Client 应报错")
	}
}

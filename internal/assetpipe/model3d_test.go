package assetpipe

import (
	"context"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

// fakeGen 是假供应商：把种子图内容拷成 "GLB"，并记录被调用的次数。
type fakeGen struct {
	calls int
	fail  map[string]bool // id → 是否失败
}

func (f *fakeGen) Generate(_ context.Context, seed, dst string) error {
	f.calls++
	b, _ := os.ReadFile(seed)
	id := filepath.Base(dst)
	if f.fail[id] {
		return errors.New("供应商拒绝")
	}
	return os.WriteFile(dst, append([]byte("GLB:"), b...), 0o644)
}
func (f *fakeGen) Name() string { return "fake" }

func seedPNG(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := writePNG(p, solidItem(20, 20, color.NRGBA{255, 0, 0, 255})); err != nil {
		t.Fatal(err)
	}
	return p
}

// 未接入供应商 → 明确报 ErrNo3DGenerator，而不是悄悄成功。
func TestStepDFailsWithoutGenerator(t *testing.T) {
	r := NewRun(filepath.Join(t.TempDir(), "run"))
	dir := t.TempDir()
	seed := seedPNG(t, dir, "a.png")
	_, err := r.StepD(context.Background(), nil, []string{seed}, []string{"a"})
	if !errors.Is(err, ErrNo3DGenerator) {
		t.Fatalf("未接入供应商应报 ErrNo3DGenerator, got %v", err)
	}
}

// 正常生成：每件产出种子图（白底）+ GLB + 登记。
func TestStepDGeneratesAndRecords(t *testing.T) {
	r := NewRun(filepath.Join(t.TempDir(), "run"))
	dir := t.TempDir()
	a, b := seedPNG(t, dir, "a.png"), seedPNG(t, dir, "b.png")
	gen := &fakeGen{}
	recs, err := r.StepD(context.Background(), gen, []string{a, b}, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || gen.calls != 2 {
		t.Fatalf("应生成 2 件, calls=%d recs=%d", gen.calls, len(recs))
	}
	for _, rec := range recs {
		if !existsNonEmpty(rec.Model) {
			t.Errorf("GLB 不存在: %s", rec.Model)
		}
		if rec.Provider != "fake" {
			t.Errorf("provider = %s", rec.Provider)
		}
	}
	// 登记文件存在且可读回。
	if !existsNonEmpty(r.PathFor(StepD, "models.json")) {
		t.Fatal("models.json 未落盘")
	}
	// 种子图必须是不透明白底（透明底在供应商那里可能被当成黑色）。
	seed, err := LoadImage(recs[0].Seed)
	if err != nil {
		t.Fatal(err)
	}
	if a := seed.NRGBAAt(0, 0).A; a != 255 {
		t.Errorf("种子图角 alpha = %d, want 255", a)
	}
	if c := seed.NRGBAAt(0, 0); c.R != 255 || c.G != 255 || c.B != 255 {
		t.Errorf("种子图背景应为纯白, got %v", c)
	}
}

// 断点续跑：已成功且 GLB 仍在的件不再提交（图生 3D 按件计费）。
func TestStepDResumesWithoutRegenerating(t *testing.T) {
	r := NewRun(filepath.Join(t.TempDir(), "run"))
	dir := t.TempDir()
	a, b := seedPNG(t, dir, "a.png"), seedPNG(t, dir, "b.png")
	gen := &fakeGen{fail: map[string]bool{"b.glb": true}}
	// 第一次：a 成功，b 失败。
	_, err := r.StepD(context.Background(), gen, []string{a, b}, []string{"a", "b"})
	if err == nil {
		t.Fatal("b 失败时应报错")
	}
	if gen.calls != 2 {
		t.Fatalf("第一次应调用 2 次, got %d", gen.calls)
	}
	// 第二次：a 已登记且 GLB 在 → 跳过；只重做 b。
	gen.fail["b.glb"] = false
	recs, err := r.StepD(context.Background(), gen, []string{a, b}, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if gen.calls != 3 {
		t.Fatalf("断点续跑应只重做 b（总调用 3 次）, got %d", gen.calls)
	}
	if len(recs) != 2 {
		t.Fatalf("登记应有 2 条, got %d", len(recs))
	}
	if recs[0].ID != "a" || recs[1].ID != "b" {
		t.Errorf("登记顺序/内容不对: %+v", recs)
	}
}

// 失败时返回已完成的登记（部分成功不丢）。
func TestStepDKeepsCompletedOnFailure(t *testing.T) {
	r := NewRun(filepath.Join(t.TempDir(), "run"))
	dir := t.TempDir()
	a, b := seedPNG(t, dir, "a.png"), seedPNG(t, dir, "b.png")
	gen := &fakeGen{fail: map[string]bool{"b.glb": true}}
	recs, err := r.StepD(context.Background(), gen, []string{a, b}, []string{"a", "b"})
	if err == nil {
		t.Fatal("应报错")
	}
	if len(recs) != 1 || recs[0].ID != "a" {
		t.Fatalf("失败时应返回已完成的 a, got %+v", recs)
	}
}

// seeds 与 ids 数量不一致 → 报错（防错位登记）。
func TestStepDLengthMismatch(t *testing.T) {
	r := NewRun(filepath.Join(t.TempDir(), "run"))
	dir := t.TempDir()
	a := seedPNG(t, dir, "a.png")
	if _, err := r.StepD(context.Background(), &fakeGen{}, []string{a}, []string{"a", "b"}); err == nil {
		t.Fatal("数量不一致应报错")
	}
}

func TestFlattenOnWhite(t *testing.T) {
	// 10×10，中间 4×4 不透明红，其余透明。
	src := solidItem(10, 10, color.NRGBA{255, 0, 0, 255})
	out := FlattenOnWhite(src)
	if a := out.NRGBAAt(0, 0).A; a != 255 {
		t.Errorf("透明处应变成不透明白, alpha=%d", a)
	}
}

package detrim

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// 合成图：8×8 奶油底（#f7f1e5）+ 中央 2×2 深块（#3a2a1a）。
// 期望：外底全清（60px）、不透明 bbox=中央块、紧裁切=块外扩 DefaultPad（截断到画布）。
func TestDetrimSynthetic(t *testing.T) {
	const w, h = 8, 8
	cream := color.NRGBA{0xf7, 0xf1, 0xe5, 0xff}
	dark := color.NRGBA{0x3a, 0x2a, 0x1a, 0xff}
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.SetNRGBA(x, y, cream)
		}
	}
	for y := 3; y <= 4; y++ {
		for x := 3; x <= 4; x++ {
			src.SetNRGBA(x, y, dark)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}

	same, tight, res, err := Detrim(buf.Bytes(), 0)
	if err != nil {
		t.Fatalf("Detrim: %v", err)
	}
	if res.Cleared != w*h-4 {
		t.Errorf("cleared = %d, want %d", res.Cleared, w*h-4)
	}
	if res.BBox != (image.Rect(3, 3, 5, 5)) {
		t.Errorf("bbox = %v, want (3,3)-(5,5)", res.BBox)
	}

	// 同框版：尺寸不变；外底 alpha=0、内块 alpha=255。
	dec, err := png.Decode(bytes.NewReader(same))
	if err != nil {
		t.Fatal(err)
	}
	if got := dec.Bounds(); got != image.Rect(0, 0, w, h) {
		t.Errorf("same-canvas bounds = %v, want 0,0-%d,%d", got, w, h)
	}
	if a := dec.At(0, 0).(color.NRGBA).A; a != 0 {
		t.Errorf("corner alpha = %d, want 0", a)
	}
	if a := dec.At(3, 3).(color.NRGBA).A; a != 255 {
		t.Errorf("inner alpha = %d, want 255", a)
	}

	// 紧裁切版：2×2 块外扩 DefaultPad 后被画布截断为 8×8 全幅。
	dec, err = png.Decode(bytes.NewReader(tight))
	if err != nil {
		t.Fatal(err)
	}
	if got := dec.Bounds().Dx(); got != w {
		t.Errorf("tight width = %d, want %d（被画布截断）", got, w)
	}
}

// 全图为外底时必须报错（防御：风格壳意外整图纯色时 fail-fast，不产出空壳）。
func TestDetrimAllBackground(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	cream := color.NRGBA{0xf7, 0xf1, 0xe5, 0xff}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			src.SetNRGBA(x, y, cream)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := Detrim(buf.Bytes(), 0); err == nil {
		t.Fatal("want error for all-background image, got nil")
	}
}

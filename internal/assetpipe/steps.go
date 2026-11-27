package assetpipe

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"path/filepath"

	"myproduct/internal/providers/hiapi"
)

// 各步骤的入口函数。每个函数：产物已存在则直接返回（幂等）；否则算提示词 →
// 组断点 key → 调通道 → 落盘。同一步骤可以反复重跑，不会重复计费。
//
// AI 步骤的约定：
//   - aspect：A1/A2/A3 用 4:3（房间画幅）；B1/F1 用 3:2（3×2 宫格）
//   - background：全部 "auto"（B1/F1 要求纯白底，由提示词保证）

// StepA1 渲染参数化白模，落 <run>/a1/shell-white.png。纯算法，不调 AI。
func (r *Run) StepA1(p ShellParams) (string, error) {
	dir, err := r.StepDir(StepA1)
	if err != nil {
		return "", err
	}
	// 白模是透明底；喂给 i2i 前压成不透明——透明 PNG 在通道里可能被当成黑色。
	img := RenderShell(p)
	opaque := image.NewNRGBA(image.Rect(0, 0, img.Rect.Dx(), img.Rect.Dy()))
	draw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.NRGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(opaque, opaque.Bounds(), img, image.Point{}, draw.Over)
	out := filepath.Join(dir, "shell-white.png")
	if err := writePNG(out, opaque); err != nil {
		return "", err
	}
	return out, nil
}

// StepA2 生成风格底图（白模 → 风格化空房间），落 <run>/a2/shell-styled.png。
func (r *Run) StepA2(ctx context.Context, client *hiapi.Client, t *Theme, whiteShell string) (string, error) {
	dir, err := r.StepDir(StepA2)
	if err != nil {
		return "", err
	}
	prompt := PromptA2(t)
	refs := []string{whiteShell}
	out := filepath.Join(dir, "shell-styled.png")
	_, _, err = Generate(ctx, client, r, GenRequest{
		Key: taskKey(StepA2, prompt, refs), Prompt: prompt, Refs: refs,
		Aspect: "4:3", Background: "auto", Out: out,
	})
	return out, err
}

// StepA3 生成满摆场景（A2 + 主题 → 摆满的房间），落 <run>/a3/scene.png。
//
// 摆哪些件由 AI 根据主题决定——这里不传物品清单，场景里有什么由 B0 看图认出。
func (r *Run) StepA3(ctx context.Context, client *hiapi.Client, t *Theme, styledShell string) (string, error) {
	dir, err := r.StepDir(StepA3)
	if err != nil {
		return "", err
	}
	prompt := PromptA3(t)
	refs := []string{styledShell}
	out := filepath.Join(dir, "scene.png")
	_, _, err = Generate(ctx, client, r, GenRequest{
		Key: taskKey(StepA3, prompt, refs), Prompt: prompt, Refs: refs,
		Aspect: "4:3", Background: "auto", Out: out,
	})
	return out, err
}

// StepB1 生成一张白底宫格：从场景里取出指定的几件，落 <run>/b1/sheet-<n>.png。
//
// n 是这张宫格的序号；同一序号重跑幂等。items 是 B0 盘点出的件，≤6 件。
func (r *Run) StepB1(ctx context.Context, client *hiapi.Client, scene string, n int, items []SceneItem) (string, error) {
	if len(items) == 0 {
		return "", fmt.Errorf("assetpipe: B1 第 %d 张没有物品", n)
	}
	if len(items) > 6 {
		return "", fmt.Errorf("assetpipe: B1 第 %d 张有 %d 件，超过 6", n, len(items))
	}
	dir, err := r.StepDir(StepB1)
	if err != nil {
		return "", err
	}
	prompt := PromptB1(items)
	refs := []string{scene}
	out := filepath.Join(dir, fmt.Sprintf("sheet-%02d.png", n))
	_, _, err = Generate(ctx, client, r, GenRequest{
		Key: taskKey(StepB1, prompt, refs), Prompt: prompt, Refs: refs,
		Aspect: "3:2", Background: "auto", Out: out,
	})
	return out, err
}

// StepF1 风格化一张 3D 拼图，落 <run>/f1/sheet-styled-<n>.png。
//
// styleRef 是风格参考图路径（通常是 A2 的风格底图或同主题已定稿的件）。
// retry>0 给提示词追加变体后缀：语义不变，taskKey 变化 → hiapi 建新任务
// 而不是幂等复用旧任务（同输入必同输出，不换 key 的重试是无效重试）。
func (r *Run) StepF1(ctx context.Context, client *hiapi.Client, t *Theme, sheet, styleRef string, n, retry int) (string, error) {
	dir, err := r.StepDir(StepF1)
	if err != nil {
		return "", err
	}
	prompt := PromptF1(t)
	if retry > 0 {
		prompt = fmt.Sprintf("%s\n(variation %d)", prompt, retry)
	}
	refs := []string{sheet, styleRef}
	// 重试版另存（-rN 后缀），两次尝试都保留——择优后手工定稿。
	out := filepath.Join(dir, fmt.Sprintf("sheet-styled-%02d.png", n))
	if retry > 0 {
		out = filepath.Join(dir, fmt.Sprintf("sheet-styled-%02d-r%d.png", n, retry))
	}
	_, _, err = Generate(ctx, client, r, GenRequest{
		Key: taskKey(StepF1, prompt, refs), Prompt: prompt, Refs: refs,
		Aspect: "3:2", Background: "auto", Out: out,
	})
	return out, err
}

// PathFor 返回某步骤产物的路径（不创建）。
func (r *Run) PathFor(step Step, name string) string {
	return r.Path(string(step), name)
}

// Exists 报告路径存在且非空。
func Exists(p string) bool { return existsNonEmpty(p) }

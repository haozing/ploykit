package main

import (
	"context"

	"myproduct/internal/pipeline"
	"myproduct/internal/sticker"
)

// pipelineAdapters 把 internal/pipeline（内部组合 internal/providers/hiapi）的
// 真实现适配到 sticker 域的三个端口（docs/09 §5.1 的 TODO(integrate) 落点）。
// 三个端口方法都委托同一份 SheetService/ProjectDocService 值——结构体零状态，
// 复制开销可忽略。
type pipelineAdapters struct {
	sheets pipeline.SheetService
	docs   pipeline.ProjectDocService
}

// GenerateSheet 实现 sticker.SheetGenerator：hiapi 提交 + 轮询 + 下载。
// dedupeKey 透传（2026-11-07 端口契约）：非空 = 断点续跑键（重 roll/重试/单件
// 补采各传新键，进程重启同键复用既有 hiapi 任务，不重复计费）；空串 = 旧
// hash(prompt+refs) 语义。internal/pipeline 侧按同一契约提供第 4 参。
func (a pipelineAdapters) GenerateSheet(ctx context.Context, promptText string, refImages []string, dedupeKey string) (string, error) {
	return a.sheets.GenerateSheet(ctx, promptText, refImages, dedupeKey)
}

// CutSheet 实现 sticker.StickerCutter：alpha 预处理 + 连通域抠图 + 件数校验
// （件数不符透传 pipeline.ErrCountMismatch，编排层按该张重 roll 处理）。
func (a pipelineAdapters) CutSheet(pngPath string, expected int) ([]sticker.CutSticker, error) {
	cuts, err := a.sheets.CutSheet(pngPath, expected)
	if err != nil {
		return nil, err
	}
	out := make([]sticker.CutSticker, len(cuts))
	for i, c := range cuts {
		out[i] = sticker.CutSticker{PNG: c.PNG, Wpx: c.Wpx}
	}
	return out, nil
}

// BuildProjectDoc 实现 sticker.ProjectDocBuilder：manifest + 模板 JSON →
// 编辑器 applyProject 可直接消费的 ProjectDoc。
func (a pipelineAdapters) BuildProjectDoc(manifestJSON, templateJSON []byte) ([]byte, error) {
	return a.docs.BuildProjectDoc(manifestJSON, templateJSON)
}

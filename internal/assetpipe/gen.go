package assetpipe

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"

	"myproduct/internal/providers/hiapi"
)

// AI 调用共用层。A2 / A3 / B1 / F1 都是「参考图 + 提示词 → 一张图」，差别
// 只在参考图数量、宽高比和提示词。
//
// 通道复用线上 hiapi 客户端（internal/providers/hiapi）：限流 6s、重试 ×6、
// curl 兜底、EnsureTask 断点续跑。这里不重新实现通道逻辑。

// GenRequest 是一次「参考图 → 图」请求。
type GenRequest struct {
	// Key 是断点续跑键。同一 run 目录下同 key 不会重复提交（重启不重复计费），
	// 所以 key 必须随输入变化：提示词或参考图变了就换 key。
	Key string
	// Prompt 是提示词。
	Prompt string
	// Refs 是参考图路径（按语义顺序：第 1 张通常是底图/形状源）。
	Refs []string
	// Aspect 是宽高比（"4:3" / "3:2" / "1:1"）。
	Aspect string
	// Background 传给通道的 background（"auto" / "transparent"）。
	Background string
	// Out 是产物落盘路径。已存在且非空则直接复用，不再提交。
	Out string
}

// Generate 执行一次生成：产物已存在则跳过；否则提交 → 等待 → 下载。
//
// 返回 (产物路径, 是否本次新生成, error)。
func Generate(ctx context.Context, client *hiapi.Client, run *Run, req GenRequest) (string, bool, error) {
	if existsNonEmpty(req.Out) {
		return req.Out, false, nil
	}
	if client == nil {
		return "", false, fmt.Errorf("assetpipe: 未配置 AI 通道（HIAPI_API_KEY）")
	}
	if req.Aspect == "" {
		req.Aspect = "4:3"
	}
	if req.Background == "" {
		req.Background = "auto"
	}
	if len(req.Refs) == 0 {
		// 无参考图 = t2i。
		id, err := client.EnsureTask(ctx, req.Key, hiapi.KindT2I, req.Prompt, nil, req.Aspect, req.Background, "")
		if err != nil {
			return "", false, fmt.Errorf("assetpipe: 提交失败 %s: %w", req.Key, err)
		}
		return waitDownload(ctx, client, run, id, req.Out)
	}
	id, err := client.EnsureTask(ctx, req.Key, hiapi.KindI2I, req.Prompt, req.Refs, req.Aspect, req.Background, "")
	if err != nil {
		return "", false, fmt.Errorf("assetpipe: 提交失败 %s: %w", req.Key, err)
	}
	return waitDownload(ctx, client, run, id, req.Out)
}

func waitDownload(ctx context.Context, client *hiapi.Client, run *Run, id, out string) (string, bool, error) {
	task, err := client.Wait(ctx, id, hiapi.PollTimeout, hiapi.PollInterval)
	if err != nil {
		return "", false, fmt.Errorf("assetpipe: 任务 %s 未成功: %w", id, err)
	}
	if task.OutputURL == "" {
		return "", false, fmt.Errorf("assetpipe: 任务 %s 成功但无输出 URL", id)
	}
	if err := client.Download(ctx, task.OutputURL, out); err != nil {
		return "", false, fmt.Errorf("assetpipe: 下载失败: %w", err)
	}
	return out, true, nil
}

// AIClient 是 AI 通道客户端的类型别名（线上 hiapi 客户端）。
type AIClient = hiapi.Client

// NewAIClient 从环境变量构造通道客户端，断点清单落在 run 目录。
func (r *Run) NewAIClient() (*hiapi.Client, error) {
	c, err := hiapi.NewFromEnv(r.TasksManifest())
	if err != nil {
		return nil, err
	}
	return c, nil
}

// existsNonEmpty 报告路径存在且非空。
func existsNonEmpty(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Size() > 0
}

// taskKey 生成断点续跑键。
//
// 键必须随**输入**变化：hiapi 的 EnsureTask 按 key 复用已提交的任务，若 key 只用
// 步骤名（如 "a3"），改了提示词或清单后重跑会复用旧任务——拿到的是改之前的图。
// 所以把参考图内容哈希 + 提示词哈希都揉进 key：输入一变，key 就变，自动重新提交。
func taskKey(step Step, prompt string, refs []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "step=%s\n", step)
	for _, r := range refs {
		b, err := os.ReadFile(r)
		if err != nil {
			// 参考图读不到：把路径写进 key，让后续 Submit 阶段报出真实错误。
			fmt.Fprintf(h, "ref=%s;ERR\n", r)
			continue
		}
		sum := sha256.Sum256(b)
		fmt.Fprintf(h, "ref=%x\n", sum)
	}
	fmt.Fprintf(h, "prompt=%s", prompt)
	return fmt.Sprintf("%s-%x", step, h.Sum(nil)[:8])
}

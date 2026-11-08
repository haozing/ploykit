package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"myproduct/internal/providers/hiapi"
)

// StyleService 是 docs/10 v2 §3 的 S0 风格壳 / S2 风格样本生图服务：hiapi i2i
// （参考图 + 可指定 aspect/background）+ 提交/轮询/下载。与 SheetService 的
// 差异只有两点：aspect/background 逐次传入（宫格主链固定 1:1/transparent，
// 风格壳 4:3/auto、样本 1:1/transparent）；断点键独立命名空间（style-shell: /
// style-sample: 前缀），与宫格任务互不复用。
//
// 依赖注入与 SheetService 相同：Client 构造注入，测试可换 httptest fake server。
type StyleService struct {
	Client       *hiapi.Client
	WorkDir      string
	Log          *slog.Logger // 可选；nil 用 slog.Default()
	PollInterval time.Duration
	PollTimeout  time.Duration
}

// GenerateStyleImage 提交一次 i2i 生图并等待完成，下载为本地 PNG 临时文件
// 返回。refImages 语义与 SheetService 一致（http(s)://、data: 透传，本地路径
// 转 data URI）；dedupeKey 非空走 EnsureTask 断点续跑（同键复用既有 hiapi
// 任务，进程重启不重复计费）。产物归调用方所有，清理由调用方负责。
func (s StyleService) GenerateStyleImage(ctx context.Context, prompt string, refImages []string,
	aspect, background, dedupeKey string) (string, error) {
	log := s.log()
	start := time.Now()
	if s.Client == nil {
		return "", fmt.Errorf("pipeline: StyleService.Client 未注入")
	}
	if aspect == "" {
		aspect = hiapi.DefaultAspect
	}
	if background == "" {
		background = hiapi.DefaultBackground
	}
	var taskID string
	var err error
	if dedupeKey != "" {
		taskID, err = s.Client.EnsureTask(ctx, "style-"+styleKeyHash(dedupeKey), hiapi.KindI2I,
			prompt, refImages, aspect, background, "")
	} else {
		taskID, err = s.Client.Submit(ctx, hiapi.KindI2I, prompt, refImages, aspect, background, "")
	}
	if err != nil {
		log.Warn("pipeline.style.submit_failed", "dedupe_key", dedupeKey,
			"dur_ms", time.Since(start).Milliseconds(), "err", err.Error())
		return "", fmt.Errorf("pipeline: 提交风格生图失败: %w", err)
	}
	log.Info("pipeline.style.submitted", "task_id", taskID, "dedupe_key", dedupeKey)
	interval, timeout := s.PollInterval, s.PollTimeout
	if interval <= 0 {
		interval = hiapi.PollInterval
	}
	if timeout <= 0 {
		timeout = hiapi.PollTimeout
	}
	task, err := s.Client.Wait(ctx, taskID, timeout, interval)
	if err != nil {
		log.Warn("pipeline.style.wait_failed", "dur_ms", time.Since(start).Milliseconds(), "err", err.Error())
		return "", fmt.Errorf("pipeline: 等待风格生图失败(%s): %w", taskID, err)
	}
	if task.OutputURL == "" {
		return "", fmt.Errorf("pipeline: 任务 %s 成功但缺结果 URL", taskID)
	}
	workDir := s.WorkDir
	if workDir == "" {
		workDir = os.TempDir()
	}
	dst := filepath.Join(workDir, "style-"+taskID+".png")
	if err := s.Client.Download(ctx, task.OutputURL, dst); err != nil {
		log.Warn("pipeline.style.download_failed", "task_id", taskID, "err", err.Error())
		return "", fmt.Errorf("pipeline: 下载风格图失败: %w", err)
	}
	log.Info("pipeline.style.done", "task_id", taskID, "dedupe_key", dedupeKey,
		"dur_ms", time.Since(start).Milliseconds())
	return dst, nil
}

// styleKeyHash 断点键 → 短哈希（与 sheetKey 同款截断；风格键与宫格键共用
// 形状但 "style-" 前缀隔离命名空间，互不复用）。
func styleKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:16]
}

func (s StyleService) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

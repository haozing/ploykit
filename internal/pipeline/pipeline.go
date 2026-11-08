// Package pipeline 是 AI 生成管线对 sticker 域暴露的 façade：prompt 构造、
// alpha 后处理/探针、连通域抠图、ProjectDoc 组装与唯一 AI 通道（hiapi）在此
// 组合。sticker 域只 import 本包与各子包的纯函数层，不直接触碰通道细节。
//
// 依赖注入：SheetService 持有 *hiapi.Client（构造函数注入），测试可换
// httptest fake server 指向的客户端。
package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"

	"myproduct/internal/pipeline/cutout"
	"myproduct/internal/pipeline/projectdoc"
	"myproduct/internal/pipeline/prompt"
	"myproduct/internal/providers/hiapi"
)

// ErrCountMismatch 件数校验失败哨兵（cutout 包所有，façade 转发）。
// 用法：errors.Is(err, pipeline.ErrCountMismatch)。
var ErrCountMismatch = cutout.ErrCountMismatch

// StickerCut 单件抠图产物。
type StickerCut struct {
	PNG []byte // 透明贴纸 PNG（bbox+pad / erode / 羽化后）
	Wpx int    // 估计默认显示宽（设计 px）
}

// SheetService 单张宫格生成 + 抠图服务。
//
// 字段说明：
//   - Client：hiapi 通道客户端（注入，便于 fake）；
//   - WorkDir：宫格 PNG 下载目录，缺省 os.TempDir()；
//   - Aspect/Background/Quality：透传 hiapi 的 input 参数，缺省 "1:1" /
//     "transparent" / ""（与老管线一致）；
//   - PollInterval/PollTimeout：轮询节奏，缺省 hiapi.PollInterval(10s) /
//     hiapi.PollTimeout(600s)（开发文档 §5.5），可注入缩短（仅测试）。
type SheetService struct {
	Client       *hiapi.Client
	WorkDir      string
	Log          *slog.Logger // 可选；nil 用 slog.Default()——submit/wait/download 追踪
	Aspect       string
	Background   string
	Quality      string
	PollInterval time.Duration
	PollTimeout  time.Duration
}

// NewSheetService 以注入的 hiapi 客户端构造服务。
func NewSheetService(c *hiapi.Client) *SheetService {
	return &SheetService{Client: c}
}

// sheetKey 断点续跑键：dedupeKey 非空 → hash(dedupeKey) 前缀（键短，与
// prompt/参考图内容解耦——重 roll 换 key 即换任务，不复用旧废图）；空串 →
// 退回旧 hash(prompt+refs)——同参数重跑自动复用已提交的 hiapi 任务
// （EnsureTask 语义），进程重启不重复计费。同 key 复用同 taskId。
func sheetKey(promptText string, refImages []string, dedupeKey string) string {
	if dedupeKey != "" {
		sum := sha256.Sum256([]byte(dedupeKey))
		return "sheet-" + hex.EncodeToString(sum[:])[:16]
	}
	h := sha256.New()
	h.Write([]byte(promptText))
	h.Write([]byte{0})
	for _, r := range refImages {
		h.Write([]byte(r))
		h.Write([]byte{0})
	}
	return "sheet-" + hex.EncodeToString(h.Sum(nil))[:16]
}

// GenerateSheet 走 hiapi 提交 + 等待 + 下载，返回落盘的宫格 PNG 路径。
// refImages 为参考图（本地路径 → data URI；http(s)://、data: 透传）；给出
// 即走 i2i（风格锁主链），否则 t2i。提交经全局 pace（1 次/6s）与 manifest
// 断点续跑（同 dedupeKey 复用既有 taskId；dedupeKey 为空退回
// hash(prompt+参考图) 旧键）。
//
// dedupeKey 语义（sticker.SheetGenerator 契约）：调用方（sticker 引擎）为每张
// 宫格给稳定键（如 face+sheetNo+attempt）——同键重跑续用同任务（崩溃恢复不
// 重复计费）；件数不符重 roll 时换键（attempt+1）强制新提交。
//
// 产物所有权：返回的 PNG 临时文件归调用方所有，清理由 sticker 引擎负责，
// 本管线侧不删（调用方可能在重试/补采间继续读该文件）。
func (s SheetService) GenerateSheet(ctx context.Context, prompt string, refImages []string,
	dedupeKey string) (pngPath string, err error) {
	if s.Client == nil {
		return "", fmt.Errorf("pipeline: SheetService.Client 未注入")
	}
	kind := hiapi.KindT2I
	if len(refImages) > 0 {
		kind = hiapi.KindI2I
	}
	log := s.log()
	refImages = refDataURIs(refImages, s.log())
	start := time.Now()
	taskID, err := s.Client.EnsureTask(ctx, sheetKey(prompt, refImages, dedupeKey), kind, prompt,
		refImages, s.Aspect, s.Background, s.Quality)
	if err != nil {
		log.Warn("pipeline.sheet.submit_failed", "dedupe_key", dedupeKey, "dur_ms", time.Since(start).Milliseconds(), "err", err.Error())
		return "", fmt.Errorf("pipeline: 提交宫格生成失败: %w", err)
	}
	log.Info("pipeline.sheet.submitted", "task_id", taskID, "kind", string(kind), "refs", len(refImages), "dedupe_key", dedupeKey)
	interval, timeout := s.PollInterval, s.PollTimeout
	if interval <= 0 {
		interval = hiapi.PollInterval
	}
	if timeout <= 0 {
		timeout = hiapi.PollTimeout
	}
	task, err := s.Client.Wait(ctx, taskID, timeout, interval)
	if err != nil {
		log.Warn("pipeline.sheet.wait_failed", "task_id", taskID, "dur_ms", time.Since(start).Milliseconds(), "err", err.Error())
		return "", fmt.Errorf("pipeline: 等待宫格生成失败(%s): %w", taskID, err)
	}
	log.Info("pipeline.sheet.done", "task_id", taskID, "dur_ms", time.Since(start).Milliseconds())
	if task.OutputURL == "" {
		return "", fmt.Errorf("pipeline: 任务 %s 成功但缺结果 URL", taskID)
	}
	workDir := s.WorkDir
	if workDir == "" {
		workDir = os.TempDir()
	}
	dst := filepath.Join(workDir, "sheet-"+taskID+".png")
	if err := s.Client.Download(ctx, task.OutputURL, dst); err != nil {
		return "", fmt.Errorf("pipeline: 下载宫格失败: %w", err)
	}
	return dst, nil
}

func (s SheetService) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// refDataURIs 参考图 → data URI，**发送前降采样**（docs/10 §11 网络病灶对策）：
// 大 PNG（如 1.27MB 白膜壳）base64 后 1.7MB，正好踩中本机跨境大包上传病灶——
// 老管线惯例是参考图一律缩到小尺寸（m1_gen.crop_ref 512px）。规则：>512KB 的
// PNG 解码后长边缩至 1024、JPEG q85（体积 ~10-20%）；小图与 http(s)/data: 引用
// 原样透传。风格参考不需要像素精度，此降采样无质量代价。
func refDataURIs(paths []string, log *slog.Logger) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") ||
			strings.HasPrefix(p, "data:") {
			out = append(out, p)
			continue
		}
		if uri, ok := shrinkToDataURI(p, log); ok {
			out = append(out, uri)
			continue
		}
		out = append(out, p)
	}
	return out
}

func shrinkToDataURI(path string, log *slog.Logger) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	if len(b) <= 512*1024 {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b), true
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return "", false
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	scale := 1024.0 / float64(max(w, h))
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	if dw < 1 || dh < 1 {
		return "", false
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return "", false
	}
	log.Info("pipeline.ref_shrunk", "path", filepath.ToSlash(path), "orig_bytes", len(b), "sent_bytes", buf.Len())
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), true
}

// CutSheet 读取宫格 PNG 跑最简抠图（alpha 标准化 → 二值化 → 连通域 →
// speck 过滤 → 件数校验 → 逐件裁切+羽化），返回逐件 PNG。件数不符返回
// errors.Is(err, ErrCountMismatch) 为真的错误（该张重 roll 信号），**同时**
// 返回已切出的合法件（salvage 契约，sticker.ports.go：上层按 missing 挽回，
// 不再整张丢弃）；无可用产出（如全透明废图）时切片为 nil。
func (s SheetService) CutSheet(pngPath string, expected int) ([]StickerCut, error) {
	f, err := os.Open(pngPath)
	if err != nil {
		return nil, fmt.Errorf("pipeline: 读宫格失败: %w", err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("pipeline: 宫格 PNG 解码失败: %w", err)
	}
	cuts, cerr := cutout.CutSheet(cutout.ToNRGBA(img), expected)
	out := make([]StickerCut, 0, len(cuts))
	for _, c := range cuts {
		var buf bytes.Buffer
		if err := png.Encode(&buf, c.Image); err != nil {
			return nil, fmt.Errorf("pipeline: 贴纸 PNG 编码失败: %w", err)
		}
		out = append(out, StickerCut{PNG: buf.Bytes(), Wpx: c.Wpx})
	}
	if cerr != nil {
		if len(out) == 0 {
			return nil, cerr // 无可用产出（全透明废图等）
		}
		return out, cerr // salvage：合法件 + ErrCountMismatch 组合返回
	}
	return out, nil
}

// ProjectDocService manifest → ProjectDoc 组装服务（无状态）。
type ProjectDocService struct{}

// BuildProjectDoc 组装编辑器可直接 applyProject 消费的 ProjectDoc JSON。
// manifest 形状见开发文档 §5.8/§6；templateJSON 提供壳图/crop/七点几何
// （projectdoc 包文档有 schema）。
func (p ProjectDocService) BuildProjectDoc(manifestJSON, templateJSON []byte) ([]byte, error) {
	if len(bytes.TrimSpace(manifestJSON)) == 0 || len(bytes.TrimSpace(templateJSON)) == 0 {
		return nil, projectdoc.ErrInvalid
	}
	return projectdoc.Build(manifestJSON, templateJSON)
}

// BuildSheetPrompt 宫格主链 prompt（物件清单 + 宫格尾巴 + 排版指令，
// 只用正面措辞）。
func BuildSheetPrompt(items []string, cols, rows int) (string, error) {
	return prompt.BuildSheetPrompt(items, cols, rows)
}

// BuildSinglePrompt 单件补采 prompt（五朝向描述 + 通用尾巴）。
func BuildSinglePrompt(desc, orientation string) (string, error) {
	return prompt.BuildSinglePrompt(desc, orientation)
}

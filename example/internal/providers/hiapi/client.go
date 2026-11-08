// Package hiapi 是工具站唯一的 AI 生成通道客户端（hiapi.ai gpt-image-2.5）。
//
// 逐条移植自老管线 pipeline/providers/client.py（实测固化的通道工程事实）：
//   - POST {BaseURL} 提交任务，body {"model","input":{prompt, aspect_ratio,
//     background, image_urls?}} → data.taskId；
//   - GET {BaseURL}/{id} 轮询 data.status（success/failed），成功后取
//     data.output[0].url 下载（结果 URL 无需鉴权）；
//   - 通道坑（必须原样保留）：
//     1. 连续快速 POST 会被服务端掐断 → 全局提交 pace 默认 6s（x/time/rate
//     在每次提交前限流，等价于老代码 ensure_task 提交后 sleep）；
//     2. 通道间歇性掐连接/空响应/非 JSON → 外层重试 ×6、间隔 8s；
//     3. 提交即落 taskId 断点续跑（EnsureTask + 本地 manifest，进程重启复用
//     已提交任务，不重复计费）。
//
// key 只从环境变量 HIAPI_API_KEY 读取（NewFromEnv）；任何错误/日志路径都绝不
// 携带 key 内容（错误信息只含状态码与响应体截断，响应体来自服务端）。
//
// 双通道（curl.go）：HTTP 层默认走 Go http.Client；连续连接级失败（timeout/
// refused/reset，非 HTTP 状态错误）自动 sticky 降级 curl 子进程（payload 写
// 临时文件 -d @file，client.py:5-9 同款），HIAPI_FORCE_CURL=1 强制全程 curl。
package hiapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// 通道常量（client.py 实测固化值，勿随手改）。
const (
	DefaultBaseURL    = "https://api.hiapi.ai/v1/tasks"
	DefaultModelPref  = "gpt-image-2.5-flare" // 仅开放 flare 的 t2i / i2i
	DefaultPace       = 6 * time.Second       // 连续 POST 最小间隔
	SubmitRetries     = 6                     // 外层重试次数
	RetryDelay        = 8 * time.Second       // 重试间隔
	RequestTimeout    = 180 * time.Second     // 单次提交/查询上限（curl --max-time 180）
	DownloadTimeout   = 120 * time.Second     // 下载上限（curl --max-time 120）
	DefaultAspect     = "1:1"
	DefaultBackground = "transparent"

	// maxErrBody 错误信息里响应体截断长度（client.py:131 同款 300 字符）。
	maxErrBody = 300

	// 轮询节奏（开发文档 §5.5：共享 10s interval / 600s timeout）。
	PollInterval = 10 * time.Second
	PollTimeout  = 600 * time.Second
)

// Kind 提交类型：t2i = text-to-image，i2i = image-to-image。
type Kind string

const (
	KindT2I Kind = "text-to-image"
	KindI2I Kind = "image-to-image"
)

// 通道哨兵错误。
var (
	ErrNoAPIKey    = errors.New("hiapi: HIAPI_API_KEY 未配置")
	ErrNoTaskID    = errors.New("hiapi: 提交响应缺 taskId")
	ErrTaskFailed  = errors.New("hiapi: 任务失败")
	ErrTimeout     = errors.New("hiapi: 轮询超时")
	ErrBadResponse = errors.New("hiapi: 响应格式不符")
	ErrI2INoImage  = errors.New("hiapi: i2i 需要 image_refs")
)

// Config 客户端配置；零值字段取默认。RetryDelay/Pace/Interval 暴露为可注入，
// 仅为单测加速（生产走 Default* 常量）。
type Config struct {
	APIKey       string        // 必填（NewFromEnv 从环境变量读）
	BaseURL      string        // 缺省 DefaultBaseURL
	ModelPrefix  string        // 缺省 DefaultModelPref
	Pace         time.Duration // 全局提交 pace，缺省 6s
	RetryDelay   time.Duration // 外层重试间隔，缺省 8s
	RequestTTL   time.Duration // 单次 HTTP 上限，缺省 180s
	DownloadTTL  time.Duration // 下载上限，缺省 120s
	ManifestPath string        // 断点续跑 manifest 落盘路径；空 = 不落盘
	HTTPClient   *http.Client  // 缺省按 RequestTTL 构造

	// 双通道（curl 兜底，curl.go）：
	ForceCurl     bool   // 强制全程 curl 子进程（NewFromEnv 读 HIAPI_FORCE_CURL=1）
	CurlThreshold int    // Go 通道连续连接级失败降级阈值，缺省 DefaultCurlThreshold(2)
	CurlPath      string // curl 可执行文件路径，缺省 exec.LookPath("curl")
}

// Client hiapi 通道客户端。并发安全：manifest 互斥，pace 限流器天然串行化提交。
type Client struct {
	cfg      Config
	http     *http.Client
	pace     *rate.Limiter
	mu       sync.Mutex
	manifest map[string]ManifestEntry

	chMu    sync.Mutex   // 保护 channel（通道降级状态）
	channel channelState // 双通道运行态（curl.go）
}

// ManifestEntry 断点续跑清单条目（key → taskId）。
type ManifestEntry struct {
	TaskID string `json:"task_id"`
	Kind   string `json:"kind"`
}

// NewClient 构造客户端；manifestPath 指向已有清单时载入（断点续跑）。
func NewClient(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.ModelPrefix == "" {
		cfg.ModelPrefix = DefaultModelPref
	}
	if cfg.Pace <= 0 {
		cfg.Pace = DefaultPace
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = RetryDelay
	}
	if cfg.RequestTTL <= 0 {
		cfg.RequestTTL = RequestTimeout
	}
	if cfg.DownloadTTL <= 0 {
		cfg.DownloadTTL = DownloadTimeout
	}
	if cfg.CurlThreshold <= 0 {
		cfg.CurlThreshold = DefaultCurlThreshold
	}
	if cfg.CurlPath == "" {
		cfg.CurlPath, _ = exec.LookPath("curl") // 找不到留给 curlJSON 报错（惰性）
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: cfg.RequestTTL}
	}
	c := &Client{
		cfg:  cfg,
		http: hc,
		// burst 1：首提立即、后续每 6s 一个令牌——与 client.py 的
		// 「提交后 sleep(pace)」在全局节奏上等价，且不阻塞首次调用。
		pace: rate.NewLimiter(rate.Every(cfg.Pace), 1),
	}
	if cfg.ManifestPath != "" {
		if m, err := loadManifest(cfg.ManifestPath); err == nil {
			c.manifest = m
		} else {
			c.manifest = map[string]ManifestEntry{}
		}
	} else {
		c.manifest = map[string]ManifestEntry{}
	}
	return c
}

// NewFromEnv 从环境变量 HIAPI_API_KEY 构造客户端。key 缺失/空白报
// ErrNoAPIKey（错误信息不含 key 值）。
func NewFromEnv(manifestPath string) (*Client, error) {
	key := strings.TrimSpace(os.Getenv("HIAPI_API_KEY"))
	if key == "" {
		return nil, ErrNoAPIKey
	}
	return NewClient(Config{APIKey: key, ManifestPath: manifestPath, ForceCurl: envForceCurl()}), nil
}

// ---------- 通道错误 ----------

// httpErr 带 HTTP 状态与截断响应体的通道错误（绝不含请求头/key）。conn 标记
// 连接级失败（传输层挂死，curl 兜底通道的降级依据，curl.go isConnLevelError）。
type httpErr struct {
	status int
	body   string
	conn   bool
}

func (e *httpErr) Error() string {
	if e.status == 0 {
		return fmt.Sprintf("hiapi: 通道错误: %s", truncate(e.body))
	}
	return fmt.Sprintf("hiapi: HTTP %d: %s", e.status, truncate(e.body))
}

func truncate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxErrBody {
		return s[:maxErrBody]
	}
	return s
}

// ---------- HTTP 通道（对应 client.py curl_json） ----------

// postJSON 提交 JSON 并解析响应。空响应/传输失败/非 JSON → 按 RetryDelay 重试
// 最多 SubmitRetries 次（client.py:93-104）；服务端返回合法 JSON（含错误体）不重试，
// 交由上层按形状校验（与老代码行为一致）。
func (c *Client) postJSON(ctx context.Context, url string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("hiapi: 序列化提交体失败: %w", err)
	}
	var last error
	for attempt := 1; attempt <= SubmitRetries; attempt++ {
		raw, err := c.roundTrip(ctx, http.MethodPost, url, body)
		if err == nil {
			return raw, nil
		}
		last = err
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.cfg.RetryDelay):
		}
	}
	return nil, fmt.Errorf("hiapi: 连续 %d 次失败: %w", SubmitRetries, last)
}

// getJSON 查询任务 JSON。与 postJSON 同一重试语义（curl_json 共用）。
func (c *Client) getJSON(ctx context.Context, url string) (json.RawMessage, error) {
	var last error
	for attempt := 1; attempt <= SubmitRetries; attempt++ {
		raw, err := c.roundTrip(ctx, http.MethodGet, url, nil)
		if err == nil {
			return raw, nil
		}
		last = err
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.cfg.RetryDelay):
		}
	}
	return nil, fmt.Errorf("hiapi: 连续 %d 次失败: %w", SubmitRetries, last)
}

// roundTrip 双通道分发：强制开关或已 sticky 降级 → curl 子进程（curlJSON）；
// 否则 Go http.Client（goJSON），失败按连接级/非连接级记账（noteGoResult）。
// postJSON/getJSON 的外层重试对两通道语义一致。
func (c *Client) roundTrip(ctx context.Context, method, url string, body []byte) (json.RawMessage, error) {
	if c.cfg.ForceCurl || c.curlActive() {
		return c.curlJSON(ctx, method, url, body)
	}
	raw, err := c.goJSON(ctx, method, url, body)
	c.noteGoResult(ctx, err)
	return raw, err
}

// goJSON Go http.Client 传输（原 roundTrip 直连实现）。错误按连接级分类包装：
// Do 失败与响应体读取中断 = 连接级（conn=true，计降级）；拿到响应后的空响应/
// 非 JSON = HTTP 级（conn=false，不计）；请求构造失败（URL 非法）不计。
func (c *Client) goJSON(ctx context.Context, method, url string, body []byte) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, &httpErr{body: err.Error()}
	}
	// key 只进请求头；任何错误路径都不携带它。
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error 包装的传输层错误：dial refused/reset/超时/TLS 握手挂死等。
		return nil, &httpErr{conn: true, body: err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		// 连接中断（响应体读一半被掐）＝ 连接级。
		return nil, &httpErr{conn: true, status: resp.StatusCode, body: "读响应失败: " + err.Error()}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		// 空响应 = 通道被掐（实测高频故障），可重试；拿到了响应＝ HTTP 级。
		return nil, &httpErr{status: resp.StatusCode, body: "空响应"}
	}
	if !json.Valid(raw) {
		return nil, &httpErr{status: resp.StatusCode, body: "非JSON响应: " + string(raw)}
	}
	// 合法 JSON 原样上交（含 4xx/5xx 错误体）——上层按形状判定，与 client.py 一致。
	_ = resp.StatusCode
	return json.RawMessage(raw), nil
}

// ---------- 任务 API（client.py:119-168） ----------

// submitBody 提交体：{"model","input":{...}}。
type submitBody struct {
	Model string   `json:"model"`
	Input inputArg `json:"input"`
}

type inputArg struct {
	Prompt      string   `json:"prompt"`
	AspectRatio string   `json:"aspect_ratio"`
	Background  string   `json:"background"`
	Quality     string   `json:"quality,omitempty"`
	ImageURLs   []string `json:"image_urls,omitempty"`
}

// Submit 提交一次生成任务并返回 taskId。image_refs 里的 http(s)://、data: 直接
// 透传，其余视为本地文件路径转 data URI（client.py data_uri 移植）。提交前先过
// 全局 pace 限流（1 次/6s）。
func (c *Client) Submit(ctx context.Context, kind Kind, prompt string, imageRefs []string,
	aspect, background, quality string) (string, error) {
	if kind != KindT2I && kind != KindI2I {
		return "", fmt.Errorf("hiapi: 未知 kind %q", kind)
	}
	if kind == KindI2I && len(imageRefs) == 0 {
		return "", ErrI2INoImage
	}
	if aspect == "" {
		aspect = DefaultAspect
	}
	if background == "" {
		background = DefaultBackground
	}
	in := inputArg{Prompt: prompt, AspectRatio: aspect, Background: background, Quality: quality}
	if kind == KindI2I {
		uris := make([]string, 0, len(imageRefs))
		for _, ref := range imageRefs {
			uri, err := ImageRefToURI(ref)
			if err != nil {
				return "", err
			}
			uris = append(uris, uri)
		}
		in.ImageURLs = uris
	}
	if err := c.pace.Wait(ctx); err != nil {
		return "", err
	}
	raw, err := c.postJSON(ctx, c.cfg.BaseURL, submitBody{
		Model: c.cfg.ModelPrefix + "/" + string(kind), Input: in,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Data struct {
			TaskID string `json:"taskId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Data.TaskID == "" {
		return "", fmt.Errorf("%w: %s", ErrNoTaskID, truncate(string(raw)))
	}
	return resp.Data.TaskID, nil
}

// Task 轮询返回的任务快照。
type Task struct {
	ID        string
	Status    string
	OutputURL string
	Raw       json.RawMessage
}

// Get 查询任务状态（client.py get）。
func (c *Client) Get(ctx context.Context, taskID string) (Task, error) {
	raw, err := c.getJSON(ctx, c.cfg.BaseURL+"/"+taskID)
	if err != nil {
		return Task{}, err
	}
	var resp struct {
		Data struct {
			Status string `json:"status"`
			Output []struct {
				URL string `json:"url"`
			} `json:"output"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Data.Status == "" {
		return Task{}, fmt.Errorf("%w: %s", ErrBadResponse, truncate(string(raw)))
	}
	t := Task{ID: taskID, Status: resp.Data.Status, Raw: raw}
	if len(resp.Data.Output) > 0 {
		t.OutputURL = resp.Data.Output[0].URL
	}
	return t, nil
}

// Wait 轮询到 success 返回任务；failed → ErrTaskFailed（带响应截断），超时 →
// ErrTimeout。查询失败不致命（通道抖动继续轮询，client.py:152-155 同款）。
func (c *Client) Wait(ctx context.Context, taskID string, timeout, interval time.Duration) (Task, error) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var lastGetErr error
	for {
		t, err := c.Get(ctx, taskID)
		if err != nil {
			lastGetErr = err // 查询失败不致命，继续轮询
		} else {
			switch t.Status {
			case "success":
				return t, nil
			case "failed":
				return t, fmt.Errorf("%w %s: %s", ErrTaskFailed, taskID, truncate(string(t.Raw)))
			}
		}
		if !time.Now().Before(deadline) {
			if lastGetErr != nil {
				return Task{}, fmt.Errorf("%w(%s): 持续查询失败: %w", ErrTimeout, taskID, lastGetErr)
			}
			return Task{}, fmt.Errorf("%w(%s, %s)", ErrTimeout, taskID, timeout)
		}
		select {
		case <-ctx.Done():
			return Task{}, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// Download 下载生成结果到 dst（结果 URL 无需鉴权）。已有非空文件直接复用
// （断点续跑语义：重启后不重复下载）。空文件/非 200 报错。
func (c *Client) Download(ctx context.Context, url, dst string) error {
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.DownloadTTL)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("hiapi: 下载失败 %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hiapi: 下载失败 %s: HTTP %d", url, resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, resp.Body)
	cerr := f.Close()
	if err != nil {
		return fmt.Errorf("hiapi: 下载失败 %s: %w", url, err)
	}
	if cerr != nil {
		return cerr
	}
	if n == 0 {
		_ = os.Remove(dst)
		return fmt.Errorf("hiapi: 下载失败 %s: 空文件", url)
	}
	return nil
}

// ImageRefToURI 参考图引用 → hiapi image_urls 条目：http(s):// 与 data: 透传，
// 其余按本地文件读入转 data URI（client.py data_uri 移植，MIME 按扩展名）。
func ImageRefToURI(ref string) (string, error) {
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") ||
		strings.HasPrefix(ref, "data:") {
		return ref, nil
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(ref), "."))
	mime := map[string]string{"png": "png", "jpg": "jpeg", "jpeg": "jpeg", "webp": "webp"}[ext]
	if mime == "" {
		mime = "png"
	}
	b, err := os.ReadFile(ref)
	if err != nil {
		return "", fmt.Errorf("hiapi: 读参考图失败: %w", err)
	}
	return "data:image/" + mime + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}

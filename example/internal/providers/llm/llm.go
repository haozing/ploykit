// Package llm 是文本/视觉模型通道（DeepSeek，OpenAI 兼容 /chat/completions）。
// 服务三个角色：S1 规划（纯文本）、S5 识图（文本+宫格图）、未来风格卡文案。
// 与 hiapi 画图通道解耦：不同云、不同密钥（DEEPSEEK_API_KEY）、不同失败域。
//
// 传图纪律（DeepSeek 文档）：图片只能放 user 消息的 content 块（base64 data
// URI，PNG ≤32MiB/张）；system 保持纯文本。单图 token 上限 1024（自动缩放）。
package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// Config 客户端配置；零值字段取默认/环境变量。
type Config struct {
	APIKey     string        // 必填（NewFromEnv 读 DEEPSEEK_API_KEY）
	Log        *slog.Logger  // 可选；nil 用 slog.Default()——调用追踪
	BaseURL    string        // 缺省 https://api.deepseek.com
	Model      string        // 缺省 deepseek-flash（带视觉）
	Timeout    time.Duration // 单次请求上限，缺省 120s
	MaxRetries int           // 传输/5xx 重试次数，缺省 2
	HTTPClient *http.Client
}

// ImagePart 一张待识别/参考图（PNG/JPEG 字节，base64 注入）。
type ImagePart struct {
	PNG []byte
}

// ChatRequest 单轮对话请求：system 纯文本 + user 文本 + 可选图片。
type ChatRequest struct {
	System    string
	User      string
	Images    []ImagePart
	MaxTokens int // 缺省 4096
}

// Client DeepSeek 对话客户端。并发安全（共享 http.Client）。
type Client struct {
	cfg  Config
	http *http.Client
	log  *slog.Logger
}

// NewClient 构造客户端。
func NewClient(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.deepseek.com"
	}
	if cfg.Model == "" {
		cfg.Model = "deepseek-flash"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: cfg.Timeout}
	}
	lg := cfg.Log
	if lg == nil {
		lg = slog.Default()
	}
	return &Client{cfg: cfg, http: hc, log: lg}
}

// ErrNoAPIKey key 缺失哨兵（NewFromEnv）。
var ErrNoAPIKey = errors.New("llm: DEEPSEEK_API_KEY 未配置")

// NewFromEnv 从环境变量构造；key 缺失报 ErrNoAPIKey（不含 key 值）。
func NewFromEnv() (*Client, error) {
	key := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if key == "" {
		return nil, ErrNoAPIKey
	}
	base := strings.TrimSpace(os.Getenv("LLM_BASE_URL"))
	model := strings.TrimSpace(os.Getenv("LLM_MODEL"))
	return NewClient(Config{APIKey: key, BaseURL: base, Model: model}), nil
}

// ChatJSON 发起对话并强制 JSON 输出：解析 choices[0].message.content，
// 剥 markdown 围栏后 json.Unmarshal 进 out。传输错误/5xx 重试 MaxRetries 次
// （指数退避 1s 起步）；4xx 不重试（请求本身有问题）。
func (c *Client) ChatJSON(ctx context.Context, req ChatRequest, out any) error {
	if c.cfg.APIKey == "" {
		return ErrNoAPIKey
	}
	body, err := c.buildBody(req)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt <= c.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("llm: 等待重试时取消: %w", ctx.Err())
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		content, retryable, err := c.roundTrip(ctx, body)
		if err != nil {
			if !retryable {
				return err
			}
			lastErr = err
			continue
		}
		return decodeJSON(content, out)
	}
	return fmt.Errorf("llm: 连续 %d 次失败: %w", c.cfg.MaxRetries+1, lastErr)
}

// chatMessage OpenAI 兼容消息；user content 支持纯文本或文本+图片块。
type chatMessage struct {
	Role    string        `json:"role"`
	Content []contentPart `json:"content"`
}

type contentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (c *Client) buildBody(req ChatRequest) ([]byte, error) {
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 4096
	}
	messages := []chatMessage{}
	if req.System != "" {
		messages = append(messages, chatMessage{Role: "system", Content: textParts(req.System)})
	}
	userParts := textParts(req.User)
	for _, img := range req.Images {
		if len(img.PNG) == 0 {
			continue
		}
		userParts = append(userParts, contentPart{
			Type:     "image_url",
			ImageURL: &imageURL{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.PNG)},
		})
	}
	messages = append(messages, chatMessage{Role: "user", Content: userParts})
	payload := map[string]any{
		"model":      c.cfg.Model,
		"messages":   messages,
		"max_tokens": maxTok,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("llm: 序列化请求: %w", err)
	}
	return body, nil
}

func textParts(s string) []contentPart {
	return []contentPart{{Type: "text", Text: s}}
}

func (c *Client) roundTrip(ctx context.Context, body []byte) (content string, retryable bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.cfg.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", false, fmt.Errorf("llm: 构造请求: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	start := time.Now()
	resp, err := c.http.Do(req)
	log := c.log
	if err != nil {
		log.Warn("llm.call.failed", "model", c.cfg.Model, "images", nimages(body), "dur_ms", time.Since(start).Milliseconds(), "err", err.Error())
		return "", true, fmt.Errorf("llm: 传输失败: %w", err)
	}
	log.Info("llm.call.done", "model", c.cfg.Model, "images", nimages(body), "status", resp.StatusCode, "dur_ms", time.Since(start).Milliseconds())
	if err != nil {
		return "", true, fmt.Errorf("llm: 传输失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", true, fmt.Errorf("llm: 读响应失败: %w", err)
	}
	if resp.StatusCode >= 500 {
		return "", true, fmt.Errorf("llm: HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	if resp.StatusCode != 200 {
		return "", false, fmt.Errorf("llm: HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", false, fmt.Errorf("llm: 响应非 JSON: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", false, errors.New("llm: 响应缺 choices")
	}
	return parsed.Choices[0].Message.Content, false, nil
}

// decodeJSON 剥 markdown 围栏后解析（模型爱包 ```json —— coarse/schema.py
// 同款鲁棒经验）。围栏缺失则直接解析。
func decodeJSON(content string, out any) error {
	s := strings.TrimSpace(content)
	if i := strings.Index(s, "```"); i >= 0 {
		if j := strings.LastIndex(s, "```"); j > i {
			inner := s[i:j]
			if k := strings.Index(inner, "\n"); k >= 0 {
				inner = inner[k+1:]
			}
			s = strings.TrimSpace(inner)
		}
	}
	if err := json.Unmarshal([]byte(s), out); err != nil {
		return fmt.Errorf("llm: 输出 JSON 解析失败: %w（原文前 200 字: %s）", err, truncate(s, 200))
	}
	return nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// nimages 统计请求里的图片数（日志用）。
func nimages(body []byte) int { return bytes.Count(body, []byte("\"image_url\"")) }

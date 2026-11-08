package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- DeepSeek ChatJSON 客户端（docs/10 v2 §5）----
// 全 fake（httptest 模拟 /chat/completions）：正常 JSON / markdown 围栏 /
// 坏 JSON / 5xx 重试 / 4xx 不重试 / 图片 base64 注入 user 块。

// chatStub 是 /chat/completions 的 httptest 假件：handler 自行拼响应，
// captured 记录请求体（并发安全）。
type chatStub struct {
	server   *httptest.Server
	captured atomic.Value // []byte 最近一次请求体
	attempts atomic.Int32
}

func newChatStub(t *testing.T, handler func(attempt int32, body []byte) (status int, content string)) *chatStub {
	t.Helper()
	st := &chatStub{}
	st.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := st.attempts.Add(1)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		st.captured.Store(body)
		code, content := handler(n, body)
		if code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"stub"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	t.Cleanup(st.server.Close)
	return st
}

func (s *chatStub) body() []byte {
	b, _ := s.captured.Load().([]byte)
	return b
}

func clientOf(st *chatStub) *Client {
	return NewClient(Config{APIKey: "test", BaseURL: st.server.URL, MaxRetries: 2})
}

type outStruct struct {
	Sheets []struct {
		ID    string `json:"id"`
		Items int    `json:"items"`
	} `json:"sheets"`
	Names []struct {
		Idx        int     `json:"idx"`
		LabelZh    string  `json:"label_zh"`
		Confidence float64 `json:"confidence"`
	} `json:"names"`
}

func TestChatJSONPlain(t *testing.T) {
	st := newChatStub(t, func(_ int32, _ []byte) (int, string) {
		return 200, `{"sheets":[{"id":"wall_decor","items":6}]}`
	})
	var out outStruct
	require.NoError(t, clientOf(st).ChatJSON(context.Background(), ChatRequest{System: "s", User: "u"}, &out))
	require.Len(t, out.Sheets, 1)
	assert.Equal(t, "wall_decor", out.Sheets[0].ID)
	assert.Equal(t, 6, out.Sheets[0].Items)
	// 请求契约：system/user 消息 + model + max_tokens（Bearer 鉴权）。
	var req struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
		MaxTokens int `json:"max_tokens"`
	}
	require.NoError(t, json.Unmarshal(st.body(), &req))
	assert.Equal(t, "deepseek-flash", req.Model, "缺省模型")
	assert.Equal(t, 4096, req.MaxTokens, "缺省 max_tokens")
	require.Len(t, req.Messages, 2)
	assert.Equal(t, "system", req.Messages[0].Role)
	assert.Equal(t, "s", req.Messages[0].Content[0].Text)
	assert.Equal(t, "user", req.Messages[1].Role)
	assert.Equal(t, "u", req.Messages[1].Content[0].Text)
}

func TestChatJSONFenced(t *testing.T) {
	// 模型爱包 ```json 围栏 —— decodeJSON 剥围栏后解析（coarse/schema.py 经验）。
	st := newChatStub(t, func(_ int32, _ []byte) (int, string) {
		return 200, "以下是结果：\n```json\n{\"names\":[{\"idx\":1,\"label_zh\":\"盆栽\",\"confidence\":0.9}]}\n```\n祝愉快"
	})
	var out outStruct
	require.NoError(t, clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u"}, &out))
	require.Len(t, out.Names, 1)
	assert.Equal(t, "盆栽", out.Names[0].LabelZh)
	assert.InDelta(t, 0.9, out.Names[0].Confidence, 1e-9)
}

func TestChatJSONBadJSON(t *testing.T) {
	st := newChatStub(t, func(_ int32, _ []byte) (int, string) {
		return 200, "这不是 JSON"
	})
	var out outStruct
	err := clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u"}, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "解析失败")
	assert.Equal(t, int32(1), st.attempts.Load(), "解析失败不重试（通道已成功应答）")
}

func TestChatJSONRetriesOn5xx(t *testing.T) {
	// 首次 500 → 重试后 200（传输/5xx 重试 ×MaxRetries）。
	st := newChatStub(t, func(n int32, _ []byte) (int, string) {
		if n == 1 {
			return 500, ""
		}
		return 200, `{"names":[{"idx":1,"label_zh":"地毯","confidence":0.8}]}`
	})
	var out outStruct
	require.NoError(t, clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u"}, &out))
	require.Len(t, out.Names, 1)
	assert.Equal(t, int32(2), st.attempts.Load())
}

func TestChatJSONRetryExhausted(t *testing.T) {
	st := newChatStub(t, func(int32, []byte) (int, string) { return 500, "" })
	var out outStruct
	err := clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u"}, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "连续 3 次失败")
	assert.Equal(t, int32(3), st.attempts.Load(), "1 + MaxRetries(2)")
}

func TestChatJSON4xxNoRetry(t *testing.T) {
	st := newChatStub(t, func(int32, []byte) (int, string) { return 401, "" })
	var out outStruct
	err := clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u"}, &out)
	require.Error(t, err)
	assert.Equal(t, int32(1), st.attempts.Load(), "4xx 不重试")
}

func TestChatJSONImageInjectedAsDataURL(t *testing.T) {
	// 传图纪律（docs/10 v2 §5）：图片只能放 user 消息 content 块（base64 data
	// URI）；system 保持纯文本。png := 1x1 白图
	st := newChatStub(t, func(_ int32, _ []byte) (int, string) { return 200, `{}` })
	png := tinyPNG(t)
	var out outStruct
	require.NoError(t, clientOf(st).ChatJSON(context.Background(), ChatRequest{
		System: "sys",
		User:   "identify",
		Images: []ImagePart{{PNG: png}},
	}, &out))

	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL *struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(st.body(), &req))
	require.Len(t, req.Messages, 2)
	// system 无图片块。
	for _, p := range req.Messages[0].Content {
		assert.Empty(t, p.ImageURL, "system 不带图")
	}
	// user 块：文本 + 图（base64 与输入字节一致）。
	require.Len(t, req.Messages[1].Content, 2)
	assert.Equal(t, "text", req.Messages[1].Content[0].Type)
	assert.Equal(t, "image_url", req.Messages[1].Content[1].Type)
	require.NotNil(t, req.Messages[1].Content[1].ImageURL)
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	assert.Equal(t, want, req.Messages[1].Content[1].ImageURL.URL)
}

func TestChatJSONMaxTokensOverride(t *testing.T) {
	st := newChatStub(t, func(_ int32, _ []byte) (int, string) { return 200, `{}` })
	var out outStruct
	require.NoError(t, clientOf(st).ChatJSON(context.Background(), ChatRequest{User: "u", MaxTokens: 128}, &out))
	var req struct {
		MaxTokens int `json:"max_tokens"`
	}
	require.NoError(t, json.Unmarshal(st.body(), &req))
	assert.Equal(t, 128, req.MaxTokens)
}

func TestChatJSONNoAPIKey(t *testing.T) {
	c := NewClient(Config{APIKey: ""})
	var out outStruct
	err := c.ChatJSON(context.Background(), ChatRequest{User: "u"}, &out)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoAPIKey))
}

func TestNewFromEnv(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	_, err := NewFromEnv()
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoAPIKey), "key 缺失报 ErrNoAPIKey（不含 key 值）")

	t.Setenv("DEEPSEEK_API_KEY", "sk-test")
	t.Setenv("LLM_BASE_URL", "https://gw.example.com")
	t.Setenv("LLM_MODEL", "deepseek-vision-x")
	c, err := NewFromEnv()
	require.NoError(t, err)
	assert.Equal(t, "https://gw.example.com", c.cfg.BaseURL)
	assert.Equal(t, "deepseek-vision-x", c.cfg.Model)
}

func TestDecodeJSONTruncateLeak(t *testing.T) {
	// 错误信息只含原文截断（200 字），长响应不整串外泄。
	long := "{" + strings.Repeat("x", 500)
	var out outStruct
	err := decodeJSON(long, &out)
	require.Error(t, err)
	assert.Less(t, len(err.Error()), 400)
}

// tinyPNG 生成 1×1 白色 PNG 字节（不依赖外部 fixture）。
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestRetryBackoffRespectsContext(t *testing.T) {
	// 重试等待期间 ctx 取消 → 返回取消错误，不再打通道。
	st := newChatStub(t, func(int32, []byte) (int, string) { return 500, "" })
	c := clientOf(st)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	var out outStruct
	err := c.ChatJSON(ctx, ChatRequest{User: "u"}, &out)
	require.Error(t, err)
	assert.Less(t, st.attempts.Load(), int32(3), "ctx 取消后不再重试")
}

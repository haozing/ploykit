package hiapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "testkey-DO-NOT-LOG"

// fakeServer 可编程的 hiapi fake：按路径分发，记录请求。
type fakeServer struct {
	mu       sync.Mutex
	server   *httptest.Server
	mux      *http.ServeMux // 保留以便同端口重启（curl 降级测试，见 curl_test.go down/up）
	reopened *http.Server   // up() 重启的监听；down() 一并关闭
	posts    []recordedReq
	gets     []recordedReq
	submitFn func(body submitBody) (int, string) // 状态码 + 响应体
	getFn    func(id string) (int, string)
	dlFn     func() (int, []byte)
}

type recordedReq struct {
	At    time.Time
	Auth  string
	Body  []byte
	Path  string
	Model string
	UA    string // User-Agent：区分 Go 通道（Go-http-client/1.1）与 curl 子进程（curl/x.y）
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{}
	mux := http.NewServeMux()
	f.mux = mux
	mux.HandleFunc("POST /v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body.Close()
		var b submitBody
		_ = json.Unmarshal(raw, &b)
		f.mu.Lock()
		f.posts = append(f.posts, recordedReq{At: time.Now(), Auth: r.Header.Get("Authorization"), Body: raw, Model: b.Model, UA: r.UserAgent()})
		fn := f.submitFn
		f.mu.Unlock()
		if fn == nil { // nil 兜底：防测试漏配 panic（返回空体 → 上层按空响应重试）
			w.WriteHeader(200)
			return
		}
		code, out := fn(b)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(out))
	})
	mux.HandleFunc("GET /v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		f.mu.Lock()
		f.gets = append(f.gets, recordedReq{At: time.Now(), Auth: r.Header.Get("Authorization"), Path: id, UA: r.UserAgent()})
		fn := f.getFn
		f.mu.Unlock()
		if fn == nil { // nil 兜底：返回 running（上层继续轮询）
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":{"status":"running"}}`))
			return
		}
		code, out := fn(id)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(out))
	})
	mux.HandleFunc("GET /file.png", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		fn := f.dlFn
		f.mu.Unlock()
		if fn == nil {
			w.WriteHeader(200)
			_, _ = w.Write([]byte("PNGDATA"))
			return
		}
		code, data := fn()
		w.WriteHeader(code)
		_, _ = w.Write(data)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// newTestClient 快速客户端：pace/retry 缩短，仅测逻辑不测真实节奏。
func newTestClient(t *testing.T, f *fakeServer, manifestPath string) *Client {
	t.Helper()
	return NewClient(Config{
		APIKey:       testKey,
		BaseURL:      f.server.URL + "/v1/tasks",
		Pace:         30 * time.Millisecond,
		RetryDelay:   time.Millisecond,
		ManifestPath: manifestPath,
	})
}

func TestSubmitShapeAndAuth(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		return 200, `{"data":{"taskId":"task-1"}}`
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")

	// 本地参考图文件 → data URI。
	img := filepath.Join(t.TempDir(), "ref.png")
	if err := os.WriteFile(img, []byte("fakepng"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := c.Submit(context.Background(), KindI2I, "a warm shelf", []string{img}, "1:1", "transparent", "")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if id != "task-1" {
		t.Fatalf("taskID = %q", id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) != 1 {
		t.Fatalf("POST 数 = %d", len(f.posts))
	}
	p := f.posts[0]
	if p.Auth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", p.Auth)
	}
	if p.Model != "gpt-image-2.5-flare/image-to-image" {
		t.Errorf("model = %q", p.Model)
	}
	var body submitBody
	if err := json.Unmarshal(p.Body, &body); err != nil {
		t.Fatalf("body 解析: %v", err)
	}
	if body.Input.Prompt != "a warm shelf" || body.Input.AspectRatio != "1:1" ||
		body.Input.Background != "transparent" {
		t.Errorf("input = %+v", body.Input)
	}
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("fakepng"))
	if len(body.Input.ImageURLs) != 1 || body.Input.ImageURLs[0] != want {
		t.Errorf("image_urls = %v", body.Input.ImageURLs)
	}
}

func TestSubmitRetryOnEmptyAndNonJSON(t *testing.T) {
	f := newFakeServer(t)
	calls := 0
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		calls++
		switch calls {
		case 1:
			return 200, "" // 空响应（通道被掐）
		case 2:
			return 502, "<html>bad gateway</html>" // 非 JSON
		default:
			return 200, `{"data":{"taskId":"ok-3"}}`
		}
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	id, err := c.Submit(context.Background(), KindT2I, "p", nil, "", "", "")
	if err != nil {
		t.Fatalf("Submit 应在第 3 次成功: %v", err)
	}
	if id != "ok-3" || calls != 3 {
		t.Fatalf("id=%q calls=%d", id, calls)
	}
}

func TestSubmitGivesUpAfterSixRetries(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, "" }
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	_, err := c.Submit(context.Background(), KindT2I, "p", nil, "", "", "")
	if err == nil || !strings.Contains(err.Error(), "连续 6 次") {
		t.Fatalf("应报连续 6 次失败: %v", err)
	}
	f.mu.Lock()
	n := len(f.posts)
	f.mu.Unlock()
	if n != SubmitRetries {
		t.Fatalf("POST 次数 = %d, want %d", n, SubmitRetries)
	}
}

func TestWaitSuccessAndURL(t *testing.T) {
	f := newFakeServer(t)
	polls := 0
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"w1"}}` }
	f.getFn = func(id string) (int, string) {
		polls++
		if polls < 3 {
			return 200, `{"data":{"status":"running"}}`
		}
		return 200, `{"data":{"status":"success","output":[{"url":"` + f.server.URL + `/file.png"}]}}`
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	ctx := context.Background()
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	task, err := c.Wait(ctx, "w1", 5*time.Second, time.Millisecond)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if task.Status != "success" || task.OutputURL != f.server.URL+"/file.png" {
		t.Fatalf("task = %+v", task)
	}
}

func TestWaitFailedStatus(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.getFn = func(id string) (int, string) {
		return 200, `{"data":{"status":"failed","error":"nsfw"}}`
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	_, err := c.Wait(context.Background(), "w2", time.Second, time.Millisecond)
	if !errors.Is(err, ErrTaskFailed) {
		t.Fatalf("应 ErrTaskFailed: %v", err)
	}
}

func TestWaitTimeout(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.getFn = func(id string) (int, string) { return 200, `{"data":{"status":"running"}}` }
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	start := time.Now()
	_, err := c.Wait(context.Background(), "w3", 50*time.Millisecond, 5*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("应 ErrTimeout: %v", err)
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatalf("超时过早返回: %v", time.Since(start))
	}
}

// 查询失败不致命（client.py:152-155）：第一次 GET 非 JSON → 继续轮询到成功。
func TestWaitQueryErrorNotFatal(t *testing.T) {
	f := newFakeServer(t)
	polls := 0
	f.mu.Lock()
	f.getFn = func(id string) (int, string) {
		polls++
		if polls == 1 {
			return 500, "boom"
		}
		return 200, `{"data":{"status":"success","output":[{"url":"u"}]}}`
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	task, err := c.Wait(context.Background(), "w4", 5*time.Second, time.Millisecond)
	if err != nil {
		t.Fatalf("Wait 应容忍查询失败: %v", err)
	}
	if task.OutputURL != "u" {
		t.Fatalf("task = %+v", task)
	}
	if polls < 2 {
		t.Fatalf("重试后应再查: polls=%d", polls)
	}
}

// pace：全局提交限流——同客户端连续两次 POST 间隔 >= pace。
func TestSubmitPaceInterval(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"p1"}}` }
	f.mu.Unlock()
	c := newTestClient(t, f, "") // pace = 30ms
	ctx := context.Background()
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) != 2 {
		t.Fatalf("POST 数 = %d", len(f.posts))
	}
	gap := f.posts[1].At.Sub(f.posts[0].At)
	if gap < 25*time.Millisecond {
		t.Fatalf("连续提交间隔 %v < pace 30ms", gap)
	}
	// 默认节奏常量是 6s（开发文档 §5.1）。
	if DefaultPace != 6*time.Second {
		t.Fatalf("DefaultPace = %v", DefaultPace)
	}
}

// 断点续跑：同 key 复用 taskId 不重复提交；跨客户端（重启）同样复用。
func TestEnsureTaskManifestResume(t *testing.T) {
	f := newFakeServer(t)
	submits := 0
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		submits++
		return 200, fmt.Sprintf(`{"data":{"taskId":"task-%d"}}`, submits)
	}
	// 复用前的终态 GET：任务存活（success）→ 照旧复用。
	f.getFn = func(id string) (int, string) {
		return 200, fmt.Sprintf(`{"data":{"status":"success","output":[{"url":"%s/file.png"}]}}`, f.server.URL)
	}
	f.mu.Unlock()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "tasks.json")

	c1 := newTestClient(t, f, manifest)
	ctx := context.Background()
	id1, err := c1.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id2, err := c1.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if id1 != "task-1" || id2 != "task-1" {
		t.Fatalf("ids = %q %q", id1, id2)
	}
	f.mu.Lock()
	if n := len(f.posts); n != 1 {
		f.mu.Unlock()
		t.Fatalf("同 key 应只提交一次, POST=%d", n)
	}
	f.mu.Unlock()

	// 新客户端（模拟进程重启）载入同一 manifest → 复用，不新增 POST。
	c2 := newTestClient(t, f, manifest)
	id3, err := c2.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if id3 != "task-1" {
		t.Fatalf("重启后应复用 taskId, got %q", id3)
	}
	f.mu.Lock()
	if n := len(f.posts); n != 1 {
		f.mu.Unlock()
		t.Fatalf("重启复用不应新增 POST, POST=%d", n)
	}
	f.mu.Unlock()

	// 不同 key → 新提交并落盘。
	id4, err := c2.EnsureTask(ctx, "left_s2", KindT2I, "p2", nil, "", "", "")
	if err != nil || id4 != "task-2" {
		t.Fatalf("新 key 应新提交: id=%q err=%v", id4, err)
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]ManifestEntry
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["left_s1"].TaskID != "task-1" || m["left_s2"].TaskID != "task-2" {
		t.Fatalf("manifest 内容 = %v", m)
	}
}

// P0-2②③：manifest 命中后先 GET 终态检查——failed 任务自动淘汰重提并更新
// manifest（坏 taskId 不再永久固化）；succeeded 照旧复用。
func TestEnsureTaskEvictsFailedAndReusesLive(t *testing.T) {
	f := newFakeServer(t)
	submits := 0
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		submits++
		return 200, fmt.Sprintf(`{"data":{"taskId":"task-%d"}}`, submits)
	}
	f.getFn = func(id string) (int, string) {
		if id == "task-1" {
			return 200, `{"data":{"status":"failed","error":"content policy"}}`
		}
		return 200, `{"data":{"status":"success","output":[{"url":"u"}]}}`
	}
	f.mu.Unlock()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "tasks.json")
	c := newTestClient(t, f, manifest)
	ctx := context.Background()

	id1, err := c.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil || id1 != "task-1" {
		t.Fatalf("首次提交: id=%q err=%v", id1, err)
	}
	// 同 key 重跑：task-1 已 failed → 自动淘汰重提 task-2（不再永久 ErrTaskFailed）。
	id2, err := c.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil || id2 != "task-2" {
		t.Fatalf("failed 应淘汰重提: id=%q err=%v", id2, err)
	}
	// manifest 已指向新任务（坏 taskId 被淘汰落盘）。
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]ManifestEntry
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m["left_s1"].TaskID != "task-2" {
		t.Fatalf("manifest 应淘汰旧条目并写入新任务: %v", m)
	}
	// 再跑：task-2 succeeded → 照旧复用，不新增 POST。
	id3, err := c.EnsureTask(ctx, "left_s1", KindT2I, "p", nil, "", "", "")
	if err != nil || id3 != "task-2" {
		t.Fatalf("succeeded 应复用: id=%q err=%v", id3, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := len(f.posts); n != 2 {
		t.Fatalf("POST 数 = %d, want 2（1 首发 + 1 淘汰重提）", n)
	}
}

// P0-2：GET 失败（通道抖动/响应异常）≠ 任务失败——保守复用旧 taskId，
// 绝不在状态未知时重复提交（不重复计费）。
func TestEnsureTaskGetErrorConservativeReuse(t *testing.T) {
	f := newFakeServer(t)
	submits := 0
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		submits++
		return 200, fmt.Sprintf(`{"data":{"taskId":"task-%d"}}`, submits)
	}
	f.getFn = func(id string) (int, string) { return 500, "boom" } // 非 JSON → 重试 6 次后仍失败
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	ctx := context.Background()
	if _, err := c.EnsureTask(ctx, "k", KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	id, err := c.EnsureTask(ctx, "k", KindT2I, "p", nil, "", "", "")
	if err != nil || id != "task-1" {
		t.Fatalf("GET 失败应保守复用: id=%q err=%v", id, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := len(f.posts); n != 1 {
		t.Fatalf("状态未知不得重复提交, POST=%d", n)
	}
}

func TestDownload(t *testing.T) {
	f := newFakeServer(t)
	c := newTestClient(t, f, "")
	dst := filepath.Join(t.TempDir(), "out.png")
	if err := c.Download(context.Background(), f.server.URL+"/file.png", dst); err != nil {
		t.Fatalf("Download: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != "PNGDATA" {
		t.Fatalf("文件内容 = %q err=%v", b, err)
	}
	// 已有非空文件 → 不重复下载（断点续跑语义）。
	if err := c.Download(context.Background(), f.server.URL+"/nope.png", dst); err != nil {
		t.Fatalf("已有文件应跳过: %v", err)
	}
	// 空响应报错。
	f.mu.Lock()
	f.dlFn = func() (int, []byte) { return 200, nil }
	f.mu.Unlock()
	dst2 := filepath.Join(t.TempDir(), "out2.png")
	if err := c.Download(context.Background(), f.server.URL+"/file.png", dst2); err == nil {
		t.Fatal("空文件应报错")
	}
}

// key 绝不进错误信息。
func TestAPIKeyNeverInErrors(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"error":"bad"}` }
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	_, err := c.Submit(context.Background(), KindT2I, "p", nil, "", "", "")
	if err == nil {
		t.Fatal("应报错（缺 taskId）")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("错误信息泄漏 key: %v", err)
	}
}

// i2i 缺参考图 / 未知 kind。
func TestSubmitValidation(t *testing.T) {
	f := newFakeServer(t)
	c := newTestClient(t, f, "")
	if _, err := c.Submit(context.Background(), KindI2I, "p", nil, "", "", ""); !errors.Is(err, ErrI2INoImage) {
		t.Fatalf("应 ErrI2INoImage: %v", err)
	}
	if _, err := c.Submit(context.Background(), Kind("nope"), "p", nil, "", "", ""); err == nil {
		t.Fatal("未知 kind 应报错")
	}
}

func TestNewFromEnv(t *testing.T) {
	t.Setenv("HIAPI_API_KEY", " envkey ")
	c, err := NewFromEnv("")
	if err != nil {
		t.Fatal(err)
	}
	if c.cfg.APIKey != "envkey" {
		t.Fatalf("key 未 trim: %q", c.cfg.APIKey)
	}
	t.Setenv("HIAPI_API_KEY", "")
	if _, err := NewFromEnv(""); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("缺 key 应 ErrNoAPIKey: %v", err)
	}
}

func TestContextCancelDuringPace(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"c1"}}` }
	f.mu.Unlock()
	c := NewClient(Config{APIKey: testKey, BaseURL: f.server.URL + "/v1/tasks",
		Pace: time.Hour, RetryDelay: time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	// burst=1 首提立即放行；第二次提交要等下一个令牌（pace=1h）→ 被超时取消。
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatalf("首次提交应立即通过: %v", err)
	}
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err == nil ||
		!(errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "context deadline")) {
		// x/time/rate 在 deadline 先于令牌时返回自己的 "would exceed context
		// deadline" 包装，语义等价：pace 等待被 ctx 取消中断。
		t.Fatalf("pace 等待中取消应透出 ctx 错误: %v", err)
	}
}

func TestSubmitRateLimitBodyNotRetried(t *testing.T) {
	// 服务端返回合法 JSON 错误体（429 类）→ 不重试直接失败（client.py 语义：
	// curl_json 只重试空/非 JSON；错误体由 _submit 判缺 taskId 报错）。
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) {
		return 429, `{"error":{"message":"rate limited"}}`
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	_, err := c.Submit(context.Background(), KindT2I, "p", nil, "", "", "")
	if err == nil || !errors.Is(err, ErrNoTaskID) {
		t.Fatalf("应 ErrNoTaskID: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := len(f.posts); n != 1 {
		t.Fatalf("合法 JSON 错误体不应重试, POST=%d", n)
	}
}

func TestGetParsesOutputURL(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.getFn = func(id string) (int, string) {
		return 200, fmt.Sprintf(`{"data":{"status":"success","output":[{"url":"%s/file.png"}]}}`, f.server.URL)
	}
	f.mu.Unlock()
	c := newTestClient(t, f, "")
	task, err := c.Get(context.Background(), "t9")
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != "t9" || task.OutputURL != f.server.URL+"/file.png" {
		t.Fatalf("task = %+v", task)
	}
}

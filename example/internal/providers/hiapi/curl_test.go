package hiapi

// curl 兜底通道测试：httptest 起本地 fake 服务，用真实 curl 子进程指向本地
// （curl 对 localhost 无 TLS 问题，绝不真实调用 api.hiapi.ai）。User-Agent 是
// 双通道的可观测证据：Go 通道 = Go-http-client/1.1，curl 子进程 = curl/x.y。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requireCurl 解析 PATH 中的 curl；缺失则跳过（环境无关性）。
func requireCurl(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("PATH 无 curl，跳过 curl 兜底通道实测")
	}
	return bin
}

// loopbackOnly 隔离代理环境变量：curl 继承进程环境，防止 http_proxy 劫持本地
// 回环请求（生产对 api.hiapi.ai 不受影响——只在本测试进程内设置）。
func loopbackOnly(t *testing.T) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
}

// down 拔线：关闭原 httptest 监听与（若已 up 重启过）重启监听——此后该地址
// 连接拒绝（连接级失败）。幂等。
func (f *fakeServer) down() {
	f.mu.Lock()
	r := f.reopened
	f.reopened = nil
	f.mu.Unlock()
	f.server.Close() // httptest.Server.Close 幂等
	if r != nil {
		_ = r.Close()
	}
}

// up 在 fake 服务原地址上重启监听（同一 mux）：模拟「通道恢复」，BaseURL 不变，
// 从而验证降级后 curl 子进程真的在替 Go 通道发包。
func (f *fakeServer) up(t *testing.T) {
	t.Helper()
	addr := strings.TrimPrefix(f.server.URL, "http://")
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("同端口重启 fake 服务失败 %s: %v", addr, err)
	}
	srv := &http.Server{Handler: f.mux}
	f.mu.Lock()
	f.reopened = srv
	f.mu.Unlock()
	t.Cleanup(func() { _ = srv.Close() }) // 与 down 幂等，LIFO 兜底
	go func() { _ = srv.Serve(l) }()
}

func newCurlTestClient(t *testing.T, f *fakeServer, curlBin string) *Client {
	t.Helper()
	return NewClient(Config{
		APIKey:     testKey,
		BaseURL:    f.server.URL + "/v1/tasks",
		Pace:       30 * time.Millisecond,
		RetryDelay: time.Millisecond,
		CurlPath:   curlBin,
	})
}

// HIAPI_FORCE_CURL=1 强制开关进 Config（NewFromEnv 读环境变量）。
func TestEnvForceCurl(t *testing.T) {
	t.Setenv("HIAPI_API_KEY", "k")
	t.Setenv("HIAPI_FORCE_CURL", "1")
	c, err := NewFromEnv("")
	if err != nil {
		t.Fatal(err)
	}
	if !c.cfg.ForceCurl {
		t.Fatal("HIAPI_FORCE_CURL=1 应置 ForceCurl")
	}
	t.Setenv("HIAPI_FORCE_CURL", "")
	if c2, _ := NewFromEnv(""); c2.cfg.ForceCurl {
		t.Fatal("未设置不应强制")
	}
	t.Setenv("HIAPI_FORCE_CURL", "TRUE") // 大小写不敏感
	if c3, _ := NewFromEnv(""); !c3.cfg.ForceCurl {
		t.Fatal("TRUE 应识别为强制")
	}
}

// 强制 curl：首个请求就由 curl 子进程发出（UA 可证）；96KB payload 远超 Windows
// 32K 命令行限制 → 证明走的是临时文件 -d @file（client.py:6 同款）。
func TestCurlForceServesLocalWithBigPayload(t *testing.T) {
	loopbackOnly(t)
	curlBin := requireCurl(t)
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"curl-1"}}` }
	f.mu.Unlock()
	c := NewClient(Config{
		APIKey: testKey, BaseURL: f.server.URL + "/v1/tasks",
		Pace: 30 * time.Millisecond, RetryDelay: time.Millisecond,
		ForceCurl: true, CurlPath: curlBin,
	})
	// 96KB 参考图 → base64 后 ~128KB，argv 放不下，必须临时文件。
	big := strings.Repeat("A", 96*1024)
	img := filepath.Join(t.TempDir(), "ref.png")
	if err := os.WriteFile(img, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := c.Submit(context.Background(), KindI2I, "big ref", []string{img}, "1:1", "transparent", "")
	if err != nil {
		t.Fatalf("curl 通道提交失败: %v", err)
	}
	if id != "curl-1" {
		t.Fatalf("id=%q", id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) != 1 {
		t.Fatalf("POST 数 = %d", len(f.posts))
	}
	p := f.posts[0]
	if !strings.HasPrefix(p.UA, "curl/") {
		t.Errorf("应由 curl 子进程发出: UA=%q", p.UA)
	}
	if p.Auth != "Bearer "+testKey {
		t.Errorf("curl 通道 Authorization = %q", p.Auth)
	}
	var body submitBody
	if err := json.Unmarshal(p.Body, &body); err != nil {
		t.Fatalf("body 解析: %v", err)
	}
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(big))
	if len(body.Input.ImageURLs) != 1 || body.Input.ImageURLs[0] != want {
		t.Errorf("payload 经临时文件转递后不一致")
	}
}

// 降级主链路：Go 连续 2 次连接级失败（端口关闭）→ sticky 降级 curl → 同端口
// 复活后由 curl 子进程真实接管请求（GET 鉴权头、UA 全部可证）。
func TestCurlFallbackDegradationAndSticky(t *testing.T) {
	loopbackOnly(t)
	curlBin := requireCurl(t)
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"ok"}}` }
	f.getFn = func(id string) (int, string) {
		return 200, `{"data":{"status":"success","output":[{"url":"u"}]}}`
	}
	f.mu.Unlock()
	c := newCurlTestClient(t, f, curlBin)
	ctx := context.Background()

	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	goUA := f.posts[0].UA
	f.mu.Unlock()
	if strings.HasPrefix(goUA, "curl/") {
		t.Fatalf("首发应走 Go 通道: UA=%q", goUA)
	}

	base := f.server.URL + "/v1/tasks"
	f.down() // 拔线：连接拒绝/重置（连接级）

	// 第 1 次连接级失败：未达阈值，不降级。
	if _, err := c.roundTrip(ctx, http.MethodGet, base+"/t1", nil); err == nil {
		t.Fatal("端口已关应失败")
	}
	if c.curlActive() {
		t.Fatal("1 次失败不应降级（阈值 2）")
	}
	// 第 2 次连续失败：达到阈值 → sticky 降级。
	if _, err := c.roundTrip(ctx, http.MethodGet, base+"/t1", nil); err == nil {
		t.Fatal("端口已关应失败")
	}
	if !c.curlActive() {
		t.Fatal("连续 2 次连接级失败应降级 curl")
	}

	f.up(t)
	// 降级后 GET 由 curl 子进程真实发出。
	task, err := c.Get(ctx, "t1")
	if err != nil {
		t.Fatalf("降级后 Get: %v", err)
	}
	if task.Status != "success" {
		t.Fatalf("task = %+v", task)
	}
	f.mu.Lock()
	n := len(f.gets)
	ua, auth := f.gets[n-1].UA, f.gets[n-1].Auth
	f.mu.Unlock()
	if !strings.HasPrefix(ua, "curl/") {
		t.Fatalf("降级后应由 curl 发出: UA=%q", ua)
	}
	if auth != "Bearer "+testKey {
		t.Fatalf("curl 通道鉴权头 = %q", auth)
	}

	// sticky：后续提交仍走 curl，不回 Go。
	if _, err := c.Submit(ctx, KindT2I, "p2", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	n = len(f.posts)
	ua = f.posts[n-1].UA
	f.mu.Unlock()
	if !strings.HasPrefix(ua, "curl/") {
		t.Fatalf("sticky: 降级后提交应仍走 curl: UA=%q", ua)
	}
}

// 恢复语义：任何非连接级结果（成功）都清零降级计数——零星抖动（失败×1 → 成功
// → 失败×1）永不降级；只有连续达到阈值才切换。
func TestGoSuccessResetsDegradationCounter(t *testing.T) {
	loopbackOnly(t)
	curlBin := requireCurl(t)
	f := newFakeServer(t)
	f.mu.Lock()
	f.submitFn = func(b submitBody) (int, string) { return 200, `{"data":{"taskId":"ok"}}` }
	f.mu.Unlock()
	c := newCurlTestClient(t, f, curlBin)
	ctx := context.Background()

	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	base := f.server.URL + "/v1/tasks"
	f.down()
	if _, err := c.roundTrip(ctx, http.MethodGet, base+"/t", nil); err == nil {
		t.Fatal("端口已关应失败")
	}
	if c.curlActive() {
		t.Fatal("单次失败不应降级")
	}

	f.up(t)
	if _, err := c.Submit(ctx, KindT2I, "p", nil, "", "", ""); err != nil {
		t.Fatal(err) // 成功 → 计数清零
	}
	f.down()
	if _, err := c.roundTrip(ctx, http.MethodGet, base+"/t", nil); err == nil {
		t.Fatal("端口已关应失败")
	}
	if c.curlActive() {
		t.Fatal("成功应清零计数：隔断后的 1 次新失败不应降级")
	}
}

// HTTP 状态错误（拿到响应）不算连接级——提交体 502 非 JSON 走外层重试，永不
// 触发降级计数（切 curl 无济于事）。
func TestHTTPStatusErrorNeverDegrades(t *testing.T) {
	loopbackOnly(t)
	curlBin := requireCurl(t)
	f := newFakeServer(t)
	c := newCurlTestClient(t, f, curlBin)
	f.mu.Lock()
	f.getFn = func(id string) (int, string) { return 502, "<html>boom</html>" }
	f.mu.Unlock()
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := c.roundTrip(ctx, http.MethodGet, f.server.URL+"/v1/tasks/x", nil); err == nil {
			t.Fatal("非 JSON 应失败")
		}
	}
	if c.curlActive() {
		t.Fatal("HTTP 级错误不应降级")
	}
}

// curl 通道错误分类：拿到响应的非 JSON = HTTP 级（conn=false，带响应体）；
// 合法 JSON 原样透传。
func TestCurlJSONBodyClassification(t *testing.T) {
	loopbackOnly(t)
	curlBin := requireCurl(t)
	f := newFakeServer(t)
	f.mu.Lock()
	calls := 0
	f.getFn = func(id string) (int, string) {
		calls++
		if calls == 1 {
			return 502, "<html>boom</html>"
		}
		return 200, `{"data":{"status":"running"}}`
	}
	f.mu.Unlock()
	c := NewClient(Config{
		APIKey: testKey, BaseURL: f.server.URL + "/v1/tasks",
		ForceCurl: true, CurlPath: curlBin, RetryDelay: time.Millisecond,
	})
	_, err := c.curlJSON(context.Background(), http.MethodGet, f.server.URL+"/v1/tasks/x", nil)
	var he *httpErr
	if !errors.As(err, &he) || he.conn {
		t.Fatalf("拿到响应的非 JSON 应为 HTTP 级错误: %v", err)
	}
	if !strings.Contains(he.body, "boom") {
		t.Fatalf("错误应携带响应体: %v", he)
	}
	raw, err := c.curlJSON(context.Background(), http.MethodGet, f.server.URL+"/v1/tasks/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "running") {
		t.Fatalf("合法 JSON 应透传: %s", raw)
	}
}

// curl 缺失时的惰性报错（不 panic、错误可读）。
func TestCurlMissingBinary(t *testing.T) {
	f := newFakeServer(t)
	c := NewClient(Config{
		APIKey: testKey, BaseURL: f.server.URL + "/v1/tasks",
		ForceCurl: true, CurlPath: "definitely-not-curl-xyz-9z",
	})
	_, err := c.curlJSON(context.Background(), http.MethodGet, f.server.URL+"/v1/tasks/x", nil)
	if err == nil {
		t.Fatal("curl 缺失应报错")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("错误不应携带 key: %v", err)
	}
}

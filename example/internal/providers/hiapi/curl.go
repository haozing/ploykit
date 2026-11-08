package hiapi

// curl 兜底通道（老管线 pipeline/providers/client.py:5-9 实测固化的通道工程）：
//
//   - 本机对 api.hiapi.ai 的 Go TLS 直连会间歇性挂死（握手超时/连接被掐）——
//     2026-11-07 当天 4 次探针 2 次撞上；老 Python 管线的解法就是 curl 子进程。
//   - Windows 32K 命令行限制 → payload（含 base64 图）一律写临时文件走
//     `curl -d @file`（client.py:6 同款，绝不放 argv）。
//
// 传输策略：默认 Go http.Client；连续 N（DefaultCurlThreshold=2）次**连接级**
// 失败（timeout/refused/reset 等传输层错误，非 HTTP 状态错误）自动降级 curl
// 子进程，降级后 sticky 常驻（与老管线全程 curl 等价，避免双通道来回抖动）；
// HIAPI_FORCE_CURL=1 从第一次请求起强制 curl。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// DefaultCurlThreshold Go 通道连续连接级失败降级阈值（默认 2 次）。
const DefaultCurlThreshold = 2

// envForceCurl 读 HIAPI_FORCE_CURL 强制开关：1/true/yes（大小写不敏感）为开。
func envForceCurl() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("HIAPI_FORCE_CURL"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// ---------- 通道状态（降级计数 + sticky） ----------

// channelState 双通道运行态：Go 通道连续连接级失败计数与 sticky 降级标志。
// 并发安全由 Client.chMu 保护；pace 限流天然串行化提交，轮询可能并发——计数
// 是通道健康度的全局估计，锁下累加即可，无精确序要求。
type channelState struct {
	goFails    int  // Go 通道连续连接级失败次数（成功/HTTP 级错误即清零）
	curlActive bool // sticky：一旦降级为 curl 即常驻，不再回 Go
}

// curlActive 报告当前是否已降级（或强制）走 curl。
func (c *Client) curlActive() bool {
	c.chMu.Lock()
	defer c.chMu.Unlock()
	return c.channel.curlActive
}

// noteGoResult 按 Go 通道结果维护降级计数：连接级失败累加，达到阈值即 sticky
// 降级；任何非连接级结果（成功 / 拿到响应的 HTTP 状态错误 / 空·非 JSON）都把
// 计数清零——零星抖动不降级，只有连续挂死才切。调用方 ctx 已取消（主动中断）
// 不计入。
func (c *Client) noteGoResult(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	c.chMu.Lock()
	defer c.chMu.Unlock()
	if err != nil && isConnLevelError(err) {
		c.channel.goFails++
		if c.cfg.CurlThreshold > 0 && c.channel.goFails >= c.cfg.CurlThreshold {
			c.channel.curlActive = true
		}
		return
	}
	c.channel.goFails = 0
}

// isConnLevelError 判定连接级失败：roundTrip 把传输层错误包装成 conn=true 的
// *httpErr（Do 失败 / 响应体读取中断）；拿到响应之后的空响应、非 JSON、HTTP
// 状态错误（conn=false）都不算——连接是通的，切 curl 无济于事。
func isConnLevelError(err error) bool {
	var he *httpErr
	if errors.As(err, &he) {
		return he.conn
	}
	// Download 等旁路的裸传输错误也按 net.Error 兜底（timeout/refused/reset）。
	var ne timeoutNeter
	return errors.As(err, &ne)
}

// timeoutNeter 是 net.Error 的最小接口别名（避免本文件再 import net 的路径
// 依赖歧义，语义与 net.Error 一致）。
type timeoutNeter interface {
	error
	Timeout() bool
}

// ---------- curl 子进程传输（client.py curl_json 移植） ----------

// curlJSON 用 curl 子进程执行一次 JSON 请求。payload 写临时文件 `-d @file`
// （Windows 32K 命令行限制，client.py:6 同款）；headers 走 argv（无长度问题，
// key 只进 -H，绝不写入临时文件与任何日志）。成功返回合法 JSON；curl 传输
// 失败（rc≠0）→ conn=true 的 httpErr；空响应/非 JSON → conn=false（与 Go
// 通道同语义，交由外层 postJSON/getJSON 统一重试）。
func (c *Client) curlJSON(ctx context.Context, method, url string, body []byte) (json.RawMessage, error) {
	if c.cfg.CurlPath == "" {
		return nil, &httpErr{conn: true, body: "curl 未找到（PATH 无 curl，且 HIAPI_FORCE_CURL 已开启）"}
	}
	args := []string{
		"-sS",             // 静默但保留错误信息（stderr）
		"--ssl-no-revoke", // Windows Schannel 吊销检查在代理环境会卡死（client.py 同款）
		"--max-time", strconv.Itoa(int(c.cfg.RequestTTL / time.Second)),
	}
	tmp := ""
	if body != nil {
		f, err := os.CreateTemp("", "hiapi-payload-*.json")
		if err != nil {
			return nil, &httpErr{body: "curl 通道写 payload 临时文件失败: " + err.Error()}
		}
		tmp = f.Name()
		defer os.Remove(tmp) // payload 落盘即用即删，进程崩溃残留也在系统临时目录
		if _, err := f.Write(body); err != nil {
			f.Close()
			return nil, &httpErr{body: "curl 通道写 payload 失败: " + err.Error()}
		}
		if err := f.Close(); err != nil {
			return nil, &httpErr{body: "curl 通道写 payload 失败: " + err.Error()}
		}
		args = append(args, "-d", "@"+tmp)
	}
	args = append(args,
		"-X", method, url,
		"-H", "Authorization: Bearer "+c.cfg.APIKey,
		"-H", "Content-Type: application/json",
	)
	cmd := exec.CommandContext(ctx, c.cfg.CurlPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err() // 调用方取消/超时优先透出
	}
	if runErr != nil {
		rc := 1
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			rc = ee.ExitCode()
		}
		// curl 传输级失败：7=拒绝连接 28=超时 35=TLS 52=空回复 56=接收中断等。
		return nil, &httpErr{conn: true, body: fmt.Sprintf("curl rc=%d: %s", rc, truncate(stderr.String()))}
	}
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return nil, &httpErr{body: "空响应: " + truncate(stderr.String())}
	}
	if !json.Valid(raw) {
		return nil, &httpErr{body: "非JSON响应: " + truncate(string(raw))}
	}
	return json.RawMessage(raw), nil
}

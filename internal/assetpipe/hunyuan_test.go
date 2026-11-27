package assetpipe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 混元 3D 的测试。响应样本分两类，不要混：
//
//   - **实测原文**（testdata/*.json 与下面标注「实测」的字面量）：2026-11-26 用真 key
//     从接口拿到的，脱敏后原样保存。字段名/形状以它们为准。
//   - 假服务器（fake3D）：照实测响应的形状回放，用来跑通 提交→轮询→下载 的控制流。
//     它只证明「客户端逻辑正确」，不证明「接口长这样」——后者只有实测能证明。

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("读夹具失败 %s: %v", name, err)
	}
	return b
}

// ---- 解析：提交（实测原文）----

func TestParseSubmitRealResponse(t *testing.T) {
	id, err := ParseSubmit(200, fixture(t, "hunyuan-submit-ok.json"))
	if err != nil || id != "1517444826563379200" {
		t.Fatalf("JobId = %q, %v; want 1517444826563379200", id, err)
	}
}

// ---- 解析：查询（实测原文）----

func TestParseQueryRealRunning(t *testing.T) {
	job, err := ParseQuery(200, fixture(t, "hunyuan-query-run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "RUN" || IsTerminal(job.Status) || len(job.Files) != 0 || job.CreditsConsumed != 0 {
		t.Errorf("RUN 响应解析不对: %+v", job)
	}
}

func TestParseQueryRealDone(t *testing.T) {
	job, err := ParseQuery(200, fixture(t, "hunyuan-query-done.json"))
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "DONE" || !IsTerminal(job.Status) || !IsSuccess(job.Status) {
		t.Errorf("应判为成功终态: %q", job.Status)
	}
	// 实测：两项文件，OBJ + GLB，各带预览图。
	if len(job.Files) != 2 || job.Files[0].Type != "OBJ" || job.Files[1].Type != "GLB" {
		t.Fatalf("文件列表不对: %+v", job.Files)
	}
	for _, f := range job.Files {
		if !strings.HasSuffix(strings.SplitN(f.Url, "?", 2)[0], "_0.zip") && !strings.HasSuffix(strings.SplitN(f.Url, "?", 2)[0], "_0.glb") {
			t.Errorf("URL 形状不对: %.80s", f.Url)
		}
		if !strings.Contains(f.PreviewImageUrl, "preview_") {
			t.Errorf("预览图 URL 形状不对: %.80s", f.PreviewImageUrl)
		}
	}
	// GLB() 必须选对那一项（不能被排在前面的 OBJ 抢走）。
	glb, ok := job.GLB()
	if !ok || glb.Type != "GLB" || !strings.Contains(glb.Url, ".glb") {
		t.Errorf("GLB() 选错了文件: %+v ok=%v", glb, ok)
	}
	if job.CreditsConsumed != 20 {
		t.Errorf("额度消耗 = %d, want 20（实测值）", job.CreditsConsumed)
	}
}

// ---- 三种错误形状（全部实测原文）----
//
// 关键：业务失败也是 HTTP 200。只看状态码会把失败当成功。

func TestErrorShapes(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"鉴权失败 401 OpenAI 风格", 401,
			`{"error":{"id":"00000000000000000000000000000000","message":"Incorrect API key provided: . You can find your API key at https://console.cloud.tencent.com/ai3d/start.","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`,
			"invalid_api_key"},
		{"请求体不合法 400 Type/Code/Msg（文档写法的 data URI 就是这个）", 400,
			`{"Type":2,"Code":1001,"Msg":"Invalid param","Desc":""}`,
			"1001"},
		{"业务失败 HTTP 200：参数为空", 200,
			`{"Response":{"RequestId":"ac3f551f-373f-46a7-b4ee-92052b933a8a","Error":{"Code":"InvalidParameter.InvalidParameter","Message":"Prompt、ImageBase64、ImageUrl不能同时为空。"}}}`,
			"InvalidParameter.InvalidParameter"},
		{"业务失败 HTTP 200：任务不存在", 200,
			`{"Response":{"RequestId":"1cebeb96-b590-4325-a764-ac8c38e84b5b","Error":{"Code":"FailedOperation.JobNotFound","Message":"任务不存在。"}}}`,
			"FailedOperation.JobNotFound"},
		{"业务失败 HTTP 200：URL 非法（ImageUrl.Url 不收 data URI 的证据）", 200,
			`{"Response":{"RequestId":"c8ad49be-72e9-476a-9127-1a188b8d4f87","Error":{"Code":"InvalidParameterValue.UrlIllegal","Message":"URL格式不合法。"}}}`,
			"InvalidParameterValue.UrlIllegal"},
		{"业务失败 HTTP 200：图片格式不支持", 200,
			`{"Response":{"RequestId":"2086ad72-a725-460c-a5d9-44464c306d1d","Error":{"Code":"InvalidParameterValue.InvalidImageFormat","Message":"ImageFormat为，不在支持的图片格式列表[jpg, jpeg, png, bmp, tiff, webp]内。"}}}`,
			"InvalidParameterValue.InvalidImageFormat"},
	}
	// 错误识别是 submit / query 共用的（parseEnvelope），所以每条样本在
	// **两条路径**上都要能识别——不能只验一条。
	parsers := map[string]func(int, []byte) error{
		"submit": func(s int, b []byte) error { _, err := ParseSubmit(s, b); return err },
		"query":  func(s int, b []byte) error { _, err := ParseQuery(s, b); return err },
	}
	for _, c := range cases {
		for path, parse := range parsers {
			err := parse(c.status, []byte(c.body))
			var ae *APIError
			if !errors.As(err, &ae) {
				t.Errorf("%s [%s]: 应报 *APIError, got %T %v", c.name, path, err, err)
				continue
			}
			if ae.Status != c.status || ae.Code != c.code {
				t.Errorf("%s [%s]: Status=%d Code=%q, want %d %q", c.name, path, ae.Status, ae.Code, c.status, c.code)
			}
		}
	}
}

// 成功但没有 JobId / 没有 Status → ErrShape（接口改版的信号）。
func TestShapeErrors(t *testing.T) {
	if _, err := ParseSubmit(200, []byte(`{"Response":{"RequestId":"r1"}}`)); !errors.Is(err, ErrShape) {
		t.Errorf("无 JobId 应报 ErrShape: %v", err)
	}
	if _, err := ParseQuery(200, []byte(`{"Response":{"RequestId":"r1"}}`)); !errors.Is(err, ErrShape) {
		t.Errorf("无 Status 应报 ErrShape: %v", err)
	}
	if _, err := ParseSubmit(200, []byte(`<html>`)); err == nil {
		t.Error("非 JSON 应报错")
	}
	// 5xx 非 JSON：带原文报 *APIError。
	_, err := ParseSubmit(502, []byte(`<html>bad gateway</html>`))
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 502 || !strings.Contains(ae.Message, "bad gateway") {
		t.Errorf("非 JSON 5xx 处理不对: %v", err)
	}
}

// 终态判定：RUN 不是终态；DONE 是成功终态；没见过的状态不猜。
func TestStatusJudges(t *testing.T) {
	if IsTerminal("RUN") || IsSuccess("RUN") {
		t.Error("RUN 不应是终态")
	}
	if !IsTerminal("DONE") || !IsSuccess("DONE") {
		t.Error("DONE 应是成功终态")
	}
	// 未亲见的状态：FAIL 类按失败终态；其它按非终态（继续轮询，不猜）。
	for _, s := range []string{"FAIL", "FAILED"} {
		if !IsTerminal(s) || IsSuccess(s) {
			t.Errorf("%q 应是失败终态", s)
		}
	}
	for _, s := range []string{"", "WAIT", "done", "whatever"} {
		if IsTerminal(s) {
			t.Errorf("%q 未识别的状态不应判终态", s)
		}
	}
}

// ---- 种子图编码：纯 base64 的白底 JPEG ----

func solidRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

func TestEncodeSeedJPEG(t *testing.T) {
	// 半透明红：透明处应被压成白底。
	src := image.NewNRGBA(image.Rect(0, 0, 200, 150))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.NRGBA{200, 50, 50, 128}), image.Point{}, draw.Src)

	b64, err := EncodeSeedJPEG(src)
	if err != nil {
		t.Fatal(err)
	}
	// **不能带 data: 前缀**——带前缀实测被拒（400 Invalid param）。
	if strings.HasPrefix(b64, "data:") {
		t.Fatal("不能带 data: 前缀（实测被拒）")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("应是合法 JPEG: %v", err)
	}
	if img.Bounds().Dx() != 200 || img.Bounds().Dy() != 150 {
		t.Errorf("尺寸被改动: %v", img.Bounds())
	}
	// 半透明红（alpha=128）压在白底上 = 粉色：a·红 + (1−a)·白 = (e3, 98, 98)。
	// 透明处必须被白色填充而不是留黑/留透明——透明底在供应商那里可能被当成黑色。
	r, g, b, _ := img.At(5, 5).RGBA()
	got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
	want := [3]int{0xe3, 0x98, 0x98}
	for i := range want {
		if d := got[i] - want[i]; d < -12 || d > 12 {
			t.Errorf("混色不对: got R=%02x G=%02x B=%02x, want ≈ e3 98 98（JPEG 有损，容差 12）", got[0], got[1], got[2])
			break
		}
	}
}

func TestEncodeSeedJPEGResizes(t *testing.T) {
	decode := func(b64 string) image.Rectangle {
		raw, _ := base64.StdEncoding.DecodeString(b64)
		img, err := jpeg.Decode(strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		return img.Bounds()
	}
	small, err := EncodeSeedJPEG(solidRGBA(40, 60, color.NRGBA{1, 2, 3, 255}))
	if err != nil {
		t.Fatal(err)
	}
	if r := decode(small); r.Dx() < hunyuanMinSide || r.Dy() < hunyuanMinSide {
		t.Errorf("小图应放大到 ≥%d: %v", hunyuanMinSide, r)
	}
	big, err := EncodeSeedJPEG(solidRGBA(6000, 3000, color.NRGBA{1, 2, 3, 255}))
	if err != nil {
		t.Fatal(err)
	}
	if r := decode(big); r.Dx() > hunyuanMaxSide {
		t.Errorf("大图应缩到 ≤%d: %v", hunyuanMaxSide, r)
	}
	if _, err := EncodeSeedJPEG(image.NewNRGBA(image.Rect(0, 0, 0, 0))); err == nil {
		t.Error("空图应报错")
	}
}

// ---- 假服务器：照实测响应形状回放，走通 提交 → 轮询 → 下载 ----

// fake3D 回放混元网关的行为（形状照实测）。
type fake3D struct {
	submits atomic.Int32
	queries atomic.Int32
	polls   int // 需要查询几次才返回 DONE
	// submitBody / queryBody 可直接指定响应原文（测错误路径）。
	submitStatus int
	submitBody   string
	queryStatus  int
	queryBody    string
	key          string // 期望的 key；空 = 不检查
	glbBytes     []byte
	// 记录收到的请求体，供断言字段名。
	lastSubmitBody []byte
}

func (f *fake3D) handler(w http.ResponseWriter, r *http.Request) {
	if f.key != "" && r.Header.Get("Authorization") != "Bearer "+f.key {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"id":"0","message":"Incorrect API key provided","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`)
		return
	}
	base := "http://" + r.Host
	switch r.URL.Path {
	case "/v1/ai3d/submit":
		f.lastSubmitBody, _ = io.ReadAll(r.Body)
		// 照实测校验：只认 ImageBase64；带 data: 前缀 → 400 Invalid param。
		var req struct {
			ImageBase64 string `json:"ImageBase64"`
			ImageUrl    *struct {
				Url string `json:"Url"`
			} `json:"ImageUrl"`
		}
		json.Unmarshal(f.lastSubmitBody, &req)
		if req.ImageUrl != nil && strings.HasPrefix(req.ImageUrl.Url, "data:") {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"Type":2,"Code":1001,"Msg":"Invalid param","Desc":""}`)
			return
		}
		if req.ImageBase64 == "" {
			io.WriteString(w, `{"Response":{"RequestId":"ac3f551f","Error":{"Code":"InvalidParameter.InvalidParameter","Message":"Prompt、ImageBase64、ImageUrl不能同时为空。"}}}`)
			return
		}
		if strings.HasPrefix(req.ImageBase64, "data:") {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"Type":2,"Code":1001,"Msg":"Invalid param","Desc":""}`)
			return
		}
		f.submits.Add(1)
		if f.submitBody != "" {
			w.WriteHeader(orDefault(f.submitStatus, 200))
			io.WriteString(w, f.submitBody)
			return
		}
		io.WriteString(w, `{"Response":{"RequestId":"req-1","JobId":"job-1"}}`)

	case "/v1/ai3d/query":
		f.queries.Add(1)
		if f.queryBody != "" {
			w.WriteHeader(orDefault(f.queryStatus, 200))
			io.WriteString(w, f.queryBody)
			return
		}
		if int(f.queries.Load()) < f.polls {
			io.WriteString(w, `{"Response":{"Status":"RUN","ResultFile3Ds":[],"ErrorCode":"","ErrorMessage":"","ResultCreditDetails":"","ResultCreditConsumed":0,"RequestId":"r"}}`)
			return
		}
		io.WriteString(w, `{"Response":{"Status":"DONE","ResultFile3Ds":[`+
			`{"Type":"OBJ","Url":"`+base+`/files/a.zip","PreviewImageUrl":"`+base+`/files/p.png"},`+
			`{"Type":"GLB","Url":"`+base+`/files/a.glb","PreviewImageUrl":"`+base+`/files/p.png"}`+
			`],"ErrorCode":"","ErrorMessage":"","ResultCreditConsumed":20,"ResultCreditDetails":"{\"GenerateType-Normal\":20}","RequestId":"r"}}`)

	case "/files/a.glb":
		w.Write(f.glbBytes)
	case "/files/p.png":
		w.Write([]byte("preview-bytes"))
	case "/files/a.zip":
		w.Write([]byte("zip-not-used"))
	default:
		http.NotFound(w, r)
	}
}

func orDefault(v, d int) int {
	if v == 0 {
		return d
	}
	return v
}

func newFake(t *testing.T, f *fake3D) *Hunyuan3D {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	return NewHunyuan3D(HunyuanConfig{APIKey: "k", BaseURL: srv.URL,
		PollInterval: time.Millisecond, PollTimeout: 2 * time.Second})
}

func writeSeed(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "seed.png")
	// 用真 PNG 写盘（透明件），走 LoadImage → EncodeSeedJPEG 的完整路径。
	img := solidRGBA(200, 200, color.NRGBA{200, 50, 50, 128})
	fh, _ := os.Create(p)
	png.Encode(fh, img)
	fh.Close()
	return p
}

func TestGenerateEndToEnd(t *testing.T) {
	f := &fake3D{polls: 3, glbBytes: []byte("glTF-fake-model-bytes")}
	c := newFake(t, f)
	dir := t.TempDir()
	dst := filepath.Join(dir, "out", "a.glb")

	if err := c.Generate(context.Background(), writeSeed(t, dir), dst); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	b, _ := os.ReadFile(dst)
	if string(b) != "glTF-fake-model-bytes" {
		t.Errorf("下载内容不对（应取 GLB 那一项，不是 zip）: %q", b)
	}
	if f.submits.Load() != 1 {
		t.Errorf("应提交 1 次, got %d", f.submits.Load())
	}
	if f.queries.Load() < 3 {
		t.Errorf("应轮询到终态（≥3 次）, got %d", f.queries.Load())
	}
	// 请求体用的字段名必须是实测正确的那个。
	var sent map[string]any
	json.Unmarshal(f.lastSubmitBody, &sent)
	v, ok := sent["ImageBase64"]
	if !ok {
		t.Fatalf("请求体应使用 ImageBase64（实测：ImageUrl.Url 不收 base64）: %.60s", f.lastSubmitBody)
	}
	if s, _ := v.(string); strings.HasPrefix(s, "data:") || len(s) == 0 {
		t.Errorf("ImageBase64 应是纯 base64: %.30s", s)
	}
	if _, has := sent["Model"]; has {
		t.Errorf("不发 Model（走服务端默认，少一个可变项）")
	}
	// 预览图顺手存了。
	if _, err := os.Stat(dst + ".preview.png"); err != nil {
		t.Errorf("应保存预览图: %v", err)
	}
	// 幂等：再调一次不再提交（按件计费）。
	if err := c.Generate(context.Background(), writeSeed(t, dir), dst); err != nil {
		t.Fatal(err)
	}
	if f.submits.Load() != 1 {
		t.Errorf("已有产物时不应重复提交, got %d 次", f.submits.Load())
	}
}

// 文档写的 data URI 写法被拒 → 明确报错，不落半截文件。
func TestGenerateDocDataURIRejected(t *testing.T) {
	f := &fake3D{polls: 1, submitStatus: 400, submitBody: `{"Type":2,"Code":1001,"Msg":"Invalid param","Desc":""}`}
	c := newFake(t, f)
	dir := t.TempDir()
	dst := filepath.Join(dir, "a.glb")
	err := c.Generate(context.Background(), writeSeed(t, dir), dst)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "1001" {
		t.Fatalf("应报 *APIError(1001): %v", err)
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		t.Error("失败时不应留下模型文件")
	}
}

// 任务失败（HTTP 200 + 状态 FAIL）→ 明确报错，带接口的错误描述。
func TestGenerateTaskFailure(t *testing.T) {
	f := &fake3D{queryBody: `{"Response":{"Status":"FAIL","ResultFile3Ds":[],"ErrorCode":"InnerError","ErrorMessage":"content filtered","RequestId":"r"}}`}
	c := newFake(t, f)
	dir := t.TempDir()
	dst := filepath.Join(dir, "a.glb")
	err := c.Generate(context.Background(), writeSeed(t, dir), dst)
	if err == nil || !strings.Contains(err.Error(), "content filtered") {
		t.Errorf("错误应带接口的错误描述: %v", err)
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		t.Error("失败时不应留下模型文件")
	}
}

// 业务错误（JobNotFound，HTTP 200）→ 轮询立即失败，不傻等到超时。
func TestQueryBusinessErrorFailsFast(t *testing.T) {
	f := &fake3D{queryBody: `{"Response":{"RequestId":"1cebeb96","Error":{"Code":"FailedOperation.JobNotFound","Message":"任务不存在。"}}}`}
	c := newFake(t, f)
	start := time.Now()
	_, err := c.Wait(context.Background(), "nope")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "FailedOperation.JobNotFound" {
		t.Fatalf("应立即报 *APIError: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Error("业务错误不应重试到超时")
	}
	if f.queries.Load() != 1 {
		t.Errorf("业务错误只应查询 1 次, got %d", f.queries.Load())
	}
}

// 鉴权失败 → *APIError(invalid_api_key)，且错误里不含 key。
func TestGenerateBadKey(t *testing.T) {
	f := &fake3D{key: "right-key"}
	c := newFake(t, f)
	c.cfg.APIKey = "wrong-key-secret"
	dir := t.TempDir()
	err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb"))
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "invalid_api_key" {
		t.Fatalf("应报 *APIError(invalid_api_key), got %v", err)
	}
	if strings.Contains(err.Error(), "wrong-key-secret") {
		t.Error("错误信息不应包含 key")
	}
	if f.submits.Load() != 0 {
		t.Error("鉴权失败不应计入提交")
	}
}

// 没配 key → 明确报错，不发请求。
func TestGenerateNoKey(t *testing.T) {
	f := &fake3D{polls: 1, glbBytes: []byte("x")}
	c := newFake(t, f)
	c.cfg.APIKey = ""
	dir := t.TempDir()
	err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb"))
	if err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Errorf("应报未配置 key: %v", err)
	}
	if f.submits.Load() != 0 {
		t.Error("没 key 不应发请求")
	}
}

// 成功但 ResultFile3Ds 里没有 GLB → ErrShape。
func TestGenerateNoGLB(t *testing.T) {
	f := &fake3D{queryBody: `{"Response":{"Status":"DONE","ResultFile3Ds":[{"Type":"OBJ","Url":"http://x/a.zip"}],"RequestId":"r"}}`}
	c := newFake(t, f)
	dir := t.TempDir()
	err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb"))
	if !errors.Is(err, ErrShape) {
		t.Errorf("应报 ErrShape, got %v", err)
	}
}

// 一直在 RUN → 轮询超时后报错（不会永远卡住）。
func TestGeneratePollTimeout(t *testing.T) {
	f := &fake3D{queryBody: `{"Response":{"Status":"RUN","ResultFile3Ds":[],"RequestId":"r"}}`}
	c := newFake(t, f)
	c.cfg.PollTimeout = 30 * time.Millisecond
	dir := t.TempDir()
	start := time.Now()
	err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb"))
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Errorf("应报超时: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("超时没有及时返回")
	}
}

// ---- 可选参数：零值不发（保持已实测的行为），设了才发 ----

// 零值时请求体里**不能出现** FaceCount/ResultFormat/GenerateType——
// 不发 = 走服务端默认 = 已实测验证过的行为。
func TestOptionalParamsOmittedWhenZero(t *testing.T) {
	f := &fake3D{polls: 1, glbBytes: []byte("x")}
	c := newFake(t, f)
	dir := t.TempDir()
	if err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb")); err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	json.Unmarshal(f.lastSubmitBody, &sent)
	for _, k := range []string{"FaceCount", "ResultFormat", "GenerateType", "Model"} {
		if _, has := sent[k]; has {
			t.Errorf("零值时不应发 %s: %s", k, f.lastSubmitBody)
		}
	}
}

// 设了才发，且原样传出去。
func TestOptionalParamsSentWhenSet(t *testing.T) {
	f := &fake3D{polls: 1, glbBytes: []byte("x")}
	c := newFake(t, f)
	c.cfg.FaceCount = 30000
	c.cfg.ResultFormat = "GLB"
	c.cfg.GenerateType = "Normal"
	dir := t.TempDir()
	if err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb")); err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	json.Unmarshal(f.lastSubmitBody, &sent)
	if sent["FaceCount"] != float64(30000) || sent["ResultFormat"] != "GLB" || sent["GenerateType"] != "Normal" {
		t.Errorf("可选参数没有原样发出: %s", f.lastSubmitBody)
	}
}

// 不合法的值本地拦下，不发请求（省一次往返；范围来自实测报错原文）。
func TestConfigValidate(t *testing.T) {
	ok := []HunyuanConfig{
		{},                         // 全零值
		{FaceCount: 3000},          // 下界
		{FaceCount: 1500000},       // 上界
		{ResultFormat: "GLB"},      // 只要 GLB
		{GenerateType: "Geometry"}, // 白模
	}
	for i, c := range ok {
		if err := c.Validate(); err != nil {
			t.Errorf("ok[%d] 不应报错: %v", i, err)
		}
	}
	bad := []HunyuanConfig{
		{FaceCount: 2999}, // 实测：不在允许范围[3000, 1500000]内
		{FaceCount: 1500001},
		{FaceCount: -1},
		{ResultFormat: "BOGUS"}, // 实测：不在 [OBJ, GLB, STL, FBX, USDZ] 内
		{ResultFormat: "glb"},   // 大小写敏感（实测列表是大写）
		{GenerateType: "BOGUS"}, // 实测：仅支持 Normal,LowPoly,Geometry,Sketch
	}
	for i, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("bad[%d] 应报错: %+v", i, c)
		}
	}
	// 不合法时 Generate 不会发请求。
	f := &fake3D{polls: 1, glbBytes: []byte("x")}
	c := newFake(t, f)
	c.cfg.FaceCount = 2999
	dir := t.TempDir()
	err := c.Generate(context.Background(), writeSeed(t, dir), filepath.Join(dir, "a.glb"))
	if err == nil || !strings.Contains(err.Error(), "FaceCount") {
		t.Errorf("应报 FaceCount 范围错误: %v", err)
	}
	if f.submits.Load() != 0 {
		t.Error("不合法的参数不应发出请求")
	}
}

// ---- 断点恢复：pending 清单 ----
//
// 场景：上次运行提交了 a 成功但轮询超时（pending.json 留了 JobId），
// 本次重跑应 ResumeJob 恢复（混元侧可能已完成），**不重复提交**。

type fakeResumable struct {
	submits atomic.Int32
	resumes []string
}

func (f *fakeResumable) Generate(ctx context.Context, seed, dst string) error {
	return os.WriteFile(dst, []byte("glb"), 0o644)
}
func (f *fakeResumable) Name() string { return "fake-resumable" }
func (f *fakeResumable) SubmitJob(ctx context.Context, imageBase64 string) (string, error) {
	n := f.submits.Add(1)
	return fmt.Sprintf("job-%d", n), nil
}
func (f *fakeResumable) ResumeJob(ctx context.Context, jobID string, dst string) (JobState, error) {
	f.resumes = append(f.resumes, jobID)
	return JobDone, os.WriteFile(dst, []byte("resumed-glb"), 0o644)
}

func TestStepDResumesPending(t *testing.T) {
	dir := t.TempDir()
	seed := filepath.Join(dir, "a.png")
	os.WriteFile(seed, []byte("seed-bytes"), 0o644)
	r := NewRun(filepath.Join(dir, "run"))

	// 预置 pending 清单：a → job-abc（上次提交的）。
	pendingPath := filepath.Join(r.Dir, "d", "pending.json")
	os.MkdirAll(filepath.Dir(pendingPath), 0o755)
	os.WriteFile(pendingPath, []byte(`{"a":"job-abc"}`), 0o644)

	gen := &fakeResumable{}
	recs, err := r.StepD(context.Background(), gen, []string{seed}, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("应恢复 1 件, got %d", len(recs))
	}
	if len(gen.resumes) != 1 || gen.resumes[0] != "job-abc" {
		t.Errorf("应调用 ResumeJob(job-abc), got %v", gen.resumes)
	}
	// pending 应清空。
	b, _ := os.ReadFile(pendingPath)
	if strings.TrimSpace(string(b)) != "{}" {
		t.Errorf("完成后 pending 应清空: %s", b)
	}
}

func TestNewHunyuanFromEnv(t *testing.T) {
	t.Setenv("TC3D_API_KEY", "")
	if _, err := NewHunyuanFromEnv(); err == nil || !strings.Contains(err.Error(), "TC3D_API_KEY") {
		t.Errorf("缺 key 应报错并指明变量名: %v", err)
	}
	t.Setenv("TC3D_API_KEY", "  sk-test  ")
	c, err := NewHunyuanFromEnv()
	if err != nil || c.cfg.APIKey != "sk-test" {
		t.Errorf("应读取并去掉首尾空白: %v", err)
	}
	if c.Name() != "hunyuan3d" || !c.HasKey() {
		t.Error("Name/HasKey 不对")
	}
	if NewHunyuan3D(HunyuanConfig{APIKey: "k"}).cfg.BaseURL != hunyuanDefaultBase {
		t.Error("BaseURL 缺省不对")
	}
}

// Hunyuan3D 满足 Model3DGenerator / JobSubmitter / JobResumer（编译期断言）。
var (
	_ Model3DGenerator = (*Hunyuan3D)(nil)
	_ JobSubmitter     = (*Hunyuan3D)(nil)
	_ JobResumer       = (*Hunyuan3D)(nil)
)

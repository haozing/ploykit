package assetpipe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
)

// 腾讯混元生3D（专业版）—— OpenAI 兼容接口。实现 Model3DGenerator。
//
// 文档：https://cloud.tencent.com/document/product/1804/126189
// 文档与实际有出入的地方以下面的**实测**为准（2026-11-26 用真 key 逐项验证过）。
//
//	POST https://api.ai3d.cloud.tencent.com/v1/ai3d/submit
//	     Authorization: Bearer <TC3D_API_KEY>
//	     {"ImageBase64": "<纯 base64，不带 data: 前缀>"}
//	  →  {"Response":{"JobId":"1517444826563379200","RequestId":"…"}}
//	POST https://api.ai3d.cloud.tencent.com/v1/ai3d/query
//	     {"JobId":"…"}
//	  →  {"Response":{"Status":"RUN"|"DONE","ResultFile3Ds":[…],"ResultCreditConsumed":20,…}}
//
// 实测要点（每条都踩过）：
//
//   - **图片用 `ImageBase64` + 纯 base64**。文档说 `ImageUrl.Url` 支持
//     "data:image/jpeg;base64,…"——实测**不支持**：带 data URI 一律 HTTP 400
//     `{"Type":2,"Code":1001,"Msg":"Invalid param"}`；`ImageUrl.Url` 只收公网 URL。
//   - **响应都包在 `Response` 里**；**业务错误也是 HTTP 200**，在 `Response.Error`
//     里（`InvalidParameterValue.UrlIllegal`、`FailedOperation.JobNotFound`…）。
//     只看状态码会把失败当成功。
//   - 请求体本身不合法时是 **HTTP 400 + `{"Type":2,"Code":1001,"Msg":…}`**（第三种形状）。
//   - 鉴权失败是 **HTTP 401 + OpenAI 风格** `{"error":{"code":"invalid_api_key"}}`。
//   - 成功后 `ResultFile3Ds` 有两项：`Type:"OBJ"`（zip：obj+mtl+贴图）与
//     `Type:"GLB"`（单文件），每项带 `PreviewImageUrl`。本流程只取 GLB。
//   - **结果 URL 带签名、有效期 24 小时、下载不需要 Authorization** →
//     生成后必须立刻下载，不能只存 URL。
//   - 耗时：实测一件约 3 分钟（RUN → DONE）。每件消耗 20 点额度。
//   - 体积：实测单件 GLB 36MB（解压后贴图 ~20MB、网格 ~35MB）。面数默认 50 万，
//     OpenAI 兼容接口没暴露减面参数——30 件 ≈ 1GB，入库前需要减面/压缩。
//   - 并发上限 3；本实现串行，撞不到。JobId 有效期 24 小时。

// ---------- 配置 ----------

// HunyuanConfig 是混元 3D 客户端配置。零值取默认。
type HunyuanConfig struct {
	APIKey  string       // 必填（NewHunyuanFromEnv 从环境变量读）
	BaseURL string       // 缺省 https://api.ai3d.cloud.tencent.com
	HTTP    *http.Client // 缺省超时 180s（提交体带图、下载 36MB）
	// PollInterval / PollTimeout 是轮询节奏与总时限。仅为单测可注入。
	PollInterval time.Duration
	PollTimeout  time.Duration

	// 以下三项**零值 = 不发该字段**，走服务端默认（即已实测验证过的行为）。
	// 实测（2026-11-26，用非法值探测，接口会校验并报出允许范围）这些参数在
	// OpenAI 兼容接口上**都生效**，尽管官方文档页只列了 Prompt/Model/ImageUrl。
	//
	// FaceCount：面数，允许 [3000, 1500000]，服务端默认 500000。默认不发出时
	// 单件 GLB 约 31–36MB（贴图 ~20MB）。**减面到多少合适尚未实测**——要减面
	// 请显式指定，并先拿一两件对比体积与观感。
	FaceCount int
	// ResultFormat：OBJ / GLB / STL / FBX / USDZ。不发 = 服务端默认返回
	// OBJ(zip)+GLB 两份。只要 GLB 时填 "GLB"（少下载一个 ~28MB 的 zip）。
	ResultFormat string
	// GenerateType：Normal（带纹理，默认）/ LowPoly（智能拓扑）/ Geometry（白模）/
	// Sketch。本流程用 Normal：F1 负责换风格，但模型要带着「哪是玻璃哪是木头」的
	// 材质信息，纯白模会丢掉这些。
	GenerateType string
}

const (
	hunyuanDefaultBase = "https://api.ai3d.cloud.tencent.com"
	hunyuanDefaultTTL  = 180 * time.Second
	// 种子图限制（标准签名接口文档 /123447）：单边 128–5000 px，base64 后 ≤6MB。
	hunyuanMinSide = 128
	hunyuanMaxSide = 5000
	hunyuanMaxB64  = 6 << 20
	// 面数允许范围（实测报错原文：不在允许范围[3000, 1500000]内）。
	hunyuanFaceMin = 3000
	hunyuanFaceMax = 1500000
)

// NewHunyuanFromEnv 从环境变量 TC3D_API_KEY 构造。key 缺失报错（错误不含 key）。
func NewHunyuanFromEnv() (*Hunyuan3D, error) {
	key := strings.TrimSpace(os.Getenv("TC3D_API_KEY"))
	if key == "" {
		return nil, errors.New("assetpipe: 混元 3D 需要 TC3D_API_KEY（环境变量）")
	}
	return NewHunyuan3D(HunyuanConfig{APIKey: key}), nil
}

// Hunyuan3D 是混元生3D 生成器，实现 Model3DGenerator。
type Hunyuan3D struct {
	cfg  HunyuanConfig
	http *http.Client
}

// NewHunyuan3D 构造客户端。
func NewHunyuan3D(cfg HunyuanConfig) *Hunyuan3D {
	if cfg.BaseURL == "" {
		cfg.BaseURL = hunyuanDefaultBase
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 8 * time.Second
	}
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 15 * time.Minute
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: hunyuanDefaultTTL}
	}
	return &Hunyuan3D{cfg: cfg, http: hc}
}

// Validate 在发请求前校验参数范围——不合法的值本地就拦下，不浪费一次往返。
// 允许范围来自实测时接口报错里给出的原文。
func (c HunyuanConfig) Validate() error {
	if c.FaceCount != 0 && (c.FaceCount < hunyuanFaceMin || c.FaceCount > hunyuanFaceMax) {
		return fmt.Errorf("assetpipe: FaceCount %d 不在允许范围 [%d, %d] 内", c.FaceCount, hunyuanFaceMin, hunyuanFaceMax)
	}
	switch c.ResultFormat {
	case "", "OBJ", "GLB", "STL", "FBX", "USDZ":
	default:
		return fmt.Errorf("assetpipe: ResultFormat %q 不在支持列表 [OBJ, GLB, STL, FBX, USDZ] 内", c.ResultFormat)
	}
	switch c.GenerateType {
	case "", "Normal", "LowPoly", "Geometry", "Sketch":
	default:
		return fmt.Errorf("assetpipe: GenerateType %q 不在支持列表 [Normal, LowPoly, Geometry, Sketch] 内", c.GenerateType)
	}
	return nil
}

// Name 实现 Model3DGenerator。
func (h *Hunyuan3D) Name() string { return "hunyuan3d" }

// HasKey 报告是否已配置 key。
func (h *Hunyuan3D) HasKey() bool { return h.cfg.APIKey != "" }

// ---------- 断点续跑：已提交任务的恢复 ----------

// SubmitJob 实现 JobSubmitter：只提交、返回 JobId（不等待）。
func (h *Hunyuan3D) SubmitJob(ctx context.Context, imageBase64 string) (string, error) {
	body, err := json.Marshal(hunyuanSubmitReq{
		ImageBase64:  imageBase64,
		FaceCount:    h.cfg.FaceCount,
		ResultFormat: h.cfg.ResultFormat,
		GenerateType: h.cfg.GenerateType,
	})
	if err != nil {
		return "", err
	}
	status, raw, err := h.postRaw(ctx, "/v1/ai3d/submit", body)
	if err != nil {
		return "", err
	}
	return ParseSubmit(status, raw)
}

// ResumeJob 实现 JobResumer：继续等待已提交的任务（可能在上次运行超时后才完成），
// 完成则下载 GLB 到 dst。返回 JobDone 表示 dst 已就绪。
func (h *Hunyuan3D) ResumeJob(ctx context.Context, jobID string, dst string) (JobState, error) {
	job, err := h.Wait(ctx, jobID)
	if err != nil {
		return "", err
	}
	glb, ok := job.GLB()
	if !ok {
		return "", fmt.Errorf("%w: 任务 %s 完成但没有 GLB", ErrShape, jobID)
	}
	if err := h.download(ctx, glb.Url, dst); err != nil {
		return "", fmt.Errorf("assetpipe: 下载 GLB 失败（URL 24h 过期）: %w", err)
	}
	if glb.PreviewImageUrl != "" {
		_ = h.download(ctx, glb.PreviewImageUrl, dst+".preview.png")
	}
	return JobDone, nil
}

// ---------- 请求形状（实测）----------

// hunyuanSubmitReq 是提交请求体：**ImageBase64 + 纯 base64**（见文件头）。
//
// 可选参数零值 = 不发该字段（json:",omitempty"），走服务端默认——即已实测验证过
// 的行为。不发 Model：实测带不带都能过（早先 400 的真因是 data URI，不是 Model）。
type hunyuanSubmitReq struct {
	ImageBase64 string `json:"ImageBase64"`
	// FaceCount：[3000, 1500000]，默认 500000。
	FaceCount int `json:"FaceCount,omitempty"`
	// ResultFormat：OBJ / GLB / STL / FBX / USDZ；不发 = OBJ(zip)+GLB 两份。
	ResultFormat string `json:"ResultFormat,omitempty"`
	// GenerateType：Normal（默认）/ LowPoly / Geometry / Sketch。
	GenerateType string `json:"GenerateType,omitempty"`
}

type hunyuanQueryReq struct {
	JobId string `json:"JobId"`
}

// ---------- 响应形状（实测）----------

// envelope 是成功/业务失败响应的外壳。
type envelope struct {
	RequestId string `json:"RequestId"`
	// 业务错误——HTTP 200 也可能有。
	Error *struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	} `json:"Error"`
	JobId  string `json:"JobId"`
	Status string `json:"Status"`
	// 任务失败时的错误描述（进行中为空串）。
	ErrorCode    string `json:"ErrorCode"`
	ErrorMessage string `json:"ErrorMessage"`
	// ResultFile3Ds 是结果文件：OBJ（zip）+ GLB。
	ResultFile3Ds []struct {
		Type            string `json:"Type"` // "OBJ" | "GLB"
		Url             string `json:"Url"`
		PreviewImageUrl string `json:"PreviewImageUrl"`
	} `json:"ResultFile3Ds"`
	ResultCreditConsumed int    `json:"ResultCreditConsumed"`
	ResultCreditDetails  string `json:"ResultCreditDetails"`
}

// badParamBody 是请求体不合法时的 HTTP 400 响应（第三种形状）。
type badParamBody struct {
	Type int    `json:"Type"`
	Code int    `json:"Code"`
	Msg  string `json:"Msg"`
	Desc string `json:"Desc"`
}

// authErrorBody 是鉴权失败的 HTTP 401 响应（OpenAI 风格）。
type authErrorBody struct {
	Error *struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
}

// APIError 是接口返回的错误。
type APIError struct {
	Status  int    // HTTP 状态码
	Code    string // 接口给的 Code（InvalidParameterValue.UrlIllegal / invalid_api_key / "1001"）
	Message string // 接口给的 Message / Msg
}

func (e *APIError) Error() string {
	return fmt.Sprintf("assetpipe: 混元 3D 接口错误 HTTP %d [%s]: %s", e.Status, e.Code, e.Message)
}

// 任务状态（实测见到 RUN → DONE）。WAIT/FAIL 是同族取值，未亲见。
const (
	StatusRun  = "RUN"
	StatusDone = "DONE"
)

// HunyuanFile 是一个结果文件。
type HunyuanFile struct {
	Type            string // "OBJ" | "GLB"
	Url             string
	PreviewImageUrl string
}

// HunyuanJob 是一次 query 的结果。
type HunyuanJob struct {
	Status string
	Files  []HunyuanFile
	// ErrorCode / ErrorMessage 是任务失败时的描述。
	ErrorCode, ErrorMessage string
	// CreditsConsumed 是本件消耗的额度点数（实测 20）。
	CreditsConsumed int
	// Raw 是响应原文（调试用；不含 key）。
	Raw []byte
}

// GLB 返回 Type=GLB 的那个文件（本流程用它）；没有返回 false。
func (j *HunyuanJob) GLB() (HunyuanFile, bool) {
	for _, f := range j.Files {
		if strings.EqualFold(f.Type, "GLB") {
			return f, true
		}
	}
	return HunyuanFile{}, false
}

// ErrShape 是响应与实测形状不符的哨兵（接口改版时会触发，提醒回来核对）。
var ErrShape = errors.New("assetpipe: 混元 3D 响应与实测形状不符（接口可能改版）")

// parseEnvelope 按**三种实测形状**识别错误；成功则返回外壳。
//
// 每次响应只在这里解析一遍——判错和取字段共用同一次解析，不会出现
// 「报错信息与解析结果对不上」。
func parseEnvelope(status int, body []byte) (*envelope, error) {
	// ① 鉴权失败：HTTP 401 + OpenAI 风格。
	var ae authErrorBody
	if json.Unmarshal(body, &ae) == nil && ae.Error != nil {
		return nil, &APIError{Status: status, Code: ae.Error.Code, Message: ae.Error.Message}
	}
	// ② 请求体不合法：HTTP 400 + Type/Code/Msg。
	var bp badParamBody
	if json.Unmarshal(body, &bp) == nil && bp.Type != 0 {
		return nil, &APIError{Status: status, Code: fmt.Sprint(bp.Code), Message: bp.Msg}
	}
	// ③ 常规：响应包在 {"Response":{…}} 里（实测）。先取出 Response 的**原文**
	// 再解码——envelope 描述的是 Response 内部，直接拿整个响应体去解码会少剥
	// 一层，JobId/Status 全读不到（出过这 bug）。
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		if status < 200 || status >= 300 {
			return nil, &APIError{Status: status, Message: strings.TrimSpace(string(body))}
		}
		return nil, fmt.Errorf("assetpipe: 混元 3D 响应不是 JSON（HTTP %d）: %w", status, err)
	}
	respRaw, ok := top["Response"]
	if !ok {
		if status < 200 || status >= 300 {
			return nil, &APIError{Status: status, Message: strings.TrimSpace(string(body))}
		}
		return nil, fmt.Errorf("%w: 响应没有 Response 外壳（HTTP %d）: %.200s", ErrShape, status, string(body))
	}
	var env envelope
	if err := json.Unmarshal(respRaw, &env); err != nil {
		return nil, fmt.Errorf("assetpipe: Response 内容无法解析: %w", err)
	}
	// 业务错误：HTTP 200 也可能有，只看状态码会把失败当成功。
	if env.Error != nil {
		return nil, &APIError{Status: status, Code: env.Error.Code, Message: env.Error.Message}
	}
	if status < 200 || status >= 300 {
		return nil, &APIError{Status: status, Message: strings.TrimSpace(string(body))}
	}
	return &env, nil
}

// ParseSubmit 从提交响应取 JobId（入参是 HTTP 状态码 + 响应体原文）。
func ParseSubmit(status int, body []byte) (string, error) {
	env, err := parseEnvelope(status, body)
	if err != nil {
		return "", err
	}
	if env.JobId == "" {
		return "", fmt.Errorf("%w: 提交成功但 Response.JobId 为空: %.200s", ErrShape, string(body))
	}
	return env.JobId, nil
}

// ParseQuery 解析 query 响应（入参是 HTTP 状态码 + 响应体原文）。
func ParseQuery(status int, body []byte) (*HunyuanJob, error) {
	env, err := parseEnvelope(status, body)
	if err != nil {
		return nil, err
	}
	job := &HunyuanJob{
		Status:          env.Status,
		ErrorCode:       env.ErrorCode,
		ErrorMessage:    env.ErrorMessage,
		CreditsConsumed: env.ResultCreditConsumed,
		Raw:             bytes.Clone(body),
	}
	for _, f := range env.ResultFile3Ds {
		job.Files = append(job.Files, HunyuanFile{Type: f.Type, Url: f.Url, PreviewImageUrl: f.PreviewImageUrl})
	}
	if job.Status == "" {
		return job, fmt.Errorf("%w: query 响应没有 Status: %.200s", ErrShape, string(body))
	}
	return job, nil
}

// IsTerminal 报告状态是否终态。未识别的状态按「非终态」处理（继续轮询到超时），
// 不猜成失败——WAIT/FAIL 是同族取值但未亲见。
func IsTerminal(status string) bool {
	switch status {
	case StatusDone, "FAIL", "FAILED", "SUCCESS", "SUCCEED":
		return true
	}
	return false
}

// IsSuccess 报告是否成功终态。
func IsSuccess(status string) bool {
	switch status {
	case StatusDone, "SUCCESS", "SUCCEED":
		return true
	}
	return false
}

// ---------- 实现 ----------

// Generate 实现 Model3DGenerator：提交 → 轮询 → 立刻下载 GLB 到 dst。
func (h *Hunyuan3D) Generate(ctx context.Context, seed string, dst string) error {
	if h.cfg.APIKey == "" {
		return errors.New("assetpipe: 混元 3D 未配置 API key")
	}
	// 幂等：dst 已存在且非空则不重复提交（按件计费）。
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return nil
	}
	img, err := LoadImage(seed)
	if err != nil {
		return err
	}
	b64, err := EncodeSeedJPEG(img)
	if err != nil {
		return err
	}
	id, err := h.Submit(ctx, b64)
	if err != nil {
		return err
	}
	job, err := h.Wait(ctx, id)
	if err != nil {
		return fmt.Errorf("assetpipe: 混元 3D 任务 %s: %w", id, err)
	}
	glb, ok := job.GLB()
	if !ok {
		return fmt.Errorf("%w: 任务 %s 状态 %s，但 ResultFile3Ds 里没有 GLB（共 %d 个文件）",
			ErrShape, id, job.Status, len(job.Files))
	}
	// 结果 URL 24 小时过期 → 必须现在下载。
	if err := h.download(ctx, glb.Url, dst); err != nil {
		return fmt.Errorf("assetpipe: 下载 GLB 失败（任务 %s；URL 24h 过期）: %w", id, err)
	}
	// 预览图顺手存一份（快速目检用；失败不影响主流程）。
	if glb.PreviewImageUrl != "" {
		_ = h.download(ctx, glb.PreviewImageUrl, dst+".preview.png")
	}
	return nil
}

// EncodeSeedJPEG 把种子图压成白底 JPEG 的**纯 base64**（不带 data: 前缀）。
//
// 用 JPEG 不用 PNG：实测同一张图 JPEG 63KB / PNG 262KB，请求体小 4 倍。
// 透明件压到纯白底上——透明底在部分供应商那里会被当成黑色。
func EncodeSeedJPEG(img *image.NRGBA) (string, error) {
	w, ht := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || ht <= 0 {
		return "", errors.New("assetpipe: 种子图为空")
	}
	// 约束：单边 128–5000。太小的放大、太大的缩小。
	k := 1.0
	if s := hunyuanMinSide / float64(min(w, ht)); s > k {
		k = s
	}
	if s := hunyuanMaxSide / float64(max(w, ht)); s < k {
		k = s
	}
	src := FlattenOnWhite(img)
	if k != 1.0 {
		nw, nh := max(hunyuanMinSide, int(float64(w)*k+0.5)), max(hunyuanMinSide, int(float64(ht)*k+0.5))
		dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
		src = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 92}); err != nil {
		return "", fmt.Errorf("assetpipe: 种子图编码失败: %w", err)
	}
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())
	if len(b64) > hunyuanMaxB64 {
		return "", fmt.Errorf("assetpipe: 种子图 base64 后 %d 字节，超过上限 %d", len(b64), hunyuanMaxB64)
	}
	return b64, nil
}

// postRaw 发一个 JSON 请求，返回 HTTP 状态码与响应原文。**不判错**——
// 判错统一在 ParseSubmit/ParseQuery 里做，每次响应只解析一遍。
func (h *Hunyuan3D) postRaw(ctx context.Context, path string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.cfg.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	// key 只进请求头；任何错误路径都不携带它。
	req.Header.Set("Authorization", "Bearer "+h.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("assetpipe: 混元 3D 请求失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, raw, err
}

// SubmitRaw 提交任务，返回 (JobId, 响应原文, error)。d-probe 用原文看接口说了什么。
func (h *Hunyuan3D) SubmitRaw(ctx context.Context, imageBase64 string) (string, []byte, error) {
	// 参数范围本地先验，不合法的不发请求（省一次往返，报错也更直接）。
	if err := h.cfg.Validate(); err != nil {
		return "", nil, err
	}
	body, err := json.Marshal(hunyuanSubmitReq{
		ImageBase64:  imageBase64,
		FaceCount:    h.cfg.FaceCount,
		ResultFormat: h.cfg.ResultFormat,
		GenerateType: h.cfg.GenerateType,
	})
	if err != nil {
		return "", nil, err
	}
	status, raw, err := h.postRaw(ctx, "/v1/ai3d/submit", body)
	if err != nil {
		return "", raw, err
	}
	id, err := ParseSubmit(status, raw)
	return id, raw, err
}

// Submit 提交一个图生 3D 任务，返回 JobId。
func (h *Hunyuan3D) Submit(ctx context.Context, imageBase64 string) (string, error) {
	id, _, err := h.SubmitRaw(ctx, imageBase64)
	return id, err
}

// QueryRaw 查询一次任务状态，返回 (解析结果, 响应原文, error)。
func (h *Hunyuan3D) QueryRaw(ctx context.Context, jobID string) (*HunyuanJob, []byte, error) {
	body, err := json.Marshal(hunyuanQueryReq{JobId: jobID})
	if err != nil {
		return nil, nil, err
	}
	status, raw, err := h.postRaw(ctx, "/v1/ai3d/query", body)
	if err != nil {
		return nil, raw, err
	}
	job, err := ParseQuery(status, raw)
	return job, raw, err
}

// Query 查询一次任务状态。
func (h *Hunyuan3D) Query(ctx context.Context, jobID string) (*HunyuanJob, error) {
	job, _, err := h.QueryRaw(ctx, jobID)
	return job, err
}

// Wait 轮询任务直到终态，返回最后一次的 job。
//
// 接口明确报错（*APIError，如 JobNotFound）时**立即失败**——这类错误不会自己
// 变好，重试到超时没有意义。只有传输层错误才继续轮询。
func (h *Hunyuan3D) Wait(ctx context.Context, jobID string) (*HunyuanJob, error) {
	deadline := time.Now().Add(h.cfg.PollTimeout)
	var last *HunyuanJob
	var lastErr error
	for {
		job, err := h.Query(ctx, jobID)
		if err == nil {
			last = job
			if IsTerminal(job.Status) {
				if !IsSuccess(job.Status) {
					return job, fmt.Errorf("任务失败: %s（%s）", job.ErrorMessage, job.ErrorCode)
				}
				return job, nil
			}
		} else {
			var ae *APIError
			if errors.As(err, &ae) {
				return last, err
			}
			lastErr = err
		}
		if !time.Now().Before(deadline) {
			if last != nil {
				return last, fmt.Errorf("轮询超时（最后状态 %s）", last.Status)
			}
			return nil, fmt.Errorf("轮询超时: %w", lastErr)
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(h.cfg.PollInterval):
		}
	}
}

// download 下载文件到 dst（临时文件 + rename，避免半截文件被当成成品）。
//
// **不带 Authorization**：结果 URL 自带签名、落在 COS 域名上，实测无需鉴权；
// 不把 key 发到第三方域名。
func (h *Hunyuan3D) download(ctx context.Context, url, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := h.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".dl-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	n, err := io.Copy(tmp, resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n == 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, dst)
}

// Package videomcp registers the video_* MCP tools (§4.6) on the product
// mcpx server. Implementation pattern = devx tools.go: typed input struct
// with jsonschema tags, first line of every handler requireToolScope (PAT
// scope gate), then the shared ProjectService method (HTTP and MCP hit the
// same code). Tool errors surface as MCP error text carrying the webx error
// code (E_VIDEO_* / E_NOT_CONFIGURED / E_QUOTA_EXCEEDED); /mcp routes are
// contract-exempt (ADR 0014) so these tools do not appear in openapi.yaml.
package videomcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// Scope names (authz catalog keys; the wiring layer registers them).
const (
	ScopeRead   = "video:read"
	ScopeWrite  = "video:write"
	ScopeRender = "video:render"
)

// ErrScopeDenied mirrors devx.ErrScopeDenied semantics (tools_test asserts
// the message shape, not the sentinel identity).
var ErrScopeDenied = errors.New("videomcp: scope denied")

// addEffectIn is the video_add_effect_at_word input (package-level so tests
// can pin the wire shape). TargetElementID is the optional element-level
// target of the IR extension (T-10): it lands on Effect.TargetElementID
// (targetElementId in the IR document) and is write-time validated there.
//
// Params is map[string]any (批2 P1-2 catch-22)：此前是 json.RawMessage——
// jsonschema 库把 []byte 推成 "null|array of integer 0-255"，而服务端校验
// 又要求 JSON object（"params must be a JSON object"），两边互斥、任何
// params 都传不进去。object 化后 schema 与服务端语义一致；handler 再 marshal
// 回 Effect.Params 存的 RawMessage。有意保持 map 而非 per-type 结构体：效果
// 参数形状由 effect type 决定，工具层不做形状校验（服务端 ir.go Validate
// 才是 strict gate）。
type addEffectIn struct {
	ProjectID       string         `json:"project_id" jsonschema:"project id"`
	AnchorText      string         `json:"anchor_text" jsonschema:"anchor word text (must exist in words[]; miss = error)"`
	Occurrence      int            `json:"occurrence,omitempty" jsonschema:"0-based occurrence of the text among words (default 0)"`
	Type            string         `json:"type" jsonschema:"effect type: pulse|counter|highlight|shake|fade|glow"`
	Params          map[string]any `json:"params,omitempty" jsonschema:"effect params as a JSON OBJECT (shape depends on type) — highlight: {\"color\":\"#5FB3B3\"}; counter: {\"from\":0,\"to\":100,\"suffix\":\"%\",\"format\":\"0:{v}\",\"decimals\":2,\"durationFrames\":30}; pulse: {\"scale\":1.2}; shake: {\"intensity\":8}; fade: {\"opacity\":0.2}; glow: {\"color\":\"rgba(255,255,255,0.85)\",\"blurMin\":16,\"blurMax\":44,\"periodFrames\":60}; omit for per-type defaults"`
	TargetElementID string         `json:"target_element_id,omitempty" jsonschema:"optional element id the effect targets (must exist in elements[]; counter positions its host at that element's bbox)"`
	ExpectedVersion *int           `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
}

// Deps carries the service plus the capability probe (no capx import: the
// probe and the snapshotter are interfaces so the tools compile without
// chromedp). Snapshot nil = single-frame capture offline — the
// video_snapshot_frame tool then degrades to a structured E_NOT_CONFIGURED
// error telling the agent to fall back to video_inspect. FrameExtract nil =
// encoded-output frame extraction offline — video_render_frames degrades the
// same way (batch G 的两双眼睛走同一套桥接/降级约定).
type Deps struct {
	Svc *videoapp.ProjectService
	Cap videoapp.CapProbe
	// Components is the component-authoring service (remediation Task 6):
	// video_replace_component drives its Replace/RestoreVariant. Nil = the
	// tool degrades to E_NOT_CONFIGURED (capability offline, structured).
	Components *videoapp.ComponentService
	// ComponentCatalog is the unified catalog surface (Task 12). Nil =
	// video_list_components degrades to E_NOT_CONFIGURED.
	ComponentCatalog *videoapp.ComponentCataloger
	// Store serves the snapshot projection's asset inlining (data URIs, the
	// same zero-network document shape as the render pipeline). Optional: nil
	// only degrades video_snapshot_frame when the IR carries image elements.
	Store storagex.Store
	// Snapshot is the single-frame capture bridge INSTANCE (Task 17: the
	// composition root injects videorender.NewCapxSnapshotter(rt); nil =
	// capture offline — the snapshot tools degrade to E_NOT_CONFIGURED, the
	// same observable behavior as the old unwired global slot).
	Snapshot videoapp.Snapshotter
	// FrameExtract is the encoded-output frame extractor bridge instance
	// (videorender.NewRuntimeFrameExtractor(rt) in production wiring; nil =
	// video_render_frames reports E_NOT_CONFIGURED).
	FrameExtract videoapp.FrameExtractor
	// TmpDir is where video_render_frames materializes the finished MP4 for
	// ffmpeg (the video feature's VIDEO_TMP_DIR). Empty = os.TempDir().
	TmpDir string
}

// Visual-tool output bounds (delivery audit C-069/C-015). The eyes return
// real MCP ImageContent blocks (not base64 inside a JSON string), a bounded
// default thumbnail, and hard per-frame / per-batch byte ceilings so one call
// can never blow the model context or the transport.
const (
	// snapshotDefaultMaxEdge is the long-edge cap of the default snapshot
	// thumbnail (when the caller omits width/height).
	snapshotDefaultMaxEdge = 768
	// snapshotMaxOutputPixels caps a requested snapshot (2x of a 1080x1920
	// canvas still fits; a 2x 2160-square canvas does not).
	snapshotMaxOutputPixels = 12_000_000
	// imageMaxFrameBytes caps one returned PNG block.
	imageMaxFrameBytes = 8 << 20
	// imageMaxBatchBytes caps the PNG bytes of one tool result.
	imageMaxBatchBytes = 16 << 20
	// renderFramesMaxBytes caps the MP4 materialized to temp storage.
	renderFramesMaxBytes int64 = 512 << 20
	// renderFramesBudget bounds materialize + every ExtractFrame of one call.
	renderFramesBudget = 2 * time.Minute
)

// imageBlock is one PNG to return as an MCP ImageContent block.
type imageBlock struct {
	data []byte
	mime string
}

// imageToolResult is the visual tools' envelope: PNG bytes become real
// *mcp.ImageContent blocks (models receive them as images) and the metadata
// (frame/width/height/cached/etc.) rides in a small JSON TextContent.
type imageToolResult struct {
	meta   map[string]any
	images []imageBlock
}

func (r imageToolResult) content() ([]mcp.Content, error) {
	total := 0
	for i, im := range r.images {
		if len(im.data) == 0 {
			return nil, validationf("image frame %d is empty", i)
		}
		if len(im.data) > imageMaxFrameBytes {
			return nil, validationf(
				"image frame %d is %d bytes (limit %d per frame) — request fewer/smaller frames or a smaller width/height",
				i, len(im.data), imageMaxFrameBytes)
		}
		total += len(im.data)
		if total > imageMaxBatchBytes {
			return nil, validationf(
				"image result is %d bytes (limit %d total) — request fewer frames or a smaller width/height",
				total, imageMaxBatchBytes)
		}
	}
	b, _ := json.Marshal(r.meta)
	content := make([]mcp.Content, 0, 1+len(r.images))
	content = append(content, &mcp.TextContent{Text: string(b)})
	for _, im := range r.images {
		mime := im.mime
		if mime == "" {
			mime = "image/png"
		}
		content = append(content, &mcp.ImageContent{Data: im.data, MIMEType: mime})
	}
	return content, nil
}

// RegisterTools installs the video_* MCP tool family — the agent's hands and
// eyes over the video studio. Division of labor: the agent (the model) owns
// creative decisions and orchestration; the tools execute deterministically
// and report ground truth back. Registration order below is hands → eyes →
// misc (order carries no behavioral meaning).
//
//   - Hands (deterministic execution): video_compose lays out the whole IR
//     from a script; video_upsert_element / video_move_element /
//     video_animate_element / video_add_effect_at_word make surgical IR edits;
//     video_upload_asset brings material in; video_render spends quota.
//   - Eyes (ground truth to judge by): video_inspect returns the IR plus every
//     anchor's resolution (exact|same_text|nearest|missing);
//     video_snapshot_frame / video_preview_frames return rendered frames
//     before encoding (IR truth); video_render_frames returns frames of the
//     encoded MP4 (deliverable truth — catches encoder/subtitle issues).
//   - Plumbing / misc: video_create_project, video_set_script,
//     video_set_words, video_list_templates, video_list_projects,
//     video_get_render, video_validate, video_list_elements, and the
//     video_generate_video shortcut.
//
// Recommended orchestration order: video_create_project → video_set_script →
// video_list_templates → video_compose → video_inspect (fix missing anchors)
// → surgical refinement → video_snapshot_frame / video_preview_frames (look)
// → video_render → video_get_render (poll) → video_render_frames (verify the
// encoded output). Every hand edit feeds the eye loop: edit → inspect/
// snapshot → decide → edit again.
func RegisterTools(s *mcp.Server, deps Deps) {
	registerEmbedNodeTool(s, deps)
	registerReplaceComponentTool(s, deps)
	// Remediation Task 12: unified catalog + author-time compile.
	registerComponentCatalogTool(s, deps)
	registerCompileComponentTool(s, deps)
	// Delivery audit R-02: the visual review loop (look → conclude).
	registerComponentReviewTools(s, deps)
	// Remediation Task 13: the semantic authoring channel + controlled
	// free-visual freeze.
	registerPlanSceneTool(s, deps)
	registerFreezeSceneTool(s, deps)
	// Delivery audit R-11: the optional beat-analysis lane.
	registerAnalyzeTempoTool(s, deps)
	// Delivery audit r3 T3-13: advisory scene/render review (generate + read).
	registerReviewSceneTools(s, deps)
	registerReviewRenderTools(s, deps)
	// ==================== Hands: deterministic execution ====================

	// ---- video_compose (video:write) ----
	type composeIn struct {
		ProjectID       string           `json:"project_id" jsonschema:"project id"`
		Script          string           `json:"script" jsonschema:"narration script text (Chinese aware; blank lines split cards; 2-20 cards)"`
		Template        string           `json:"template" jsonschema:"template key from video_list_templates (cover|listicle|feature|chart|quote|endcard)"`
		Theme           string           `json:"theme" jsonschema:"theme key from video_list_templates (ink|midnight|vigoro|pastel)"`
		ExpectedVersion *int             `json:"expected_version,omitempty" jsonschema:"optimistic-lock version; omit to skip the check"`
		WorkspaceID     string           `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
		Motion          *videoapp.Motion `json:"motion,omitempty" jsonschema:"card motion {enter?, enterParam?, exit?, exitParam?} — effect names from video_list_effects; omit for a plain fade both ways"`
	}
	mcpAdd(s, "video_list_effects",
		"List the effects menu: named motion recipes (popIn, riseIn, dissolveOut, ...) the cards of a composition can enter and leave with. "+
			"Each entry says which element types it applies to, whether it targets a group (staggered), and its tunable params with defaults and ranges. "+
			"Pass a name as video_compose's motion.enter / motion.exit (with motion.enterParam / exitParam for overrides). "+
			"The recipes expand into IR animation atoms at compose; nothing but atoms reaches the IR.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (any, error) {
			return map[string]any{"effects": deps.Svc.EffectsCatalog()}, nil
		})

	mcpAdd(s, "video_compose",
		"Compose a whole video from one narration script (THE normal path — no hand-placed elements needed): cards are split from the script "+
			"(blank lines / list items), laid out with the chosen template × theme, timed against the derived word table (TTS → aligner → estimated, "+
			"never fails on missing TTS — check words_source), keyword highlights anchored at real words. Replaces the project IR wholesale (audio tracks survive) and bumps version. "+
			"Editing copy? Re-run compose with the corrected FULL script — cards are re-split and re-timed atomically (there is no per-card edit tool; surgical element tweaks remain available via video_upsert_element / video_move_element). "+
			"Response carries the card list, words_source, and every anchor resolution (reason: exact|same_text|nearest|missing). "+
			"After editing, call video_snapshot_frame to see the frame and judge visually; video_inspect shows the IR + anchor resolutions.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			input := videoapp.ComposeInput{
				Script: in.Script, TemplateKey: in.Template, ThemeKey: in.Theme, ExpectedVersion: in.ExpectedVersion,
			}
			if in.Motion != nil {
				input.Motion = *in.Motion
			}
			res, err := deps.Svc.ComposeProject(ctx, p, in.ProjectID, input)
			if err != nil {
				return nil, err
			}
			return res, nil
		})

	// ---- video_upsert_element (video:write) ----
	type upsertElementIn struct {
		ProjectID       string         `json:"project_id" jsonschema:"project id"`
		Element         map[string]any `json:"element" jsonschema:"element object {id,type:image|text|shape,src?,x,y,w,h,z,startFrame/endFrame (start_frame/end_frame accepted as aliases),transformOrigin?,clip?,mixBlendMode?,animations?}; src must be a video/<workspace>/ storage key uploaded first (unregistered src = 400 E_VIDEO_IR_INVALID details.field elements[N].src); transformOrigin is a CSS transform-origin like \"top left\"/\"50% 0\"/\"center\" (default 50% 50%, drives scaleIn/rotate pivot); clip is a FIXED camera window {x,y,w,h,radius} in canvas coordinates (the element's animations play inside the window, e.g. 卡框内房间相机); mixBlendMode is one of multiply|screen|overlay|soft-light|hard-light|color-dodge|color-burn|darken|lighten|difference|exclusion|hue|saturation|color|luminosity"`
		ExpectedVersion *int           `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
		WorkspaceID     string         `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_upsert_element",
		"Insert or replace one canvas element by id. REPLACE-WHOLESALE semantics: the existing element is discarded wholesale — animations and the startFrame/endFrame window on the existing element are dropped unless included in the new element (this is upsert, not a patch). "+
			"Frame-window and font-size fields accept both camelCase (startFrame/endFrame/fontSize, canonical) and snake_case aliases (start_frame/end_frame/font_size — matching list_elements' response field names); camelCase wins if both are sent. "+
			"Image src must reference an uploaded asset (video_upload_asset first); a dangling src is rejected at write time with E_VIDEO_IR_INVALID (asset not registered). "+
			"After editing, call video_snapshot_frame to see the frame and judge visually; video_inspect shows the IR + anchor resolutions.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in upsertElementIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			el, err := decodeElement(in.Element)
			if err != nil {
				return nil, err
			}
			version, _, err := deps.Svc.UpsertElement(ctx, p, in.ProjectID, el, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version}, nil
		})

	// ---- video_move_element (video:write) ----
	type moveElementIn struct {
		ProjectID       string  `json:"project_id" jsonschema:"project id"`
		ElementID       string  `json:"element_id" jsonschema:"element id to move"`
		X               float64 `json:"x" jsonschema:"new x (canvas px; clamped at projection)"`
		Y               float64 `json:"y" jsonschema:"new y"`
		ExpectedVersion *int    `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
		WorkspaceID     string  `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_move_element",
		"Reposition one element. After editing, call video_snapshot_frame to see the frame and judge visually; video_inspect shows the IR + anchor resolutions.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in moveElementIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if err := requireElementArg(ctx, deps, p, in.ProjectID, in.ElementID); err != nil {
				return nil, err
			}
			version, err := deps.Svc.MoveElement(ctx, p, in.ProjectID, in.ElementID, in.X, in.Y, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version}, nil
		})

	// ---- video_animate_element (video:write) ----
	type animateIn struct {
		ProjectID       string         `json:"project_id" jsonschema:"project id"`
		ElementID       string         `json:"element_id" jsonschema:"element id to animate"`
		Type            string         `json:"type" jsonschema:"animation type: move|scaleIn|rotate|fadeIn|fadeOut|resize"`
		From            map[string]any `json:"from,omitempty" jsonschema:"move start {x,y}; resize start {w,h} px"`
		To              map[string]any `json:"to,omitempty" jsonschema:"move end {x,y}; resize end {w,h} px"`
		AtFrame         *int           `json:"at_frame,omitempty" jsonschema:"explicit frame anchor (global timeline); mutually exclusive with start_anchor — use this when timing to the beat instead of to a script word"`
		FromValue       *float64       `json:"fromValue,omitempty" jsonschema:"scaleIn/rotate start value"`
		ToValue         *float64       `json:"toValue,omitempty" jsonschema:"scaleIn/rotate end value"`
		StartAnchor     string         `json:"start_anchor,omitempty" jsonschema:"anchor word text the animation starts at"`
		Occurrence      int            `json:"occurrence,omitempty" jsonschema:"anchor occurrence (default 0)"`
		DurationFrames  int            `json:"duration_frames" jsonschema:"animation length in frames (>0)"`
		Easing          string         `json:"easing,omitempty" jsonschema:"linear|power1.out|power2.out|power3.out|back.out|expo.out"`
		ExpectedVersion *int           `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
		WorkspaceID     string         `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_animate_element",
		"Append an animation to an element (move/scaleIn/rotate/fadeIn/fadeOut/resize). "+
			"Timing: start_anchor ties it to a script word; at_frame (0-based, global timeline, mutually exclusive with start_anchor) ties it to an explicit beat — resize is width/height px from {w,h} to {w,h}, top-left anchored. "+
			"After editing, call video_snapshot_frame to see the frame and judge visually; video_inspect shows the IR + anchor resolutions.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in animateIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			an := videoapp.ElementAnimation{
				Type: in.Type, DurationFrames: in.DurationFrames, Easing: in.Easing,
				FromValue: in.FromValue, ToValue: in.ToValue,
			}
			if in.From != nil {
				pt, perr := decodePoint(in.From)
				if perr != nil {
					return nil, perr
				}
				an.From = pt
			}
			if in.To != nil {
				pt, perr := decodePoint(in.To)
				if perr != nil {
					return nil, perr
				}
				an.To = pt
			}
			if in.StartAnchor != "" {
				an.StartAnchor = &videoapp.Anchor{Text: in.StartAnchor, Occurrence: in.Occurrence}
			}
			an.AtFrame = in.AtFrame
			if err := requireElementArg(ctx, deps, p, in.ProjectID, in.ElementID); err != nil {
				return nil, err
			}
			version, rf, err := deps.Svc.AnimateElement(ctx, p, in.ProjectID, in.ElementID, an, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "resolvedFrom": rf}, nil
		})

	// ---- video_add_effect_at_word (video:write) ----
	type addEffectWorkspaceIn struct {
		addEffectIn
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_add_effect_at_word",
		"Add a motion effect anchored at a word. Resolved word index + reason come back in resolvedFrom. Pass target_element_id to bind the effect to an existing element (counter renders at that element's position). "+
			"params is a JSON OBJECT whose shape depends on type — highlight: {\"color\":\"#5FB3B3\"}, counter: {\"from\":0,\"to\":100}; omit it for per-type defaults. "+
			"After editing, call video_snapshot_frame to see the frame and judge visually; video_inspect shows the IR + anchor resolutions.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in addEffectWorkspaceIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			// params map → Effect.Params 的 RawMessage（省略时保持 nil，效果走
			// per-type 默认值——与旧行为一致）。
			params, err := effectParamsRaw(in.Params)
			if err != nil {
				return nil, err
			}
			version, rf, err := deps.Svc.AddEffectAtWord(ctx, p,
				in.ProjectID, videoapp.Anchor{Text: in.AnchorText, Occurrence: in.Occurrence},
				in.Type, params, in.TargetElementID, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "resolvedFrom": rf}, nil
		})

	// ---- video_upload_asset (video:write) ----
	type uploadIn struct {
		ProjectID   string `json:"project_id" jsonschema:"project id the asset belongs to"`
		Filename    string `json:"filename" jsonschema:"original filename (extension informs content-type detection when content_type is omitted)"`
		ContentType string `json:"content_type,omitempty" jsonschema:"image/png|image/jpeg|image/gif|image/webp|audio/mpeg|audio/mp4|audio/wav|font/woff2"`
		DataBase64  string `json:"data_base64" jsonschema:"file bytes, base64 (≤ ~700KB; large assets go through the REST multipart endpoint)"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_upload_asset",
		"Upload one small asset (image/audio/woff2-font ≤700KB base64). Stored content-addressed under video/<workspace>/assets/<project>/. Returns the storage key for element src / audio keys (attach audio with video_set_audio) / fontAssets entries "+
			"(brand fonts: upload the woff2 with content_type font/woff2, then reference the returned key in the IR's fontAssets [{key,family,weight}] via PUT /api/video/projects/{id}/ir — the projector inlines it as an @font-face and validates the key like an image src).",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in uploadIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			// Length gate BEFORE decoding: the /mcp body limit is tens of MiB,
			// so decoding first would allocate ~3/4 of the body only to reject
			// it against the 700KB asset limit.
			maxEncoded := base64.StdEncoding.EncodedLen(int(videoapp.UploadLimit)) + 4
			if len(in.DataBase64) > maxEncoded {
				return nil, videoapp.ErrAssetTooLarge
			}
			data, err := base64Decode(in.DataBase64)
			if err != nil {
				return nil, videoapp.ErrAssetUnsupported
			}
			if int64(len(data)) > videoapp.UploadLimit {
				return nil, videoapp.ErrAssetTooLarge
			}
			ct := in.ContentType
			if ct == "" {
				ct = contentTypeFromName(in.Filename)
			}
			key, err := deps.Svc.UploadAsset(ctx, p, in.ProjectID, in.Filename, ct, data, videoapp.UploadLimit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"key": key, "url": "/api/video/files/" + key, "size": len(data)}, nil
		})

	// ---- video_set_audio (video:write) ----
	// G-01（批G 提案）：音频挂载断链的补口——上传工具承诺了 audio keys 却
	// 无消费路径。null 语义 = 清除对应轨（Audio 指针字段天然支持）。
	// 输入类型 setAudioIn 在包级（tools_test 钉 wire 形状）。
	mcpAdd(s, "video_set_audio",
		"Attach or update voice/BGM audio tracks on the project (the keys video_upload_asset returned). "+
			"PATCH semantics: a key field you omit is left unchanged; pass null (or an empty string) to clear that track; pass a key to set it. At least one of voice_key/bgm_key must be present. "+
			"A key must reference a registered AUDIO asset (kind=audio, <=700KB uploaded via video_upload_asset); non-audio keys are rejected at write time (E_VIDEO_IR_INVALID). "+
			"voice_duration_sec extends the render timeline when the voice runs past meta duration; volume fields are 0-1. "+
			"After setting audio, video_inspect shows the audio block and video_render mixes it into the MP4.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in setAudioIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(in.ProjectID) == "" {
				return nil, webx.NewValidation("project_id is required")
			}
			voiceSet := in.voiceSet || in.VoiceKey != nil
			bgmSet := in.bgmSet || in.BGMKey != nil
			if !voiceSet && !bgmSet {
				return nil, webx.NewValidation("at least one of voice_key or bgm_key is required (omit a field to leave that track unchanged; pass null or an empty string to clear it)")
			}
			patch := videoapp.AudioPatch{SetVoice: voiceSet, SetBGM: bgmSet}
			if voiceSet && in.VoiceKey != nil {
				if key := strings.TrimSpace(*in.VoiceKey); key != "" {
					if len(key) > 1024 {
						return nil, webx.NewValidation("voice_key is too long")
					}
					ok, aerr := deps.Svc.CanAccessAudioKey(ctx, p, key)
					if aerr != nil {
						return nil, aerr
					}
					if !ok {
						return nil, webx.NewError(400, "E_VIDEO_IR_INVALID",
							"audio key "+key+" is not a registered audio asset (upload via video_upload_asset / POST /api/video/assets with an audio content type first)")
					}
					patch.Voice = &videoapp.AudioTrack{Key: key, DurationSec: in.VoiceDuration, Volume: in.VoiceVolume}
				}
			}
			if bgmSet && in.BGMKey != nil {
				if key := strings.TrimSpace(*in.BGMKey); key != "" {
					if len(key) > 1024 {
						return nil, webx.NewValidation("bgm_key is too long")
					}
					ok, aerr := deps.Svc.CanAccessAudioKey(ctx, p, key)
					if aerr != nil {
						return nil, aerr
					}
					if !ok {
						return nil, webx.NewError(400, "E_VIDEO_IR_INVALID",
							"audio key "+key+" is not a registered audio asset (upload via video_upload_asset / POST /api/video/assets with an audio content type first)")
					}
					patch.BGM = &videoapp.AudioTrack{Key: key, Volume: in.BGMVolume}
				}
			}
			version, audio, err := deps.Svc.PatchAudio(ctx, p, in.ProjectID, patch, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "audio": audio}, nil
		})

	// ---- video_render (video:render) ----
	type renderParams struct {
		FPS           int      `json:"fps,omitempty" jsonschema:"output fps (default meta.fps)"`
		Width         int      `json:"width,omitempty" jsonschema:"output width (default meta.width)"`
		Height        int      `json:"height,omitempty" jsonschema:"output height (default meta.height)"`
		BurnSubtitles bool     `json:"burn_subtitles" jsonschema:"legacy flag: true = subtitle_mode burn"`
		SubtitleMode  string   `json:"subtitle_mode,omitempty" jsonschema:"burn|soft|none (default from burn_subtitles)"`
		BGMVolume     *float64 `json:"bgm_volume,omitempty" jsonschema:"bgm volume override 0-1 (0 mutes the bgm track; omit = use the track default)"`
	}
	type renderIn struct {
		ProjectID       string       `json:"project_id" jsonschema:"project id"`
		Params          renderParams `json:"params,omitempty" jsonschema:"render overrides"`
		ExpectedVersion *int         `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
		RequestID       string       `json:"request_id,omitempty" jsonschema:"idempotency key: retries with the same request_id return the first submission instead of charging quota twice"`
		WorkspaceID     string       `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_render",
		"Submit a render of the project's IR snapshot. Fails with E_NOT_CONFIGURED when the render capability is offline (no quota spent), E_QUOTA_EXCEEDED when the monthly quota is out. "+
			"Once video_get_render reports succeeded, fetch the finished file's output_url with Authorization: Bearer <PAT> PLUS the X-Workspace-Id header (workspace member) — a bare PAT GET returns 400 E_VALIDATION.",
		ScopeRender, func(ctx context.Context, _ *mcp.CallToolRequest, in renderIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			pp := in.Params
			params := videoapp.RenderParams{
				FPS: pp.FPS, Width: pp.Width, Height: pp.Height,
				BurnSubtitles: pp.BurnSubtitles, SubtitleMode: pp.SubtitleMode, BGMVolume: pp.BGMVolume,
			}
			r, err := deps.Svc.SubmitRender(ctx, p, in.ProjectID, params, in.ExpectedVersion, in.RequestID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"render_id": r.ID, "status": r.Status}, nil
		})

	// ---- video_cancel_render (video:render) ----
	// freefilm P1-12: stops a queued/running render — the row CASes to
	// interrupted (quota released via the released_at claim) and the
	// in-flight capture/encode context is canceled so the pipeline stops
	// instead of finishing into a discarded render. already-terminal renders
	// answer stopped=false (nothing to stop, not an error).
	type cancelRenderIn struct {
		RenderID    string `json:"render_id" jsonschema:"render id (from video_render / video_list_renders)"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_cancel_render",
		"Cancel a queued or running render: the render row moves to the terminal interrupted state (its quota spend is released) and the paired river job is cancelled (the in-flight capture/encode stops, even on another instance). "+
			"Already-terminal (succeeded/failed/interrupted) or out-of-workspace renders answer 409 E_VIDEO_RENDER_NOT_CANCELLABLE — nothing to cancel (same as the REST cancel endpoint). Same workspace scoping as the rest of the render tools.",
		ScopeRender, func(ctx context.Context, _ *mcp.CallToolRequest, in cancelRenderIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(in.RenderID) == "" {
				return nil, webx.NewValidation("render_id is required")
			}
			// Task 17: the cancel goes through RenderService (Svc.Cancel →
			// the injected RenderCanceler); no videorender import here.
			render, err := deps.Svc.Cancel(ctx, p, in.RenderID)
			if err != nil {
				return nil, err
			}
			// RenderService answers ErrRenderNotCancellable (409
			// E_VIDEO_RENDER_NOT_CANCELLABLE) for already-terminal, missing or
			// cross-workspace renders — the same contract as REST.
			return map[string]any{"render_id": render.ID, "stopped": true, "status": render.Status}, nil
		})

	// ==================== Eyes: ground truth to judge by ====================

	// ---- video_inspect (video:read) ----
	type inspectIn struct {
		ProjectID   string `json:"project_id" jsonschema:"project id (from video_list_projects)"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_inspect",
		"Read the project's current state — the agent's screen reader. Returns the full IR snapshot (elements, effects, animations, words) plus "+
			"resolutions[]: for every effect/animation anchor the resolved word index and reason (exact|same_text|nearest|missing). "+
			"A missing anchor means that effect/animation will NOT appear in the render — fix the anchor first (video_set_script / video_set_words / "+
			"video_add_effect_at_word), then render. Pair with video_snapshot_frame for the visual pixel check.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in inspectIn) (any, error) {
			// /mcp 不挂 wsMW：PAT principal 的 WorkspaceID 可能为空，先解析
			// （单工作区 scope 解析 / 显式 workspace_id 经 AllowsWorkspace
			// 校验）——空 workspace 直查会变成 uuid 空串 SQL 错。
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			pr, err := deps.Svc.Get(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ir": pr.IR, "version": pr.Version,
				"resolutions": videoapp.ResolveAll(pr.IR, videoapp.PrevWordIndexes(pr.IR)),
			}, nil
		})

	// ---- video_snapshot_frame (video:write) ----
	// 截图走浏览器（headless Chrome 起页 + seek + 截屏），成本远高于一次 DB
	// 读——权限因此落 video:write 而非 video:read。agent 的"眼睛"：改完 IR
	// 调本工具按帧号拿一张 PNG 自行评判（标题大小/配色/布局/元素重叠）。
	mcpAdd(s, "video_snapshot_frame",
		"Capture ONE rendered frame of the current IR as an MCP image block (PNG) plus a small JSON metadata block — the agent's eyes: call it after every edit to visually judge the result "+
			"(title size, colors, layout, element overlap). For 2-6 frames at once use video_preview_frames (one projection render for the whole batch, saves per-call round trips). "+
			"Frame numbers are 0-based; negative frames are rejected and frames above duration_frames-1 are clamped to the last frame and "+
			"the response says so. By default returns a bounded thumbnail (long edge <= 768); pass width AND height together to override (odd values rejected — yuv420p contract). "+
			"Identical (version, frame, size) captures within 5 minutes return the cached PNG (cached=true, zero cost). "+
			"Offline capture capability = structured E_NOT_CONFIGURED error: fall back to video_inspect (IR + anchor resolutions) instead.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in snapshotIn) (any, error) {
			// 前置校验 + 能力探针（DB 无关，单测直接打这个函数）。
			p, snap, err := prepareSnapshot(ctx, deps, webx.PrincipalFrom(ctx), in)
			if err != nil {
				return nil, err
			}
			// 项目取数：workspace 谓词先行（Get 的语义），跨工作区 id 与
			// 不存在 id 同样 404——不存在性不泄漏。
			pr, err := deps.Svc.Get(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			total := videoapp.DurationFrames(pr.IR, pr.IR.Meta.FPS)
			frame := in.Frame
			clamped := false
			if frame > total-1 {
				frame, clamped = total-1, true
			}
			geom, err := snapshotGeometry(pr.IR.Meta.Width, pr.IR.Meta.Height, in.Width, in.Height)
			if err != nil {
				return nil, err
			}
			html, err := projectHTML(ctx, deps, p.WorkspaceID, pr.IR)
			if err != nil {
				return nil, err
			}
			// Hard server-side cap (freefilm P0-7): a snapshot that outlives
			// its client keeps a pool Chrome busy for minutes; with direct
			// seeks it should take seconds, so two minutes is already generous.
			cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			res, err := snap.Snapshot(cctx, videoapp.SnapshotDoc{
				HTML:       html,
				TimelineID: "main",
				// Unforgeable cache identity: workspace + project + version.
				// The version alone is per-project (every project starts at 1),
				// which made the process-wide capture cache serve one tenant's
				// frame to another (delivery audit P0).
				CacheScope: p.WorkspaceID + "/" + pr.ID + "/" + strconv.Itoa(pr.Version),
			}, videoapp.SnapshotSpec{
				Width: geom.CanvasW, Height: geom.CanvasH, Scale: geom.Scale,
				FPS:            pr.IR.Meta.FPS,
				Frame:          frame,
				DurationFrames: total,
			})
			if err != nil {
				// 桥接未接线（stub 构建 / 运行时惰性）：结构化降级——agent 能
				// 读懂去退化用 video_inspect。
				if errors.Is(err, videoapp.ErrSnapshotNotConfigured) {
					return nil, videoapp.ErrNotConfigured
				}
				return nil, err
			}
			out := map[string]any{
				"frame":           res.Frame,
				"width":           res.Width,
				"height":          res.Height,
				"duration_frames": res.DurationFrames,
				"cached":          res.Cached,
			}
			if clamped {
				out["frame_clamped"] = true
				out["hint"] = "frame was out of range and clamped to the last frame (" + strconv.Itoa(total-1) + ") of " + strconv.Itoa(total)
			}
			return imageToolResult{meta: out, images: []imageBlock{{data: res.PNG, mime: "image/png"}}}, nil
		})

	// ---- video_preview_frames (video:write) ----
	// G-02 多帧批量眼：一次调用截 2-6 帧。桥接层 SnapshotMulti 在同一文档
	// 一次投影渲染收集全部目标帧（投影/浏览器起页只付一次），每帧独立缓存
	// 键（命中跳过重截——同一版本反复预览趋近零成本）。权限与单帧一致
	// （video:write——同样要起浏览器）。
	mcpAdd(s, "video_preview_frames",
		"Capture 2-6 rendered frames of the current IR in ONE call — returns one MCP image block per frame plus a small JSON metadata block. The batch eye for visual self-review: compare card transitions, "+
			"check a whole animation across its span, review layout at several moments with a single projection render instead of repeated single-frame calls "+
			"(video_snapshot_frame stays for the one-frame case). Frames are 0-based, deduped and sorted; negative frames are rejected and frames above duration_frames-1 are clamped to the last frame "+
			"(clamped frames are flagged in the metadata). By default each frame is a bounded thumbnail (long edge <= 768); pass width AND height together to override (odd values rejected). "+
			"Per-frame (version, frame, size) caching applies: hit frames come back with cached=true at zero cost. "+
			"Offline capture capability = structured E_NOT_CONFIGURED error: fall back to video_inspect instead. "+
			"To verify the ENCODED deliverable (after render) use video_render_frames — this tool sees the pre-encode IR projection.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in previewFramesIn) (any, error) {
			p, snap, err := prepareSnapshot(ctx, deps, webx.PrincipalFrom(ctx), snapshotIn{
				ProjectID:   in.ProjectID,
				Frame:       0,
				Width:       in.Width,
				Height:      in.Height,
				WorkspaceID: in.WorkspaceID,
			})
			if err != nil {
				return nil, err
			}
			if len(in.Frames) < 2 || len(in.Frames) > 6 {
				return nil, webx.NewValidation("frames must contain 2-6 frame numbers")
			}
			multi := videoapp.MultiFor(snap)
			if multi == nil {
				return nil, videoapp.ErrNotConfigured
			}
			pr, err := deps.Svc.Get(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			total := videoapp.DurationFrames(pr.IR, pr.IR.Meta.FPS)
			geom, err := snapshotGeometry(pr.IR.Meta.Width, pr.IR.Meta.Height, in.Width, in.Height)
			if err != nil {
				return nil, err
			}
			// 去重升序 + 越界钳制（钳到最后一帧并在响应里标记——单帧工具
			// 同款语义，批量路径保持一致）。
			seen := map[int]bool{}
			frames := make([]int, 0, len(in.Frames))
			clampedSet := map[int]bool{}
			for _, f := range in.Frames {
				if f < 0 {
					return nil, webx.NewValidation("frames must be >= 0 (0-based frame numbers)")
				}
				if f > total-1 {
					clampedSet[total-1] = true
					f = total - 1
				}
				if !seen[f] {
					seen[f] = true
					frames = append(frames, f)
				}
			}
			sortInts(frames)
			html, err := projectHTML(ctx, deps, p.WorkspaceID, pr.IR)
			if err != nil {
				return nil, err
			}
			// Hard server-side cap (freefilm P0-7): same rationale as the
			// single-frame tool.
			cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			results, err := multi.SnapshotMulti(cctx, videoapp.SnapshotDoc{
				HTML:       html,
				TimelineID: "main",
				// Unforgeable cache identity: workspace + project + version.
				// The version alone is per-project (every project starts at 1),
				// which made the process-wide capture cache serve one tenant's
				// frame to another (delivery audit P0).
				CacheScope: p.WorkspaceID + "/" + pr.ID + "/" + strconv.Itoa(pr.Version),
			}, videoapp.SnapshotSpec{
				Width: geom.CanvasW, Height: geom.CanvasH, Scale: geom.Scale,
				FPS:            pr.IR.Meta.FPS,
				DurationFrames: total,
			}, frames)
			if err != nil {
				if errors.Is(err, videoapp.ErrSnapshotNotConfigured) {
					return nil, videoapp.ErrNotConfigured
				}
				return nil, err
			}
			outFrames := make([]map[string]any, 0, len(results))
			images := make([]imageBlock, 0, len(results))
			for _, res := range results {
				entry := map[string]any{
					"frame":  res.Frame,
					"width":  res.Width,
					"height": res.Height,
					"cached": res.Cached,
				}
				if clampedSet[res.Frame] {
					entry["frame_clamped"] = true
				}
				outFrames = append(outFrames, entry)
				images = append(images, imageBlock{data: res.PNG, mime: "image/png"})
			}
			return imageToolResult{
				meta: map[string]any{
					"frames":          outFrames,
					"duration_frames": total,
				},
				images: images,
			}, nil
		})

	// ============ Plumbing & misc: discovery, words, shortcut ============

	// ---- video_create_project (video:write) ----
	type createIn struct {
		Title       string `json:"title" jsonschema:"project title (1-200 chars after trim)"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_create_project",
		"Create a video studio project. Returns the id and initial version (1).",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			pr, err := deps.Svc.Create(ctx, p, in.Title)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": pr.ID, "version": pr.Version}, nil
		})

	// ---- video_set_script (video:write) ----
	type setScriptIn struct {
		ProjectID       string `json:"project_id" jsonschema:"project id"`
		Script          string `json:"script" jsonschema:"new script text (≤5000 chars); words re-derived (TTS → aligner → estimated)"`
		ExpectedVersion *int   `json:"expected_version,omitempty" jsonschema:"optimistic-lock version; omit to skip the check"`
		WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_set_script",
		"Replace the narration script. Words are re-derived and every effect/animation anchor is re-resolved; the response lists which anchors drifted. "+
			"An empty/whitespace script is rejected at the tool layer (an empty script would clear the word table — there is no legitimate clear-by-empty path; word timing is always re-derived from real text). "+
			"Word derivation degrades and never fails: when TTS is unwired or its vendor call errors, the aligner is tried next; when neither succeeds "+
			"the words fall back to the char-proportional estimate (words_source=\"estimated\"). There is NO E_TTS_UNAVAILABLE / E_ALIGNER_UNAVAILABLE error "+
			"code — a missing or failing voice capability is not an error surface; check words_source in the response instead (§8.5a ruling).",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in setScriptIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			// 空串门禁（批2 P2-5）：服务层 SetScript 对空 script 静默接受并把
			// 词表清成空（E2E 实拍）——编排 agent 拼错参数名（script 落到别的
			// 字段上）时无任何反馈，锚点全灭。MCP 工具层 fail-closed；REST 面
			// 的 service 语义本批不动。
			if strings.TrimSpace(in.Script) == "" {
				return nil, webx.NewValidation("script is required (empty script would clear the word table)")
			}
			version, resolutions, source, err := deps.Svc.SetScript(ctx, p, in.ProjectID, in.Script, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "words_source": source, "resolutions": resolutions}, nil
		})

	// ---- video_set_words (video:write) ----
	type setWordsIn struct {
		ProjectID       string          `json:"project_id" jsonschema:"project id"`
		Words           []videoapp.Word `json:"words" jsonschema:"word list [{text,start,end,source?}] — replaces the table wholesale"`
		ExpectedVersion *int            `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
		WorkspaceID     string          `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_set_words",
		"Human/debug channel for manual word-timing refinement; orchestration agents should rely on set_script's automatic derivation "+
			"(TTS → aligner → estimated) instead of hand-authoring timestamps. Replaces the word timing table wholesale; anchors are re-resolved against the new table. "+
			"Brand fonts (2026-11-17): there is no dedicated font tool — upload the woff2 via video_upload_asset (content_type font/woff2), then set the IR's fontAssets "+
			"array [{key: <returned key>, family: \"My Brand\", weight: \"800\"|\"400 900\"}] through PUT /api/video/projects/{id}/ir (expected_version required); "+
			"fontAssets keys are validated like image src (unregistered key = 400) and the projector inlines each as an @font-face.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in setWordsIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			version, resolutions, err := deps.Svc.SetWords(ctx, p, in.ProjectID, in.Words, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "resolutions": resolutions}, nil
		})

	// ---- video_list_templates (video:read) ----
	mcpAdd(s, "video_list_templates",
		"List the style templates and themes for one-call script composition. Prefer composing over hand-placing elements: "+
			"video_compose turns a narration script into a fully laid-out IR using these templates (cover/listicle/feature/chart/quote/endcard) "+
			"and themes (each theme's bg/fg/accent already pass the WCAG contrast gate).",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (any, error) {
			return deps.Svc.TemplateCatalog(ctx), nil
		})

	// ---- video_list_projects (video:read) ----
	type listIn struct {
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_list_projects",
		"List the workspace's video studio projects (id, title, version, updated_at).",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			items, err := deps.Svc.List(ctx, p)
			if err != nil {
				return nil, err
			}
			return map[string]any{"projects": items}, nil
		})

	// ---- video_get_render (video:read) ----
	type getRenderIn struct {
		RenderID    string `json:"render_id" jsonschema:"render id (from video_render)"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_get_render",
		"Fetch one render's status/progress/output (queued|running|succeeded|failed|interrupted + frames counters + output_url when done). "+
			"status=interrupted is the terminal user-cancellation state (resubmit video_render to run again). "+
			"output_url must be fetched with Authorization: Bearer <PAT> PLUS the X-Workspace-Id header (workspace member) — a bare PAT GET returns 400 E_VALIDATION.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in getRenderIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			r, err := deps.Svc.GetRender(ctx, p, in.RenderID)
			if err != nil {
				return nil, err
			}
			out := renderTaskViewFields(r)
			if r.OutputKey != "" {
				out["output_url"] = "/api/video/files/" + r.OutputKey
			}
			return out, nil
		})

	// ---- video_validate (video:read) ----
	// G-03 只读预检（收窄版，批G 驳回裁定：不重建 Mutate 校验管线——写时门
	// 已保证存量 IR 合法）。增量只有五块：能力探针、帧数预览、锚点汇总、
	// 音频摘要、末词截断告警（真校验盲区：无配音时 words 超时长会被
	// DurationFrames 静默截掉）。全只读，不建 render 行不扣配额。
	// e2e agent2 P2-7 追加第六块：零元素项目 → renderable=false + 告警
	// （此前空项目被判 renderable=true，烧配额渲出 26KB 空白片）。
	mcpAdd(s, "video_validate",
		"Read-only pre-render check (dry-run): what would happen if you submitted video_render right now. Returns the render capability status, the frame "+
			"count the render would produce, an anchor-resolution summary (exact/nearest/missing counts + the missing list — missing anchors will NOT appear), "+
			"an audio summary (voice/bgm keys and words_source), a last-word-truncation warning (words ending past the timeline get silently cut), and the "+
			"current render quota projection (available/unlimited/mode/exhausted/resets_at). "+
			"Creates no render row, spends no quota, bumps no version. The IR itself needs no re-validation — every stored IR already passed the write-time gates.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in inspectIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			pr, err := deps.Svc.Get(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			capOnline := deps.Cap != nil && deps.Cap.CapAvailable()
			total := videoapp.DurationFrames(pr.IR, pr.IR.Meta.FPS)
			resolutions := videoapp.ResolveAll(pr.IR, videoapp.PrevWordIndexes(pr.IR))
			counts := map[string]int{"exact": 0, "same_text": 0, "nearest": 0, "missing": 0}
			var missingList []map[string]any
			for _, res := range resolutions {
				if res.Reason == videoapp.AnchorSameText {
					counts["same_text"]++
				} else {
					counts[res.Reason]++
				}
				if res.Reason == videoapp.AnchorMissing {
					missingList = append(missingList, map[string]any{
						"owner_id": res.OwnerID, "owner": res.Owner, "anchor_text": res.AnchorText,
					})
				}
			}
			// 音频摘要 + 末词截断告警：无配音（或 voice.durationSec 未填）时
			// 真时长 = max(meta.durationSec, voice)，末词 end 超出会被渲染期
			// 静默截掉——写时 Validate 只查 voice 侧（ir.go voice-cover 检查
			// 需要 voice.DurationSec>0），这条 preflight 是盲区的唯一可见面。
			warnings := []string{}
			audio := map[string]any{"voice": nil, "bgm": nil, "words_source": wordsSourceOf(pr.IR)}
			timeline := pr.IR.Meta.DurationSec
			if pr.IR.Audio != nil {
				if v := pr.IR.Audio.Voice; v != nil {
					audio["voice"] = map[string]any{"key": v.Key, "duration_sec": v.DurationSec, "volume": v.Volume}
					if v.DurationSec > timeline {
						timeline = v.DurationSec
					}
				}
				if b := pr.IR.Audio.BGM; b != nil {
					audio["bgm"] = map[string]any{"key": b.Key, "volume": b.Volume}
				}
			}
			if last := lastWord(pr.IR); last != nil && last.End > timeline+1e-6 {
				warnings = append(warnings, fmt.Sprintf(
					"last word ends at %.2fs but the timeline is %.2fs — it will be silently truncated in the render. Shorten the script, or attach a voice track whose duration covers it (video_set_audio with voice_duration_sec).",
					last.End, timeline))
			}
			if len(pr.IR.Words) == 0 {
				warnings = append(warnings, "no word table: subtitles and word-anchored effects/animations have nothing to anchor to")
			}
			renderable, noElements := validateRenderable(pr.IR, capOnline)
			if noElements != nil {
				warnings = append(warnings, *noElements)
			}
			out := map[string]any{
				"renderable":        renderable,
				"capability_online": capOnline,
				"frames_total":      total,
				"resolutions":       map[string]any{"counts": counts, "missing": missingList},
				"audio":             audio,
				"warnings":          warnings,
			}
			// Real remaining allowance for the monthly render quota (ADR 0021
			// §1 / ROADMAP quota QuotaPort trigger). Read-only: never reserves
			// or consumes. When the projection cannot be read, omit the field
			// rather than emitting a placeholder value.
			if qs, qerr := deps.Svc.QuotaRemaining(ctx, p.WorkspaceID, videoapp.QuotaKey); qerr == nil {
				out["quota"] = qs
			}
			if !capOnline {
				out["hint"] = "render capability offline: video_render will fail with E_NOT_CONFIGURED (no quota spent)"
			} else if !renderable {
				out["hint"] = "no canvas elements: submitting video_render now would burn quota and produce an empty video"
			}
			return out, nil
		})

	// ---- video_list_elements (video:read) ----
	// G-04 轻量元素清单：精修循环高频调用——只回 id/几何/文本截断，不回全
	// IR（大项目省 token；全量走 video_inspect）。
	mcpAdd(s, "video_list_elements",
		"List the project's canvas elements in a compact form (id, type, geometry x/y/w/h, z, start/end frame window, text truncated to 40 chars) — "+
			"the cheap element discovery for surgical refinement loops (feed ids into video_move_element / video_animate_element / video_upsert_element). "+
			"Does NOT return the full IR: animations, effects, anchors, words and full text come from video_inspect.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in inspectIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			pr, err := deps.Svc.Get(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			type listedElement struct {
				ID         string  `json:"id"`
				Type       string  `json:"type"`
				X          float64 `json:"x"`
				Y          float64 `json:"y"`
				W          float64 `json:"w"`
				H          float64 `json:"h"`
				Z          int     `json:"z"`
				StartFrame *int    `json:"start_frame,omitempty"`
				EndFrame   *int    `json:"end_frame,omitempty"`
				Text       string  `json:"text,omitempty"`
			}
			elements := make([]listedElement, 0, len(pr.IR.Elements))
			for _, el := range pr.IR.Elements {
				text := ""
				if el.Type == videoapp.ElementText {
					text = el.Text
					if r := []rune(text); len(r) > 40 {
						text = string(r[:40]) + "…"
					}
				}
				elements = append(elements, listedElement{
					ID: el.ID, Type: el.Type,
					X: el.X, Y: el.Y, W: el.W, H: el.H, Z: el.Z,
					StartFrame: el.StartFrame, EndFrame: el.EndFrame,
					Text: text,
				})
			}
			return map[string]any{"elements": elements, "count": len(elements)}, nil
		})

	// ---- video_remove_element (video:write) ----
	// G-05：手搭路径此前有增/改/移/动画但没有删除——加错一个元素只能整体
	// 重 compose，丢掉全部手工精修。
	type removeElementIn struct {
		ProjectID       string `json:"project_id" jsonschema:"project id"`
		ElementID       string `json:"element_id" jsonschema:"element id to delete (ids come from video_list_elements)"`
		ExpectedVersion *int   `json:"expected_version,omitempty" jsonschema:"optimistic-lock version; omit to skip the check"`
		WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_remove_element",
		"Delete one canvas element by id (ids come from video_list_elements). Animations and effects bound to that element are removed with it. "+
			"Unknown id fails with E_VIDEO_ELEMENT_NOT_FOUND (the id is wrong — do not rewrite the script). "+
			"After deleting, call video_snapshot_frame to confirm the frame still looks right.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in removeElementIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			version, err := deps.Svc.RemoveElement(ctx, p, in.ProjectID, in.ElementID, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version, "removed": in.ElementID}, nil
		})

	// ---- video_set_meta (video:write) ----
	// G-06：画布尺寸/fps/时长此前没有任何写入口（钉死模板默认）——agent 想
	// 出方图/横版或把 10s 拉到 20s 时无路可走。
	type setMetaIn struct {
		ProjectID       string   `json:"project_id" jsonschema:"project id"`
		Width           *int     `json:"width,omitempty" jsonschema:"canvas width px (omit to keep); 360-2160"`
		Height          *int     `json:"height,omitempty" jsonschema:"canvas height px (omit to keep); 360-2160"`
		FPS             *int     `json:"fps,omitempty" jsonschema:"frame rate (omit to keep); one of 18|20|24|25|30|50|60"`
		DurationSec     *float64 `json:"duration_sec,omitempty" jsonschema:"film length seconds (omit to keep); <= 600"`
		ExpectedVersion *int     `json:"expected_version,omitempty" jsonschema:"optimistic-lock version; omit to skip the check"`
		WorkspaceID     string   `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_set_meta",
		"Update the canvas/timing metadata — width, height, fps and/or duration_sec. Omitted fields are left unchanged, so one call can change just the aspect or just the length. "+
			"Changing fps or duration re-interprets existing frame windows (they stay numeric), so re-check with video_snapshot_frame afterwards. "+
			"Bounds: 360-2160 px per side (even values), fps in 18|20|24|25|30|50|60, duration <= 600s. "+
			"The 360px floor applies to the CANVAS: to verify a small widget (a 260px-wide dot cluster, say), place it on a normal canvas project — the widget keeps its own viewport and position, only the canvas must be >= 360.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in setMetaIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			version, err := deps.Svc.SetMeta(ctx, p, in.ProjectID, videoapp.MetaPatch{
				Width: in.Width, Height: in.Height, FPS: in.FPS, DurationSec: in.DurationSec,
			}, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{"version": version}, nil
		})

	// ---- video_list_renders (video:read) ----
	// G-10：渲染历史此前只有 REST（service.ListRenders），MCP 侧查不到，
	// agent 无法回答"这个项目出过几版、上一版成功了吗"。
	type listRendersIn struct {
		ProjectID   string `json:"project_id" jsonschema:"project id"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_list_renders",
		"List this project's render history (newest first, up to 100): id, status, frames_done/frames_total, output_url/thumb_url, error. "+
			"Use it to find a previous render id for video_get_render / video_render_frames, or to check whether the last attempt failed.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in listRendersIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			renders, err := deps.Svc.ListRenders(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			for i := range renders {
				renders[i].Error = videoapp.PublicRenderError(renders[i].Status, renders[i].Error)
			}
			return map[string]any{"renders": renders, "count": len(renders)}, nil
		})

	// ---- video_delete_project (video:write) ----
	// G-11：删除项目只有 REST。agent 清理草稿项目时得让人类代劳。
	// 有在途渲染时拒绝（E_VIDEO_RENDER_ACTIVE），不会静默丢掉配额。
	type deleteProjectIn struct {
		ProjectID   string `json:"project_id" jsonschema:"project id to delete"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
	}
	mcpAdd(s, "video_delete_project",
		"Delete a project and its assets permanently. Refused with E_VIDEO_RENDER_ACTIVE while a render is queued/running — wait for it to finish, fail or cancel it first. "+
			"Terminal renders (succeeded/failed/interrupted) do not block deletion; interrupted renders are already canceled and terminal. "+
			"Irreversible: renders and asset rows cascade with the project.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in deleteProjectIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if err := deps.Svc.Delete(ctx, p, in.ProjectID); err != nil {
				return nil, err
			}
			return map[string]any{"deleted": in.ProjectID}, nil
		})

	// ---- video_list_assets (video:read) ----
	// G-09：上一轮上传的 key 没有发现路径，agent 只能靠对话记忆。
	mcpAdd(s, "video_list_assets",
		"List this project's registered assets, newest first (key, kind, bytes, content_type, created_at). "+
			"Use the key for element src (images) or video_set_audio (audio) — this is how you recover a key uploaded in an earlier turn.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in inspectIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			assets, err := deps.Svc.ListAssets(ctx, p, in.ProjectID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"assets": assets, "count": len(assets)}, nil
		})

	// ---- video_render_frames (video:read) ----
	// G-07 成品抽帧眼：从已完成的 output.mp4 用 ffmpeg 逐帧 seek 抽 PNG
	// （pipe 到内存，不落盘临时文件）。验证的是编码后真实画面（字幕烧录/
	// 软字幕/混流/压缩失真）——与 IR 截图（video_preview_frames /
	// video_snapshot_frame）互补。成品已存在，纯读操作 → video:read。
	mcpAdd(s, "video_render_frames",
		"Extract 2-6 frames from a FINISHED render's encoded MP4 as MCP image blocks (PNG) plus a small JSON metadata block — the deliverable eye: this sees the real encoded picture "+
			"(burned/soft subtitles, audio muxing, compression), which the pre-encode IR snapshots (video_snapshot_frame / video_preview_frames) cannot show. "+
			"time_sec values are seconds into the output video, deduped and sorted; a time past the end of the video errors. "+
			"Requires status=succeeded and the output file present. Pure read (video:read): the output file is materialized to the video temp dir (size-capped) and removed after ffmpeg pipes each frame to memory; the whole call is bounded by a 2-minute budget.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in renderFramesIn) (any, error) {
			if strings.TrimSpace(in.RenderID) == "" {
				return nil, webx.NewValidation("render_id is required")
			}
			if len(in.Frames) < 2 || len(in.Frames) > 6 {
				return nil, webx.NewValidation("frames must contain 2-6 time_sec values")
			}
			extract := deps.FrameExtract
			if extract == nil {
				return nil, videoapp.ErrNotConfigured
			}
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			// workspace 谓词先行（GetRender 的语义）：跨工作区 render id 与
			// 不存在的 id 同样 404。
			r, err := deps.Svc.GetRender(ctx, p, in.RenderID)
			if err != nil {
				return nil, err
			}
			if r.Status != videoapp.RenderSucceeded {
				return nil, webx.NewValidation("render is not finished (status " + r.Status + "): poll video_get_render until succeeded before extracting frames")
			}
			if r.OutputKey == "" {
				return nil, webx.NewValidation("render carries no output file")
			}
			// 去重升序 + 非负校验（逐帧独立 seek，顺序不影响结果）。
			seen := map[float64]bool{}
			times := make([]float64, 0, len(in.Frames))
			for _, t := range in.Frames {
				if t < 0 {
					return nil, webx.NewValidation("frames must be >= 0 (seconds into the output)")
				}
				if !seen[t] {
					seen[t] = true
					times = append(times, t)
				}
			}
			sortFloats(times)
			// capx 的 ffmpeg 走 `-i <path>`（需要真实文件路径），而 storagex
			// 接口只暴露流（本地 FS / S3 皆然）——storage key 不能直接当路径
			// 传（首调实拍 exit -2 的根因：相对路径在进程 CWD 下不存在）。
			// 把产物物化到 video 的临时目录，逐帧抽完即删；Store 未接线时
			// 明确报错。Size + copy caps and a whole-call deadline keep this
			// path from filling the OS temp disk or hanging indefinitely.
			// (视频评审车道复用 videoapp.StoredFrameExtractor 的同一座桥；
			// 此处保留更严的 512MiB 上限与整调用预算。)
			if deps.Store == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED",
					"render frame extraction unavailable: storage not wired for materializing the output file")
			}
			ctx, cancel := context.WithTimeout(ctx, renderFramesBudget)
			defer cancel()
			src, obj, err := deps.Store.Open(ctx, r.OutputKey)
			if err != nil {
				return nil, err
			}
			if obj.Size > renderFramesMaxBytes {
				src.Close()
				return nil, validationf("render output is %d bytes (limit %d) — too large to materialize for frame extraction", obj.Size, renderFramesMaxBytes)
			}
			tmp, err := os.CreateTemp(deps.TmpDir, "video-frames-*.mp4")
			if err != nil {
				src.Close()
				return nil, fmt.Errorf("materialize render output: %w", err)
			}
			tmpName := tmp.Name()
			defer os.Remove(tmpName)
			if _, err := copyLimitedContext(ctx, tmp, src, renderFramesMaxBytes); err != nil {
				tmp.Close()
				src.Close()
				if errors.Is(err, errCopyLimitExceeded) {
					return nil, validationf("render output exceeds %d bytes — too large to materialize for frame extraction", renderFramesMaxBytes)
				}
				return nil, fmt.Errorf("materialize render output: %w", err)
			}
			if err := tmp.Close(); err != nil {
				src.Close()
				return nil, fmt.Errorf("materialize render output: %w", err)
			}
			src.Close()
			outFrames := make([]map[string]any, 0, len(times))
			images := make([]imageBlock, 0, len(times))
			for _, t := range times {
				png, err := extract.ExtractFrame(ctx, tmpName, t)
				if err != nil {
					return nil, err
				}
				outFrames = append(outFrames, map[string]any{
					"time_sec": t,
					"bytes":    len(png),
				})
				images = append(images, imageBlock{data: png, mime: "image/png"})
			}
			return imageToolResult{
				meta: map[string]any{
					"frames":       outFrames,
					"render_id":    r.ID,
					"output_key":   r.OutputKey,
					"frames_total": r.FramesTotal,
					"frames_done":  r.FramesDone,
					"params":       r.Params,
				},
				images: images,
			}, nil
		})

	// ---- video_generate_video (video:write + render on submit) ----
	type generateIn struct {
		Title       string `json:"title,omitempty" jsonschema:"project title (1-200 chars; default: first line of script, trimmed)"`
		Script      string `json:"script" jsonschema:"narration script text (<=5000 chars); the ONLY required input (Chinese aware; blank lines split cards)"`
		Template    string `json:"template,omitempty" jsonschema:"template key (cover|listicle|feature|chart|quote|endcard); default listicle"`
		Theme       string `json:"theme,omitempty" jsonschema:"theme key (ink|midnight|vigoro|pastel); default ink"`
		WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
		FPS         int    `json:"fps,omitempty" jsonschema:"output fps (default IR meta 30)"`
		Width       int    `json:"width,omitempty" jsonschema:"output width (default 1080)"`
		Height      int    `json:"height,omitempty" jsonschema:"output height (default 1920)"`
		RequestID   string `json:"request_id,omitempty" jsonschema:"optional idempotency key — a retry carrying the same request_id cannot charge quota twice for the same submission"`
		Wait        *bool  `json:"wait,omitempty" jsonschema:"true = poll until the render reaches a terminal state before returning (default); false = return render_id immediately"`
	}
	mcpAdd(s, "video_generate_video",
		"Convenience shortcut — NOT the entry point for orchestrating agents. Orchestrating agents compose stepwise "+
			"(video_create_project → video_set_script → video_list_templates → video_compose → video_inspect → video_snapshot_frame → video_render) "+
			"to make a creative decision at each step and check the frame before render quota is spent. "+
			"This tool is for fire-and-forget scripts where the copy is already final: pass the narration script and it creates the project, composes it into "+
			"a fully laid-out IR (cards split from the script, styled with template × theme, timed against the word table, keyword highlights anchored at real words), "+
			"submits the render, and (wait defaults to true) polls up to 10 minutes until the MP4 is done, returning output_url (a still-running render returns stage=poll_timeout with its render_id). "+
			"Fails cleanly when the render capability is offline (E_NOT_CONFIGURED, no quota spent), the monthly quota is out (E_QUOTA_EXCEEDED), or the caller lacks video:render (E_FORBIDDEN) — all before any project is created.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in generateIn) (any, error) {
			// Permission ordering: resolve the workspace principal (which
			// enforces the declared write role) AND require the render role
			// BEFORE any side effect — the old flow created a project and
			// composed the IR before discovering the caller lacked
			// video:render, leaving an orphan project on every retry.
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			script := strings.TrimSpace(in.Script)
			if script == "" {
				return nil, webx.NewValidation("script is required")
			}
			if utf8.RuneCountInString(script) > videoapp.MaxScriptChars {
				return nil, webx.NewValidation("script exceeds " + strconv.Itoa(videoapp.MaxScriptChars) + " characters")
			}
			title := strings.TrimSpace(in.Title)
			if title != "" && utf8.RuneCountInString(title) > 200 {
				return nil, webx.NewValidation("title must be 1-200 characters after trim")
			}
			if rerr := deps.Svc.RequirePerm(ctx, p, ScopeRender); rerr != nil {
				return nil, wrapStageErr("video_generate_video failed at stage render_permit: ", ErrScopeDenied,
					" — rendering requires the video:render permission (owner/admin); ask a workspace admin, or stop after video_compose and let a human render")
			}
			if deps.Cap == nil || !deps.Cap.CapAvailable() {
				return nil, videoapp.ErrNotConfigured
			}
			if title == "" {
				// 首行截断做标题（与 Studio 创建流 deriveTitleFromScript 同思路）。
				for _, line := range strings.Split(script, "\n") {
					line = strings.TrimSpace(line)
					if line != "" {
						title = line
						break
					}
				}
				if len([]rune(title)) > 24 {
					title = string([]rune(title)[:24])
				}
			}
			pr, err := deps.Svc.Create(ctx, p, title)
			if err != nil {
				return nil, err
			}
			tpl := in.Template
			if strings.TrimSpace(tpl) == "" {
				tpl = "listicle"
			}
			th := in.Theme
			if strings.TrimSpace(th) == "" {
				th = "ink"
			}
			res, err := deps.Svc.ComposeProject(ctx, p, pr.ID, videoapp.ComposeInput{
				Script: script, TemplateKey: tpl, ThemeKey: th,
			})
			if err != nil {
				// stage 失败必须 isError=true（批2 P2-4，E2E 实拍：compose 阶段
				// 失败曾以 isError=false + error 字段返回——编排 agent 可能当作
				// 成功收尾）。项目保留（可能想重试），错误文本带 project_id 与
				// 清理路径。
				return nil, generateStageErr("compose", "fix the cause and re-run video_generate_video", err, pr.ID)
			}
			params := videoapp.RenderParams{FPS: in.FPS, Width: in.Width, Height: in.Height}
			submissionKey := strings.TrimSpace(in.RequestID)
			if submissionKey == "" {
				submissionKey = pr.ID
			}
			r, err := deps.Svc.SubmitRender(ctx, p, pr.ID, params, &res.Version, submissionKey)
			if err != nil {
				return nil, generateStageErr("render_submit",
					"the composed IR survives — submit video_render on the same project_id to retry", err, pr.ID)
			}
			out := map[string]any{
				"project_id": pr.ID, "render_id": r.ID, "status": r.Status,
				"cards": res.Cards, "words_source": res.WordsSource,
			}
			wait := true
			if in.Wait != nil {
				wait = *in.Wait
			}
			if !wait {
				return out, nil
			}
			// wait=true：轮询到终态（每次间隔 1s，上限 10 分钟——渲染 10s 片约 40s，
			// 10800 帧全片约 15 分钟量级，此处按演示短片上量封顶，超时返回在途状态）。
			deadline := time.Now().Add(10 * time.Minute)
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-timer.C:
				}
				cur, err := deps.Svc.GetRender(ctx, p, r.ID)
				if err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					// 轮询失败同样是失败面（isError=true）：渲染行还在，agent
					// 拿 render_id 去 video_get_render 查真值。错误文本经
					// wrapStageErr 脱敏（未知底层错误不回显）。
					return nil, generatePollErr(err, pr.ID, r.ID)
				}
				out["status"] = cur.Status
				out["frames_done"] = cur.FramesDone
				out["frames_total"] = cur.FramesTotal
				switch cur.Status {
				case "succeeded":
					out["output_url"] = "/api/video/files/" + cur.OutputKey
					out["download_hint"] = "GET output_url with the same credentials — Authorization: Bearer <PAT> plus the X-Workspace-Id header (workspace member; bare PAT GET = 400 E_VALIDATION)"
					return out, nil
				case "failed", "interrupted":
					// 终态失败也 isError=true（与 stage 失败同理由：isError=false +
					// "error" 字段会被编排 agent 当成功收尾）。项目保留；错误
					// 明细经白名单脱敏（原始管道错误不回显）。
					return nil, renderTerminalErr(cur, pr.ID)
				}
				if time.Now().After(deadline) {
					out["stage"] = "poll_timeout"
					out["hint"] = "render still in flight; poll video_get_render with render_id"
					return out, nil
				}
				timer.Reset(time.Second)
			}
		})
}

// snapshotIn is video_snapshot_frame's input (package-level so tests pin the
// wire shape).
type snapshotIn struct {
	ProjectID   string `json:"project_id" jsonschema:"project id"`
	Frame       int    `json:"frame" jsonschema:"0-based frame number to capture (clamped into [0, duration_frames-1] when out of range)"`
	Width       int    `json:"width,omitempty" jsonschema:"capture width px (default IR meta.width; pass with height; odd values rejected)"`
	Height      int    `json:"height,omitempty" jsonschema:"capture height px (default IR meta.height; pass with width; odd values rejected)"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
}

// previewFramesIn is video_preview_frames' input (G-02; package-level so
// tests pin the wire shape).
type previewFramesIn struct {
	ProjectID   string `json:"project_id" jsonschema:"project id"`
	Frames      []int  `json:"frames" jsonschema:"2-6 frame numbers to capture (0-based; deduped, sorted, clamped into [0, duration_frames-1])"`
	Width       int    `json:"width,omitempty" jsonschema:"capture width px (default IR meta.width; pass with height; odd values rejected)"`
	Height      int    `json:"height,omitempty" jsonschema:"capture height px (default IR meta.height; pass with width; odd values rejected)"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
}

// renderFramesIn is video_render_frames' input (G-07; package-level so tests
// pin the wire shape).
type renderFramesIn struct {
	RenderID    string    `json:"render_id" jsonschema:"render id (from video_render; must be status=succeeded)"`
	Frames      []float64 `json:"frames" jsonschema:"2-6 time_sec values (seconds into the encoded output; deduped, sorted)"`
	WorkspaceID string    `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`
}

// projectHTML is the shared projection step of both snapshot tools: the
// DataURIResolver document (zero network, byte-identical to the render
// pipeline's projection). An unwired Store fails only when the IR actually
// carries image elements — pure-text projects stay capturable without it.
// (The review evidence lane projects through the same shared
// videoapp.SnapshotHTML helper; this tool keeps the extra tenant gate that
// refuses keys outside the calling workspace.)
func projectHTML(ctx context.Context, deps Deps, workspaceID string, ir *videoapp.IR) ([]byte, error) {
	if deps.Store == nil && len(ir.Elements) > 0 {
		for _, el := range ir.Elements {
			if el.Type == videoapp.ElementImage && el.Src != "" {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED",
					"snapshot unavailable: storage not wired for asset inlining (element "+el.ID+" carries an image src)")
			}
		}
	}
	resolver := videoapp.DataURIResolver{
		Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			if deps.Store == nil {
				return nil, storagex.Object{}, webx.NewError(503, "E_NOT_CONFIGURED", "storage not wired")
			}
			// Tenant gate: never inline an object outside the caller's
			// workspace, even if a historical IR carries a foreign key.
			if workspaceID == "" || !strings.HasPrefix(key, "video/"+workspaceID+"/") {
				return nil, storagex.Object{}, webx.NewValidation("asset key is outside the calling workspace")
			}
			return deps.Store.Open(ctx, key)
		},
	}
	projector := videoapp.NewProjector(resolver)
	if deps.Store != nil {
		projector = projector.WithNodes(&videoapp.NodePackageLoader{Store: deps.Store, Workspace: workspaceID})
	}
	html, err := projector.HTML(ctx, ir, "")
	if err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	return html, nil
}

// wordsSourceOf reports where the word table came from (the first word's
// source stamp — SetScript/SetWords stamp the table uniformly; an empty table
// reads as "none").
func wordsSourceOf(ir *videoapp.IR) string {
	if len(ir.Words) == 0 {
		return "none"
	}
	return ir.Words[0].Source
}

// lastWord returns the final word of the table (nil when empty).
func lastWord(ir *videoapp.IR) *videoapp.Word {
	if len(ir.Words) == 0 {
		return nil
	}
	return &ir.Words[len(ir.Words)-1]
}

// sortInts sorts small ascending slices (n ≤ 6 in practice; insertion sort
// keeps the dependency surface minimal).
func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// sortFloats is sortInts for the render_frames time_sec list.
func sortFloats(a []float64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// setAudioIn is video_set_audio's input (G-01a; package-level so tests pin
// the wire shape). Pointer-typed keys distinguish "set this track" from
// "leave/clear it" — omitting BOTH is rejected by the handler (clearing two
// tracks at once is not this tool's job).
type setAudioIn struct {
	ProjectID       string  `json:"project_id" jsonschema:"project id"`
	VoiceKey        *string `json:"voice_key,omitempty" jsonschema:"voice track storage key (video/<workspace>/... from video_upload_asset); omit = leave unchanged, null or empty = clear the voice track"`
	VoiceDuration   float64 `json:"voice_duration_sec,omitempty" jsonschema:"voice duration seconds (extends the timeline when past meta.duration_sec)"`
	VoiceVolume     float64 `json:"voice_volume,omitempty" jsonschema:"voice volume 0-1 (omit or 0 = default 1.0; a true mute is not expressible in v1)"`
	BGMKey          *string `json:"bgm_key,omitempty" jsonschema:"bgm track storage key; omit = leave unchanged, null or empty = clear the bgm track"`
	BGMVolume       float64 `json:"bgm_volume,omitempty" jsonschema:"bgm volume 0-1 (omit or 0 = default 1.0; a true mute is not expressible in v1)"`
	ExpectedVersion *int    `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
	WorkspaceID     string  `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs; single-workspace PATs resolve automatically"`

	// Presence flags: *string alone cannot distinguish omitted from JSON null
	// (both decode to nil), so UnmarshalJSON records whether each key field
	// was present. Omitted = patch leaves it unchanged; present+null = clear.
	voiceSet bool
	bgmSet   bool
}

func (in *setAudioIn) UnmarshalJSON(b []byte) error {
	type alias setAudioIn
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*in = setAudioIn(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	_, in.voiceSet = raw["voice_key"]
	_, in.bgmSet = raw["bgm_key"]
	return nil
}

// prepareSnapshot is video_snapshot_frame's precondition chain, extracted
// from the handler so unit tests exercise it without a database (every check
// here precedes Svc.Get). Returns the workspace-resolved principal and the
// capture bridge, or an agent-readable error:
//   - project_id missing / frame negative / width-height mismatch / odd dims
//   - capability offline (deps.Snapshot nil or the bridge unwired) → the
//     E_NOT_CONFIGURED error that tells the agent to fall back to
//     video_inspect
//
// snapshotGeom is the capture geometry derived from a snapshot request
// (freefilm P0-6): the viewport is ALWAYS the authored canvas — the page
// lays out exactly as projected — and a smaller request rides the device
// scale factor, so the PNG comes back as a real downscaled thumbnail of the
// whole frame. Before this, the requested size went straight into the
// viewport and a 540-wide request of a 1080 canvas returned the top-left
// corner magnified (calibrated with boxes at known positions).
type snapshotGeom struct {
	CanvasW, CanvasH int
	Scale            float64 // 1 = full size; 0.5 = half-resolution thumbnail
}

// snapshotGeometry validates an optional requested size against the canvas.
// Zero means "bounded default thumbnail": the viewport stays the authored
// canvas and Scale is chosen so the long edge is at most
// snapshotDefaultMaxEdge (previously scale=1 inlined a full-resolution
// 1080x1920+ PNG into every response). Non-zero must be even, both axes
// given, preserve the canvas aspect ratio (within 0.5%) and stay within
// 0.1x-2x with a total pixel ceiling.
func snapshotGeometry(canvasW, canvasH, reqW, reqH int) (snapshotGeom, error) {
	g := snapshotGeom{CanvasW: canvasW, CanvasH: canvasH, Scale: 1}
	if reqW == 0 && reqH == 0 {
		if edge := max(canvasW, canvasH); edge > snapshotDefaultMaxEdge {
			g.Scale = float64(snapshotDefaultMaxEdge) / float64(edge)
		}
		return g, nil
	}
	if reqW == 0 || reqH == 0 {
		return g, webx.NewValidation("width and height must be passed together (or both omitted for the bounded default thumbnail)")
	}
	if reqW%2 != 0 || reqH%2 != 0 {
		return g, validationf("width and height must be even (got %dx%d)", reqW, reqH)
	}
	xs := float64(reqW) / float64(canvasW)
	ys := float64(reqH) / float64(canvasH)
	if d := (xs - ys) / xs; d < -0.005 || d > 0.005 {
		return g, validationf("requested %dx%d does not preserve the canvas aspect ratio %dx%d — capture stays at the canvas and scales uniformly", reqW, reqH, canvasW, canvasH)
	}
	if xs < 0.1 || xs > 2 {
		return g, validationf("requested scale %.3f is outside 0.1–2.0 (canvas %dx%d)", xs, canvasW, canvasH)
	}
	if reqW*reqH > snapshotMaxOutputPixels {
		return g, validationf("requested %dx%d exceeds %d pixels — request a smaller width/height", reqW, reqH, snapshotMaxOutputPixels)
	}
	g.Scale = xs
	return g, nil
}

func prepareSnapshot(ctx context.Context, deps Deps, p *webx.Principal, in snapshotIn) (*webx.Principal, videoapp.Snapshotter, error) {
	if strings.TrimSpace(in.ProjectID) == "" {
		return nil, nil, webx.NewValidation("project_id is required")
	}
	// /mcp 不挂 wsMW：PAT principal 的 WorkspaceID 可能为空，与
	// video_generate_video 相同的 resolve 模式（单工作区 scope 解析 /
	// 显式传参经 AllowsWorkspace 校验）。
	p, err := resolveWorkspacePrincipal(ctx, deps, p, in.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}
	if in.Frame < 0 {
		return nil, nil, webx.NewValidation("frame must be >= 0 (0-based frame number)")
	}
	// 尺寸：width/height 传一必须传二（都缺省用 IR meta）；奇数拒
	// （capx FrameSpec.Validate 的 yuv420p 契约，提前拒绝省一次 Chrome 起页）。
	w, h := in.Width, in.Height
	if (w == 0) != (h == 0) {
		return nil, nil, webx.NewValidation("width and height must be passed together (both omitted = bounded default thumbnail)")
	}
	if w%2 != 0 || h%2 != 0 {
		return nil, nil, webx.NewValidation("width and height must be even (libx264 yuv420p contract)")
	}
	snap := deps.Snapshot
	if snap == nil {
		return nil, nil, videoapp.ErrNotConfigured
	}
	return p, snap, nil
}

// resolveWorkspacePrincipal fills an empty principal.WorkspaceID for the
// /mcp surface (no wsMW there): single-workspace PATs resolve from the
// credential scope; multi-workspace PATs must pass workspace_id explicitly
// (validated with Scope.AllowsWorkspace — the scope gate is never bypassed).
// A principal that already carries a workspace passes through untouched.
// This is the video_generate_video resolve pattern, extracted when the
// snapshot tool needed the same semantics.
func resolveWorkspacePrincipal(ctx context.Context, deps Deps, p *webx.Principal, workspaceID string) (*webx.Principal, error) {
	p, err := resolveWorkspaceID(p, workspaceID)
	if err != nil {
		return nil, err
	}
	// Role-matrix enforcement (delivery audit P1): the PAT's declared scope is
	// necessary but not sufficient — the workspace role decides. mcpAdd puts
	// the tool's declared permission in ctx so this check is structural
	// (no tool can forget it).
	if scope, ok := ctx.Value(toolScopeKey{}).(string); ok && deps.Svc != nil {
		if perr := deps.Svc.RequirePerm(ctx, p, scope); perr != nil {
			return nil, fmt.Errorf("%w: role does not grant %s in this workspace", ErrScopeDenied, scope)
		}
	}
	return p, nil
}

// resolveWorkspaceID is the pure workspace-resolution half (no role check):
// it fills an empty principal.WorkspaceID for the PAT face. Split out so the
// resolution rules stay unit-testable without a service.
func resolveWorkspaceID(p *webx.Principal, workspaceID string) (*webx.Principal, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: no principal", ErrScopeDenied)
	}
	if p.WorkspaceID != "" {
		return p, nil
	}
	wsID := strings.TrimSpace(workspaceID)
	if wsID == "" {
		var ids []string
		if p.Scope != nil {
			ids = p.Scope.WorkspaceIDs
		}
		switch len(ids) {
		case 1:
			wsID = ids[0]
		case 0:
			return nil, webx.NewValidation("workspace unresolved: unrestricted PAT needs workspace_id argument (or call through a workspace-scoped surface)")
		default:
			return nil, webx.NewValidation("workspace unresolved: this PAT spans multiple workspaces — pass workspace_id (one of: " + strings.Join(ids, ", ") + ")")
		}
	} else if !p.Scope.AllowsWorkspace(wsID) {
		return nil, webx.NewForbidden("workspace_id not in this PAT's credential scope")
	}
	p2 := *p
	p2.WorkspaceID = wsID
	return &p2, nil
}

// requireElement is the pure element-existence check (批2 P1-3)：service 层
// MoveElement/AnimateElement 对未知元素 id 复用 ErrAnchorNotFound（"anchor
// text not found in words"——E2E 实拍：move_element 传不存在的 element_id
// 被报成锚词缺失，agent 自修复被带去改剧本）。本批不碰 app/service.go，
// 所以在 MCP 层先查元素存在再进 Mutate；错误码沿用 targetElementId 校验的
// E_VIDEO_IR_INVALID（同一类引用不存在错误），文案与锚词完全解耦。
func requireElement(ir *videoapp.IR, elementID string) error {
	for i := range ir.Elements {
		if ir.Elements[i].ID == elementID {
			return nil
		}
	}
	return webx.NewError(404, "E_VIDEO_ELEMENT_NOT_FOUND",
		"element "+elementID+" not found (discover existing ids with video_list_elements)")
}

// requireElementArg is move_element / animate_element's precondition: the
// element must exist in the project's current IR before the mutate runs.
// Costs one read-only Get per call — acceptable for surgical-edit cadence.
// The atomic gate is inside service Mutate (MoveElement/AnimateElement return
// ErrElementNotFound), so a concurrent remove/compose that drops the element
// between this pre-check and the write still fails closed with the same code.
func requireElementArg(ctx context.Context, deps Deps, p *webx.Principal, projectID, elementID string) error {
	if strings.TrimSpace(elementID) == "" {
		return webx.NewValidation("element_id is required")
	}
	pr, err := deps.Svc.Get(ctx, p, projectID)
	if err != nil {
		return err
	}
	return requireElement(pr.IR, elementID)
}

// generateStageErr builds the isError=true failure text for the shortcut
// pipeline (批2 P2-4)：stage 失败曾以 isError=false + 结构化字段返回，编排
// agent 可能当作成功。所有失败面（compose / render_submit / poll / 终态）
// 统一为一行带 stage、cause、project 去向的文本；项目保留（agent 可能想
// 重试），清理路径（REST DELETE）写进文本。
func generateStageErr(stage, next string, cause error, projectID string) error {
	prefix := fmt.Sprintf("video_generate_video failed at stage %s: ", stage)
	suffix := fmt.Sprintf(" — project_id %s kept for retry; %s "+
		"(delete the project via REST DELETE /api/video/projects/%s if unwanted)", projectID, next, projectID)
	return wrapStageErr(prefix, cause, suffix)
}

// generatePollErr is the poll-stage failure surface; the cause is sanitized
// through wrapStageErr (typed webx errors keep their code/message, unknown
// errors collapse to E_INTERNAL without echoing raw storage/DB text).
func generatePollErr(cause error, projectID, renderID string) error {
	prefix := "video_generate_video failed at stage poll: "
	suffix := fmt.Sprintf(" — project_id %s, render_id %s; "+
		"the render row survives — poll video_get_render with that render_id for ground truth", projectID, renderID)
	return wrapStageErr(prefix, cause, suffix)
}

// renderTerminalErr builds the terminal failed/interrupted tool error. The
// render row's error column is produced by the render worker from arbitrary
// pipeline causes (storage paths, ffmpeg output, encoder details), so only
// known safe prefixes keep their detail; anything else is replaced with the
// stable sanitized "internal tool error" text.
func renderTerminalErr(r *videoapp.Render, projectID string) error {
	detail := "internal tool error"
	status, code := 500, "E_INTERNAL"
	record := strings.TrimSpace(r.Error)
	switch {
	case strings.HasPrefix(record, "E_VIDEO_IR_INVALID:"):
		detail, status, code = record, 400, "E_VIDEO_IR_INVALID"
	case strings.HasPrefix(record, "render budget exceeded:"):
		detail, status, code = record, 400, "E_VIDEO_RENDER_PARAMS_INVALID"
	case strings.HasPrefix(record, "interrupted:"):
		detail, status, code = record, 409, "E_VIDEO_RENDER_INTERRUPTED"
	case record == "canceled by user":
		detail, status, code = "canceled by user", 409, "E_VIDEO_RENDER_INTERRUPTED"
	}
	msg := fmt.Sprintf("render %s ended with status %s: %s — project_id %s kept for retry "+
		"(inspect with video_inspect, resubmit video_render when fixed; delete the project via REST DELETE /api/video/projects/%s if unwanted)",
		r.ID, r.Status, detail, projectID, projectID)
	return webx.NewError(status, code, msg)
}

// effectParamsRaw converts the tool's params map into the RawMessage shape
// Effect.Params stores (nil map = nil = per-type defaults). Extracted so the
// decode contract is unit-testable without a database.
func effectParamsRaw(p map[string]any) (json.RawMessage, error) {
	if p == nil {
		return nil, nil
	}
	return json.Marshal(p)
}

// toolScopeKey carries the tool's declared permission from mcpAdd (which
// knows it) to resolveWorkspacePrincipal (which knows the target workspace).
// Splitting the two would let a tool forget its role check; funnelling the
// permission through ctx makes the check structural.
type toolScopeKey struct{}

// mcpAdd is the shared tool skeleton (§4.6): the credential gate is literally
// the first line inside the wrapped handler, and the declared scope travels
// in ctx so the workspace resolution enforces the ROLE matrix too — a PAT's
// scope alone is necessary but not sufficient (delivery audit P1: REST
// enforces authz.CanIn, so MCP must as well).
func mcpAdd[In any](s *mcp.Server, name, description, scope string, fn func(context.Context, *mcp.CallToolRequest, In) (any, error)) {
	mcpx.AddTool(s, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			if err := requireToolScope(ctx, scope); err != nil {
				return videoToolErrorResult(err), nil, nil
			}
			ctx = context.WithValue(ctx, toolScopeKey{}, scope)
			out, err := fn(ctx, req, in)
			if err != nil {
				return videoToolErrorResult(err), nil, nil
			}
			// Visual tools return real MCP image blocks + bounded metadata
			// instead of base64 stuffed into a JSON TextContent.
			if ir, ok := out.(imageToolResult); ok {
				content, cerr := ir.content()
				if cerr != nil {
					return videoToolErrorResult(cerr), nil, nil
				}
				return &mcp.CallToolResult{Content: content}, nil, nil
			}
			b, _ := json.Marshal(out)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
}

// errCopyLimitExceeded marks a stream that crossed the copy byte ceiling.
var errCopyLimitExceeded = errors.New("copy limit exceeded")

// copyLimitedContext copies src to dst while checking ctx and enforcing a
// hard byte limit (io.Copy neither respects cancellation nor bounds size).
func copyLimitedContext(ctx context.Context, dst io.Writer, src io.Reader, limit int64) (int64, error) {
	buf := make([]byte, 64<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return total, errCopyLimitExceeded
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return total, werr
			}
		}
		if rerr == io.EOF {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

// videoToolErrorResult turns EVERY non-nil tool error into the structured MCP
// ToolError contract — no raw error string is left on the SDK error-text path.
// Typed webx/context errors keep their mapping (429/503 retryable + retry
// hint, quota 402 non-retryable + next_action, 4xx validation codes); the
// scope sentinel maps to E_FORBIDDEN; adapter-originated validation errors are
// explicit webx.NewValidation (E_VALIDATION) so human-actionable messages
// survive; every unknown/untyped error is sanitized by mcpx to stable
// E_INTERNAL / "internal tool error" (never SQL/relation/path/stack text).
func videoToolErrorResult(err error) *mcp.CallToolResult {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrScopeDenied) {
		return mcpx.ToolErrorResult(webx.NewForbidden(err.Error()))
	}
	return mcpx.ToolErrorResult(err)
}

// validationf builds an explicit E_VALIDATION error for user/parameter
// validation performed in the adapter layer (messages are agent-actionable).
func validationf(format string, args ...any) error {
	return webx.NewValidation(fmt.Sprintf(format, args...))
}

// wrapStageErr adds safe stage/project context around a pipeline cause. Typed
// webx errors keep code/status/retry-after and their trusted message; scope
// denial stays E_FORBIDDEN; context errors keep E_TIMEOUT/E_CANCELLED by
// wrapping; unknown/untyped causes are NEVER echoed (sanitized to E_INTERNAL /
// "internal tool error") so SQL, storage paths and stack text cannot leak.
func wrapStageErr(prefix string, cause error, suffix string) error {
	if cause == nil {
		return nil
	}
	if errors.Is(cause, ErrScopeDenied) {
		return webx.NewError(403, webx.CodeForbidden, prefix+cause.Error()+suffix)
	}
	var we *webx.Error
	if errors.As(cause, &we) {
		msg := we.Message
		if msg == "" {
			msg = "internal tool error"
		}
		return &webx.Error{Status: we.Status, Code: we.Code, Message: prefix + msg + suffix, RetryAfter: we.RetryAfter}
	}
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled) {
		return fmt.Errorf("%s%w%s", prefix, cause, suffix)
	}
	return webx.NewError(500, "E_INTERNAL", prefix+"internal tool error"+suffix)
}

// renderTaskViewFields projects a render row onto the uniform TaskView polling
// contract while preserving the legacy status/frames_done/frames_total/error
// fields.
func renderTaskViewFields(r *videoapp.Render) map[string]any {
	out := map[string]any{
		"id":                 r.ID,
		"status":             r.Status,
		"frames_done":        r.FramesDone,
		"frames_total":       r.FramesTotal,
		"error":              videoapp.PublicRenderError(r.Status, r.Error),
		"stage":              renderStage(r.Status),
		"current":            r.FramesDone,
		"total":              r.FramesTotal,
		"updated_at":         r.UpdatedAt,
		"poll_after_seconds": renderPollAfterSeconds(r.Status),
		"retryable":          renderRetryable(r.Status),
	}
	if r.FramesTotal > 0 {
		pct := r.FramesDone * 100 / r.FramesTotal
		if pct > 100 {
			pct = 100
		}
		out["progress_percent"] = pct
	}
	if r.Status == videoapp.RenderSucceeded {
		out["result_reuse_hint"] = "same parameters/idempotency key can reuse this completed render"
	}
	return out
}

func renderStage(status string) string {
	switch status {
	case videoapp.RenderQueued:
		return "queued"
	case videoapp.RenderRunning:
		return "rendering"
	case videoapp.RenderSucceeded:
		return "completed"
	case videoapp.RenderFailed:
		return "failed"
	case videoapp.RenderInterrupted:
		return "interrupted"
	default:
		return status
	}
}

func renderPollAfterSeconds(status string) int {
	switch status {
	case videoapp.RenderQueued, videoapp.RenderRunning:
		return 2
	default:
		return 0
	}
}

func renderRetryable(status string) bool {
	return status == videoapp.RenderFailed || status == videoapp.RenderInterrupted
}

// requireToolScope enforces the PAT-only contract for the video MCP surface
// (v2.0 D6; delivery audit section 5 P12): browser sessions are REJECTED, not
// scope-checked and passed. Rationale: /mcp sits in the CSRF-exempt prefix
// list, so a session cookie plus same-site XSS could otherwise invoke
// agent-grade tools with the user's privileges; PAT possession is the
// agent-capability boundary. (devx keeps its session-passing shape because
// its surface is the developer's own log/job tooling, not a production
// write path.)
func requireToolScope(ctx context.Context, scope string) error {
	p := webx.PrincipalFrom(ctx)
	if p == nil {
		return fmt.Errorf("%w: no principal", ErrScopeDenied)
	}
	if p.Source != webx.SourcePAT {
		return fmt.Errorf("%w: video MCP tools require a PAT (session callers use the REST surface)", ErrScopeDenied)
	}
	// An unrestricted PAT (Scope == nil) is allow-all everywhere else in the
	// stack, but the video tool face is an agent-capability boundary: ADR 0017
	// promises pat-all credentials are rejected, so reject them here rather
	// than letting a nil scope bypass the declaration (delivery audit P1).
	// The message must tell the caller HOW to fix it (freefilm P0-4): the
	// same unrestricted PAT works fine on REST, so the MCP-only refusal
	// reads as a bug unless the two PAT kinds are named.
	if p.Scope == nil {
		return fmt.Errorf("%w: video MCP tools require a PAT with an explicit credential scope — "+
			"create the PAT with workspace_ids and permissions declared (e.g. video:* for this workspace); "+
			"an unrestricted PAT is allow-all on the REST surface but is refused here (agent-capability boundary)",
			ErrScopeDenied)
	}
	if !p.Scope.Allows(scope) {
		return fmt.Errorf("%w: PAT scope does not include %s", ErrScopeDenied, scope)
	}
	return nil
}

// elementKeyAliases maps the snake_case spellings agents naturally send onto
// the IR document's camelCase json keys (批2 P1-1：E2E 实拍——list_elements
// 的响应字段是 snake_case（start_frame/end_frame），编排 agent 按响应字段名
// 反推输入名是最自然的动作；此前这些键被静默丢弃，元素窗口丢失无任何反馈）。
var elementKeyAliases = map[string]string{
	"start_frame": "startFrame",
	"end_frame":   "endFrame",
	"font_size":   "fontSize",
}

// animationKeyAliases is the same alias pass for nested animations[] entries
// (animate_element 的顶层入参用 duration_frames，upsert_element 内嵌动画的
// IR 键却是 durationFrames——同一族不一致，一并兜底).
var animationKeyAliases = map[string]string{
	"duration_frames": "durationFrames",
	"from_value":      "fromValue",
	"to_value":        "toValue",
	"start_anchor":    "startAnchor",
	"resolved_from":   "resolvedFrom",
	"at_frame":        "atFrame",
}

// applyKeyAliases moves snake_case alias keys onto their camelCase canonical
// keys, in place. camelCase wins when both spellings appear (snake 兜底、
// 不做冲突检测——刻意最简，见批2 修复清单第 1 条；冲突值静默丢弃与现状的
// 静默丢弃等价，但至少 canonical 语义可达).
func applyKeyAliases(m map[string]any, aliases map[string]string) {
	for snake, camel := range aliases {
		v, ok := m[snake]
		if !ok {
			continue
		}
		if _, exists := m[camel]; !exists {
			m[camel] = v
		}
		delete(m, snake)
	}
}

// decodeElement converts the tool's map into the typed Element (explicit
// keys; unknown keys silently dropped — the IR Validate is the strict gate).
// snake_case alias keys (elementKeyAliases / animationKeyAliases) are
// normalized onto the camelCase IR keys first, so an agent mirroring
// list_elements' response field names gets the element it asked for instead
// of a silently window-less element.
func decodeElement(m map[string]any) (videoapp.Element, error) {
	applyKeyAliases(m, elementKeyAliases)
	if anims, ok := m["animations"].([]any); ok {
		for _, a := range anims {
			if am, ok := a.(map[string]any); ok {
				applyKeyAliases(am, animationKeyAliases)
				// start_anchor is a STRING on the animate_element tool but an
				// Anchor OBJECT in the IR: accept the tool's string spelling
				// inside upsert_element animations too.
				if s, ok := am["startAnchor"].(string); ok {
					am["startAnchor"] = map[string]any{"text": s}
				}
			}
		}
	}
	if err := checkElementKeys(m); err != nil {
		return videoapp.Element{}, err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return videoapp.Element{}, err
	}
	var el videoapp.Element
	if err := json.Unmarshal(b, &el); err != nil {
		return videoapp.Element{}, webx.NewError(400, "E_VIDEO_IR_INVALID",
			"element: element must be a valid element object ("+jsonFieldError(err)+")")
	}
	return el, nil
}

// jsonFieldError extracts the field name from a json.UnmarshalTypeError
// without leaking Go type/package details into the response.
func jsonFieldError(err error) string {
	if ute, ok := err.(*json.UnmarshalTypeError); ok && ute.Field != "" {
		return "invalid value for field " + ute.Field
	}
	return "invalid field shape"
}

// allowedJSONKeys returns the JSON property names of a struct type.
func allowedJSONKeys(v any) map[string]bool {
	out := map[string]bool{}
	t := reflect.TypeOf(v)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		out[name] = true
	}
	return out
}

// checkElementKeys rejects unknown keys instead of silently dropping them
// (a typo like "width" for "w" or "fontSiz" for "fontSize" used to produce a
// misleading or silently lost edit).
func checkElementKeys(m map[string]any) error {
	allowed := allowedJSONKeys(videoapp.Element{})
	var unknown []string
	for k := range m {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return webx.NewError(400, "E_VIDEO_IR_INVALID",
			"element: unknown key(s) "+strings.Join(unknown, ", ")+" (see the element schema description)")
	}
	if anims, ok := m["animations"].([]any); ok {
		animAllowed := allowedJSONKeys(videoapp.ElementAnimation{})
		for i, a := range anims {
			am, ok := a.(map[string]any)
			if !ok {
				continue
			}
			var bad []string
			for k := range am {
				if !animAllowed[k] {
					bad = append(bad, k)
				}
			}
			if len(bad) > 0 {
				sort.Strings(bad)
				return webx.NewError(400, "E_VIDEO_IR_INVALID",
					"element.animations["+strconv.Itoa(i)+"]: unknown key(s) "+strings.Join(bad, ", "))
			}
		}
	}
	return nil
}

func decodePoint(m map[string]any) (*videoapp.Point, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, webx.NewValidation("point must be {x,y} numbers")
	}
	var pt videoapp.Point
	if err := json.Unmarshal(b, &pt); err != nil {
		return nil, webx.NewValidation("point must be {x,y} numbers")
	}
	return &pt, nil
}

func base64Decode(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

func contentTypeFromName(name string) string {
	switch {
	case strings.HasSuffix(name, ".png"):
		return "image/png"
	case strings.HasSuffix(name, ".jpg"), strings.HasSuffix(name, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(name, ".gif"):
		return "image/gif"
	case strings.HasSuffix(name, ".webp"):
		return "image/webp"
	case strings.HasSuffix(name, ".mp3"):
		return "audio/mpeg"
	case strings.HasSuffix(name, ".m4a"):
		return "audio/mp4"
	case strings.HasSuffix(name, ".wav"):
		return "audio/wav"
	case strings.HasSuffix(name, ".woff2"):
		return "font/woff2"
	}
	return ""
}

package videoapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/template"

	"github.com/haozing/ploykit/platform/storagex"
)

//go:embed assets/gsap.min.js
var gsapFS embed.FS

//go:embed timeline-builder.js
var builderFS embed.FS

//go:embed node-consumer.js
var consumerFS embed.FS

//go:embed assets/fonts/notosanssc-vf-subset.woff2
var fontVFSubset []byte

// AssetResolver maps a storagex key to the URL form the projected document
// should use. The render path and the preview path share one projector: the
// ONLY difference between them is this resolver (§4.4.1 — DOM and timeline
// are byte-identical).
type AssetResolver interface {
	// Preview returns the same-origin authorized URL /api/video/files/<key>;
	// Render returns a data: URI (worker preloads via storagex.Open).
	URL(ctx context.Context, key string) (string, error)
}

// PreviewResolver produces same-origin /api/video/files/<key> URLs under the
// given origin (empty origin = relative URLs, same-origin document).
type PreviewResolver struct{}

func (PreviewResolver) URL(_ context.Context, key string) (string, error) {
	if !storagex.ValidKey(key) {
		return "", fmt.Errorf("invalid storage key %q", key)
	}
	if !strings.HasPrefix(key, "video/") {
		return "", fmt.Errorf("key %q is outside the video domain", key)
	}
	return "/api/video/files/" + escapeKeyPath(key), nil
}

// escapeKeyPath percent-encodes each segment (storagex.escapeKey equivalent,
// kept local to avoid depending on unexported state).
func escapeKeyPath(key string) string {
	segs := strings.Split(key, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// DataURIResolver inlines object bytes as data: URIs (render path: the
// document must not touch the network — §4.4.5). loader is storagex.Open.
type DataURIResolver struct {
	Loader func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error)
}

func (r DataURIResolver) URL(ctx context.Context, key string) (string, error) {
	if r.Loader == nil {
		return "", fmt.Errorf("video: data resolver loader not wired")
	}
	body, obj, err := r.Loader(ctx, key)
	if err != nil {
		return "", fmt.Errorf("preload %s: %w", key, err)
	}
	defer body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(body); err != nil {
		return "", err
	}
	media := obj.ContentType
	if media == "" {
		media = "application/octet-stream"
	}
	return "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// withDeclaredMime replaces the media type of a data: URI with the type the
// node package declared for the asset, leaving every other URL form untouched
// (a storage URL is served with its own headers and is not this function's
// business). `declared` empty means the package said nothing, in which case
// the URI is returned as it came.
func withDeclaredMime(uri, declared string) string {
	if declared == "" || !strings.HasPrefix(uri, "data:") {
		return uri
	}
	// data:<type>[;base64],<payload>
	rest := uri[len("data:"):]
	semi := strings.IndexByte(rest, ';')
	if semi < 0 {
		return uri
	}
	return "data:" + declared + rest[semi:]
}

// Projector renders one IR into the self-contained player document (§4.4.1).
type Projector struct {
	assets AssetResolver
	nodes  NodePackageProvider
	// staticCache is the per-document static-subtree cache flag (Task 16,
	// P1-08): it rides the boot script the projector emits, so a projector
	// instance is the unit of configuration — the render pipeline, the probe
	// lane and the preview face can each be wired (or flipped in tests)
	// without touching shared state. Default true (plan §23.1).
	staticCache bool
}

func NewProjector(resolver AssetResolver) *Projector {
	if resolver == nil {
		resolver = PreviewResolver{}
	}
	return &Projector{assets: resolver, staticCache: true}
}

// WithStaticCache overrides the static-subtree cache flag for THIS projector
// (plan §23.1: VIDEO_NODE_STATIC_CACHE=0 restores full per-frame redraws).
// The flag lands in the boot script, so the CSP hash of a cache-off document
// differs from the default — InlineScriptHash follows the same instance
// state via the projector-free variant used by the preview face.
func (p *Projector) WithStaticCache(enabled bool) *Projector {
	p.staticCache = enabled
	return p
}

// WithNodes wires the verified NodePackage loader. Node elements fail closed
// when no provider is configured.
func (p *Projector) WithNodes(nodes NodePackageProvider) *Projector {
	p.nodes = nodes
	return p
}

// GSAPJS returns the vendored gsap bundle (also used by the CSP hash helper).
func GSAPJS() ([]byte, error) { return gsapFS.ReadFile("assets/gsap.min.js") }

// BuilderJS returns the timeline builder source.
func BuilderJS() ([]byte, error) { return builderFS.ReadFile("timeline-builder.js") }

// NodeConsumerJS returns the fixed, hash-pinned node consumer source.
func NodeConsumerJS() ([]byte, error) { return consumerFS.ReadFile("node-consumer.js") }

// NodePackageProvider loads and verifies one embedded node package.
type NodePackageProvider interface {
	LoadNodePackage(ctx context.Context, ref *NodeRef) (*LoadedNodePackage, error)
}

// FontSubset returns the vendored Noto Sans SC variable-font subset (OFL 1.1;
// see assets/fonts/FONTS-README.md for source, license and charset digest).
func FontSubset() []byte { return fontVFSubset }

// FontFaceCSS returns the @font-face rule inlining the subset font as a data
// URI. Projection stays self-contained (§4.4.5 zero-network): the document
// never fetches the font over the network. The variable wght axis (100–900)
// survives subsetting, so one rule covers every weight without synthetic bold.
// The 'Noto Sans SC Sub' family name is prepended to the CSS fallback chain in
// the template, making glyph rasterization identical across machines that
// lack (or differ in) system CJK fonts — the F-FNT-01 determinism fix.
func FontFaceCSS() string {
	return "@font-face{font-family:'Noto Sans SC Sub';" +
		"src:url(data:font/woff2;base64," +
		base64.StdEncoding.EncodeToString(fontVFSubset) +
		") format('woff2');font-weight:400 900;font-style:normal;font-display:block;}"
}

// InlineScriptHash returns the 'sha256-...' CSP source expression covering
// the exact inline script the projector emits (gsap + builder + boot). §4.4.4:
// constant scripts pass by hash; the IR data block is a non-executable
// <script type="application/json"> and needs no hash.
func InlineScriptHash() (string, error) {
	g, err := GSAPJS()
	if err != nil {
		return "", err
	}
	b, err := BuilderJS()
	if err != nil {
		return "", err
	}
	c, err := NodeConsumerJS()
	if err != nil {
		return "", err
	}
	// The preview face never flips the flag (the composition root's env
	// decision is per-document, see WithStaticCache), so the default boot
	// script defines the hash — the same bytes HTML() emits for a default
	// projector.
	boot, err := renderBoot(true)
	if err != nil {
		return "", err
	}
	all := append(append(append([]byte{}, g...), b...), c...)
	sum := sha256.Sum256(append(all, boot...))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'", nil
}

func inlineScript(gsap, builder, consumer []byte) []byte {
	boot, err := renderBoot(true)
	if err != nil {
		panic("boot script render: " + err.Error()) // static template: unreachable
	}
	return append(append(append(append([]byte{}, gsap...), builder...), consumer...), boot...)
}

// inlineScriptWithCache is the instance-configured variant: the boot script
// carries THIS projector's static-cache flag (P1-08). The zero-arg inlineScript
// above stays the default-boot canonical form shared with InlineScriptHash.
func (p *Projector) inlineScriptWithCache(gsap, builder, consumer []byte) []byte {
	boot, err := renderBoot(p.staticCache)
	if err != nil {
		panic("boot script render: " + err.Error()) // static template: unreachable
	}
	return append(append(append(append([]byte{}, gsap...), builder...), consumer...), boot...)
}

// renderBoot renders the boot script with the cache flag.
func renderBoot(staticCache bool) ([]byte, error) {
	var b bytes.Buffer
	if err := bootTmpl.Execute(&b, map[string]any{"StaticCache": staticCache}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type projection struct {
	Width, Height int
	FPS           int
	// IRJSON is the data-block payload, inserted via text/template.
	// html/template CANNOT be used here: inside a
	// <script type="application/json"> context it applies its script-JSON
	// escaping to the blob, emitting a quoted JS string literal —
	// JSON.parse(textContent) then returns a string and the player silently
	// loses the IR (delivery-audit-video-studio §3 N1). text/template is safe
	// because the value is not raw user content: it is
	// escapeJSONBlock(json.Marshal(...)) — encoding/json escapes <, >, & as
	// \u003c/\u003e/\u0026 by default and escapeJSONBlock closes the
	// </script> early-closure hole. Injection tests in projector_test.go pin
	// both layers.
	IRJSON string
	// InlineScript is the verbatim embedded player bundle (vendored gsap +
	// timeline-builder + boot). Inserted via text/template; it is served
	// under a hash-pinned CSP (§4.4.4) and its bytes are locked by
	// TestInlineScriptHash_MatchesEmittedScript.
	InlineScript string
	// FontFaceCSS is the @font-face rule inlining the Noto Sans SC subset as
	// a data URI (F-FNT-01). Non-user content: vendored font bytes.
	FontFaceCSS string
	// BrandFontCSS carries the @font-face rules of ir.FontAssets (2026-11-17,
	// brand fonts in the IR): each Key is resolved through the SAME AssetResolver
	// as image src (preview: authorized URL; render: data URI) and spliced into
	// one style block after the subset rule. Family/Weight are write-time
	// validated against a CSS-metacharacter-free charset (validateFontAssets),
	// so the splice is not an injection surface. Empty for legacy IRs — the
	// block is omitted and the document stays byte-identical (back-compat).
	BrandFontCSS string
}

// bootJS starts the builder; the builder installs window.__player itself.
// Task 16: the static-cache flag rides the boot script (text/template —
// the value is a bool, no injection surface).
var bootTmpl = template.Must(template.New("boot").Parse(
	`window.__nodeStaticCache = {{.StaticCache}};
if (window.__player && window.__player.seek) { window.__player.seek(0); }
`))

// HTML renders the full document (§4.4.1). The IR rides in a
// script[type="application/json"] data block (not executable; outside
// script-src; builder reads textContent), so the hash CSP of §4.4.4 holds.
func (p *Projector) HTML(ctx context.Context, ir *IR, _ string) ([]byte, error) {
	// Beat anchors resolve to flat frames here (2026-11-18, hypit-inspired
	// temporal model): the projected document is always a frame timeline, so
	// the builder and every downstream consumer stay beat-agnostic.
	if err := ResolveBeats(ir); err != nil {
		return nil, err
	}
	gsap, err := GSAPJS()
	if err != nil {
		return nil, fmt.Errorf("embed gsap: %w", err)
	}
	builder, err := BuilderJS()
	if err != nil {
		return nil, fmt.Errorf("embed builder: %w", err)
	}
	consumer, err := NodeConsumerJS()
	if err != nil {
		return nil, fmt.Errorf("embed node consumer: %w", err)
	}

	// Resolve every element image src through the resolver (preview:
	// authorized URL; render: data URI). inlineAssetBytes accumulates the
	// RAW bytes the document carries inline as data URIs — the projection-
	// time truth of the MaxInlineAssetBytes axis (P1-07: the submit-time
	// proxy cannot see these; only the resolver's output can). Preview
	// resolver URLs contribute nothing (they are references, not bytes).
	elements := make([]map[string]any, 0, len(ir.Elements))
	inlineAssetBytes := int64(0)
	for _, el := range ir.Elements {
		m := elementMap(el)
		if el.Type == ElementImage && el.Src != "" {
			u, uerr := p.assets.URL(ctx, el.Src)
			if uerr != nil {
				return nil, uerr
			}
			inlineAssetBytes += dataURIPayloadBytes(u)
			m["src"] = u
		}
		if el.Type == ElementNode {
			if p.nodes == nil {
				return nil, fmt.Errorf("node element %q requires a NodePackageProvider", el.ID)
			}
			window, werr := resolveNodeWindow(ir, el)
			if werr != nil {
				return nil, werr
			}
			// Host transform (Task 8): beat anchors resolve to absolute host
			// frames HERE so the consumer stays pure replay (it samples
			// pre-resolved atFrame tweens and never touches the beat grid).
			// A nil Host keeps the payload free of the host key — legacy
			// documents project byte-identically.
			hostPayload, herr := ResolveHostTransform(el.Node.Host, ir)
			if herr != nil {
				return nil, fmt.Errorf("resolve host transform %q: %w", el.ID, herr)
			}
			pkg, lerr := p.nodes.LoadNodePackage(ctx, el.Node)
			if lerr != nil {
				return nil, fmt.Errorf("load node %q: %w", el.ID, lerr)
			}
			assets := map[string]string{}
			// The asset's type is a VERIFIED declaration: the loader already
			// refused the package unless the manifest's mimeType agrees with the
			// artifact's. The stored object's own content type is not verified
			// against anything — it is whatever the uploader sent — so for an
			// inlined data URI the declared type wins. With an empty or wrong
			// stored type the browser received application/octet-stream and drew
			// a broken-image placeholder: no error, on either side.
			declaredMime := map[string]string{}
			for _, asset := range pkg.Bundle.Artifact.Assets {
				declaredMime[asset.AssetID] = asset.MimeType
			}
			for _, binding := range el.Node.Assets {
				u, uerr := p.assets.URL(ctx, binding.Key)
				if uerr != nil {
					return nil, uerr
				}
				inlineAssetBytes += dataURIPayloadBytes(u)
				assets[binding.AssetID] = withDeclaredMime(u, declaredMime[binding.AssetID])
			}
			fonts := make([]map[string]string, 0, len(el.Node.Fonts))
			for _, binding := range el.Node.Fonts {
				u, uerr := p.assets.URL(ctx, binding.Key)
				if uerr != nil {
					return nil, uerr
				}
				inlineAssetBytes += dataURIPayloadBytes(u)
				fonts = append(fonts, map[string]string{
					// key is the registration identity: the fixed consumer
					// dedupes @font-face rules across every mounted node by it
					// (url/family fallbacks cover payloads projected before the
					// field existed). Without it only the first node's fonts
					// were registered at all.
					"key":            binding.Key,
					"artifactFamily": binding.ArtifactFamily,
					"family":         binding.Family,
					"url":            u,
				})
			}
			// background is the exporter's explicit declaration (manifest.background)
			// of who paints the page background. It is passed as its own payload
			// field on purpose: the consumer must not read it off the manifest
			// object, so a payload without the field (e.g. an old test harness)
			// falls back to NOT painting instead of guessing.
			nodePkg := map[string]any{
				"window": map[string]int{
					"start":        window.StartFrame,
					"endExclusive": window.EndFrameExclusive,
				},
				"bundle":     pkg.Bundle,
				"manifest":   pkg.Manifest,
				"assets":     assets,
				"fonts":      fonts,
				"background": pkg.Manifest.Background,
			}
			if hostPayload != nil {
				nodePkg["host"] = hostPayload
			}
			m["nodePackage"] = nodePkg
		}
		elements = append(elements, m)
	}
	schemaVersion := ir.SchemaVersion
	if schemaVersion == 0 {
		schemaVersion = IRSchemaVersion // in-memory IRs predate stamping
	}
	payload := map[string]any{
		"schemaVersion": schemaVersion,
		"meta":          ir.Meta,
		"script":        ir.Script,
		"words":         ir.Words,
		"effects":       ir.Effects,
		"elements":      elements,
		"audio":         ir.Audio,
	}
	irJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	brandCSS, err := p.brandFontCSS(ctx, ir)
	if err != nil {
		return nil, err
	}
	// Brand fonts inline as data URIs on the render path — they carry
	// projection-time bytes like every other inlined asset (P1-07).
	inlineAssetBytes += brandFontDataURIBytes(brandCSS)

	tpl := template.Must(template.New("player").Parse(playerTemplate))
	var out bytes.Buffer
	err = tpl.Execute(&out, projection{
		Width:        ir.Meta.Width,
		Height:       ir.Meta.Height,
		FPS:          ir.Meta.FPS,
		IRJSON:       escapeJSONBlock(irJSON),
		InlineScript: string(p.inlineScriptWithCache(gsap, builder, consumer)),
		FontFaceCSS:  FontFaceCSS(),
		BrandFontCSS: brandCSS,
	})
	if err != nil {
		return nil, err
	}
	// P1-07 authoritative hard gate: the final document bytes now exist, so
	// the two axes with projection-time truth are enforced on the EXACT
	// values instead of the submit-time proxies. Runs after Validate's
	// CheckNodeBudget (ir.go) — a document that slipped through both proxies
	// is still rejected here, before the HTML reaches a renderer.
	if err := EnforceProjectedBudget(out.Len(), inlineAssetBytes, DefaultNodeBudgets); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// dataURIPayloadBytes reports how many INLINED bytes one resolved URL
// carries: a data URI's base64 payload decodes to roughly 3/4 of its length,
// but the budget's honest unit is the bytes the DOCUMENT carries, so the
// full URI length counts (the document is what ships). A non-data URI
// (preview resolver: /api/video/files/...) contributes zero — it is a
// reference, not payload.
func dataURIPayloadBytes(u string) int64 {
	if !strings.HasPrefix(u, "data:") {
		return 0
	}
	return int64(len(u))
}

// brandFontDataURIBytes charges the brand-font block's data URI payloads the
// same way (the @font-face src:url(data:...) bytes live in the document).
func brandFontDataURIBytes(css string) int64 {
	total := int64(0)
	for {
		idx := strings.Index(css, "url(data:")
		if idx < 0 {
			return total
		}
		css = css[idx+len("url("):]
		end := strings.Index(css, ")")
		if end < 0 {
			return total
		}
		total += int64(end)
		css = css[end:]
	}
}

// brandFontCSS renders the @font-face rules for ir.FontAssets (2026-11-17,
// brand fonts in the IR). Each Key goes through the SAME AssetResolver as
// image src — preview gets the authorized /api/video/files URL, render gets
// the data: URI (DataURIResolver loads storagex bytes) — so both paths stay
// self-contained per §4.4.5 (preview fetches same-origin under its CSP;
// render inlines bytes). Family/Weight were write-time validated against
// the CSS-metacharacter-free charset (validateFontAssets), so the splice
// below carries no injection surface. font-display:block mirrors the subset
// rule: the player's fonts.ready gate (already in timeline-builder.js)
// covers these faces for free — same @font-face mechanism, same gate.
func (p *Projector) brandFontCSS(ctx context.Context, ir *IR) (string, error) {
	if len(ir.FontAssets) == 0 {
		return "", nil // legacy IR: no block, byte-identical document
	}
	var b strings.Builder
	for _, fa := range ir.FontAssets {
		u, err := p.assets.URL(ctx, fa.Key)
		if err != nil {
			return "", fmt.Errorf("brand font %s: %w", fa.Family, err)
		}
		b.WriteString("@font-face{font-family:'")
		b.WriteString(fa.Family)
		b.WriteString("';src:url(")
		b.WriteString(u)
		b.WriteString(") format('woff2');font-style:normal;font-display:block;")
		if fa.Weight != "" {
			b.WriteString("font-weight:")
			b.WriteString(fa.Weight)
			b.WriteString(";")
		}
		b.WriteString("}")
	}
	return b.String(), nil
}

// escapeJSONBlock prevents </script> early closure inside the data block:
// every "</" becomes "<\/" which JSON.parse treats identically.
func escapeJSONBlock(b []byte) string {
	s := string(b)
	s = strings.ReplaceAll(s, "</", "<\\/")
	return s
}

// elementMap converts an Element to the JSON-friendly map the builder
// consumes (explicit keys, not reflection, so unknown fields drop cleanly).
func elementMap(el Element) map[string]any {
	m := map[string]any{
		"id":   el.ID,
		"type": el.Type,
		"x":    el.X,
		"y":    el.Y,
		"w":    el.W,
		"h":    el.H,
		"z":    el.Z,
	}
	if el.Src != "" {
		m["src"] = el.Src
	}
	if el.Text != "" {
		m["text"] = el.Text
	}
	if el.Color != "" {
		m["color"] = el.Color
	}
	if el.FontSize != 0 {
		m["fontSize"] = el.FontSize
	}
	// Element time window (P0-1): pointers project as numbers only when set,
	// so legacy IRs (both nil) produce no keys and the builder's windowed
	// path never activates — byte-identical projection for old documents.
	if el.StartFrame != nil {
		m["startFrame"] = *el.StartFrame
	}
	if el.EndFrame != nil {
		m["endFrame"] = *el.EndFrame
	}
	// transformOrigin / clip / mixBlendMode (2026-11-17, camera gap): values
	// project only when set, so legacy IRs produce no keys and the builder's
	// camera paths never activate — byte-identical projection for old
	// documents (same pattern as the window passthrough above).
	if el.TransformOrigin != "" {
		m["transformOrigin"] = el.TransformOrigin
	}
	if el.Clip != nil {
		m["clip"] = el.Clip
	}
	if el.MixBlendMode != "" {
		m["mixBlendMode"] = el.MixBlendMode
	}
	// Visual styling layer (2026-11-18): passthrough only when set, same
	// byte-identical-for-legacy rule as the camera fields above.
	if el.FontFamily != "" {
		m["fontFamily"] = el.FontFamily
	}
	if el.FontWeight != 0 {
		m["fontWeight"] = el.FontWeight
	}
	if el.LetterSpacing != 0 {
		m["letterSpacing"] = el.LetterSpacing
	}
	if el.LineHeight != 0 {
		m["lineHeight"] = el.LineHeight
	}
	if el.TextAlign != "" {
		m["textAlign"] = el.TextAlign
	}
	if el.StrokeColor != "" {
		m["strokeColor"] = el.StrokeColor
		m["strokeWidth"] = el.StrokeWidth
	}
	if el.TextShadow != nil {
		m["textShadow"] = el.TextShadow
	}
	if el.TextGradient != nil {
		m["textGradient"] = el.TextGradient
	}
	if el.TextReveal != nil {
		m["textReveal"] = el.TextReveal
	}
	if el.Opacity != 0 {
		m["opacity"] = el.Opacity
	}
	if el.Radius != nil {
		m["radius"] = *el.Radius
	}
	if el.Gradient != nil {
		m["gradient"] = el.Gradient
	}
	if len(el.Animations) > 0 {
		ans := make([]map[string]any, 0, len(el.Animations))
		for _, an := range el.Animations {
			am := map[string]any{
				"id":             an.ID,
				"type":           an.Type,
				"durationFrames": an.DurationFrames,
			}
			if an.From != nil {
				am["from"] = an.From
			}
			if an.To != nil {
				am["to"] = an.To
			}
			if an.FromValue != nil {
				am["fromValue"] = *an.FromValue
			}
			if an.ToValue != nil {
				am["toValue"] = *an.ToValue
			}
			if an.Pivot != nil {
				am["pivot"] = an.Pivot
			}
			if an.StartAnchor != nil {
				am["startAnchor"] = an.StartAnchor
			}
			// atFrame (v1 bridge to v2 `at:{frame}`, spec §2.8.1): pointer
			// projects as a number only when set, so legacy IRs produce no key
			// and the builder's atFrame path never activates — byte-identical
			// projection for old documents (same pattern as the element
			// startFrame/endFrame passthrough above).
			if an.AtFrame != nil {
				am["atFrame"] = *an.AtFrame
			}
			if an.Easing != "" {
				am["easing"] = an.Easing
			}
			if an.ResolvedFrom != nil {
				am["resolvedFrom"] = an.ResolvedFrom
			}
			ans = append(ans, am)
		}
		m["animations"] = ans
	}
	return m
}

const playerTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<title>ploykit video preview</title>
<style>
  {{.FontFaceCSS}}
  {{if .BrandFontCSS}}{{.BrandFontCSS}}{{end}}
  html, body { margin: 0; padding: 0; background: #111; }
  #stage {
    position: relative;
    width: {{.Width}}px;
    height: {{.Height}}px;
    background: #000;
    overflow: hidden;
    transform-origin: top left;
  }
  #canvas { position: absolute; inset: 0; isolation: isolate; }
  .el { position: absolute; will-change: transform; }
  .el img, img.el { width: 100%; height: 100%; object-fit: contain; }
  .el-clipwrap { position: absolute; }
  .el-text {
    font-family: "Noto Sans SC Sub", "Noto Sans SC", "PingFang SC", "Microsoft YaHei", sans-serif;
    white-space: pre-wrap; line-height: 1.35; font-size: 48px; color: #fff;
  }
  .el-text.counter { font-size: 96px; font-weight: 700; }
  .el-shape { border-radius: 8px; }
</style>
</head>
<body>
<div id="stage"><div id="canvas"></div></div>
<script type="application/json" id="ploykit-ir">{{.IRJSON}}</script>
<script>{{.InlineScript}}</script>
</body>
</html>
`

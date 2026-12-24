package videoapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// AssetService owns the material surface (remediation plan Task 17, uploads
// moved in by delivery audit P1-13): the upload lane (channel size caps,
// content-type whitelist, magic-byte gate, content-addressed Put, registry
// row, audit), the video_asset registry rows, the write-time reference
// existence gate, the reference list and the key authorization ladder the
// file handler uses. It shares ProjectService's pool/ports/log (one backing
// state, split responsibility) — constructed via NewAssetService and reached
// either directly or through the ProjectService compat façade (same method
// names, delegated bodies).
type AssetService struct {
	svc *ProjectService
}

// NewAssetService binds the asset surface to the parent service's state.
func NewAssetService(parent *ProjectService) *AssetService {
	return &AssetService{svc: parent}
}

// assetsOf resolves the asset surface for a possibly zero-value facade
// (struct-literal construction in tests skips NewProjectService).
func (s *ProjectService) assetsOf() *AssetService {
	if s.assets == nil {
		return &AssetService{svc: s}
	}
	return s.assets
}

// sha256Hex is the content digest shared by upload and TTS registration.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// bytesReader adapts a byte slice to io.Reader for storage Put calls.
func bytesReader(b []byte) io.Reader { return &byteSliceReader{b: b} }

type byteSliceReader struct {
	b []byte
	i int
}

func (r *byteSliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

// magicMatches reports whether data's file header carries the magic bytes of
// the declared content type (e2e agent2 P2-5). Unknown-to-the-whitelist
// types never reach here (the caller's whitelist switch runs first). An
// empty/too-short body matches nothing — a 5-byte "hello" cannot pass as a
// PNG.
func magicMatches(contentType string, data []byte) bool {
	switch contentType {
	case "image/png":
		// \x89PNG\r\n\x1a\n — the 4-byte \x89PNG prefix pins the family.
		return len(data) >= 4 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G'
	case "image/jpeg":
		// SOI + first marker byte: every JPEG starts \xFF\xD8\xFF.
		return len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF
	case "image/gif":
		// GIF87a / GIF89a signature.
		return len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a")
	case "image/webp":
		// RIFF container, WEBP fourcc at offset 8.
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	case "audio/mpeg":
		// ID3v2 tag, or a bare MPEG audio frame sync (0xFF Ex: 11-bit sync).
		return (len(data) >= 3 && string(data[:3]) == "ID3") ||
			(len(data) >= 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0)
	case "audio/mp4":
		// ISO-BMFT: size box then 'ftyp' at offset 4 (m4a/mp4 containers).
		return len(data) >= 12 && string(data[4:8]) == "ftyp"
	case "audio/wav", "audio/x-wav":
		// RIFF container, WAVE form identifier at offset 8.
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE"
	case "font/woff2":
		// WOFF2 signature "wOF2" (the WOFF1 signature is "wOF " — a
		// mislabeled WOFF1 is a mismatch, the projector only ever emits
		// format('woff2')).
		return len(data) >= 4 && string(data[:4]) == "wOF2"
	case "image/svg+xml":
		// SVG is text, not a binary container: strip a BOM, leading
		// whitespace and an optional <?xml ...?> declaration, then require an
		// <svg root followed by a delimiter (so "<svgz" does not pass).
		// freefilm P0-3 — the free-scene node packages' scene-svg artifacts
		// are engine-sanitized static vectors.
		s := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		s = bytes.TrimLeft(s, " \t\r\n")
		if bytes.HasPrefix(s, []byte("<?xml")) {
			if i := bytes.IndexByte(s, '>'); i >= 0 {
				s = bytes.TrimLeft(s[i+1:], " \t\r\n")
			}
		}
		if !bytes.HasPrefix(s, []byte("<svg")) {
			return false
		}
		rest := s[4:]
		return len(rest) > 0 && (rest[0] == '>' || rest[0] == '/' || rest[0] == ' ' ||
			rest[0] == '\t' || rest[0] == '\r' || rest[0] == '\n')
	}
	return false
}

// imageDecodable verifies raster image bodies with the real format decoder
// (header-only DecodeConfig) so the declared content type cannot be forged
// with a bare magic prefix. Non-raster types (svg/audio/font) are covered by
// magicMatches alone.
func imageDecodable(contentType string, data []byte) bool {
	var cfg image.Config
	var err error
	switch contentType {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	case "image/gif":
		cfg, err = gif.DecodeConfig(bytes.NewReader(data))
	case "image/webp":
		return validWebP(data)
	default:
		return true
	}
	return err == nil && cfg.Width > 0 && cfg.Height > 0
}

// validWebP validates the RIFF/WEBP container structure (WebP has no stdlib
// decoder): RIFF size must fit the body and the first chunk must be a real
// VP8/VP8L/VP8X payload inside the file.
func validWebP(data []byte) bool {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	riffSize := int64(binary.LittleEndian.Uint32(data[4:8]))
	if riffSize < 4 || riffSize+8 > int64(len(data)) {
		return false
	}
	switch string(data[12:16]) {
	case "VP8 ", "VP8L", "VP8X":
	default:
		return false
	}
	chunkSize := int64(binary.LittleEndian.Uint32(data[16:20]))
	return chunkSize > 0 && 20+chunkSize <= int64(len(data))
}

// registerAsset inserts one video_asset row (migration 1011). tx nil = own
// statement (pool Exec); non-nil = join the caller's transaction (TTS voice
// registration rides SetScript's locked phase).
func (a *AssetService) registerAsset(ctx context.Context, tx pgx.Tx, wsID, projectID, key, kind string, size int64, sha, contentType string) error {
	const q = `INSERT INTO video_asset
		(id, workspace_id, project_id, key, kind, bytes, sha256, content_type)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (key) DO NOTHING`
	if tx != nil {
		_, err := tx.Exec(ctx, q, ids.NewV7().String(), wsID, projectID, key, kind, size, sha, contentType)
		return err
	}
	_, err := a.svc.pool.Exec(ctx, q, ids.NewV7().String(), wsID, projectID, key, kind, size, sha, contentType)
	return err
}

// ListAssets lists a project's registered assets (migration 1011 reference
// list), newest first.
func (a *AssetService) ListAssets(ctx context.Context, p *webxPrincipal, projectID string) ([]Asset, error) {
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	ok, aerr := a.svc.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	rows, err := a.svc.pool.Query(ctx, `
		SELECT id, workspace_id, project_id, key, kind, bytes, sha256, content_type, created_at
		FROM video_asset WHERE project_id=$1 AND workspace_id=$2
		ORDER BY created_at DESC LIMIT 200`, projectID, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Asset{}
	for rows.Next() {
		var asset Asset
		if err := rows.Scan(&asset.ID, &asset.Workspace, &asset.ProjectID, &asset.Key, &asset.Kind, &asset.Bytes,
			&asset.SHA256, &asset.ContentType, &asset.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, asset)
	}
	return out, rows.Err()
}

// CanAccessKey decides whether the principal may serve one storage key
// through /api/video/files (F-AUTH-01/F-TRA-01). Layered authorization:
// (1) workspace membership is the handler's first gate; (2) THIS check is the
// second — the key must trace to a registered ownership credential: a
// video_asset row (uploads and TTS voice scratch), a video_render row
// (outputs and thumbnails share the render id namespace), or — for review
// evidence — the subject row the evidence was collected for (a component
// variant, a project or a render of the caller's workspace).
func (a *AssetService) CanAccessKey(ctx context.Context, p *webxPrincipal, key string) (bool, error) {
	if a.svc.pool == nil {
		return false, nil
	}
	// Render outputs / thumbnails: video/<ws>/renders/<renderID>/<file>.
	if rest, ok := strings.CutPrefix(key, "video/"); ok {
		wsSeg, tail, _ := strings.Cut(rest, "/")
		if wsSeg == p.WorkspaceID && strings.HasPrefix(tail, "renders/") {
			rest := strings.TrimPrefix(tail, "renders/")
			renderID, file, hasFile := strings.Cut(rest, "/")
			if renderID != "" {
				if !uuidShape(renderID) {
					return false, nil
				}
				if hasFile && file != "output.mp4" && file != "thumb.png" {
					return false, nil
				}
				var n int
				if err := a.svc.pool.QueryRow(ctx,
					`SELECT count(*) FROM video_render WHERE id=$1 AND workspace_id=$2`,
					renderID, p.WorkspaceID).Scan(&n); err != nil {
					return false, err
				}
				return n > 0, nil
			}
		}
	}
	// Review evidence (delivery audit R-02 / R-15 #3):
	// video/<ws>/review/<kind>/<id>/<name>.png. The ownership credential is
	// the SUBJECT row — a component variant, a project or a render of the
	// caller's workspace. A tenant prefix alone was never a credential (the
	// audit's finding: evidence keys had no authorization record, so the file
	// route refused the very images a review is supposed to show).
	if ws, kind, id, ok := EvidenceOwner(key); ok && ws == p.WorkspaceID {
		return a.reviewSubjectExists(ctx, ws, kind, id)
	}
	// Assets (uploads + TTS voice scratch): registered video_asset rows.
	var n int
	if err := a.svc.pool.QueryRow(ctx,
		`SELECT count(*) FROM video_asset WHERE key=$1 AND workspace_id=$2`,
		key, p.WorkspaceID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// reviewSubjectExists reports whether the row a piece of review evidence
// belongs to exists in the workspace: the evidence of a subject the caller's
// workspace does not own is indistinguishable from a missing object.
func (a *AssetService) reviewSubjectExists(ctx context.Context, ws, kind, id string) (bool, error) {
	var query string
	switch kind {
	case EvidenceKindVariant:
		query = `SELECT count(*) FROM video_component_variant WHERE workspace_id=$1 AND variant_hash=$2`
	case EvidenceKindProject:
		if !uuidShape(id) {
			return false, nil
		}
		query = `SELECT count(*) FROM video_project WHERE workspace_id=$1 AND id=$2`
	case EvidenceKindRender:
		if !uuidShape(id) {
			return false, nil
		}
		query = `SELECT count(*) FROM video_render WHERE workspace_id=$1 AND id=$2`
	default:
		return false, nil
	}
	var n int
	if err := a.svc.pool.QueryRow(ctx, query, ws, id).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// UploadAsset persists one asset under the content-addressed layout
// (§4.9.4): video/<wsID>/assets/<projectID>/<sha256>.<ext>. Idempotent per
// content. Returns the storage key. The upload also writes one video_asset
// registry row (migration 1011, F-AUTH-01): the row is the ownership
// credential the file handler checks — workspace membership alone no longer
// grants read on any key. MCP video_upload_asset and REST /api/video/assets
// share this method (through the façade), so both surfaces register.
//
// limit is the CHANNEL cap (e2e agent2 P2-3): the MCP base64 tool passes
// UploadLimit (~700KB — /mcp body limit), the REST multipart handler passes
// UploadLimitLarge (50MB — matched to main.go's BodyLimitExcept). The size
// gate runs before any storage/registry write.
//
// Magic-byte sniffing (e2e agent2 P2-5): the declared content type must
// match the file header — a 5-byte "hello" posing as image/png is rejected
// instead of being registered as an image asset. Both channels share the
// gate (the MCP tool sniffs content-type from the filename when omitted;
// the REST handler takes the multipart part's declared type).
func (a *AssetService) UploadAsset(ctx context.Context, p *webx.Principal, projectID, filename, contentType string, data []byte, limit int64) (string, error) {
	s := a.svc
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return "", aerr
	}
	if !ok {
		return "", ErrForbidden
	}
	if int64(len(data)) > limit {
		return "", ErrAssetTooLarge
	}
	switch contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"image/svg+xml", // freefilm P0-3：节点包 scene-svg 资产的合法入口（引擎侧
		// 已 sanitize 过的静态矢量）；存储栈对 svg 一律 attachment（dispositionFor），
		// 直接导航只下载不执行，<img> 消费不受影响。
		"audio/mpeg", "audio/mp4", "audio/wav", "audio/x-wav",
		"font/woff2": // 品牌字体（2026-11-17）：与图片同一条上传/登记车道
	default:
		return "", ErrAssetUnsupported
	}
	if !uuidShape(projectID) {
		// Malformed id → 404 semantics before any content/storage work
		// (uuidShape; the EXISTS probe below would otherwise surface the
		// bad id as a 500). Consistent with Get: identity first, body
		// validation after.
		return "", ErrProjectNotFound
	}
	// Magic mismatch = the declared type is a lie (agent2 P2-5): reject with
	// the same 400 family, message distinguishes the cause.
	if !magicMatches(contentType, data) {
		return "", ErrAssetMismatch
	}
	// Raster images must actually decode as their declared format: a 4-byte
	// "\x89PNG" magic was enough to store tens of megabytes of arbitrary bytes
	// as image/png, which then got base64-inlined into every projection
	// (delivery audit C-015). DecodeConfig reads only the header and rejects
	// forged/malformed bodies.
	if !imageDecodable(contentType, data) {
		return "", ErrAssetUndecodable
	}
	if s.ports.Store == nil {
		return "", fmt.Errorf("video: storage port not wired")
	}
	if s.pool == nil {
		// No DB = no registry = no upload: the registry row is the
		// ownership credential (F-AUTH-01), so an upload that cannot
		// register must not store either.
		return "", fmt.Errorf("video: asset registration unavailable (no database)")
	}
	// The project must exist and belong to the caller's workspace before any
	// storage/registry write (the FK alone would surface a bad id as a 500).
	var projExists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM video_project WHERE id=$1 AND workspace_id=$2)`,
		projectID, p.WorkspaceID).Scan(&projExists); err != nil {
		return "", err
	}
	if !projExists {
		return "", ErrProjectNotFound
	}
	ext := "bin"
	switch contentType {
	case "image/png":
		ext = "png"
	case "image/jpeg":
		ext = "jpg"
	case "image/gif":
		ext = "gif"
	case "image/webp":
		ext = "webp"
	case "image/svg+xml":
		ext = "svg"
	case "audio/mpeg":
		ext = "mp3"
	case "audio/mp4":
		ext = "m4a"
	case "audio/wav", "audio/x-wav":
		ext = "wav"
	case "font/woff2":
		ext = "woff2"
	}
	sha := sha256Hex(data)
	key := fmt.Sprintf("video/%s/assets/%s/%s.%s", p.WorkspaceID, projectID, sha, ext)
	obj, err := s.ports.Store.Put(ctx, key, contentType, bytesReader(data))
	if err != nil {
		return "", err
	}
	kind := AssetKindImage
	if strings.HasPrefix(contentType, "audio/") {
		kind = AssetKindAudio
	}
	if contentType == "font/woff2" {
		kind = AssetKindFont
	}
	// Registry row (ON CONFLICT no-op = content-addressed idempotency: the
	// same bytes re-uploaded keep the first registration). Failure here
	// aborts the upload — an object served without its ownership credential
	// is exactly the F-AUTH-01 hole this table closes.
	if rerr := a.registerAsset(ctx, nil, p.WorkspaceID, projectID, obj.Key, kind,
		obj.Size, sha, contentType); rerr != nil {
		return "", fmt.Errorf("video: asset registration failed: %w", rerr)
	}
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditAssetUploaded, "video_asset", obj.Key,
			map[string]any{"size": obj.Size, "origin": originOf(ctx)})
	}
	return obj.Key, nil
}

// assetKeysForProject lists the storage keys registered for one project
// (the video_asset reference list), used by the project delete sweep.
func (a *AssetService) assetKeysForProject(ctx context.Context, tx pgx.Tx, wsID, projectID string) ([]string, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if tx != nil {
		rows, err = tx.Query(ctx,
			`SELECT key FROM video_asset WHERE project_id=$1 AND workspace_id=$2`, projectID, wsID)
	} else {
		rows, err = a.svc.pool.Query(ctx,
			`SELECT key FROM video_asset WHERE project_id=$1 AND workspace_id=$2`, projectID, wsID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// validateAssetRefs enforces write-time existence for every image element
// src, every embedded node storage key, every brand-font key and every audio
// track key: a reference must trace to a video_asset registry row OR the
// storage object itself must exist (legacy window; fail-closed on probe
// errors). See the façade's full historical note on ProjectService.
func (a *AssetService) validateAssetRefs(ctx context.Context, wsID, projectID string, ir *IR) error {
	if a.svc.pool == nil && a.svc.ports.Store == nil {
		// No registry AND no storage: existence is unknowable, so fail open
		// (Mutate itself cannot run without a pool anyway — this keeps direct
		// callers safe).
		return nil
	}
	for i := range ir.Elements {
		el := &ir.Elements[i]
		if el.Type != ElementImage || el.Src == "" {
			continue
		}
		if err := a.assetRefExists(ctx, wsID, projectID, el.Src,
			fmt.Sprintf("elements[%d].src", i), AssetKindImage); err != nil {
			return err
		}
	}
	// Node element keys: every key a node needs is a storage key under the
	// same registry-or-storage contract; the explicit prefix check rejects
	// another tenant's key before any probe runs.
	for i := range ir.Elements {
		el := &ir.Elements[i]
		if el.Type != ElementNode || el.Node == nil {
			continue
		}
		refs := []struct{ field, key string }{
			{fmt.Sprintf("elements[%d].node.manifestKey", i), el.Node.ManifestKey},
			{fmt.Sprintf("elements[%d].node.bundleKey", i), el.Node.BundleKey},
		}
		for j, binding := range el.Node.Assets {
			refs = append(refs, struct{ field, key string }{
				fmt.Sprintf("elements[%d].node.assets[%d].key", i, j), binding.Key})
		}
		for j, binding := range el.Node.Fonts {
			refs = append(refs, struct{ field, key string }{
				fmt.Sprintf("elements[%d].node.fonts[%d].key", i, j), binding.Key})
		}
		for _, ref := range refs {
			if ref.key == "" {
				continue
			}
			if !strings.HasPrefix(ref.key, "video/"+wsID+"/") {
				return webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg(ref.field,
					"node storage key must live under video/<this workspace>/ (cross-workspace references are rejected)"))
			}
			if err := a.assetRefExists(ctx, wsID, projectID, ref.key, ref.field, ""); err != nil {
				return err
			}
		}
	}
	// FontAssets (brand fonts): same registry-or-storage contract as image src.
	for i := range ir.FontAssets {
		if err := a.assetRefExists(ctx, wsID, projectID, ir.FontAssets[i].Key,
			fmt.Sprintf("fontAssets[%d].key", i), AssetKindFont); err != nil {
			return err
		}
	}
	// Audio tracks: same registry-or-storage contract as image src.
	if ir.Audio != nil {
		for _, t := range []struct {
			field string
			track *AudioTrack
		}{
			{"audio.voice.key", ir.Audio.Voice},
			{"audio.bgm.key", ir.Audio.BGM},
		} {
			if t.track == nil || t.track.Key == "" {
				continue
			}
			if err := a.assetRefExists(ctx, wsID, projectID, t.track.Key, t.field, AssetKindAudio); err != nil {
				return err
			}
		}
	}
	return nil
}

// assetRefExists enforces the registry-or-storage contract for one reference
// (image src or audio key). Field feeds the E_VIDEO_IR_INVALID details.field
// surface (same shape as every pure Validate error).
func (a *AssetService) assetRefExists(ctx context.Context, wsID, projectID, key, field, wantKind string) error {
	if projectID != "" {
		if owned, ok := assetKeyProjectSegment(wsID, key); ok && owned != projectID {
			return webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg(field,
				"asset key belongs to another project; assets are project-scoped — upload or copy it into this project"))
		}
	}
	// Registry first (the round-8+ path; also the ownership credential). A
	// nil pool (unit contexts) skips the registry and lets the storage probe
	// decide — production Mutate cannot reach this function without a pool.
	if a.svc.pool != nil {
		var owner, kind string
		err := a.svc.pool.QueryRow(ctx,
			`SELECT project_id::text, kind FROM video_asset WHERE key=$1 AND workspace_id=$2`,
			key, wsID).Scan(&owner, &kind)
		if err == nil {
			if wantKind != "" && kind != wantKind {
				return webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg(field,
					"asset kind is "+kind+", expected "+wantKind+" (upload the matching file type)"))
			}
			if owner == projectID || projectID == "" {
				return nil
			}
			return webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg(field,
				"asset key belongs to another project; assets are project-scoped — upload or copy it into this project"))
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	// Legacy window: unregistered but physically present. A storage failure
	// reads as absence (fail-closed). TENANT GATE: the probe is only
	// meaningful for objects inside this workspace's key prefix.
	if a.svc.ports.Store != nil && strings.HasPrefix(key, "video/"+wsID+"/") {
		body, _, oerr := a.svc.ports.Store.Open(ctx, key)
		if oerr == nil {
			if body != nil {
				body.Close()
			}
			return nil
		}
		if !errorsIsNotExist(oerr) {
			a.svc.log.Warn("video src existence probe failed; rejecting as unregistered",
				"key", key, "err", oerr)
		}
	}
	return webx.NewError(400, "E_VIDEO_IR_INVALID",
		fieldMsg(field, "asset not registered (upload via video_upload_asset / POST /api/video/assets first)"))
}

// assetKeyProjectSegment extracts the project-id segment from the upload key
// layout video/<ws>/assets/<projectID>/<sha>.<ext>. ok=true only when the key
// carries a UUID project segment other than the shared voice scratch prefix
// (video/<ws>/assets/voice/...). Legacy unregistered keys under older layouts
// return ok=false and are decided by the storage probe.
func assetKeyProjectSegment(wsID, key string) (projectID string, ok bool) {
	prefix := "video/" + wsID + "/assets/"
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	seg, _, _ := strings.Cut(strings.TrimPrefix(key, prefix), "/")
	if seg == "" || seg == "voice" || !uuidShape(seg) {
		return "", false
	}
	return seg, true
}

// errorsIsNotExist is os.ErrNotExist matching without pulling more imports
// into the call path.
func errorsIsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// webxPrincipal keeps the split files' principal reference on one alias
// (defined once; the façade passes the same type through).
type webxPrincipal = webx.Principal

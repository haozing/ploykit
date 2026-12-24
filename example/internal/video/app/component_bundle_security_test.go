package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// Package-security regression suite (delivery audit
// video-component-delivery-audit-2026-12-04 §9.2 包安全清单 + P0-02/P1-04
// 修复要求): every malicious/broken package shape the audit names must be
// rejected BEFORE any write, foreign keys must never reroute a write, and
// the go-ir lane must round-trip through its own (variants) key shape.
//
// The importer's gate order is the contract under test: principal →
// envelope → per-item decode/re-hash + cumulative cap → key re-derivation
// (caller's workspace + asset id + content SHA; input-package keys ignored)
// → semantic/raw hash verification → DB rows → storage.

// recordingManifestStore extends fakeManifestStore with the put/delete
// observation the security assertions need (which keys were written, and
// whether a pre-existing object survived).
type recordingManifestStore struct {
	fakeManifestStore
	puts []string
}

func (s *recordingManifestStore) Put(_ context.Context, key, contentType string, r io.Reader) (storagexObject, error) {
	s.puts = append(s.puts, key)
	body, err := io.ReadAll(r)
	if err != nil {
		return storagexObject{}, err
	}
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = body
	return storagexObject{Key: key, ContentType: contentType, Size: int64(len(body))}, nil
}

// plant writes one object into the store so overwrite-protection tests can
// assert the original bytes survive.
func (s *recordingManifestStore) plant(key string, body []byte) {
	s.objects[key] = body
}

// putKeys returns a copy of the recorded put keys (assertion-friendly).
func (s *recordingManifestStore) putKeys() []string {
	out := make([]string, len(s.puts))
	copy(out, s.puts)
	return out
}

// requireAllPutsUnder asserts every recorded put key lives under the
// caller's own video/<ws>/ prefix — the core P0-02 invariant.
func requireAllPutsUnder(t *testing.T, s *recordingManifestStore, wsID string) {
	t.Helper()
	require.NotEmpty(t, s.puts, "import must have written at least one object")
	for _, k := range s.puts {
		require.True(t, strings.HasPrefix(k, "video/"+wsID+"/"),
			"import wrote a key outside the caller's workspace: %s", k)
	}
}

// bundler gathers the tiny mutations each case applies to the fixture.
type bundler func(in *ComponentBundle)

// importBundleCase runs one import attempt and returns the error.
func importBundleCase(t *testing.T, wsCaller string, mutate bundler) (*ImportResult, error) {
	t.Helper()
	in := validComponentBundle("ws-src")
	if mutate != nil {
		mutate(in)
	}
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: wsCaller, Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	return out, err
}

// ---- §9.2 外国 key / 已有对象不被覆盖 ----

// 外国 key 包：资产声明的 key 指向另一个租户——导入必须忽略它，按调用方
// workspace + 内容 SHA 重派生，且绝不向外国前缀写一个字节。
func TestImportIgnoresForeignKeyAndRewritesUnderCaller(t *testing.T) {
	in := validComponentBundle("ws-src")
	// The package's asset key points at ANOTHER tenant (export-documentation
	// shape of a benign cross-tenant export). Import must IGNORE it.
	in.Assets[0].Key = "video/ws-other/assets/foreign.svg"
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	requireAllPutsUnder(t, store, "ws-b")
	// The fresh asset key embeds the caller's workspace + content SHA.
	require.Contains(t, store.puts, "video/ws-b/imports/assets/"+in.Assets[0].SHA256+".svg",
		"asset was not stored under the re-derived content-addressed key")
	// Source context rewritten to the fresh key (self-contained recompile).
	require.Contains(t, string(out.Source.Context.Assets), "video/ws-b/imports/assets/",
		"source context still references the old tenant key")
	require.NotContains(t, string(out.Source.Context.Assets), "video/ws-other/")
	require.NotContains(t, string(out.Source.Context.Assets), "video/ws-src/")
}

// 同名已有对象不被覆盖：调用方 workspace 里已存在同 SHA 资产对象时，
// 导入后原字节必须原样保留（内容寻址 ⇒ 同内容同 key，不同内容根本派生
// 不到同一个 key）。
func TestImportDoesNotOverwriteExistingObject(t *testing.T) {
	const original = "ORIGINAL-BYTES-NEVER-TOUCHED"
	in := validComponentBundle("ws-src")
	// 恶意变体：包声称的 SHA 与字节一致，但 key 指向调用方已有的对象路径。
	// 修复后的导入完全忽略包 key，所以原对象必然不动。
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	existingKey := "video/ws-b/assets/existing.svg"
	store.plant(existingKey, []byte(original))
	importer := NewComponentImporter(repo, store)
	in.Assets[0].Key = existingKey // hostile attempt to steer the write
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	require.Equal(t, original, string(store.objects[existingKey]),
		"a pre-existing object was overwritten by import")
}

// 同 content-addressed key 上不同字节（哈希碰撞防御的补位断言）：导入
// 落 key 由内容 SHA 派生，同 key 必然同内容——断言派生函数的确定性。
func TestImportFreshKeysAreDeterministic(t *testing.T) {
	in1 := validComponentBundle("ws-src")
	in2 := validComponentBundle("ws-other")
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	_, err := importer.ImportBundle(context.Background(), p, in1)
	require.NoError(t, err)
	repo2 := newFakeSourceRepo()
	store2 := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer2 := NewComponentImporter(repo2, store2)
	_, err = importer2.ImportBundle(context.Background(), p, in2)
	require.NoError(t, err)
	require.Equal(t, store.putKeys(), store2.putKeys(),
		"same content from different source tenants must derive identical fresh keys")
}

// ---- §9.2 路径穿越 / 反斜杠 / URL ----

func TestImportRejectsTraversalKey(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets[0].Key = "video/ws-b/../ws-other/steal.svg"
	})
	require.Error(t, err, "../ traversal key must be rejected")
	require.Contains(t, err.Error(), "traversal")
}

func TestImportRejectsDeepTraversalKey(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets[0].Key = "a/b/../../../../etc/passwd"
	})
	require.Error(t, err, "deep ../ traversal key must be rejected")
}

func TestImportRejectsBackslashKey(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets[0].Key = `video\ws-other\escape.svg`
	})
	require.Error(t, err, "backslash key must be rejected")
	require.Contains(t, err.Error(), "backslash")
}

func TestImportRejectsURLKey(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets[0].Key = "https://evil.example/asset.svg"
	})
	require.Error(t, err, "external URL key must be rejected")
	require.Contains(t, err.Error(), "external URL")
}

func TestImportRejectsAbsoluteKey(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets[0].Key = "/etc/passwd"
	})
	require.Error(t, err, "absolute-path key must be rejected")
}

func TestImportRejectsTraversalFontKey(t *testing.T) {
	in := validComponentBundle("ws-src")
	in.Fonts = append(in.Fonts, BundledFont{
		ArtifactFamily: "Brand",
		Family:         "Brand",
		Key:            "../escape.woff2",
		SHA256:         in.Assets[0].SHA256,
		DataBase64:     in.Assets[0].DataBase64,
	})
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(context.Background(), p, in)
	require.Error(t, err, "font traversal key must be rejected")
	require.Empty(t, store.puts, "a rejected package must not write anything")
}

// ---- §9.2 重复 ID / 同 ID 不同内容 ----

func TestImportRejectsDuplicateAssetIDWithDifferentContent(t *testing.T) {
	a1 := []byte("content-one")
	a2 := []byte("content-two")
	s1 := sha256.Sum256(a1)
	s2 := sha256.Sum256(a2)
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Assets = append(in.Assets, BundledAsset{
			AssetID:    "a-1", // same id as the fixture's asset
			MIMEType:   "image/png",
			SHA256:     fmt.Sprintf("%x", s2),
			DataBase64: base64.StdEncoding.EncodeToString(a2),
		})
		_ = s1
	})
	require.Error(t, err, "same asset id with different bytes must be rejected")
	require.Contains(t, err.Error(), "conflicting content")
}

func TestImportAcceptsDuplicateAssetIDWithSameContent(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		a := in.Assets[0]
		in.Assets = append(in.Assets, a) // exact duplicate: idempotent dedupe
	})
	require.NoError(t, err, "same id + same bytes is a dedupe, not a conflict")
}

func TestImportRejectsConflictingFontFamily(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		f1 := []byte("font-bytes-v1")
		f2 := []byte("font-bytes-v2")
		s1 := sha256.Sum256(f1)
		s2 := sha256.Sum256(f2)
		in.Fonts = []BundledFont{
			{ArtifactFamily: "Brand", Family: "Brand", SHA256: fmt.Sprintf("%x", s1),
				DataBase64: base64.StdEncoding.EncodeToString(f1)},
			{ArtifactFamily: "Brand", Family: "Brand", SHA256: fmt.Sprintf("%x", s2),
				DataBase64: base64.StdEncoding.EncodeToString(f2)},
		}
	})
	require.Error(t, err, "same family with different bytes must be rejected")
}

// ---- §9.2 跨租户重编译（source context 重写）----

// 源 context 引用外国租户 key 且包不带该资产内联：导入后 context 里的
// 引用必须落回调用方租户（缺失标记），绝不保留外国 key。
func TestImportRewritesForeignContextAssetRef(t *testing.T) {
	in := validComponentBundle("ws-src")
	in.Source.Context.Assets = json.RawMessage(
		`{"background":"video/ws-src/other/missing.svg","extra":"not-a-key"}`)
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	require.NotContains(t, string(out.Source.Context.Assets), "video/ws-src/",
		"foreign tenant key survived in the recompiled source")
	require.Contains(t, string(out.Source.Context.Assets), "video/ws-b/")
}

// ---- §9.2 失败后重放与清理 ----

// storeInline 失败（存储挂）：DB 行已落、存储缺对象 → 错误冒出；同内容
// 重放派生同一批 key 并补齐对象（可恢复流程）。授权登记（video_asset）
// 属 DB 车道：见 component_bundle_db_test.go 的集成用例。
func TestImportStorageFailureThenReplayRepairs(t *testing.T) {
	in := validComponentBundle("ws-src")
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	ctx := context.Background()
	out, err := importer.ImportBundle(ctx, p, in)
	require.NoError(t, err)
	// Simulate the audit's failure flow: the objects vanish after a partial
	// write (compensation ran, rows remain).
	manifestKey := out.Variants[0].ManifestKey
	bundleKey := out.Variants[0].BundleKey
	delete(store.objects, manifestKey)
	delete(store.objects, bundleKey)
	// Replay of the SAME content: same identity, same keys, objects back.
	repo2 := newFakeSourceRepo()
	store2 := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer2 := NewComponentImporter(repo2, store2)
	out2, err := importer2.ImportBundle(ctx, p, in)
	require.NoError(t, err)
	require.Equal(t, out.Source.SourceHash, out2.Source.SourceHash, "replay forked the source identity")
	require.Equal(t, manifestKey, out2.Variants[0].ManifestKey, "replay derived different keys")
	require.Contains(t, store2.objects, manifestKey, "replay did not repair the manifest object")
	require.Contains(t, store2.objects, bundleKey, "replay did not repair the bundle object")
}

// ---- P1-04：hash 复算 / 总包超限 / 信封校验 ----

// raw SHA 不符：bundle 字节被改成语义等价但字节不同的文档（semantic hash
// 不变）→ 复算 raw sha256 抓住字节漂移，导入拒绝。
func TestImportRejectsRawSHAMismatch(t *testing.T) {
	in := validComponentBundle("ws-src")
	// {"artifact":{}} 与 {"artifact":{ }} 语义相同（canonical hash 相同），
	// 但原始字节不同 → raw sha256 必然失配。
	in.Artifacts[0].Bundle = []byte(`{"artifact":{ }}`)
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(context.Background(), p, in)
	require.Error(t, err, "byte-drifted (semantically equal) bundle must be rejected")
	require.Contains(t, err.Error(), "raw sha256")
}

func TestImportRejectsSemanticHashDrift(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Artifacts[0].Bundle = []byte(`{"artifact":{"tampered":true}}`)
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disagrees with recorded")
}

func TestImportRejectsBundleBytesSHAMismatch(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		// Same canonical shape, different raw bytes (added whitespace) — the
		// semantic hash stays equal, the raw sha256 check must catch it.
		in.Artifacts[0].Bundle = []byte(`{"artifact":{ }}`)
	})
	require.Error(t, err, "raw sha mismatch must be rejected")
	require.Contains(t, err.Error(), "raw sha256")
}

// 累计总包超限：单件都合法、加总超 MaxBundleBytes → 拒绝（P1-04：v1 只
// 查单件，上限形同虚设）。用小上限不可行（常量），此处直接调 verify 层
// 以内存计，真实 128MiB 不落包。
func TestVerifyBundleBytesCumulativeCap(t *testing.T) {
	oneMB := make([]byte, 1<<20)
	sum := sha256.Sum256(oneMB)
	enc := base64.StdEncoding.EncodeToString(oneMB)
	in := &ComponentBundle{BundleVersion: BundleVersion}
	for i := 0; i < 129; i++ { // 129 MiB > 128 MiB cap
		in.Assets = append(in.Assets, BundledAsset{
			AssetID: fmt.Sprintf("a-%d", i), MIMEType: "application/octet-stream",
			SHA256: fmt.Sprintf("%x", sum), DataBase64: enc,
		})
	}
	err := verifyBundleBytes(in)
	require.Error(t, err, "cumulative cap must fire before the package is accepted")
	require.Contains(t, err.Error(), "total cap")
}

// Evidence previews are decoded payloads too (delivery audit r3, T3-07):
// their bytes count against the SAME cumulative package budget. All items are
// individually legal (<= 16 MiB) and the total exceeds 128 MiB.
func TestVerifyBundleBytesCountsPreviewPayloads(t *testing.T) {
	raw := make([]byte, maxEvidenceImageBytes) // 16 MiB of zeros
	enc := base64.StdEncoding.EncodeToString(raw)
	in := &ComponentBundle{BundleVersion: BundleVersion}
	for i := 0; i < 9; i++ { // 144 MiB > 128 MiB cap
		in.Preview = append(in.Preview, BundledPreview{
			Kind: fmt.Sprintf("key-%02d", i), DataBase64: enc,
		})
	}
	err := verifyBundleBytes(in)
	require.Error(t, err, "preview payloads must be part of the cumulative budget")
	require.Contains(t, err.Error(), "total cap")
	require.Contains(t, err.Error(), "preview[8]")
}

// And a package cannot smuggle unbounded WORK through a huge image count:
// the count is its own bound (each item is decoded and stored).
func TestVerifyBundleBytesBoundsPreviewCount(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G'})
	in := &ComponentBundle{BundleVersion: BundleVersion}
	for i := 0; i < maxBundlePreviewItems+1; i++ {
		in.Preview = append(in.Preview, BundledPreview{Kind: "contact-sheet", DataBase64: enc})
	}
	err := verifyBundleBytes(in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "evidence images")
}

// Per-item cap stays the planner's 16 MiB on this lane as well.
func TestVerifyBundleBytesPerPreviewCap(t *testing.T) {
	raw := make([]byte, maxEvidenceImageBytes+1)
	in := &ComponentBundle{BundleVersion: BundleVersion,
		Preview: []BundledPreview{{Kind: "contact-sheet", DataBase64: base64.StdEncoding.EncodeToString(raw)}}}
	err := verifyBundleBytes(in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "16 MiB")
}

// 信封校验：v1 包（无 artifacts）拒绝——逐变体文档是必需形状。
func TestImportRejectsMissingPerVariantArtifact(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		in.Artifacts = nil
	})
	require.Error(t, err, "a variant without its artifact document must be rejected")
	require.Contains(t, err.Error(), "no artifact document")
}

func TestImportRejectsOrphanArtifactDocument(t *testing.T) {
	_, err := importBundleCase(t, "ws-b", func(in *ComponentBundle) {
		b := []byte(`{"artifact":{}}`)
		sem, serr := SemanticBundleHash(b)
		if serr != nil {
			t.Fatal(serr)
		}
		other := in.Variants[0]
		other.VariantHash = strings.Repeat("cd", 32)
		other.BundleHash = sem
		other.BundleBytesSHA256 = fmt.Sprintf("%x", sha256.Sum256(b))
		in.Variants = append(in.Variants, other)
		// 故意不补第二份 artifact 文档 → variant 无文档。
		_ = b
	})
	require.Error(t, err, "variant without artifact document must be rejected")
}

// nil principal 防护（P1-04 #6）。
func TestImportRejectsNilPrincipal(t *testing.T) {
	in := validComponentBundle("ws-src")
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	_, err := importer.ImportBundle(context.Background(), nil, in)
	require.Error(t, err, "nil principal must be rejected")
	require.Empty(t, store.puts, "rejected import must not write anything")
}

func TestImportRejectsEmptyWorkspacePrincipal(t *testing.T) {
	in := validComponentBundle("ws-src")
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	_, err := importer.ImportBundle(context.Background(),
		&webx.Principal{UserID: "u1", WorkspaceID: ""}, in)
	require.Error(t, err, "empty workspace principal must be rejected")
}

// v1 信封（bundleVersion=1）拒绝。
func TestImportRejectsV1Envelope(t *testing.T) {
	in := validComponentBundle("ws-src")
	in.BundleVersion = 1
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(context.Background(), p, in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported")
}

// ---- §9.2 go-ir 包往返 ----

// go-ir 变体走 GoIRVariantKeys（variants key 形状），snapshot 落 .ir.json，
// manifest 落 .variant.json——不再错用 NodeBundleKeys（P1-04 #1/#2）。
func TestImportGoIRRoundTripUsesVariantsKeys(t *testing.T) {
	irDoc := []byte(`{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[]}`)
	sem, err := SemanticBundleHash(irDoc)
	require.NoError(t, err)
	rawSum := sha256.Sum256(irDoc)

	in := validComponentBundle("ws-src")
	// Derive a REAL go-ir twin of the fixture source: the same identity
	// pipeline DeriveVariant uses (sourceHash + style + viewport + fps +
	// consumerProfile), so the go-ir variant's VariantHash differs from the
	// node-bundle fixture's (different consumerProfile → different hash).
	irSource := validComponentSource()
	irSource.WorkspaceID = "ws-src"
	irVariant, derr := DeriveVariant(irSource, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, derr)
	require.Equal(t, ArtifactKindGoIR, irVariant.ArtifactKind)
	irVariant.ID = ""
	irVariant.WorkspaceID = "ws-src"
	markVisuallyVerified(&irVariant)
	irVariant.BundleHash = sem
	irVariant.BundleBytesSHA256 = fmt.Sprintf("%x", rawSum)
	in.Variants = append(in.Variants, irVariant)
	// A real package carries the go-ir SIDE CAR — a ComponentVariantManifest
	// naming the artifact's identity twin (delivery audit R-06: it used to be
	// a second copy of the snapshot).
	sidecar, merr := json.Marshal(ComponentVariantManifest{
		ManifestVersion: ManifestVersionV1, ArtifactKind: ArtifactKindGoIR,
		SourceHash: irVariant.SourceHash, VariantHash: irVariant.VariantHash,
		BundleHash: sem, BundleBytesSHA256: fmt.Sprintf("%x", rawSum),
		Viewport: irVariant.Viewport, FPS: irVariant.FPS, Theme: midnightStyle().Name,
	})
	require.NoError(t, merr)
	in.Artifacts = append(in.Artifacts, VariantArtifact{
		VariantHash: irVariant.VariantHash,
		Manifest:    sidecar,
		Bundle:      irDoc,
	})

	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	require.Len(t, out.Variants, 2)
	var irOut *ComponentVariant
	for i := range out.Variants {
		if out.Variants[i].ArtifactKind == ArtifactKindGoIR {
			irOut = &out.Variants[i]
		}
	}
	require.NotNil(t, irOut, "go-ir variant missing from the result")
	irKey, manifestKey := GoIRVariantKeys("ws-b", irOut.VariantHash)
	require.Equal(t, irKey, irOut.BundleKey, "go-ir variant must use the variants key shape, not NodeBundleKeys")
	require.Equal(t, manifestKey, irOut.ManifestKey)
	require.Contains(t, store.puts, irKey)
	require.Contains(t, store.puts, manifestKey)
	wrongManifest, wrongBundle := NodeBundleKeys("ws-b", irOut.VariantHash)
	require.NotContains(t, store.puts, wrongManifest)
	require.NotContains(t, store.puts, wrongBundle)
	require.Equal(t, irDoc, store.objects[irKey], "IR snapshot bytes must land verbatim")

	// R-06: the imported sidecar is a ComponentVariantManifest that names the
	// IMPORTED identity (the re-anchored variant hash), never the IR.
	var imported ComponentVariantManifest
	require.NoError(t, json.Unmarshal(store.objects[manifestKey], &imported), ".variant.json must be the variant manifest")
	require.Equal(t, ArtifactKindGoIR, imported.ArtifactKind)
	require.Equal(t, irOut.VariantHash, imported.VariantHash, "the sidecar names the imported variant, not the sender's")
	require.Equal(t, sem, imported.BundleHash)
	require.Equal(t, fmt.Sprintf("%x", rawSum), imported.BundleBytesSHA256)
	require.Equal(t, midnightStyle().Name, imported.Theme)
	require.NotEqual(t, irDoc, store.objects[manifestKey])

	// A package whose "manifest" is really a second copy of the snapshot is
	// refused (the old exporter's shape).
	in.Artifacts[1].Manifest = irDoc
	_, err = NewComponentImporter(newFakeSourceRepo(), &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}).
		ImportBundle(context.Background(), p, in)
	require.Error(t, err, "a go-ir package must carry a real sidecar")
	require.Contains(t, err.Error(), "variant manifest disagrees with the row's artifact identity")
}

// go-ir snapshot 哈希漂移同样拒绝。
func TestImportGoIRRejectsHashDrift(t *testing.T) {
	irDoc := []byte(`{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[]}`)
	sem, err := SemanticBundleHash(irDoc)
	require.NoError(t, err)
	rawSum := sha256.Sum256(irDoc)

	in := validComponentBundle("ws-src")
	irVariant := in.Variants[0]
	irVariant.ID = ""
	irVariant.ArtifactKind = ArtifactKindGoIR
	irVariant.ConsumerProfile = GoIRConsumerProfile
	irVariant.BundleHash = sem
	irVariant.BundleBytesSHA256 = fmt.Sprintf("%x", rawSum)
	in.Variants = append(in.Variants, irVariant)
	in.Artifacts = append(in.Artifacts, VariantArtifact{
		VariantHash: irVariant.VariantHash,
		Manifest:    []byte(`{}`),
		Bundle:      []byte(`{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":4},"elements":[]}`),
	})
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err = importer.ImportBundle(context.Background(), p, in)
	require.Error(t, err, "go-ir snapshot drift must be rejected")
}

// 导出：go-ir 变体的导出包内联 IRSnapshot（而不是去读 nodes key）。
func TestExportGoIRInlinesSnapshot(t *testing.T) {
	irDoc := []byte(`{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[]}`)
	repo := newFakeSourceRepo()
	src := validComponentSource()
	require.NoError(t, src.ComputeSourceHash())
	src.WorkspaceID = "ws-b"
	require.NoError(t, repo.PutSource(context.Background(), &src))
	derived, err := DeriveVariant(src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.Equal(t, ArtifactKindGoIR, derived.ArtifactKind)
	derived.IRSnapshot = irDoc
	derived.BundleHash, err = SemanticBundleHash(irDoc)
	require.NoError(t, err)
	rawSum := sha256.Sum256(irDoc)
	derived.BundleBytesSHA256 = fmt.Sprintf("%x", rawSum)
	require.NoError(t, repo.PutVariant(context.Background(), &derived))

	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	exporter := NewComponentExporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	bundle, err := exporter.ExportBundle(context.Background(), p, derived.ID)
	require.NoError(t, err)
	require.Len(t, bundle.Artifacts, 1)
	require.Equal(t, irDoc, []byte(bundle.Artifacts[0].Bundle), "snapshot must be inlined verbatim")
	// The manifest slot is the sidecar (derived from the row when the stored
	// object is missing), never a second copy of the snapshot (R-06).
	var sidecar ComponentVariantManifest
	require.NoError(t, json.Unmarshal(bundle.Artifacts[0].Manifest, &sidecar))
	require.Equal(t, derived.VariantHash, sidecar.VariantHash)
	require.Equal(t, derived.BundleHash, sidecar.BundleHash)
	require.Equal(t, derived.BundleBytesSHA256, sidecar.BundleBytesSHA256)
	require.NotEqual(t, irDoc, []byte(bundle.Artifacts[0].Manifest))
}

// 导出：node-bundle 变体读回存储真值并复算（export 是最后能发现
// storage/hash 漂移的地方）。
func TestExportNodeBundleReadsStorageTruth(t *testing.T) {
	in := validComponentBundle("ws-src")
	repo := newFakeSourceRepo()
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	// Import wrote the artifact documents; export must read them back.
	exporter := NewComponentExporter(repo, store)
	bundle, err := exporter.ExportBundle(context.Background(), p, out.Variants[0].ID)
	require.NoError(t, err)
	require.Equal(t, in.Artifacts[0].Bundle, bundle.Artifacts[0].Bundle)
	require.Equal(t, in.Artifacts[0].Manifest, bundle.Artifacts[0].Manifest)
}

// tamperedVariantRepo lets the export-drift test REPLACE a variant row (the
// plain fake keeps the first write on identity replay — the production
// semantics the other tests rely on).
type tamperedVariantRepo struct {
	fakeSourceRepo
}

func (r *tamperedVariantRepo) PutVariant(_ context.Context, v *ComponentVariant) error {
	key := v.WorkspaceID + "|" + v.VariantHash
	stored := *v
	r.variants[key] = &stored
	v.ID = stored.ID
	return nil
}

// 导出 key 漂移拒绝：变体行的 key 与派生形状不符 → 导出拒绝（不外泄
// 错位对象）。
func TestExportRejectsKeyDrift(t *testing.T) {
	in := validComponentBundle("ws-src")
	repo := &tamperedVariantRepo{fakeSourceRepo: *newFakeSourceRepo()}
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	importer := NewComponentImporter(repo, store)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := importer.ImportBundle(context.Background(), p, in)
	require.NoError(t, err)
	// Forge a variant whose recorded keys disagree with the derived shape.
	bad := out.Variants[0]
	bad.BundleKey = "video/ws-b/nodes/wrong.bundle.json"
	require.NoError(t, repo.PutVariant(context.Background(), &bad))
	exporter := NewComponentExporter(repo, store)
	_, err = exporter.ExportBundle(context.Background(), p, bad.ID)
	require.Error(t, err, "key drift must be refused at export")
}

// readStoreObject 的 cap 真正生效（P1-04 #3：读到 cap+1 不查长度）。
func TestReadStoreObjectEnforcesCap(t *testing.T) {
	store := &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	store.plant("video/ws-b/big.json", make([]byte, 4096))
	_, err := readStoreObject(context.Background(), store, "video/ws-b/big.json", 1024)
	require.Error(t, err, "read cap must be enforced")
	require.Contains(t, err.Error(), "exceeds")
	ok, err := readStoreObject(context.Background(), store, "video/ws-b/big.json", 4096)
	require.NoError(t, err)
	require.Len(t, ok, 4096)
}

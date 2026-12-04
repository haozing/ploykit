package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// ---- catalog ----

// fakeListingRepo 覆盖 ListVariants（目录 join 面）。
type fakeListingRepo struct {
	fakeSourceRepo
	rows []CatalogVariantRow
}

func (r *fakeListingRepo) ListVariants(_ context.Context, wsID string) ([]CatalogVariantRow, error) {
	var out []CatalogVariantRow
	for i := range r.rows {
		if r.rows[i].Variant.WorkspaceID == wsID {
			out = append(out, r.rows[i])
		}
	}
	return out, nil
}

// catalogRow 造一行已发布变体的目录行。
func catalogRow(wsID, ref string, kind ComponentKind, status string, degraded ...string) CatalogVariantRow {
	v := variant("v-" + ref + "-" + status)
	v.Status = status
	v.WorkspaceID = wsID
	v.VariantHash = "hash-" + ref + "-" + status
	v.Style = midnightStyle()
	v.Viewport = Viewport{Width: 960, Height: 540}
	v.FPS = 30
	v.ArtifactKind = ArtifactKindNodeBundle
	v.Degraded = degraded
	return CatalogVariantRow{Variant: v, DefinitionRef: ref, Kind: kind}
}

// plan Task 12 Step 1 原文测试：未验证（draft）变体不得 available=true，
// 原因必须非空。
func TestCatalogDoesNotPublishUnverifiedVariant(t *testing.T) {
	repo := &fakeListingRepo{rows: []CatalogVariantRow{
		catalogRow("ws", "question-hook@2", ComponentNode, VariantStatusDraft),
	}}
	catalog := NewComponentCataloger(repo, nil)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	entry := entries[0]
	require.False(t, entry.Available, "unverified variant must not be available")
	require.NotEmpty(t, entry.Reason, "missing capability reason")
	require.False(t, entry.Variants[0].Available)
}

// 已发布变体可用；非目标 capability 的变体永不可用（带原因）。
func TestCatalogAvailabilityTruth(t *testing.T) {
	repo := &fakeListingRepo{rows: []CatalogVariantRow{
		catalogRow("ws", "hero@1", ComponentNode, VariantStatusPublished),
		catalogRow("ws", "player@1", ComponentNode, VariantStatusPublished, "video-frame-sampling"),
	}}
	catalog := NewComponentCataloger(repo, nil)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	require.True(t, byRef["hero@1"].Available)
	require.False(t, byRef["player@1"].Available)
	require.Contains(t, byRef["player@1"].Reason, "non-goal capability video-frame-sampling")
}

// 跨工作区行不可见（租户隔离在列表面同样成立）。
func TestCatalogTenantIsolation(t *testing.T) {
	repo := &fakeListingRepo{rows: []CatalogVariantRow{
		catalogRow("ws-a", "hero@1", ComponentNode, VariantStatusPublished),
	}}
	catalog := NewComponentCataloger(repo, nil)
	entries, err := catalog.Catalog(context.Background(), "ws-b")
	require.NoError(t, err)
	require.Empty(t, entries, "foreign rows must not surface")
}

// ---- bundle ----

// validComponentBundle（§22.1）造一个最小合法包：node-bundle 变体 +
// manifest 文档 + 一个内联资产（字节/哈希一致）。
func validComponentBundle(sourceWS string) *ComponentBundle {
	assetBytes := []byte("asset-bytes-0123456789")
	sum := sha256.Sum256(assetBytes)
	src := validComponentSource()
	src.WorkspaceID = sourceWS
	v := variant("var-bundle")
	v.Status = VariantStatusPublished
	v.WorkspaceID = sourceWS
	v.ArtifactKind = ArtifactKindNodeBundle
	v.BundleHash = "ab12cd34ab12cd34ab12cd34ab12cd34ab12cd34ab12cd34ab12cd34ab12cd34"
	v.BundleBytesSHA256 = remediationNodeHash
	v.Viewport = Viewport{Width: 960, Height: 540}
	v.FPS = 30
	return &ComponentBundle{
		BundleVersion: BundleVersion,
		Source:        src,
		Variants:      []ComponentVariant{v},
		Manifest:      []byte(`{"manifestVersion":"1"}`),
		Bundle:        []byte(`{"artifact":{}}`),
		Assets: []BundledAsset{{
			AssetID: "a-1", Key: "video/" + sourceWS + "/assets/a-1.svg",
			MIMEType: "image/svg+xml", SHA256: fmt.Sprintf("%x", sum),
			DataBase64: base64.StdEncoding.EncodeToString(assetBytes),
		}},
	}
}

// plan Task 12 Step 1 原文测试：导入重绑工作区、语义 bundleHash 不变、
// tenant key 重派生。
func TestComponentBundleRoundTripRebindsWorkspaceWithoutChangingArtifact(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	importer := NewComponentImporter(repo, store)
	in := validComponentBundle("ws-src")
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}

	out, err := importer.ImportBundle(ctx, p, in)
	require.NoError(t, err)
	require.Equal(t, "ws-b", out.Source.WorkspaceID, "workspace not rebound")
	require.Equal(t, in.Variants[0].BundleHash, out.Variants[0].BundleHash, "artifact identity changed")
	require.NotEqual(t, in.Variants[0].ManifestKey, out.Variants[0].ManifestKey, "tenant key was not re-derived")
	// 内联资产按原 key 落存储（包内 key 已携带源租户路径——重算见下）。
	require.Len(t, out.Variants, 1)
	require.Equal(t, VariantStatusDraft, out.Variants[0].Status, "imported variants re-enter review")
}

// 哈希漂移拒绝：sender 声称的 sha256 与字节不符时导入 fail-closed。
func TestImportRejectsHashDrift(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	importer := NewComponentImporter(repo, store)
	in := validComponentBundle("ws-src")
	in.Assets[0].SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(ctx, p, in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "disagrees with recorded")
}

// 版本不符拒绝。
func TestImportRejectsUnknownBundleVersion(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	importer := NewComponentImporter(repo, store)
	in := validComponentBundle("ws-src")
	in.BundleVersion = 99
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(ctx, p, in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported")
}

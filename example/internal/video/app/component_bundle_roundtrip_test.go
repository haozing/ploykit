package videoapp

// Real export → import round trips (delivery audit R-06/R-17). The existing
// bundle tests drove HAND-BUILT packages; these start from what the compile
// lane actually persists in one tenant — artifacts, tenant bindings, review
// evidence — export it with the real exporter, import it into another
// tenant with the real importer, and prove the imported variant is whole:
// recompilable, re-reviewable and embeddable in the new tenant.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

const roundTripFont = "video/ws-components/nodes/rt/fonts/Brand.woff2"

func roundTripAssetKey() string { return "video/ws-components/nodes/rt/assets/bg.png" }

// TestRoundTripNodeBundleWithBindingsAndEvidence: a bound, reviewed
// node-bundle variant exported from one tenant imports whole into another —
// asset and font bytes, artifact pair and evidence images all land under the
// importing tenant's keys; the imported draft replays its own identity on
// recompile, refreshes its evidence locally, publishes and embeds.
func TestRoundTripNodeBundleWithBindingsAndEvidence(t *testing.T) {
	ctx := context.Background()
	assetBytes := fixtureEvidencePNG(90)
	fontBytes := []byte("wOF2roundtripfontbytes")
	assetBinding := NodeAssetBinding{AssetID: "bg", Key: roundTripAssetKey(), SHA256: nodeSHA256Hex(assetBytes)}
	fontBinding := NodeFontBinding{ArtifactFamily: "Brand Font", Key: roundTripFont,
		Family: "Brand_Font", SHA256: nodeSHA256Hex(fontBytes)}

	// ---- tenant A: compile (bound), review, publish -----------------------
	f := newPortraitFixture(t, compiledNodeOptions{
		assets: []NodeAssetBinding{assetBinding},
		fonts:  []NodeFontBinding{fontBinding},
	})
	f.store.putObject(assetBinding.Key, assetBytes)
	f.store.putObject(fontBinding.Key, fontBytes)
	draftA, err := f.create(t)
	require.NoError(t, err)
	publishedA, err := visualPass(t, f.svc, f.p, draftA, "")
	require.NoError(t, err)
	require.Len(t, publishedA.Assets, 1)
	require.Len(t, publishedA.Fonts, 1)

	// ---- export: the package carries bytes, not references ----------------
	exporter := NewComponentExporter(f.repo, f.store)
	bundle, err := exporter.ExportBundle(ctx, f.p, publishedA.ID)
	require.NoError(t, err)
	require.Len(t, bundle.Assets, 1, "the bound asset travels inline")
	require.Equal(t, "bg", bundle.Assets[0].AssetID)
	require.Equal(t, "image/png", bundle.Assets[0].MIMEType)
	require.Equal(t, assetBinding.SHA256, bundle.Assets[0].SHA256)
	rawAsset, err := base64.StdEncoding.DecodeString(bundle.Assets[0].DataBase64)
	require.NoError(t, err)
	require.Equal(t, assetBytes, rawAsset)
	require.Len(t, bundle.Fonts, 1, "the bound font travels inline")
	require.Equal(t, "Brand Font", bundle.Fonts[0].ArtifactFamily)
	rawFont, err := base64.StdEncoding.DecodeString(bundle.Fonts[0].DataBase64)
	require.NoError(t, err)
	require.Equal(t, fontBytes, rawFont)
	require.NotEmpty(t, bundle.Preview, "the review evidence travels inline")
	require.Len(t, bundle.Preview, 3)
	for _, pv := range bundle.Preview {
		require.Equal(t, publishedA.VariantHash, pv.VariantHash)
		raw, err := base64.StdEncoding.DecodeString(pv.DataBase64)
		require.NoError(t, err)
		require.Equal(t, nodeSHA256Hex(raw), pv.SHA256)
		require.Equal(t, mustReportOf(t, publishedA).Images[pv.Kind], pv.Key)
	}
	require.Len(t, bundle.Artifacts, 1)
	require.NotEmpty(t, bundle.Artifacts[0].Manifest)
	require.NotEmpty(t, bundle.Artifacts[0].Bundle)

	// ---- tenant B: import --------------------------------------------------
	pB := &webx.Principal{UserID: "u2", WorkspaceID: "ws-b", Source: webx.SourceSession}
	importer := NewComponentImporter(f.repo, f.store)
	out, err := importer.ImportBundle(ctx, pB, bundle)
	require.NoError(t, err)
	require.Len(t, out.Variants, 1)
	imported := out.Variants[0]
	require.Equal(t, VariantStatusDraft, imported.Status, "imported variants re-enter review")
	require.Equal(t, "ws-b", imported.WorkspaceID)
	require.NotEqual(t, publishedA.ID, imported.ID)
	require.NotEqual(t, publishedA.VariantHash, imported.VariantHash, "the identity re-anchors on the rebound source context")

	// Bindings re-keyed into tenant B, recording the hash of the VERIFIED
	// bytes (R-17) — never the sender's key.
	require.Len(t, imported.Assets, 1)
	require.True(t, len(imported.Assets[0].Key) > 0 && imported.Assets[0].Key[:11] == "video/ws-b/", "asset key re-keyed: %s", imported.Assets[0].Key)
	require.Equal(t, assetBinding.SHA256, imported.Assets[0].SHA256)
	require.Len(t, imported.Fonts, 1)
	require.Equal(t, "Brand_Font", imported.Fonts[0].Family)
	require.Equal(t, fontBinding.SHA256, imported.Fonts[0].SHA256)
	storedAsset := f.store.object(imported.Assets[0].Key)
	require.Equal(t, assetBytes, storedAsset, "the asset bytes landed under the fresh key")
	require.Equal(t, fontBytes, f.store.object(imported.Fonts[0].Key))

	// The report carries the imported evidence (re-keyed, digest recomputed)
	// and says it is imported: publishing is an explicit decision.
	var report ReviewReport
	require.NoError(t, json.Unmarshal(imported.Review, &report))
	require.Len(t, report.Images, 3)
	require.NotEmpty(t, report.EvidenceDigest)
	require.Equal(t, ReviewWarn, report.Status)
	found := false
	for _, c := range report.Checks {
		if c.Code == "EVIDENCE_IMPORTED" && c.Status == ReviewWarn {
			found = true
		}
	}
	require.True(t, found, "imported evidence is flagged: %+v", report.Checks)
	probe := imported
	require.NoError(t, VerifyEvidence(ctx, f.store, &probe), "the imported evidence is whole in tenant B")
	svcB := newComponentService(f.repo, f.compiler, f.store, &recordingAuditor{})
	require.NoError(t, svcB.verifyArtifacts(ctx, &imported), "the imported artifact pair and bindings verify in tenant B")

	// ---- recompile in tenant B replays the imported identity ---------------
	derivedB := variantFor(out.Source, f.style, f.vp, 30)
	require.Equal(t, imported.VariantHash, derivedB.VariantHash, "the imported source recompiles to the imported identity")
	replay := &fakeComponentCompiler{compiled: compiledNodeFor(derivedB, 90, compiledNodeOptions{
		assets: imported.Assets, fonts: imported.Fonts,
	})}
	svcB.compiler = replay
	replayed, err := svcB.CreateVariant(ctx, pB, out.Source, f.style, f.vp, 30)
	require.NoError(t, err)
	require.Equal(t, imported.ID, replayed.ID, "a recompile of the imported source replays its row — no fork")
	require.Equal(t, 1, callCount2(f.repo, "ws-b"), "one row in tenant B")

	// ---- the importing tenant looks for itself, publishes, embeds ---------
	reviewer := &fakeEvidenceReviewer{store: f.store}
	svcB.WithReviewer(reviewer)
	refreshed, err := svcB.RefreshEvidence(ctx, pB, imported.ID)
	require.NoError(t, err)
	local := mustReportOf(t, refreshed)
	require.Equal(t, ReviewPass, local.Status, "locally collected evidence carries no imported flag: %+v", local.Checks)
	require.NotEmpty(t, local.EvidenceDigest)
	publishedB, err := visualPass(t, svcB, pB, refreshed, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, publishedB.Status)

	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: publishedB.ID, DefinitionRef: "hero-title@3", X: 0, Y: 0, Z: 2, AtFrame: intp(0)}
	els, err := lowerComponentInstance(ctx, &ci, f.repo, "ws-b", f.store, 0, &spec)
	require.NoError(t, err)
	require.Len(t, els, 1)
	require.Equal(t, publishedB.ID, els[0].Node.VariantID)
	require.Equal(t, imported.Assets[0].Key, els[0].Node.Assets[0].Key, "the embedded node references tenant B's keys")
	require.Equal(t, imported.Fonts[0].Key, els[0].Node.Fonts[0].Key)
}

func callCount2(repo *fakeSourceRepo, ws string) int {
	repo.mu.Lock()
	defer repo.mu.Unlock()
	n := 0
	for _, v := range repo.variants {
		if v.WorkspaceID == ws {
			n++
		}
	}
	return n
}

// TestRoundTripGoIRNativeVariant: a reviewed native (go-ir) variant exports
// its snapshot plus the real sidecar, imports whole, and still projects in
// the new tenant.
func TestRoundTripGoIRNativeVariant(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	src := validComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	reviewer := &fakeEvidenceReviewer{store: store}
	svc := newComponentService(repo, &fakeComponentCompiler{compiled: compiledGoIRFor(derived, goIRFixtureSnapshot)}, store, &recordingAuditor{}).
		WithReviewer(reviewer)
	pA := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	draft, err := svc.CreateVariant(ctx, pA, src, style, vp, 30)
	require.NoError(t, err)
	published, err := visualPass(t, svc, pA, draft, "")
	require.NoError(t, err)

	bundle, err := NewComponentExporter(repo, store).ExportBundle(ctx, pA, published.ID)
	require.NoError(t, err)
	require.Equal(t, string(goIRFixtureSnapshot), string(bundle.Artifacts[0].Bundle))
	var sidecar ComponentVariantManifest
	require.NoError(t, json.Unmarshal(bundle.Artifacts[0].Manifest, &sidecar))
	require.Equal(t, published.VariantHash, sidecar.VariantHash)
	require.NotEmpty(t, sidecar.BundleBytesSHA256, "the native sidecar carries its raw sha (R-06 #4)")
	require.Len(t, bundle.Preview, 3)

	pB := &webx.Principal{UserID: "u2", WorkspaceID: "ws-b", Source: webx.SourceSession}
	out, err := NewComponentImporter(repo, store).ImportBundle(ctx, pB, bundle)
	require.NoError(t, err)
	imported := out.Variants[0]
	require.Equal(t, ArtifactKindGoIR, imported.ArtifactKind)
	irKey, manifestKey := GoIRVariantKeys("ws-b", imported.VariantHash)
	require.Equal(t, string(goIRFixtureSnapshot), string(store.object(irKey)), "the snapshot landed at the go-ir key shape")
	var importedSidecar ComponentVariantManifest
	require.NoError(t, json.Unmarshal(store.object(manifestKey), &importedSidecar))
	require.Equal(t, imported.VariantHash, importedSidecar.VariantHash, "the sidecar names the imported identity")
	require.Equal(t, published.BundleHash, importedSidecar.BundleHash)
	require.Equal(t, style.Name, importedSidecar.Theme)
	require.NoError(t, svcVerify(svc, ctx, &imported), "the imported pair verifies")

	// …and it projects: the standalone preview of the imported variant is a
	// real document in tenant B.
	ir, err := imported.PreviewIR(ctx, store)
	require.NoError(t, err)
	require.NotEmpty(t, ir.Elements)
	html, err := SnapshotHTML(ctx, store, ir)
	require.NoError(t, err)
	require.NotEmpty(t, html)
	require.NoError(t, VerifyEvidence(ctx, store, &imported), "imported evidence is whole")
}

func svcVerify(s *ComponentService, ctx context.Context, v *ComponentVariant) error {
	return s.verifyArtifacts(ctx, v)
}

// TestExportRefusesBindingDrift: export is the last place storage truth and
// recorded hashes can drift — a bound object that no longer hashes to its
// recorded sha256 fails the export instead of shipping a lie.
func TestExportRefusesBindingDrift(t *testing.T) {
	ctx := context.Background()
	assetBytes := fixtureEvidencePNG(90)
	assetBinding := NodeAssetBinding{AssetID: "bg", Key: roundTripAssetKey(), SHA256: nodeSHA256Hex(assetBytes)}
	f := newPortraitFixture(t, compiledNodeOptions{assets: []NodeAssetBinding{assetBinding}})
	f.store.putObject(assetBinding.Key, assetBytes)
	draft, err := f.create(t)
	require.NoError(t, err)
	published, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err)

	// The object is substituted after the review.
	f.store.putObject(assetBinding.Key, fixtureEvidencePNG(200))
	_, err = NewComponentExporter(f.repo, f.store).ExportBundle(ctx, f.p, published.ID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no longer hashes to the recorded sha256")
}

// TestImportRefusesMIMELieAndBindingHashLie (R-17): a declared MIME type
// that contradicts the bytes is refused (it used to be stored under the
// extension "mismatched"), and a binding recording another hash than the
// inline bytes is refused.
func TestImportRefusesMIMELieAndBindingHashLie(t *testing.T) {
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	newCase := func() (*ComponentBundle, *recordingManifestStore) {
		in := validComponentBundle("ws-src")
		return in, &recordingManifestStore{fakeManifestStore: fakeManifestStore{objects: map[string][]byte{}}}
	}

	// MIME lie: PNG declared, SVG bytes.
	in, store := newCase()
	in.Assets[0].MIMEType = "image/png"
	in.Variants[0].Assets = nil
	_, err := NewComponentImporter(newFakeSourceRepo(), store).ImportBundle(ctx, p, in)
	require.Error(t, err)
	require.Contains(t, err.Error(), "contradicts the bytes")
	for key := range store.objects {
		require.NotContains(t, key, "mismatched", "nothing is stored under a lie")
	}

	// Binding hash lie: the row binds the asset with a sha256 that is not
	// the inline bytes' hash.
	in2, store2 := newCase()
	sum := sha256Hex([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	in2.Variants[0].Assets = []NodeAssetBinding{{
		AssetID: "a-1",
		Key:     "video/ws-src/imports/assets/" + sum + ".svg",
		SHA256:  strings_Repeat("ab", 32),
	}}
	_, err = NewComponentImporter(newFakeSourceRepo(), store2).ImportBundle(ctx, p, in2)
	require.Error(t, err)
	require.Contains(t, err.Error(), "but the package's bytes hash")
}

func strings_Repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

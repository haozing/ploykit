package components

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// DB-lane package-security integration (delivery audit 2026-12-04 §9.2:
// 跨租户重编译 + 失败后的重放与清理): the ComponentImporter against the
// REAL PGStore (1012 schema, pgmigrate bootstrap — this package's env
// helper) and a real local storage backend. The app package's unit lane
// covers the malicious-package matrix; this lane proves the DB semantics
// the fake cannot: hash-verified identity upserts, tenant-scoped isolation,
// the cross-tenant recompile (source context rewritten to the caller's
// content-addressed keys), and the repair-on-replay recoverability flow.
//
// video_asset authorization note (P0-02 residual, boundary declared): the
// importer writes component ARTIFACT documents (nodes/variants keys — the
// same unregistered-by-design namespaces the node ingest lane uses; they
// are consumed by NodePackageLoader/IR loaders through the tenant-prefix-
// checked storage port, not through the /api/video/files registry ladder)
// plus inline assets under video/<ws>/imports/ (validateAssetRefs's
// registry-or-storage contract accepts workspace-prefix objects; a product
// that wants file-route serving of imported assets registers video_asset
// rows in its own project lane). The recoverability contract under test:
// rows + objects re-derive from the same content on replay, so a storage
// failure leaves a repairable state, never a broken reference.

// bundleImporterEnv is the real-store import harness over newComponentsEnv.
type bundleImporterEnv struct {
	importer *videoapp.ComponentImporter
	repo     *PGStore
	pool     *pgxpool.Pool
	store    storagex.Store
	wsA      string
	wsB      string
	userID   string
}

func newBundleImporterEnv(t *testing.T) *bundleImporterEnv {
	t.Helper()
	pool, wsMain, wsForeign := newComponentsEnv(t)
	root := t.TempDir()
	store, err := storagex.NewLocal(root)
	require.NoError(t, err)
	repo := NewPGStore(pool)
	return &bundleImporterEnv{
		importer: videoapp.NewComponentImporter(repo, store),
		repo:     repo,
		pool:     pool,
		store:    store,
		wsA:      wsMain,
		wsB:      wsForeign,
		userID:   "bundle-it-user",
	}
}

func (e *bundleImporterEnv) principal(ws string) *webx.Principal {
	return &webx.Principal{UserID: e.userID, WorkspaceID: ws, Source: webx.SourceSession}
}

// readAll opens one object and reads it fully (test-side storage truth).
func readAll(ctx context.Context, store storagex.Store, key string) ([]byte, error) {
	rc, _, err := store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// fixtureBundle builds a self-consistent node-bundle package: real hashes
// over the artifact documents (the importer recomputes and refuses forged
// ones), one inline SVG asset, and a source context naming that asset.
func fixtureBundle(t *testing.T, sourceWS string) *videoapp.ComponentBundle {
	t.Helper()
	bundleDoc := []byte(`{"artifact":{"protocolVersion":"9"}}`)
	manifestDoc := []byte(`{"manifestVersion":"1","artifactProtocol":"9"}`)
	semantic, err := videoapp.SemanticBundleHash(bundleDoc)
	require.NoError(t, err)
	bundleSum := sha256.Sum256(bundleDoc)
	assetBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	assetSum := sha256.Sum256(assetBytes)

	src := videoapp.ComponentSource{
		WorkspaceID:   sourceWS,
		DefinitionRef: "hero-title@3",
		Kind:          videoapp.ComponentNode,
		Inputs:        json.RawMessage(`{"title":"春天"}`),
		Context: videoapp.SourceContext{
			AlgorithmSetVersion: "as-2026-12",
			Seed:                42,
			Assets: json.RawMessage(`{"background":"video/` + sourceWS +
				`/assets/old-tenant.svg"}`),
			Measurements: json.RawMessage(`{"safeArea":[64,64]}`),
		},
	}
	require.NoError(t, src.ComputeSourceHash())
	v, err := videoapp.DeriveVariant(src, fixtureStyle("midnight@1"),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.Equal(t, videoapp.ArtifactKindNodeBundle, v.ArtifactKind)
	v.Status = videoapp.VariantStatusPublished
	v.BundleHash = semantic
	v.BundleBytesSHA256 = fmt.Sprintf("%x", bundleSum)
	v.ManifestKey, v.BundleKey = videoapp.NodeBundleKeys(sourceWS, semantic)

	return &videoapp.ComponentBundle{
		BundleVersion: videoapp.BundleVersion,
		Source:        src,
		Variants:      []videoapp.ComponentVariant{v},
		Artifacts: []videoapp.VariantArtifact{{
			VariantHash: v.VariantHash,
			Manifest:    manifestDoc,
			Bundle:      bundleDoc,
		}},
		Assets: []videoapp.BundledAsset{{
			AssetID:    "background",
			Key:        "video/" + sourceWS + "/assets/old-tenant.svg",
			MIMEType:   "image/svg+xml",
			SHA256:     fmt.Sprintf("%x", assetSum),
			DataBase64: base64.StdEncoding.EncodeToString(assetBytes),
		}},
	}
}

// TestIntegration_ImportBundle_CrossTenantRebindAndReplay is the P0-02
// end-to-end: import into the caller's workspace re-derives every key,
// rewrites the recompile context, keeps the artifact identity, isolates the
// second tenant completely, and a replay after object loss repairs
// everything with identical keys.
func TestIntegration_ImportBundle_CrossTenantRebindAndReplay(t *testing.T) {
	env := newBundleImporterEnv(t)
	ctx := context.Background()

	// Tenant A imports the package (whose fixture rows carry ws-src strings
	// and old-tenant keys — all of which must be ignored/re-derived).
	outA, err := env.importer.ImportBundle(ctx, env.principal(env.wsA), fixtureBundle(t, "ws-src"))
	require.NoError(t, err)
	require.Equal(t, env.wsA, outA.Source.WorkspaceID, "workspace not rebound")
	require.NotContains(t, string(outA.Source.Context.Assets), "ws-src",
		"source-tenant key survived the rebind")
	require.Contains(t, string(outA.Source.Context.Assets),
		"video/"+env.wsA+"/imports/assets/", "context not rewritten to the fresh key")

	vA := outA.Variants[0]
	mkA, bkA := videoapp.NodeBundleKeys(env.wsA, vA.BundleHash)
	require.Equal(t, mkA, vA.ManifestKey, "manifest key not re-derived under A")
	require.Equal(t, bkA, vA.BundleKey, "bundle key not re-derived under A")
	require.Equal(t, videoapp.VariantStatusDraft, vA.Status, "imported variant must re-enter review")

	// Storage truth: bundle bytes under A's derived key, byte-faithful.
	in := fixtureBundle(t, "ws-src")
	stored, err := readAll(ctx, env.store, bkA)
	require.NoError(t, err)
	require.JSONEq(t, string(in.Artifacts[0].Bundle), string(stored))

	// Tenant B imports the same package: independent rows and keys, no
	// collision, no visibility of A's rows (cross-tenant recompile guard).
	outB, err := env.importer.ImportBundle(ctx, env.principal(env.wsB), fixtureBundle(t, "ws-src"))
	require.NoError(t, err)
	require.Equal(t, env.wsB, outB.Source.WorkspaceID)
	_, bkB := videoapp.NodeBundleKeys(env.wsB, outB.Variants[0].BundleHash)
	require.NotEqual(t, bkA, bkB, "tenant key collision")
	_, err = env.repo.Source(ctx, env.wsB, outA.Source.SourceHash)
	require.ErrorIs(t, err, videoapp.ErrNotFound, "A's source leaked into B")
	// The rebind makes the source identity TENANT-LOCAL: the context's asset
	// references now embed each workspace's own fresh keys, so the two
	// tenants' source hashes differ (same semantic recipe, tenant-scoped
	// storage addresses). Each tenant's rows are fully independent.
	require.NotEqual(t, outA.Source.SourceHash, outB.Source.SourceHash,
		"the rebound source identity must be tenant-local")

	// Recoverability (audit: 失败后的重放与清理): wipe A's objects, replay
	// the same package, everything comes back under the same keys.
	require.NoError(t, env.store.Delete(ctx, bkA))
	require.NoError(t, env.store.Delete(ctx, mkA))
	replay, err := env.importer.ImportBundle(ctx, env.principal(env.wsA), fixtureBundle(t, "ws-src"))
	require.NoError(t, err)
	require.Equal(t, outA.Source.ID, replay.Source.ID, "replay forked A's source row")
	require.Equal(t, vA.VariantHash, replay.Variants[0].VariantHash, "replay forked the variant identity")
	require.Equal(t, vA.ID, replay.Variants[0].ID, "replay forked the variant row")
	stored2, err := readAll(ctx, env.store, bkA)
	require.NoError(t, err, "replay did not repair the bundle object")
	require.JSONEq(t, string(in.Artifacts[0].Bundle), string(stored2))
}

// TestIntegration_ImportBundle_HashDriftRejectedOnRealSQL pins the fail-
// closed gate on the real lane: a package whose bundle bytes disagree with
// its recorded hashes never writes a row.
func TestIntegration_ImportBundle_HashDriftRejectedOnRealSQL(t *testing.T) {
	env := newBundleImporterEnv(t)
	ctx := context.Background()
	in := fixtureBundle(t, "ws-src")
	in.Artifacts[0].Bundle = []byte(`{"artifact":{"protocolVersion":"8"}}`) // tampered

	_, err := env.importer.ImportBundle(ctx, env.principal(env.wsA), in)
	require.Error(t, err, "tampered package must be rejected on the DB lane")

	// No source row for the caller: nothing was written before the gate.
	var n int
	require.NoError(t, env.pool.QueryRow(ctx,
		`SELECT count(*) FROM video_component_source WHERE workspace_id = $1`,
		env.wsA).Scan(&n))
	assert.Equal(t, 0, n, "a rejected import must not leave rows")
}

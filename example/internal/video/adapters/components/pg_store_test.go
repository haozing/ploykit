package components

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pgmigrate"

	videoapp "myproduct/internal/video/app"
)

// DB-gated integration suite (TEST_DATABASE_URL; skipped otherwise — the
// same convention as the app package's service_db_test.go). Bootstrap runs
// the REAL migrator (pgmigrate) over the framework chain and the product
// chain, exactly like cmd/app/main.go boot does — so a scratch database ends
// up indistinguishable from a production one (full-stem schema_migrations
// keys), which is also what lets TestMigration1012UpDownUp drive the genuine
// production rollback path (pgmigrate.Migrator.Down).
//
// Scratch-database lane: point TEST_DATABASE_URL at a throwaway database
// (create → run → drop) and never at a shared development database — the
// suite applies the full framework + product migration chains and the
// migration test drops/recreates product tables as it runs.

// productMigrationsDir is ../../../../cmd/app/migrations relative to this
// package (example/internal/video/adapters/components).
const productMigrationsDir = "../../../../cmd/app/migrations"

// newComponentsEnv connects to TEST_DATABASE_URL, applies the framework +
// product migration chains via the real pgmigrate engine, creates one user
// with two workspaces (main + foreign) and registers cleanup. Returns the
// pool and the two workspace IDs.
func newComponentsEnv(t *testing.T) (*pgxpool.Pool, string, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()

	// Framework chain (001-999) via the real engine, like main.go.
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	// Product chain (1001+) from the migrations directory on disk, via the
	// real engine (full-stem bookkeeping keys — production-faithful).
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS(productMigrationsDir), "."), "product migration chain 1001+")

	uniq := time.Now().UnixNano()
	var uid string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'component test') RETURNING id`,
		fmt.Sprintf("components-%d@test.local", uniq)).Scan(&uid))
	mkWs := func(name string) string {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
			fmt.Sprintf("components-%d-%s", uniq, name), name, uid).Scan(&id))
		return id
	}
	wsMain := mkWs("main")
	wsForeign := mkWs("foreign")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id IN ($1, $2)`, wsMain, wsForeign)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})
	return pool, wsMain, wsForeign
}

// fixtureSource is this package's minimal native component source. (The
// §22.1 fixtures live in the app package's test files and are not
// importable from here; this local fixture has no shared name with them.)
func fixtureSource(workspaceID string) videoapp.ComponentSource {
	return videoapp.ComponentSource{
		WorkspaceID:   workspaceID,
		DefinitionRef: "hero-title@3",
		Kind:          videoapp.ComponentNative,
		Inputs:        json.RawMessage(`{"title":"春天","accentColor":"#FF3D8A","lines":2}`),
		Context: videoapp.SourceContext{
			AlgorithmSetVersion: "as-2026-12",
			Seed:                42,
			Assets:              json.RawMessage(`{"background":"bg-dawn.png"}`),
			Measurements:        json.RawMessage(`{"safeArea":[64,64]}`),
		},
	}
}

// fixtureStyle returns a full style profile (stand-in for the shared
// midnightStyle fixture, which lives in the app package's test files).
func fixtureStyle(name string) videoapp.StyleProfile {
	return videoapp.StyleProfile{
		Name:    name,
		Version: "1",
		Node:    videoapp.NodeStyleRef{Name: "hero-title", Version: "3"},
		Visual: videoapp.VisualTokens{
			Background: "#0B1020", Text: "#F5F7FF", Accent: "#5B8CFF",
			Muted: "#6B7280", Surface: "#141B33", Stroke: "#27314F",
		},
		Typography: videoapp.TypographyTokens{Family: "Noto Sans SC", Weight: "600", Scale: 1.25, LineHeight: 1.4},
		Layout:     videoapp.LayoutTokens{SafeMargin: 64, Gap: 24, BlockHeight: 160, Small: 24, Medium: 40, Large: 64},
		Motion: videoapp.MotionTokens{
			Mood: "calm", Enter: "fade-rise", Exit: "fade", Easing: "ease-out", DurationFrames: 12,
		},
	}
}

// TestPGStore_SourceRoundtripAndIdempotent covers the source lane: same
// content upserted twice is ONE row with one stable ID (content identity),
// the read-back is field-faithful, and returned structs are defensive
// copies (mutating them never touches stored data).
func TestPGStore_SourceRoundtripAndIdempotent(t *testing.T) {
	pool, wsMain, wsForeign := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	require.NotEmpty(t, src.ID, "PutSource assigns the identity")
	require.Len(t, src.SourceHash, 64)

	// Idempotent replay: same content (different struct) keeps the first row.
	replay := fixtureSource(wsMain)
	replay.ID = ids.NewV7().String() // caller-assigned IDs are ignored on replay
	require.NoError(t, store.PutSource(ctx, &replay))
	assert.Equal(t, src.ID, replay.ID, "replay adopts the first row's identity")

	var rows int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM video_component_source WHERE workspace_id = $1 AND source_hash = $2`,
		wsMain, src.SourceHash).Scan(&rows))
	assert.Equal(t, 1, rows, "same hash upserts stay one row")

	// Field-faithful read-back.
	got, err := store.Source(ctx, wsMain, src.SourceHash)
	require.NoError(t, err)
	assert.Equal(t, src.ID, got.ID)
	assert.Equal(t, wsMain, got.WorkspaceID)
	assert.Equal(t, "hero-title@3", got.DefinitionRef)
	assert.Equal(t, videoapp.ComponentNative, got.Kind)
	assert.JSONEq(t, `{"title":"春天","accentColor":"#FF3D8A","lines":2}`, string(got.Inputs))
	assert.Equal(t, int64(42), got.Context.Seed)
	assert.Equal(t, "as-2026-12", got.Context.AlgorithmSetVersion)
	assert.JSONEq(t, `{"background":"bg-dawn.png"}`, string(got.Context.Assets))
	assert.JSONEq(t, `{"safeArea":[64,64]}`, string(got.Context.Measurements))
	assert.Equal(t, src.SourceHash, got.SourceHash)

	// Defensive copies: mutations of returned structs must not persist.
	got.Inputs[0] = '['
	got.Context.Seed = 999
	reread, err := store.Source(ctx, wsMain, src.SourceHash)
	require.NoError(t, err)
	assert.JSONEq(t, `{"title":"春天","accentColor":"#FF3D8A","lines":2}`, string(reread.Inputs))
	assert.Equal(t, int64(42), reread.Context.Seed, "mutating a returned source must not change stored data")

	// Tenant predicate: the same hash is invisible from another workspace…
	_, err = store.Source(ctx, wsForeign, src.SourceHash)
	require.True(t, errors.Is(err, videoapp.ErrNotFound), "cross-workspace source read must be not-found, got %v", err)
	// …and an unknown hash is the same sentinel.
	_, err = store.Source(ctx, wsMain, "deadbeef")
	require.True(t, errors.Is(err, videoapp.ErrNotFound))
}

// TestPGStore_VariantsOfSameSource covers the variant lane: one source,
// several variants (different style / viewport), each with its own row and
// identity; identity replay is idempotent; defaults (status draft) apply;
// events/degraded/ir snapshot round-trip; defensive copies hold.
func TestPGStore_VariantsOfSameSource(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))

	portrait, err := videoapp.DeriveVariant(src, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	portrait.Events = map[string]videoapp.NodeEventWindow{
		"hero.enter.end": {Start: 12, End: 24},
		"hero.loop":      {Start: 30, End: 90},
	}
	portrait.Degraded = []string{"fonts.subset"}
	portrait.IRSnapshot = json.RawMessage(`{"meta":{"fps":30,"width":1080},"elements":[]}`)
	// Artifact integrity fields are compile-lane outputs (empty for a
	// pre-compile draft); the roundtrip pins them as stored verbatim.
	portrait.BundleHash = strings.Repeat("aa", 32)
	portrait.BundleBytesSHA256 = strings.Repeat("bb", 32)
	require.NoError(t, store.PutVariant(ctx, &portrait))
	require.NotEmpty(t, portrait.ID)
	assert.Equal(t, videoapp.VariantStatusDraft, portrait.Status, "status defaults to draft")
	assert.Equal(t, videoapp.ArtifactKindGoIR, portrait.ArtifactKind)
	irKey, manifestKey := videoapp.GoIRVariantKeys(wsMain, portrait.VariantHash)
	assert.Equal(t, irKey, portrait.BundleKey, "go-ir variants carry their derived keys")
	assert.Equal(t, manifestKey, portrait.ManifestKey)

	landscape, err := videoapp.DeriveVariant(src, fixtureStyle("midnight"), videoapp.Viewport{Width: 1920, Height: 1080}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &landscape))
	inked, err := videoapp.DeriveVariant(src, fixtureStyle("ink"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &inked))

	// Three distinct identities over one source.
	assert.NotEqual(t, portrait.VariantHash, landscape.VariantHash)
	assert.NotEqual(t, portrait.VariantHash, inked.VariantHash)
	assert.Equal(t, src.SourceHash, portrait.SourceHash)
	var count int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM video_component_variant WHERE source_id = $1`, src.ID).Scan(&count))
	assert.Equal(t, 3, count, "one source holds many variants")

	// Read by ID and by hash — field-faithful including events/degraded.
	byID, err := store.Variant(ctx, wsMain, portrait.ID)
	require.NoError(t, err)
	assert.Equal(t, portrait.VariantHash, byID.VariantHash)
	assert.Equal(t, videoapp.GoIRConsumerProfile, byID.ConsumerProfile)
	require.Len(t, byID.Events, 2)
	assert.Equal(t, videoapp.NodeEventWindow{Start: 12, End: 24}, byID.Events["hero.enter.end"])
	assert.Equal(t, videoapp.NodeEventWindow{Start: 30, End: 90}, byID.Events["hero.loop"])
	assert.Equal(t, []string{"fonts.subset"}, byID.Degraded)
	assert.JSONEq(t, `{"meta":{"fps":30,"width":1080},"elements":[]}`, string(byID.IRSnapshot))
	assert.Equal(t, portrait.BundleHash, byID.BundleHash)

	byHash, err := store.VariantByHash(ctx, wsMain, portrait.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, portrait.ID, byHash.ID)

	// Identity replay: same hash → same row, caller's new ID ignored.
	replay := portrait
	replay.ID = ids.NewV7().String()
	require.NoError(t, store.PutVariant(ctx, &replay))
	assert.Equal(t, portrait.ID, replay.ID)
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM video_component_variant WHERE workspace_id = $1 AND variant_hash = $2`,
		wsMain, portrait.VariantHash).Scan(&count))
	assert.Equal(t, 1, count, "same variant hash stays one row")

	// Defensive copies: events map / degraded slice / raw bytes are cloned.
	byID.Events["hero.enter.end"] = videoapp.NodeEventWindow{Start: 0, End: 0}
	byID.Events["injected"] = videoapp.NodeEventWindow{Start: 1, End: 2}
	byID.Degraded[0] = "mutated"
	byID.IRSnapshot[0] = '['
	reread, err := store.VariantByHash(ctx, wsMain, portrait.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.NodeEventWindow{Start: 12, End: 24}, reread.Events["hero.enter.end"])
	_, injected := reread.Events["injected"]
	assert.False(t, injected, "mutating a returned events map must not change stored data")
	assert.Equal(t, []string{"fonts.subset"}, reread.Degraded)
	assert.JSONEq(t, `{"meta":{"fps":30,"width":1080},"elements":[]}`, string(reread.IRSnapshot))

	// Identity mismatch fail-closed: a forged variant hash is refused.
	forged := landscape
	forged.VariantHash = "00" + forged.VariantHash[2:]
	err = store.PutVariant(ctx, &forged)
	require.Error(t, err, "a variantHash that does not match its content must be refused")

	// Unknown source reference (wrong workspace) is not-found, not an FK 500.
	orphan := portrait
	orphan.SourceID = ids.NewV7().String()
	orphan.WorkspaceID = wsMain
	orphan.VariantHash = ""
	err = store.PutVariant(ctx, &orphan)
	require.True(t, errors.Is(err, videoapp.ErrNotFound), "variant over an unknown source must be not-found, got %v", err)
}

// TestPGStore_VariantByHashTenantIsolation pins the tenant predicate: the
// same variant identity written into two workspaces yields two rows
// (workspace-scoped unique key), each workspace's VariantByHash sees only
// its own row, and a hash that exists only elsewhere is not-found.
func TestPGStore_VariantByHashTenantIsolation(t *testing.T) {
	pool, wsMain, wsForeign := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	// Identical content in both workspaces → identical hashes, two rows.
	srcMain := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &srcMain))
	srcForeign := fixtureSource(wsForeign)
	require.NoError(t, store.PutSource(ctx, &srcForeign))
	assert.Equal(t, srcMain.SourceHash, srcForeign.SourceHash, "content identity spans workspaces; the unique key does not")

	variantMain, err := videoapp.DeriveVariant(srcMain, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &variantMain))
	variantForeign, err := videoapp.DeriveVariant(srcForeign, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &variantForeign))
	assert.Equal(t, variantMain.VariantHash, variantForeign.VariantHash)
	assert.NotEqual(t, variantMain.ID, variantForeign.ID)

	// Each workspace resolves the shared hash to its OWN row only.
	gotMain, err := store.VariantByHash(ctx, wsMain, variantMain.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, wsMain, gotMain.WorkspaceID)
	assert.Equal(t, variantMain.ID, gotMain.ID)
	gotForeign, err := store.VariantByHash(ctx, wsForeign, variantMain.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, wsForeign, gotForeign.WorkspaceID)
	assert.Equal(t, variantForeign.ID, gotForeign.ID)

	// A hash that exists only in another workspace is not-found (never the
	// foreign row): write one variant only in wsMain and query from a
	// throwaway third workspace.
	_, wsThird := mkExtraWorkspace(t, pool)
	_, err = store.VariantByHash(ctx, wsThird, variantMain.VariantHash)
	require.True(t, errors.Is(err, videoapp.ErrNotFound), "VariantByHash must not leak another tenant's data, got %v", err)
	// Same discipline for the by-ID read.
	_, err = store.Variant(ctx, wsThird, variantMain.ID)
	require.True(t, errors.Is(err, videoapp.ErrNotFound))
}

// TestMigration1012UpDownUp drives the REAL production rollback path over
// the product chain on the scratch database: down (Migrator.Down, one step —
// the most recently applied version is 1012), verify both tables are gone,
// up again, verify the tables are back and functional. This is the plan's
// "迁移 up/down/up" check; cmd/app has no test harness of its own, so it
// lives next to the store tests that bootstrap the same chains (see
// newComponentsEnv — full-stem schema_migrations keys, production-faithful).
func TestMigration1012UpDownUp(t *testing.T) {
	pool, wsMain := newRollbackEnv(t)
	ctx := context.Background()

	tableExists := func(t *testing.T, table string) bool {
		t.Helper()
		var exists bool
		require.NoError(t, pool.QueryRow(ctx,
			// Unqualified: it resolves in the isolated schema (never the shared one).
			`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists))
		return exists
	}
	require.True(t, tableExists(t, "video_component_source"))
	require.True(t, tableExists(t, "video_component_variant"))

	migrator := pgmigrate.New(pool, os.DirFS(productMigrationsDir), ".")

	// DOWN: roll back everything after 1012 (the chain now continues to
	// 1013 scene-spec, 1014 variant-bindings and 1015 review reports, so the
	// package tables need FOUR steps down; this is also plan §23.2's
	// 1015→1014→1013→1012 order).
	rolled, err := migrator.Down(ctx, 4)
	require.NoError(t, err)
	require.Equal(t, []string{"1015_video_review_report", "1014_video_variant_bindings", "1013_video_scene_spec", "1012_video_component_source"}, rolled,
		"Down(4) rolls back 1015, 1014, then 1013, then 1012")
	assert.False(t, tableExists(t, "video_component_variant"), "down drops the variant table")
	assert.False(t, tableExists(t, "video_component_source"), "down drops the source table")

	// UP again: the chain re-applies 1012+1013+1014 and the schema is
	// functional.
	applied, err := migrator.Up(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"1012_video_component_source", "1013_video_scene_spec", "1014_video_variant_bindings", "1015_video_review_report"}, applied)
	require.True(t, tableExists(t, "video_component_source"))
	require.True(t, tableExists(t, "video_component_variant"))

	store := NewPGStore(pool)
	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	variant, err := videoapp.DeriveVariant(src, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &variant))
	got, err := store.VariantByHash(ctx, wsMain, variant.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, variant.ID, got.ID, "post-up/down/up schema accepts and serves writes")
}

// TestPGStore_ReviewAndPublishTransitions is the delivery-audit P0-01 real
// database suite (scratch lane): the review verdict must reach the DB row —
// PASS publishes, accepted-WARN publishes with its reason, FAIL rejects,
// WARN without reason stays draft — and every path returns the row AS STORED
// (re-read from the database, never the caller's memory). Since delivery
// audit R-02 a transition to published additionally requires the report to
// carry evidence and a passing human/Agent conclusion bound to it.
func TestPGStore_ReviewAndPublishTransitions(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	putReviewed := func(t *testing.T, wsID string) videoapp.ComponentVariant {
		t.Helper()
		src := fixtureSource(wsID)
		require.NoError(t, store.PutSource(ctx, &src))
		// The style NAME is part of the variant identity: each call must mint
		// a DISTINCT variant row or every "variant" here would share one hash
		// (and the second verdict would — correctly — be refused by the
		// overwrite guard on the already-published row).
		style := fixtureStyle("midnight-" + ids.NewV7().String())
		v, err := videoapp.DeriveVariant(src, style, videoapp.Viewport{Width: 1080, Height: 1920}, 30)
		require.NoError(t, err)
		require.NoError(t, store.PutVariant(ctx, &v))
		require.Equal(t, videoapp.VariantStatusDraft, v.Status)
		// The evidence is on the row before anybody concludes on it (delivery
		// audit r3, T3-02) — the same set every `reviewed` report binds to.
		staged := videoapp.ReviewReport{Status: videoapp.ReviewPass, Images: map[string]string{}}
		bindEvidence(&staged, "vh")
		stageEvidence(t, store, wsID, v, staged)
		return v
	}
	// bare builds the AUTOMATED report — no evidence, no conclusion.
	bare := func(status videoapp.ReviewStatus) func() videoapp.ReviewReport {
		created := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		return func() videoapp.ReviewReport {
			return videoapp.ReviewReport{
				SourceHash:  strings.Repeat("11", 32),
				VariantHash: strings.Repeat("22", 32),
				Status:      status,
				Checks: []videoapp.ReviewCheck{{
					Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass,
					Message: "compile identity verified",
				}},
				Images:    map[string]string{},
				CreatedAt: created,
			}
		}
	}
	// reviewed wraps an automated report as one that PASSED its visual
	// review (evidence + a human conclusion bound to its digest).
	reviewed := func(status videoapp.ReviewStatus) func() videoapp.ReviewReport {
		return func() videoapp.ReviewReport {
			r := bare(status)()
			bindVisualPass(t, &r, "vh")
			return r
		}
	}
	marshal := func(r videoapp.ReviewReport) json.RawMessage {
		b, err := json.Marshal(r)
		require.NoError(t, err)
		return b
	}

	// The structural gate (R-02): a report nobody looked at never publishes,
	// whatever its automated verdict.
	gateV := putReviewed(t, wsMain)
	for name, automated := range map[string]func() videoapp.ReviewReport{
		"pass without a look": bare(videoapp.ReviewPass),
		"warn without a look": bare(videoapp.ReviewWarn),
	} {
		_, err := store.ReviewAndPublish(ctx, wsMain, gateV.VariantHash, videoapp.VariantStatusPublished, marshal(automated()), "")
		require.Error(t, err, "%s: the store must refuse to publish", name)
		assert.Contains(t, err.Error(), "cannot be published")
	}
	gateRow, err := store.VariantByHash(ctx, wsMain, gateV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, gateRow.Status, "a refused publish leaves the row draft")

	// PASS + a passing visual review → published; the DB row carries the report.
	passV := putReviewed(t, wsMain)
	passJSON := marshal(reviewed(videoapp.ReviewPass)())
	got, err := store.ReviewAndPublish(ctx, wsMain, passV.VariantHash,
		videoapp.VariantStatusPublished, passJSON, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status, "response status comes from the transition")
	assert.NotEmpty(t, got.Review)
	dbRow, err := store.VariantByHash(ctx, wsMain, passV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, dbRow.Status, "DB row is published after PASS")
	assert.JSONEq(t, string(passJSON), string(dbRow.Review), "DB row carries the report")
	assert.Empty(t, dbRow.ReviewOverrideReason)

	// FAIL → rejected; the DB row carries the report; not embeddable later.
	failV := putReviewed(t, wsMain)
	failJSON := marshal(bare(videoapp.ReviewFail)())
	got, err = store.ReviewAndPublish(ctx, wsMain, failV.VariantHash,
		videoapp.VariantStatusRejected, failJSON, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, got.Status)
	dbRow, err = store.VariantByHash(ctx, wsMain, failV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, dbRow.Status, "DB row is rejected after FAIL")

	// WARN without a reason → the service keeps draft (no transition call);
	// the report rides on the row through PutVariant. putReviewed staged the
	// evidence on the row; a SECOND PutVariant of the same hash is an
	// identity replay the DO NOTHING upsert ignores — whatever review the
	// replay carries never replaces the first row's. That is the store's
	// documented contract: the report reaches a draft through the refresh
	// lane (status draft), not through PutVariant.
	warnV := putReviewed(t, wsMain)
	dbRow, err = store.VariantByHash(ctx, wsMain, warnV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, dbRow.Status)
	assert.NotEmpty(t, dbRow.Review, "the staged evidence is on the row")
	firstReview := string(dbRow.Review)
	replay := warnV
	replay.Review = marshal(bare(videoapp.ReviewWarn)())
	require.NoError(t, store.PutVariant(ctx, &replay))
	dbRow, err = store.VariantByHash(ctx, wsMain, warnV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, firstReview, string(dbRow.Review), "identity replay must not overwrite the first row")
	// A still-draft row picks its report up through the draft refresh lane.
	warnJSON := marshal(bare(videoapp.ReviewWarn)())
	got, err = store.ReviewAndPublish(ctx, wsMain, warnV.VariantHash,
		videoapp.VariantStatusDraft, warnJSON, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, got.Status)
	assert.Equal(t, warnV.ID, got.ID)
	dbRow, err = store.VariantByHash(ctx, wsMain, warnV.VariantHash)
	require.NoError(t, err)
	assert.JSONEq(t, string(warnJSON), string(dbRow.Review), "the draft carries the refreshed report")

	// WARN + a passing visual review + override reason → published AND the
	// reason persists.
	warnOV := putReviewed(t, wsMain)
	got, err = store.ReviewAndPublish(ctx, wsMain, warnOV.VariantHash,
		videoapp.VariantStatusPublished, marshal(reviewed(videoapp.ReviewWarn)()), "accepted degradation for this campaign")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status)
	assert.Equal(t, "accepted degradation for this campaign", got.ReviewOverrideReason)
	dbRow, err = store.VariantByHash(ctx, wsMain, warnOV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, dbRow.Status)
	assert.Equal(t, "accepted degradation for this campaign", dbRow.ReviewOverrideReason,
		"override reason must persist on the DB row")

	// Draft refresh verdict returns the stored row untouched (no report given).
	draftV := putReviewed(t, wsMain)
	got, err = store.ReviewAndPublish(ctx, wsMain, draftV.VariantHash,
		videoapp.VariantStatusDraft, nil, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, got.Status)
	assert.Equal(t, draftV.ID, got.ID)

	// Guard rails: unknown status refused; missing row is ErrNotFound; a
	// verdict can never overwrite a row that already carries a different
	// state; re-publishing a published row with the SAME verdict is the
	// idempotent replay and returns the DB row.
	_, err = store.ReviewAndPublish(ctx, wsMain, draftV.VariantHash, "frobnicate", nil, "")
	require.Error(t, err, "unknown transition status must be refused")
	_, err = store.ReviewAndPublish(ctx, wsMain, strings.Repeat("ab", 32),
		videoapp.VariantStatusPublished, passJSON, "")
	require.True(t, errors.Is(err, videoapp.ErrNotFound), "missing row must be not-found, got %v", err)
	_, err = store.ReviewAndPublish(ctx, wsMain, failV.VariantHash,
		videoapp.VariantStatusPublished, passJSON, "")
	require.Error(t, err, "a rejected row must not be moved to published by a second verdict")
	assert.ErrorIs(t, err, videoapp.ErrReviewVerdictConflict, "the refusal is a verdict conflict, never an overwrite")
	_, err = store.ReviewAndPublish(ctx, wsMain, passV.VariantHash,
		videoapp.VariantStatusRejected, failJSON, "")
	require.Error(t, err, "a reviewed published row must not be rejected by a second verdict")
	assert.ErrorIs(t, err, videoapp.ErrReviewVerdictConflict)
	// Idempotent replay over the already-published row: same verdict →
	// the DB row (status and ID re-read from the database).
	got, err = store.ReviewAndPublish(ctx, wsMain, passV.VariantHash,
		videoapp.VariantStatusPublished, marshal(reviewed(videoapp.ReviewPass)()), "")
	require.NoError(t, err)
	assert.Equal(t, passV.ID, got.ID, "idempotent replay returns the stored row identity")
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status)
}

// bindEvidence adds the evidence set every store fixture shares (one image
// under the given variant hash) and the digest that binds a conclusion to it.
func bindEvidence(r *videoapp.ReviewReport, variantHash string) {
	r.Images["contact-sheet"] = videoapp.ReviewEvidenceKey("ws", videoapp.EvidenceKindVariant, variantHash, "contact-sheet")
	r.ImageHashes = map[string]string{"contact-sheet": strings.Repeat("aa", 32)}
	r.EvidenceDigest = videoapp.EvidenceDigestOf(r.Images, r.ImageHashes)
}

// bindVisualPass adds evidence and a passing human conclusion bound to its
// digest to a report — the structural shape the publication gate requires.
func bindVisualPass(t *testing.T, r *videoapp.ReviewReport, variantHash string) {
	t.Helper()
	bindEvidence(r, variantHash)
	r.Visual = &videoapp.VisualVerdict{Decision: videoapp.ReviewPass, Note: "reviewed", Reviewer: videoapp.VisualReviewerHuman,
		Actor: "u1", EvidenceDigest: r.EvidenceDigest}
}

// stageEvidence puts a report's EVIDENCE half on a row through the refresh
// lane — the state the service always leaves before a conclusion (delivery
// audit r3, T3-02: a visual conclusion only lands on a row that still carries
// the evidence it was drawn on, so a store test that concludes must first
// show the row that evidence).
func stageEvidence(t *testing.T, store *PGStore, ws string, v videoapp.ComponentVariant, r videoapp.ReviewReport) {
	t.Helper()
	r.Visual = nil
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	_, err = store.ReviewAndPublish(context.Background(), ws, v.VariantHash, videoapp.VariantStatusDraft, raw, "")
	require.NoError(t, err)
}

// TestPGStore_ReviewAndPublishTenantIsolation pins the workspace predicate on
// the guarded transition: the same content hash in two workspaces yields two
// rows, and ReviewAndPublish only ever moves the caller's own row.
func TestPGStore_ReviewAndPublishTenantIsolation(t *testing.T) {
	pool, wsMain, wsForeign := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	srcMain := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &srcMain))
	srcForeign := fixtureSource(wsForeign)
	require.NoError(t, store.PutSource(ctx, &srcForeign))
	vMain, err := videoapp.DeriveVariant(srcMain, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &vMain))
	vForeign, err := videoapp.DeriveVariant(srcForeign, fixtureStyle("midnight"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &vForeign))
	require.Equal(t, vMain.VariantHash, vForeign.VariantHash)

	reviewed := videoapp.ReviewReport{SourceHash: vMain.SourceHash, VariantHash: vMain.VariantHash,
		Status: videoapp.ReviewPass, Checks: []videoapp.ReviewCheck{}, Images: map[string]string{}, CreatedAt: time.Now()}
	bindVisualPass(t, &reviewed, vMain.VariantHash)
	reviewedJSON, err := json.Marshal(reviewed)
	require.NoError(t, err)
	stageEvidence(t, store, wsMain, vMain, reviewed)

	// Publish only in wsMain…
	got, err := store.ReviewAndPublish(ctx, wsMain, vMain.VariantHash,
		videoapp.VariantStatusPublished, reviewedJSON, "")
	require.NoError(t, err)
	assert.Equal(t, vMain.ID, got.ID)
	// …and the foreign row must still be draft.
	foreignRow, err := store.VariantByHash(ctx, wsForeign, vForeign.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, foreignRow.Status,
		"the guarded transition must never cross the workspace boundary")
}

// mkExtraWorkspace creates one more workspace for isolation assertions and
// registers its cleanup.
func mkExtraWorkspace(t *testing.T, pool *pgxpool.Pool) (userID, wsID string) {
	t.Helper()
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'component third') RETURNING id`,
		fmt.Sprintf("components-third-%d@test.local", uniq)).Scan(&userID))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'third', $2) RETURNING id`,
		fmt.Sprintf("components-%d-third", uniq), userID).Scan(&wsID))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})
	return userID, wsID
}

// TestPGStore_ReviewReplayIgnoresTimestamp is the R-01 store-level regression,
// reproduced on real PostgreSQL: every replay of the same content regenerates
// the report's createdAt, and the old byte-level comparison read that as "a
// different verdict" — so the replay that should have repaired a published
// row's missing objects was refused and the identity stayed unusable forever.
// The verdict comparison must ignore timestamps (the report's and its visual
// conclusion's) and nothing else.
func TestPGStore_ReviewReplayIgnoresTimestamp(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	v, err := videoapp.DeriveVariant(src, fixtureStyle("midnight-"+ids.NewV7().String()),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &v))

	mkReport := func(status videoapp.ReviewStatus, createdAt time.Time, message string) json.RawMessage {
		r := videoapp.ReviewReport{
			SourceHash: v.SourceHash, VariantHash: v.VariantHash, Status: status,
			Checks:    []videoapp.ReviewCheck{{Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass, Message: message}},
			Images:    map[string]string{},
			CreatedAt: createdAt,
		}
		bindVisualPass(t, &r, v.VariantHash)
		if r.Visual != nil {
			r.Visual.At = createdAt
		}
		b, err := json.Marshal(r)
		require.NoError(t, err)
		return b
	}
	first := mkReport(videoapp.ReviewPass, time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), "compile identity verified")
	var staged videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(first, &staged))
	stageEvidence(t, store, wsMain, v, staged)
	got, err := store.ReviewAndPublish(ctx, wsMain, v.VariantHash, videoapp.VariantStatusPublished, first, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status)

	// Same verdict, different timestamps (every replay regenerates them).
	later := mkReport(videoapp.ReviewPass, time.Date(2026, 12, 5, 23, 59, 59, 0, time.UTC), "compile identity verified")
	replayed, err := store.ReviewAndPublish(ctx, wsMain, v.VariantHash, videoapp.VariantStatusPublished, later, "")
	require.NoError(t, err, "a replay with fresh timestamps is the SAME verdict")
	assert.Equal(t, v.ID, replayed.ID)
	assert.Equal(t, videoapp.VariantStatusPublished, replayed.Status)
	dbRow, err := store.VariantByHash(ctx, wsMain, v.VariantHash)
	require.NoError(t, err)
	assert.JSONEq(t, string(first), string(dbRow.Review),
		"the stored verdict is immutable: the replay does not overwrite it with its own timestamp")

	// Anything else that differs is refused: a different automated verdict
	// by the verdict guard, a removed conclusion by the structural gate.
	var stripped videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(first, &stripped))
	stripped.Visual = nil
	strippedRaw, err := json.Marshal(stripped)
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		raw  json.RawMessage
		want string
	}{
		"different status":   {mkReport(videoapp.ReviewWarn, time.Now(), "compile identity verified"), "different review verdict"},
		"different checks":   {mkReport(videoapp.ReviewPass, time.Now(), "something else was found"), "different review verdict"},
		"conclusion removed": {strippedRaw, "cannot be published"},
	} {
		_, err := store.ReviewAndPublish(ctx, wsMain, v.VariantHash, videoapp.VariantStatusPublished, tc.raw, "")
		require.Error(t, err, "%s: must never overwrite the stored verdict", name)
		assert.Contains(t, err.Error(), tc.want)
	}
	// A conflicting transition target is refused too (published → rejected):
	// the SAME conclusion under another target is not a replay.
	_, err = store.ReviewAndPublish(ctx, wsMain, v.VariantHash, videoapp.VariantStatusRejected, later, "")
	require.Error(t, err)
	assert.ErrorIs(t, err, videoapp.ErrReviewVerdictConflict)

	// The same timestamp-insensitivity holds for the draft refresh: a draft
	// row may take a refreshed report (diagnostics follow the latest compile).
	v2, err := videoapp.DeriveVariant(src, fixtureStyle("midnight-"+ids.NewV7().String()),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &v2))
	warnA := mkReport(videoapp.ReviewWarn, time.Now(), "compile degraded: fonts.subset")
	_, err = store.ReviewAndPublish(ctx, wsMain, v2.VariantHash, videoapp.VariantStatusDraft, warnA, "")
	require.NoError(t, err)
	warnB := mkReport(videoapp.ReviewWarn, time.Now().Add(time.Second), "compile degraded: fonts.subset, shadows")
	_, err = store.ReviewAndPublish(ctx, wsMain, v2.VariantHash, videoapp.VariantStatusDraft, warnB, "")
	require.NoError(t, err)
	dbRow2, err := store.VariantByHash(ctx, wsMain, v2.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, dbRow2.Status)
	assert.JSONEq(t, string(warnB), string(dbRow2.Review), "the draft carries the latest diagnostics")
	// …and the refreshed draft then transitions normally.
	warnAccepted := mkReport(videoapp.ReviewWarn, time.Now(), "compile degraded: fonts.subset, shadows")
	_, err = store.ReviewAndPublish(ctx, wsMain, v2.VariantHash, videoapp.VariantStatusPublished, warnAccepted, "accepted")
	require.NoError(t, err, "draft → published after a refresh")
	dbRow2, err = store.VariantByHash(ctx, wsMain, v2.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, dbRow2.Status)
	assert.Equal(t, "accepted", dbRow2.ReviewOverrideReason)
	assert.JSONEq(t, string(warnAccepted), string(dbRow2.Review), "the transition writes the verdict it was given")
}

// TestPGStore_PreGateRowTakesItsFirstVisualReview: a row published before
// the visual gate (no conclusion on its report) is not stuck — it takes its
// first evidence and conclusion in place (annotated on the same automated
// verdict), or fails its look and becomes rejected. A reviewed row stays
// immutable.
func TestPGStore_PreGateRowTakesItsFirstVisualReview(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	seed := func(report *videoapp.ReviewReport) videoapp.ComponentVariant {
		src := fixtureSource(wsMain)
		require.NoError(t, store.PutSource(ctx, &src))
		v, err := videoapp.DeriveVariant(src, fixtureStyle("midnight-"+ids.NewV7().String()),
			videoapp.Viewport{Width: 1080, Height: 1920}, 30)
		require.NoError(t, err)
		// A pre-gate row: published directly (the state older deployments
		// carry), carrying its automated report at most.
		require.NoError(t, store.PutVariant(ctx, &v))
		if report != nil {
			raw, err := json.Marshal(report)
			require.NoError(t, err)
			_, err = store.ReviewAndPublish(ctx, wsMain, v.VariantHash, videoapp.VariantStatusDraft, raw, "")
			require.NoError(t, err)
			raw = nil
			_ = raw
		}
		_, err = store.pool.Exec(ctx, `UPDATE video_component_variant SET status='published' WHERE workspace_id=$1 AND variant_hash=$2`,
			wsMain, v.VariantHash)
		require.NoError(t, err)
		row, err := store.VariantByHash(ctx, wsMain, v.VariantHash)
		require.NoError(t, err)
		require.Equal(t, videoapp.VariantStatusPublished, row.Status)
		require.False(t, row.VisuallyVerified())
		return *row
	}
	automated := func() videoapp.ReviewReport {
		return videoapp.ReviewReport{SourceHash: strings.Repeat("11", 32), VariantHash: strings.Repeat("22", 32),
			Status: videoapp.ReviewPass,
			Checks: []videoapp.ReviewCheck{{Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass, Message: "compile identity verified"}},
			Images: map[string]string{}, CreatedAt: time.Now()}
	}

	// 1. Evidence-only refresh on a pre-gate row (the report gains images,
	//    no status change, still unusable).
	withReport := seed(func() *videoapp.ReviewReport { r := automated(); return &r }())
	evidence := automated()
	evidence.Images["contact-sheet"] = videoapp.ReviewEvidenceKey(wsMain, videoapp.EvidenceKindVariant, withReport.VariantHash, "contact-sheet")
	evidence.ImageHashes = map[string]string{"contact-sheet": strings.Repeat("bb", 32)}
	evidence.EvidenceDigest = videoapp.EvidenceDigestOf(evidence.Images, evidence.ImageHashes)
	evidenceRaw, err := json.Marshal(evidence)
	require.NoError(t, err)
	refreshed, err := store.ReviewAndPublish(ctx, wsMain, withReport.VariantHash, videoapp.VariantStatusDraft, evidenceRaw, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, refreshed.Status, "collecting evidence changes no status")
	assert.NotEmpty(t, mustImages(t, refreshed.Review), "the pre-gate row took its evidence")
	assert.False(t, refreshed.VisuallyVerified())

	// 2. A passing conclusion on the SAME automated verdict annotates in place.
	looked := evidence
	looked.Visual = &videoapp.VisualVerdict{Decision: videoapp.ReviewPass, Note: "reviewed", Reviewer: videoapp.VisualReviewerHuman,
		Actor: "u1", EvidenceDigest: evidence.EvidenceDigest}
	lookedRaw, err := json.Marshal(looked)
	require.NoError(t, err)
	published, err := store.ReviewAndPublish(ctx, wsMain, withReport.VariantHash, videoapp.VariantStatusPublished, lookedRaw, "late acceptance")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, published.Status)
	assert.True(t, published.VisuallyVerified())
	assert.Equal(t, "late acceptance", published.ReviewOverrideReason, "the reason travels with the conclusion")
	dbRow, err := store.VariantByHash(ctx, wsMain, withReport.VariantHash)
	require.NoError(t, err)
	assert.JSONEq(t, string(lookedRaw), string(dbRow.Review))

	// 3. Once reviewed, the row is immutable: another (passing) conclusion
	//    with a different note is a different verdict; a failing one never
	//    even reaches the guard (the structural gate refuses it first).
	second := looked
	second.Visual = &videoapp.VisualVerdict{Decision: videoapp.ReviewPass, Note: "changed my mind", Reviewer: videoapp.VisualReviewerHuman,
		Actor: "u1", EvidenceDigest: evidence.EvidenceDigest}
	secondRaw, err := json.Marshal(second)
	require.NoError(t, err)
	_, err = store.ReviewAndPublish(ctx, wsMain, withReport.VariantHash, videoapp.VariantStatusPublished, secondRaw, "")
	require.Error(t, err, "a reviewed row never takes a second conclusion")
	assert.Contains(t, err.Error(), "different review verdict")
	failingView := looked
	failingView.Visual = &videoapp.VisualVerdict{Decision: videoapp.ReviewFail, Note: "changed my mind", EvidenceDigest: evidence.EvidenceDigest}
	failingRaw, err := json.Marshal(failingView)
	require.NoError(t, err)
	_, err = store.ReviewAndPublish(ctx, wsMain, withReport.VariantHash, videoapp.VariantStatusPublished, failingRaw, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot be published")

	// 4. A DIFFERENT automated verdict never rides in behind a conclusion.
	drifted := looked
	drifted.Checks = append([]videoapp.ReviewCheck(nil), looked.Checks...)
	drifted.Checks[0].Message = "something else"
	driftedRaw, err := json.Marshal(drifted)
	require.NoError(t, err)
	fresh := seed(func() *videoapp.ReviewReport { r := automated(); return &r }())
	_, err = store.ReviewAndPublish(ctx, wsMain, fresh.VariantHash, videoapp.VariantStatusPublished, driftedRaw, "")
	require.Error(t, err, "a conclusion may not smuggle in a different automated verdict")
	assert.Contains(t, err.Error(), "different automated verdict")

	// 5. A pre-gate row that FAILS its look becomes rejected.
	failing := seed(nil)
	fail := automated()
	fail.Images["contact-sheet"] = videoapp.ReviewEvidenceKey(wsMain, videoapp.EvidenceKindVariant, failing.VariantHash, "contact-sheet")
	fail.ImageHashes = map[string]string{"contact-sheet": strings.Repeat("cc", 32)}
	fail.EvidenceDigest = videoapp.EvidenceDigestOf(fail.Images, fail.ImageHashes)
	fail.Visual = &videoapp.VisualVerdict{Decision: videoapp.ReviewFail, Note: "title overflows", Actor: "u1", EvidenceDigest: fail.EvidenceDigest}
	stageEvidence(t, store, wsMain, failing, fail) // the row takes its evidence before the look
	failRaw, err := json.Marshal(fail)
	require.NoError(t, err)
	rejected, err := store.ReviewAndPublish(ctx, wsMain, failing.VariantHash, videoapp.VariantStatusRejected, failRaw, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, rejected.Status)
	dbRow, err = store.VariantByHash(ctx, wsMain, failing.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, dbRow.Status)
}

func mustImages(t *testing.T, raw json.RawMessage) map[string]string {
	t.Helper()
	var r videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(raw, &r))
	return r.Images
}

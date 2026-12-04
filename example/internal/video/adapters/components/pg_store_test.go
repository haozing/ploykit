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
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/ids"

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
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()

	tableExists := func(t *testing.T, table string) bool {
		t.Helper()
		var exists bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists))
		return exists
	}
	require.True(t, tableExists(t, "video_component_source"))
	require.True(t, tableExists(t, "video_component_variant"))

	migrator := pgmigrate.New(pool, os.DirFS(productMigrationsDir), ".")

	// DOWN: roll back everything after 1012 (the chain now continues to
	// 1013 scene-spec and 1014 variant-bindings, so the package tables need
	// THREE steps down; this is also plan §23.2's 1014→1013→1012 order).
	rolled, err := migrator.Down(ctx, 3)
	require.NoError(t, err)
	require.Equal(t, []string{"1014_video_variant_bindings", "1013_video_scene_spec", "1012_video_component_source"}, rolled,
		"Down(3) rolls back 1014, then 1013, then 1012")
	assert.False(t, tableExists(t, "video_component_variant"), "down drops the variant table")
	assert.False(t, tableExists(t, "video_component_source"), "down drops the source table")

	// UP again: the chain re-applies 1012+1013+1014 and the schema is
	// functional.
	applied, err := migrator.Up(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"1012_video_component_source", "1013_video_scene_spec", "1014_video_variant_bindings"}, applied)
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
// (re-read from the database, never the caller's memory).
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
		return v
	}
	report := func(status videoapp.ReviewStatus) func() videoapp.ReviewReport {
		// The report's CreatedAt is part of the JSON payload: the guard rail
		// compares review payloads semantically, so every marshal must use a
		// FIXED timestamp or two "same" reports would differ and the
		// idempotent-replay check would refuse (the verdict is immutable).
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
	passReport := report(videoapp.ReviewPass)
	failReport := report(videoapp.ReviewFail)
	warnReport := report(videoapp.ReviewWarn)

	// PASS → published; the DB row carries the report.
	passV := putReviewed(t, wsMain)
	passJSON, err := json.Marshal(passReport())
	require.NoError(t, err)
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
	failJSON, err := json.Marshal(failReport())
	require.NoError(t, err)
	got, err = store.ReviewAndPublish(ctx, wsMain, failV.VariantHash,
		videoapp.VariantStatusRejected, failJSON, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, got.Status)
	dbRow, err = store.VariantByHash(ctx, wsMain, failV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusRejected, dbRow.Status, "DB row is rejected after FAIL")

	// WARN without a reason → the service keeps draft (no transition call);
	// the report rides on the row through PutVariant. putReviewed already
	// Put the row once (review nil, first write wins), so the SECOND
	// PutVariant of the same hash is an identity replay the DO NOTHING
	// upsert ignores — the stored review stays NULL. That is the store's
	// documented contract, and it is exactly why the SERVICE computes the
	// report BEFORE the first PutVariant (or moves it through the guarded
	// transition afterwards).
	warnV := putReviewed(t, wsMain)
	warnV.Review, err = json.Marshal(warnReport())
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &warnV))
	dbRow, err = store.VariantByHash(ctx, wsMain, warnV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, dbRow.Status)
	assert.Empty(t, dbRow.Review,
		"identity replay must not overwrite the first row — the report is written pre-Put (service order) or via the transition")
	// A still-draft row can pick its report up through the draft no-op lane
	// (the replay leg of the guarded transition returns the DB row).
	got, err = store.ReviewAndPublish(ctx, wsMain, warnV.VariantHash,
		videoapp.VariantStatusDraft, dbRow.Review, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, got.Status)
	assert.Equal(t, warnV.ID, got.ID)

	// WARN + override reason → published AND the reason persists.
	warnOV := putReviewed(t, wsMain)
	warnJSON, err := json.Marshal(warnReport())
	require.NoError(t, err)
	got, err = store.ReviewAndPublish(ctx, wsMain, warnOV.VariantHash,
		videoapp.VariantStatusPublished, warnJSON, "accepted degradation for this campaign")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status)
	assert.Equal(t, "accepted degradation for this campaign", got.ReviewOverrideReason)
	dbRow, err = store.VariantByHash(ctx, wsMain, warnOV.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, dbRow.Status)
	assert.Equal(t, "accepted degradation for this campaign", dbRow.ReviewOverrideReason,
		"override reason must persist on the DB row")

	// Draft no-op verdict returns the stored row untouched.
	draftV := putReviewed(t, wsMain)
	got, err = store.ReviewAndPublish(ctx, wsMain, draftV.VariantHash,
		videoapp.VariantStatusDraft, nil, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusDraft, got.Status)
	assert.Equal(t, draftV.ID, got.ID)

	// Guard rails: unknown status refused; missing row is ErrNotFound; a
	// verdict can never overwrite a row that already carries a different
	// state; re-publishing a published row with the SAME report is the
	// idempotent replay and returns the DB row.
	_, err = store.ReviewAndPublish(ctx, wsMain, draftV.VariantHash, "frobnicate", nil, "")
	require.Error(t, err, "unknown transition status must be refused")
	_, err = store.ReviewAndPublish(ctx, wsMain, strings.Repeat("ab", 32),
		videoapp.VariantStatusPublished, passJSON, "")
	require.True(t, errors.Is(err, videoapp.ErrNotFound), "missing row must be not-found, got %v", err)
	_, err = store.ReviewAndPublish(ctx, wsMain, failV.VariantHash,
		videoapp.VariantStatusPublished, passJSON, "")
	require.Error(t, err, "a rejected row must not be moved to published by a second verdict")
	// Idempotent PASS replay over the already-published row: same report →
	// the DB row (status and ID re-read from the database).
	replayJSON, err := json.Marshal(passReport())
	require.NoError(t, err)
	got, err = store.ReviewAndPublish(ctx, wsMain, passV.VariantHash,
		videoapp.VariantStatusPublished, replayJSON, "")
	require.NoError(t, err)
	assert.Equal(t, passV.ID, got.ID, "idempotent replay returns the stored row identity")
	assert.Equal(t, videoapp.VariantStatusPublished, got.Status)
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

	passJSON, err := json.Marshal(videoapp.ReviewReport{
		SourceHash: vMain.SourceHash, VariantHash: vMain.VariantHash,
		Status: videoapp.ReviewPass, Checks: []videoapp.ReviewCheck{},
		Images: map[string]string{}, CreatedAt: time.Now(),
	})
	require.NoError(t, err)

	// Publish only in wsMain…
	got, err := store.ReviewAndPublish(ctx, wsMain, vMain.VariantHash,
		videoapp.VariantStatusPublished, passJSON, "")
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

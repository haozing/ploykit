package components

// Delivery-audit 2026-12-04 P1-03 DB lane (§9.2): the variant binding lists
// roundtrip through the 1014 jsonb columns, the migration's up/down/up keeps
// the schema functional, and legacy rows read back as zero bindings. DB-gated
// (TEST_DATABASE_URL) like the rest of this suite.

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// tableExistsPub reports whether a public-schema table exists (the migration
// assertions' table probe; a local twin of pg_store_test.go's closure).
func tableExistsPub(t *testing.T, pool *pgxpool.Pool, table string) bool {
	t.Helper()
	var exists bool
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists))
	return exists
}

// productMigrationsFS is the product migration chain as an fs.FS (the same
// dir the store tests bootstrap from; TestMigration1012UpDownUp builds its
// migrator with os.DirFS(productMigrationsDir) — identical shape here).
func productMigrationsFS() fs.FS {
	return os.DirFS(productMigrationsDir)
}

// fixtureBindings is the roundtrip's binding payload: one image binding and
// one font binding over the fixture workspace (the shapes Validate enforces).
func fixtureBindings(wsID string) ([]videoapp.NodeAssetBinding, []videoapp.NodeFontBinding) {
	assets := []videoapp.NodeAssetBinding{{
		AssetID: "bg",
		Key:     "video/" + wsID + "/nodes/" + strings.Repeat("aa", 32) + "/assets/bg.png",
		SHA256:  strings.Repeat("cc", 32),
	}}
	fonts := []videoapp.NodeFontBinding{{
		ArtifactFamily: "Brand Font",
		Key:            "video/" + wsID + "/nodes/" + strings.Repeat("aa", 32) + "/fonts/Brand_Font.woff2",
		Family:         "Brand_Font",
		Weight:         "700",
		SHA256:         strings.Repeat("dd", 32),
	}}
	return assets, fonts
}

// TestPGStore_VariantBindingsRoundtrip: the binding lists persist through
// PutVariant and read back field-faithful from Variant/VariantByHash, a
// legacy (pre-binding) row reads back as EMPTY lists (never nil-null), and
// returned slices are defensive copies.
func TestPGStore_VariantBindingsRoundtrip(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))

	bound, err := videoapp.DeriveVariant(src, fixtureStyle("bound"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	bound.BundleHash = strings.Repeat("aa", 32)
	bound.BundleBytesSHA256 = strings.Repeat("bb", 32)
	assets, fonts := fixtureBindings(wsMain)
	bound.Assets = assets
	bound.Fonts = fonts
	require.NoError(t, store.PutVariant(ctx, &bound))

	got, err := store.VariantByHash(ctx, wsMain, bound.VariantHash)
	require.NoError(t, err)
	require.Len(t, got.Assets, 1)
	assert.Equal(t, "bg", got.Assets[0].AssetID)
	assert.Equal(t, assets[0].Key, got.Assets[0].Key)
	assert.Equal(t, assets[0].SHA256, got.Assets[0].SHA256)
	require.Len(t, got.Fonts, 1)
	assert.Equal(t, "Brand Font", got.Fonts[0].ArtifactFamily)
	assert.Equal(t, "Brand_Font", got.Fonts[0].Family)
	assert.Equal(t, "700", got.Fonts[0].Weight)
	assert.Equal(t, fonts[0].Key, got.Fonts[0].Key)
	assert.Equal(t, fonts[0].SHA256, got.Fonts[0].SHA256)

	// by-ID read carries the same lists (one decoder, both queries).
	byID, err := store.Variant(ctx, wsMain, bound.ID)
	require.NoError(t, err)
	require.Len(t, byID.Assets, 1)
	require.Len(t, byID.Fonts, 1)

	// Defensive copies: mutating returned slices never touches stored data.
	got.Assets[0].AssetID = "mutated"
	got.Fonts[0].Family = "Mutated"
	reread, err := store.VariantByHash(ctx, wsMain, bound.VariantHash)
	require.NoError(t, err)
	assert.Equal(t, "bg", reread.Assets[0].AssetID)
	assert.Equal(t, "Brand_Font", reread.Fonts[0].Family)

	// Zero-binding row reads back as EMPTY lists (jsonb '[]' default — the
	// legacy row shape), never nil.
	plain, err := videoapp.DeriveVariant(src, fixtureStyle("plain"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &plain))
	plainGot, err := store.VariantByHash(ctx, wsMain, plain.VariantHash)
	require.NoError(t, err)
	assert.NotNil(t, plainGot.Assets, "assets must read back as an empty list, not nil")
	assert.NotNil(t, plainGot.Fonts, "fonts must read back as an empty list, not nil")
	assert.Empty(t, plainGot.Assets)
	assert.Empty(t, plainGot.Fonts)
}

// TestPGStore_VariantBindingTenantGate: the store boundary refuses a variant
// whose binding key escapes the row's workspace (the 400-family gate, not a
// silent cross-tenant write).
func TestPGStore_VariantBindingTenantGate(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	v, err := videoapp.DeriveVariant(src, fixtureStyle("crossed"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	v.BundleHash = strings.Repeat("aa", 32)
	v.BundleBytesSHA256 = strings.Repeat("bb", 32)
	assets, _ := fixtureBindings(wsMain)
	assets[0].Key = "video/ws-other/nodes/x/assets/bg.png" // foreign tenant key
	v.Assets = assets
	err = store.PutVariant(ctx, &v)
	require.Error(t, err, "a foreign-tenant binding key must be refused")
	require.Contains(t, err.Error(), "tenant boundary")
}

// TestMigration1014UpDownUp drives the REAL production rollback path over
// the 1014 columns: down two steps lands on 1013 (bindings gone, variant
// table intact), up again restores the columns and the store roundtrips
// through them. Same harness as TestMigration1012UpDownUp (full-stem keys,
// production-faithful).
func TestMigration1014UpDownUp(t *testing.T) {
	pool, wsMain := newRollbackEnv(t)
	ctx := context.Background()

	colExists := func(t *testing.T, col string) bool {
		t.Helper()
		var exists bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.columns
			  WHERE table_schema=current_schema() AND table_name='video_component_variant' AND column_name=$1)`, col).Scan(&exists))
		return exists
	}
	require.True(t, colExists(t, "assets"), "1014 up added the assets column")
	require.True(t, colExists(t, "fonts"), "1014 up added the fonts column")

	migrator := pgmigrate.New(pool, productMigrationsFS(), ".")

	// DOWN: roll back the 1015 review-report table and then 1014 (the chain
	// tip moved when r3 T3-13 added 1015). The variant table survives; the
	// binding columns go.
	rolled, err := migrator.Down(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, []string{"1015_video_review_report", "1014_video_variant_bindings"}, rolled)
	assert.False(t, colExists(t, "assets"))
	assert.False(t, colExists(t, "fonts"))
	assert.True(t, tableExistsPub(t, pool, "video_component_variant"), "down keeps the variant table")

	// UP again: the columns return and the schema is functional end to end.
	applied, err := migrator.Up(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"1014_video_variant_bindings", "1015_video_review_report"}, applied)
	require.True(t, colExists(t, "assets"))
	require.True(t, colExists(t, "fonts"))

	store := NewPGStore(pool)
	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	v, err := videoapp.DeriveVariant(src, fixtureStyle("postdown"), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	v.BundleHash = strings.Repeat("aa", 32)
	v.BundleBytesSHA256 = strings.Repeat("bb", 32)
	assets, fonts := fixtureBindings(wsMain)
	v.Assets = assets
	v.Fonts = fonts
	require.NoError(t, store.PutVariant(ctx, &v))
	got, err := store.VariantByHash(ctx, wsMain, v.VariantHash)
	require.NoError(t, err)
	require.Len(t, got.Assets, 1)
	require.Len(t, got.Fonts, 1, "post-up/down/up schema accepts and serves binding writes")
}

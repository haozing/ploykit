package videoapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Delivery audit P2-02: the unified catalog must aggregate ALL declaration
// sources (native six-pack + tovideo node pack + free-scene, injected by the
// composition root through the definitions func) and availability must reflect
// the FULL truth — review verdict and storage integrity, not just the status
// column and the non-goal capability list. These tests pin the cataloger
// contract; the composition-root declaration table itself is exercised in
// cmd/app (component_catalog wiring drift test).

// catalogDefs is the declaration provider double: the same shape the
// composition root injects (native + node + free-scene entries).
func catalogDefs() []ComponentDefinition {
	return []ComponentDefinition{
		{
			Ref:          "cover@1",
			Kind:         ComponentNative,
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"card":{"type":"object"}}}`),
			Variants:     json.RawMessage(`{"styles":["ink@1","midnight@1"],"viewports":["portrait","landscape"]}`),
			Capabilities: []string{"text", "text-metrics"},
		},
		{
			Ref:          "hero-title@1",
			Kind:         ComponentNode,
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"title":{},"subtitle":{}}}`),
			Variants:     json.RawMessage(`{"styles":["ink@1","midnight@1"],"viewports":["portrait","landscape"]}`),
			Capabilities: []string{"text", "text-metrics", "affine-transform"},
			Events:       []string{"enter", "complete"},
		},
		{
			Ref:          "character@1",
			Kind:         ComponentFreeScene,
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"svg":{},"frameCount":{},"name":{}}}`),
			Variants:     json.RawMessage(`{"styles":["ink@1"],"viewports":["portrait","landscape"]}`),
			Capabilities: []string{"text", "affine-transform"},
			Events:       []string{"enter"},
		},
	}
}

// reviewReportRaw marshals a review report in the exact shape the variant
// row records (mustMarshalReview output).
func reviewReportRaw(t *testing.T, status ReviewStatus, failing ...ReviewCheck) json.RawMessage {
	t.Helper()
	report := ReviewReport{
		Status:    status,
		Checks:    failing,
		Images:    map[string]string{},
		CreatedAt: time.Now(),
	}
	if status != ReviewFail {
		// A pass/warn report on a PUBLISHED row has passed its visual review
		// (delivery audit R-02): evidence + a conclusion bound to its digest.
		images := map[string]string{"contact-sheet": ReviewEvidenceKey("ws", EvidenceKindVariant, "vh", "contact-sheet")}
		hashes := map[string]string{"contact-sheet": nodeSHA256Hex([]byte("sheet"))}
		digest := EvidenceDigestOf(images, hashes)
		report.Images, report.ImageHashes, report.EvidenceDigest = images, hashes, digest
		report.Visual = &VisualVerdict{Decision: ReviewPass, Note: "reviewed", Reviewer: VisualReviewerHuman, Actor: "u1", EvidenceDigest: digest}
	}
	b, err := json.Marshal(report)
	require.NoError(t, err)
	return b
}

// withReview pins a review report on a catalog row.
func withReview(row CatalogVariantRow, raw json.RawMessage) CatalogVariantRow {
	row.Variant.Review = raw
	return row
}

// P2-02 原文要求：未编译的公开 Definition 必须可见 —— 声明注入后，没有
// 任何变体的定义也出现在目录里，available=false 且原因点名"尚未编译"，
// inputSchema/variants 声明元数据随条目带出。
func TestCatalogDeclaredDefinitionVisibleWithoutVariants(t *testing.T) {
	repo := &fakeListingRepo{rows: []CatalogVariantRow{
		// 一个无关变体，证明声明条目不是变体行的副产品。
		catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished),
	}}
	catalog := NewComponentCataloger(repo, catalogDefs)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)

	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	require.Len(t, entries, 3, "declared definitions must all be visible")

	// cover@1：纯声明、零变体 —— 未编译但必须可见。
	cover, ok := byRef["cover@1"]
	require.True(t, ok, "uncompiled declared definition must surface")
	require.Equal(t, ComponentNative, cover.Definition.Kind)
	require.False(t, cover.Available)
	require.Equal(t, "no verified variant compiled yet", cover.Reason)
	require.NotEmpty(t, cover.Definition.Variants, "declared variant metadata must travel in the entry")
	require.NotEmpty(t, cover.Definition.InputSchema)
	require.NotEmpty(t, cover.Definition.Capabilities)

	// character@1：free-scene 声明同样可见。
	sc, ok := byRef["character@1"]
	require.True(t, ok)
	require.Equal(t, ComponentFreeScene, sc.Definition.Kind)
	require.False(t, sc.Available)
	require.Equal(t, "no verified variant compiled yet", sc.Reason)
}

// 声明 + 变体的 join：声明条目吸收其变体行；无声明的变体行仍以孤儿条目
// 可见（不隐藏）。
func TestCatalogJoinsDeclarationWithVariantRows(t *testing.T) {
	repo := &fakeListingRepo{rows: []CatalogVariantRow{
		catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished),
		catalogRow("ws", "ghost@9", ComponentNode, VariantStatusPublished),
	}}
	catalog := NewComponentCataloger(repo, catalogDefs)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)

	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	require.Len(t, entries, 4, "3 declarations + 1 orphaned variant definition")

	joined := byRef["hero-title@1"]
	require.True(t, joined.Available)
	require.Len(t, joined.Variants, 1, "declared entry absorbs its variant rows")
	require.True(t, joined.Variants[0].Available)
	require.NotEmpty(t, joined.Variants[0].VariantID, "the catalog publishes the row id the Studio selects (T3-10)")
	require.Empty(t, joined.Reason)

	orphan := byRef["ghost@9"]
	require.True(t, orphan.Available)
	require.Empty(t, orphan.Definition.InputSchema, "orphan entries carry no declared metadata")
}

// review FAIL 的变体不可用，且原因带评审报告的失败点（P2-02：评审真值）。
func TestCatalogReviewFailVariantUnavailable(t *testing.T) {
	row := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	row = withReview(row, reviewReportRaw(t, ReviewFail, ReviewCheck{
		Code: "EVIDENCE_CONTACT_SHEET", Status: ReviewFail,
		Message: "contact sheet disagrees with the compiled bundle",
	}))
	repo := &fakeListingRepo{rows: []CatalogVariantRow{row}}
	catalog := NewComponentCataloger(repo, catalogDefs)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 3)
	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	entry := byRef["hero-title@1"]
	require.False(t, entry.Available)
	v := entry.Variants[0]
	require.False(t, v.Available)
	require.Equal(t, "fail", v.ReviewStatus)
	require.Contains(t, v.Reason, "review verdict fail")
	require.Contains(t, v.Reason, "contact sheet disagrees with the compiled bundle")
}

// review WARN 的变体可用但标注 warn；带 override 时原因写明。
func TestCatalogReviewWarnVariantAvailableButFlagged(t *testing.T) {
	warned := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	warned = withReview(warned, reviewReportRaw(t, ReviewWarn, ReviewCheck{
		Code: "CAPABILITY_DEGRADED", Status: ReviewWarn,
		Message: "compile degraded: font-x",
	}))
	warned.Variant.ReviewOverrideReason = "accepted-risk: badge font swap"
	repo := &fakeListingRepo{rows: []CatalogVariantRow{warned}}
	catalog := NewComponentCataloger(repo, catalogDefs)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 3)
	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	entry := byRef["hero-title@1"]
	require.True(t, entry.Available)
	v := entry.Variants[0]
	require.True(t, v.Available, "warn must not block availability")
	require.Equal(t, "warn", v.ReviewStatus)
	require.Contains(t, v.Reason, "accepted-risk: badge font swap")
}

// 存储完整性：manifest key 在存储中打不开 → 条目标注不可用；打得到 → 可用。
// nil store（未接线）不改变判定（该能力是 lazy 增强，不是硬依赖）。
func TestCatalogStorageIntegrityFlaggedOnManifest(t *testing.T) {
	missing := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	present := catalogRow("ws", "cover@1", ComponentNative, VariantStatusPublished)
	repo := &fakeListingRepo{rows: []CatalogVariantRow{missing, present}}
	store := &fakeManifestStore{objects: map[string][]byte{}}
	// 只有 present 的 artifact pair 在存储里。
	store.objects[present.Variant.ManifestKey] = []byte(`{"manifestVersion":"1"}`)
	store.objects[present.Variant.BundleKey] = []byte(`{"artifact":{"protocolVersion":"9"}}`)

	catalog := NewComponentCataloger(repo, nil).WithStore(store)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	bad := byRef["hero-title@1"]
	require.False(t, bad.Available, "manifest key must Open for an available variant")
	require.False(t, bad.Variants[0].Available)
	require.Contains(t, bad.Variants[0].Reason, "manifest unreadable in storage")

	good := byRef["cover@1"]
	require.True(t, good.Available, "an openable artifact pair keeps the variant available")
	require.Empty(t, good.Reason)
}

// 目录探测的是 pair 的两个对象（delivery audit r3，T3-01）：manifest 还在、
// bundle 被删的已发布行同样不可用——目录不能把一个加载不出 bundle 的变体
// 报成可用。探测只到 Open（存在性），不拉字节。
func TestCatalogStorageIntegrityFlaggedOnBundle(t *testing.T) {
	noBundle := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	repo := &fakeListingRepo{rows: []CatalogVariantRow{noBundle}}
	store := &fakeManifestStore{objects: map[string][]byte{}}
	store.objects[noBundle.Variant.ManifestKey] = []byte(`{"manifestVersion":"1"}`)

	catalog := NewComponentCataloger(repo, nil).WithStore(store)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.False(t, entries[0].Available)
	require.Contains(t, entries[0].Variants[0].Reason, "bundle unreadable in storage")

	// The object comes back (a repair): the line is available again.
	store.objects[noBundle.Variant.BundleKey] = []byte(`{"artifact":{"protocolVersion":"9"}}`)
	entries, err = catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.True(t, entries[0].Available)
}

// 已发布但行里没有任何 artifact key（缺 artifact）→ 不可用，即使 store
// 未接线（key 存在性是行级真值，不依赖存储）。manifest 与 bundle 任一缺失
// 都算：pair 少一半就没有可嵌入的东西。
func TestCatalogPublishedWithoutArtifactKeyUnavailable(t *testing.T) {
	for name, clear := range map[string]func(*ComponentVariant){
		"manifest key": func(v *ComponentVariant) { v.ManifestKey = "" },
		"bundle key":   func(v *ComponentVariant) { v.BundleKey = "" },
		"both":         func(v *ComponentVariant) { v.ManifestKey, v.BundleKey = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			row := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
			clear(&row.Variant)
			repo := &fakeListingRepo{rows: []CatalogVariantRow{row}}
			catalog := NewComponentCataloger(repo, nil)
			entries, err := catalog.Catalog(context.Background(), "ws")
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.False(t, entries[0].Available)
			require.Contains(t, entries[0].Variants[0].Reason, "no compiled artifact key")
		})
	}
}

// 面级接线：ComponentService.NewCataloger 必须把 definitions + store 带进
// 目录器（组合根唯一构造点，P2-02 的修正在此生效）。
func TestCatalogServiceFaceWiresDefinitionsAndStore(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	svc := NewComponentService(repo, nil, store, nil)
	catalog := svc.NewCataloger(catalogDefs)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 3, "declared definitions visible through the service face")
	for _, e := range entries {
		require.False(t, e.Available)
		require.Equal(t, "no verified variant compiled yet", e.Reason)
	}
}

// 损坏的 review 报告不得读成绿色 —— fail-closed（P2-02：目录不信任部分
// 真值，坏报告本身就是必须展示的真值）。
func TestCatalogCorruptReviewReportFailsClosed(t *testing.T) {
	row := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	row = withReview(row, json.RawMessage(`{"status":"pass","checks":[`))
	repo := &fakeListingRepo{rows: []CatalogVariantRow{row}}
	catalog := NewComponentCataloger(repo, nil)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.False(t, entries[0].Available)
	require.Contains(t, entries[0].Variants[0].Reason, "review report unreadable")
}

// delivery audit R-02: published alone is not "available" — a row published
// without a visual review (it predates the gate) is reported unusable, with
// the remedy, until a passing conclusion lands.
func TestCatalogPublishedWithoutVisualReviewUnavailable(t *testing.T) {
	row := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	row.Variant.Review = nil // pre-gate row: published, nobody ever looked
	repo := &fakeListingRepo{rows: []CatalogVariantRow{row}}
	catalog := NewComponentCataloger(repo, nil)
	entries, err := catalog.Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.False(t, entries[0].Available)
	v := entries[0].Variants[0]
	require.False(t, v.Available)
	require.Empty(t, v.VisualReview, "no conclusion exists")
	require.Contains(t, v.Reason, "without a visual review")
	require.Contains(t, v.Reason, "submit one")

	// A published row that FAILED its visual review is unusable too.
	failed := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	failed.Variant.Status = VariantStatusRejected
	repo = &fakeListingRepo{rows: []CatalogVariantRow{failed}}
	entries, err = NewComponentCataloger(repo, nil).Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.False(t, entries[0].Available)
	require.Contains(t, entries[0].Variants[0].Reason, "variant is rejected")
}

// The catalog card can show the conclusion and the accepted-risk reason.
func TestCatalogExposesVisualReviewAndOverrideReason(t *testing.T) {
	reviewed := catalogRow("ws", "hero-title@1", ComponentNode, VariantStatusPublished)
	warned := catalogRow("ws", "cover@1", ComponentNative, VariantStatusPublished)
	warned = withReview(warned, reviewReportRaw(t, ReviewWarn, ReviewCheck{
		Code: "CAPABILITY_DEGRADED", Status: ReviewWarn, Message: "compile degraded: font-x",
	}))
	warned.Variant.ReviewOverrideReason = "accepted-risk: badge font swap"
	repo := &fakeListingRepo{rows: []CatalogVariantRow{reviewed, warned}}
	entries, err := NewComponentCataloger(repo, nil).Catalog(context.Background(), "ws")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	byRef := map[string]CatalogEntry{}
	for _, e := range entries {
		byRef[e.Definition.Ref] = e
	}
	require.Equal(t, "pass", byRef["hero-title@1"].Variants[0].VisualReview)
	require.Empty(t, byRef["hero-title@1"].Variants[0].ReviewOverrideReason)
	warnLine := byRef["cover@1"].Variants[0]
	require.True(t, warnLine.Available)
	require.Equal(t, "pass", warnLine.VisualReview)
	require.Equal(t, "warn", warnLine.ReviewStatus)
	require.Equal(t, "accepted-risk: badge font swap", warnLine.ReviewOverrideReason)
}

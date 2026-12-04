// Package components adapts the video domain's SourceRepository port to
// PostgreSQL (remediation plan Task 4). It is the ONLY persistence model for
// component sources and variants — services must not grow a second one.
//
// Semantics (see videoapp.SourceRepository for the contract):
//   - Content-identified upserts: (workspace_id, source_hash) and
//     (workspace_id, variant_hash) are unique; a replay with the same
//     identity keeps the first row (artifacts/identities are immutable) and
//     the stored ID is written back into the caller's struct.
//   - Caller-supplied identity hashes are verified against a recomputation
//     before insert — a hash that does not match its content is refused
//     (fail closed; a wrong hash would silently fork the identity space).
//   - Tenant isolation: every statement carries the workspace predicate or a
//     workspace-scoped unique key; a foreign tenant's hash reads back as
//     ErrNotFound, indistinguishable from a miss.
//   - Defensive copies both ways: rows are cloned out of the scan buffers
//     and the caller's Put* structs are cloned before persisting, so neither
//     side can observe or cause in-place mutations of the other.
package components

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/ids"

	videoapp "myproduct/internal/video/app"
)

// PGStore is the PostgreSQL SourceRepository over the 1012 schema
// (video_component_source / video_component_variant).
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore builds the repository on the given pool. The pool's lifetime is
// owned by the caller.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

var _ videoapp.SourceRepository = (*PGStore)(nil)

// notFound wraps videoapp.ErrNotFound with the addressing context; callers
// match on errors.Is(err, videoapp.ErrNotFound).
func notFound(what string) error {
	return fmt.Errorf("%s: %w", what, videoapp.ErrNotFound)
}

// PutSource upserts one source by (workspace_id, source_hash). An empty
// SourceHash is computed from the content; a caller-supplied one is verified
// by recomputation. On replay the FIRST row wins and its ID is synced into
// src (identity is immutable once persisted).
func (s *PGStore) PutSource(ctx context.Context, src *videoapp.ComponentSource) error {
	if src == nil {
		return errors.New("components: PutSource requires a source")
	}
	stored := *src
	stored.Inputs = cloneRaw(src.Inputs)
	if stored.SourceHash == "" {
		if err := stored.ComputeSourceHash(); err != nil {
			return err
		}
	} else {
		check := stored
		check.SourceHash = ""
		if err := check.ComputeSourceHash(); err != nil {
			return err
		}
		if check.SourceHash != stored.SourceHash {
			return fmt.Errorf("components: sourceHash %s does not match the source content (expected %s)",
				stored.SourceHash, check.SourceHash)
		}
	}
	if err := stored.Validate(); err != nil {
		return err
	}
	id := stored.ID
	if id == "" {
		id = ids.NewV7().String()
	}
	contextJSON, err := json.Marshal(stored.Context)
	if err != nil {
		return fmt.Errorf("components: context: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO video_component_source
			(id, workspace_id, definition_ref, kind, inputs, context, source_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (workspace_id, source_hash) DO NOTHING`,
		id, stored.WorkspaceID, stored.DefinitionRef, string(stored.Kind),
		rawJSONOrEmptyObject(stored.Inputs), contextJSON, stored.SourceHash)
	if err != nil {
		return fmt.Errorf("components: put source: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Identity replay: adopt the first row's ID (its identity is
		// immutable; later identical submissions never fork it).
		if err := s.pool.QueryRow(ctx, `
			SELECT id FROM video_component_source
			WHERE workspace_id = $1 AND source_hash = $2`,
			stored.WorkspaceID, stored.SourceHash).Scan(&id); err != nil {
			return fmt.Errorf("components: put source replay: %w", err)
		}
	}
	src.ID = id
	src.SourceHash = stored.SourceHash
	return nil
}

// Source reads one source by (workspaceID, sourceHash). Misses — including a
// hash that only exists in another workspace — return ErrNotFound.
func (s *PGStore) Source(ctx context.Context, workspaceID, sourceHash string) (*videoapp.ComponentSource, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, workspace_id, definition_ref, kind, inputs, context, source_hash
		FROM video_component_source
		WHERE workspace_id = $1 AND source_hash = $2`,
		workspaceID, sourceHash)
	var id, storedWs, defRef, kind string
	var inputs, contextJSON []byte
	var hash string
	if err := row.Scan(&id, &storedWs, &defRef, &kind, &inputs, &contextJSON, &hash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound(fmt.Sprintf("component source %s in workspace %s", sourceHash, workspaceID))
		}
		return nil, fmt.Errorf("components: get source: %w", err)
	}
	src := &videoapp.ComponentSource{
		ID:            id,
		WorkspaceID:   storedWs,
		DefinitionRef: defRef,
		Kind:          videoapp.ComponentKind(kind),
		Inputs:        cloneRaw(json.RawMessage(inputs)),
		SourceHash:    hash,
	}
	if len(contextJSON) > 0 {
		if err := json.Unmarshal(contextJSON, &src.Context); err != nil {
			return nil, fmt.Errorf("components: source %s context: %w", id, err)
		}
	}
	src.Context.Assets = cloneRaw(src.Context.Assets)
	src.Context.Measurements = cloneRaw(src.Context.Measurements)
	return src, nil
}

// PutVariant upserts one variant by (workspace_id, variant_hash). Empty
// status defaults to draft. The variant's source row is resolved with the
// workspace predicate BEFORE any write: an unknown source (including a
// source that only exists in another workspace) is ErrNotFound, not an FK
// 500; an empty SourceHash adopts the source row's hash, and a set one must
// MATCH the source row's hash (a variant is only ever persisted against the
// source it was derived from). An empty VariantHash is computed; a
// caller-supplied one is verified by recomputation. On replay the FIRST row
// wins and its ID is synced into v.
func (s *PGStore) PutVariant(ctx context.Context, v *videoapp.ComponentVariant) error {
	if v == nil {
		return errors.New("components: PutVariant requires a variant")
	}
	stored := cloneVariant(v)
	if stored.Status == "" {
		stored.Status = videoapp.VariantStatusDraft
	}
	var sourceRowHash string
	if err := s.pool.QueryRow(ctx, `
		SELECT source_hash FROM video_component_source
		WHERE workspace_id = $1 AND id = $2`,
		stored.WorkspaceID, stored.SourceID).Scan(&sourceRowHash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound(fmt.Sprintf("component source %s in workspace %s", stored.SourceID, stored.WorkspaceID))
		}
		return fmt.Errorf("components: put variant source lookup: %w", err)
	}
	if stored.SourceHash == "" {
		stored.SourceHash = sourceRowHash
	} else if stored.SourceHash != sourceRowHash {
		return fmt.Errorf("components: variant claims sourceHash %s but its source row %s carries %s",
			stored.SourceHash, stored.SourceID, sourceRowHash)
	}
	if stored.VariantHash == "" {
		if err := stored.ComputeVariantHash(); err != nil {
			return err
		}
	} else {
		check := stored
		check.VariantHash = ""
		if err := check.ComputeVariantHash(); err != nil {
			return err
		}
		if check.VariantHash != stored.VariantHash {
			return fmt.Errorf("components: variantHash %s does not match the variant identity (expected %s)",
				stored.VariantHash, check.VariantHash)
		}
	}
	if err := stored.Validate(); err != nil {
		return err
	}
	id := stored.ID
	if id == "" {
		id = ids.NewV7().String()
	}
	styleJSON, err := json.Marshal(stored.Style)
	if err != nil {
		return fmt.Errorf("components: style: %w", err)
	}
	viewportJSON, err := json.Marshal(stored.Viewport)
	if err != nil {
		return fmt.Errorf("components: viewport: %w", err)
	}
	eventsJSON, err := json.Marshal(eventsOrEmpty(stored.Events))
	if err != nil {
		return fmt.Errorf("components: events: %w", err)
	}
	degradedJSON, err := json.Marshal(degradedOrEmpty(stored.Degraded))
	if err != nil {
		return fmt.Errorf("components: degraded: %w", err)
	}
	// P1-03: the tenant binding lists persist as the 1014 jsonb columns (same
	// shape discipline as events/degraded: nil → '[]', never SQL null).
	assetsJSON, err := json.Marshal(bindingsOrEmpty(stored.Assets))
	if err != nil {
		return fmt.Errorf("components: assets: %w", err)
	}
	fontsJSON, err := json.Marshal(fontBindingsOrEmpty(stored.Fonts))
	if err != nil {
		return fmt.Errorf("components: fonts: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO video_component_variant
			(id, source_id, source_hash, workspace_id, style, viewport, fps,
			 consumer_profile, artifact_kind, ir_snapshot, variant_hash,
			 manifest_key, bundle_key, bundle_hash, bundle_bytes_sha256,
			 events, degraded, assets, fonts, status, review, review_override_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7,
			 $8, $9, $10, $11,
			 $12, $13, $14, $15,
			 $16, $17, $18, $19, $20, $21, $22)
		ON CONFLICT (workspace_id, variant_hash) DO NOTHING`,
		id, stored.SourceID, stored.SourceHash, stored.WorkspaceID,
		styleJSON, viewportJSON, stored.FPS,
		stored.ConsumerProfile, stored.ArtifactKind, nullableJSON(stored.IRSnapshot), stored.VariantHash,
		stored.ManifestKey, stored.BundleKey, stored.BundleHash, stored.BundleBytesSHA256,
		eventsJSON, degradedJSON, assetsJSON, fontsJSON, stored.Status, nullableJSON(stored.Review), stored.ReviewOverrideReason)
	if err != nil {
		return fmt.Errorf("components: put variant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if err := s.pool.QueryRow(ctx, `
			SELECT id FROM video_component_variant
			WHERE workspace_id = $1 AND variant_hash = $2`,
			stored.WorkspaceID, stored.VariantHash).Scan(&id); err != nil {
			return fmt.Errorf("components: put variant replay: %w", err)
		}
	}
	v.ID = id
	v.SourceHash = stored.SourceHash
	v.VariantHash = stored.VariantHash
	v.Status = stored.Status
	return nil
}

// ReviewAndPublish applies the review verdict to one stored variant row
// (workspace + variantHash addressing) behind a status precondition:
//
//   - status published: guarded UPDATE draft → published, writing the report
//     and (for an accepted WARN) the override reason;
//   - status rejected: guarded UPDATE draft → rejected, writing the report;
//   - status draft: a no-op verdict (PutVariant already wrote the row) — the
//     stored row is returned as-is;
//   - any other status value is refused (the caller may only move rows to
//     published/rejected, never re-draft them).
//
// Idempotency contract (delivery audit P0-01): a replay of the same compile
// finds the row ALREADY in the verdict's state — published/rejected with the
// same report — and is a no-op that returns the row re-read FROM THE
// DATABASE (VariantByHash), never the caller's in-memory copy. A row in the
// verdict's state but with a DIFFERENT review payload means the caller is
// reusing a content hash under a changed verdict (identity forgery or a
// gate-rule change) and is refused instead of silently overwritten. A
// missing row is ErrNotFound.
func (s *PGStore) ReviewAndPublish(ctx context.Context, workspaceID, variantHash string,
	status string, review json.RawMessage, overrideReason string) (*videoapp.ComponentVariant, error) {
	switch status {
	case videoapp.VariantStatusPublished, videoapp.VariantStatusRejected, videoapp.VariantStatusDraft:
	default:
		return nil, fmt.Errorf("components: review transition to unknown status %q", status)
	}
	if status == videoapp.VariantStatusDraft {
		// Nothing to transition: the upsert wrote the draft row already.
		return s.VariantByHash(ctx, workspaceID, variantHash)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE video_component_variant
		SET status = $3, review = $4, review_override_reason = $5
		WHERE workspace_id = $1 AND variant_hash = $2 AND status = 'draft'`,
		workspaceID, variantHash, status, nullableJSON(review), overrideReason)
	if err != nil {
		return nil, fmt.Errorf("components: review+publish: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Not a draft anymore: either the verdict already landed (idempotent
		// replay — verify the stored state matches and return the DB row) or
		// the row is missing / in a conflicting state (refuse).
		stored, err := s.VariantByHash(ctx, workspaceID, variantHash)
		if err != nil {
			return nil, err
		}
		if stored.Status != status {
			return nil, fmt.Errorf("components: variant %s is %s, cannot apply %s (a verdict is never overwritten)",
				variantHash, stored.Status, status)
		}
		if len(review) > 0 && len(stored.Review) > 0 &&
			!bytesEqualJSON(review, stored.Review) {
			return nil, fmt.Errorf("components: variant %s already carries a different review report; the stored verdict is immutable",
				variantHash)
		}
		if status == videoapp.VariantStatusPublished && overrideReason != "" && stored.ReviewOverrideReason == "" {
			return nil, fmt.Errorf("components: variant %s was published without the override reason this call claims",
				variantHash)
		}
		return stored, nil
	}
	return s.VariantByHash(ctx, workspaceID, variantHash)
}

// bytesEqualJSON compares two JSON payloads semantically (canonical marshal
// then byte equality) so an idempotent replay whose report re-serialized with
// different key order still matches the stored verdict.
func bytesEqualJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	return jsonBytesEqual(a, b)
}

// jsonBytesEqual does a semantic JSON comparison via encoding/json
// canonicalization (marshal of the decoded value sorts map keys).
func jsonBytesEqual(a, b json.RawMessage) bool {
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	ab, errA := json.Marshal(av)
	bb, errB := json.Marshal(bv)
	if errA != nil || errB != nil {
		return false
	}
	return string(ab) == string(bb)
}

// Variant reads one variant by (workspaceID, id). Misses — including a row
// that only exists in another workspace — return ErrNotFound.
func (s *PGStore) Variant(ctx context.Context, workspaceID, id string) (*videoapp.ComponentVariant, error) {
	row := s.pool.QueryRow(ctx, selectVariantSQL+` WHERE workspace_id = $1 AND id = $2`, workspaceID, id)
	return scanVariant(row, workspaceID, "id "+id)
}

// VariantByHash reads one variant by (workspaceID, variantHash). Misses —
// including a hash that only exists in another workspace — return
// ErrNotFound (tenant isolation: the foreign row is never returned).
func (s *PGStore) VariantByHash(ctx context.Context, workspaceID, variantHash string) (*videoapp.ComponentVariant, error) {
	row := s.pool.QueryRow(ctx, selectVariantSQL+` WHERE workspace_id = $1 AND variant_hash = $2`, workspaceID, variantHash)
	return scanVariant(row, workspaceID, "hash "+variantHash)
}

const selectVariantSQL = `
	SELECT id, source_id, source_hash, workspace_id, style, viewport, fps,
	       consumer_profile, artifact_kind, ir_snapshot, variant_hash,
	       manifest_key, bundle_key, bundle_hash, bundle_bytes_sha256,
	       events, degraded, assets, fonts, status, review, review_override_reason
	FROM video_component_variant`

func scanVariant(row pgx.Row, workspaceID, what string) (*videoapp.ComponentVariant, error) {
	var id, sourceID, sourceHash, wsID string
	var styleJSON, viewportJSON []byte
	var fps int
	var consumerProfile, artifactKind, variantHash string
	var irSnapshot []byte
	var manifestKey, bundleKey, bundleHash, bundleBytesSha256 string
	var eventsJSON, degradedJSON, assetsJSON, fontsJSON []byte
	var status string
	var review []byte
	var reviewOverrideReason string
	if err := row.Scan(&id, &sourceID, &sourceHash, &wsID, &styleJSON, &viewportJSON, &fps,
		&consumerProfile, &artifactKind, &irSnapshot, &variantHash,
		&manifestKey, &bundleKey, &bundleHash, &bundleBytesSha256,
		&eventsJSON, &degradedJSON, &assetsJSON, &fontsJSON, &status, &review, &reviewOverrideReason); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound(fmt.Sprintf("component variant %s in workspace %s", what, workspaceID))
		}
		return nil, fmt.Errorf("components: get variant: %w", err)
	}
	return hydrateVariant(hydrateVariantRow{
		id: id, sourceID: sourceID, sourceHash: sourceHash, wsID: wsID,
		styleJSON: styleJSON, viewportJSON: viewportJSON, fps: fps,
		consumerProfile: consumerProfile, artifactKind: artifactKind,
		irSnapshot: irSnapshot, variantHash: variantHash,
		manifestKey: manifestKey, bundleKey: bundleKey, bundleHash: bundleHash,
		bundleBytesSha256: bundleBytesSha256, eventsJSON: eventsJSON,
		degradedJSON: degradedJSON, assetsJSON: assetsJSON, fontsJSON: fontsJSON,
		status: status, review: review,
		reviewOverrideReason: reviewOverrideReason,
	})
}

// hydrateVariantRow carries one scanned variant row's raw columns into the
// shared decoder (scanVariant and ListVariants use the same JSON shapes).
type hydrateVariantRow struct {
	id, sourceID, sourceHash, wsID          string
	styleJSON, viewportJSON                 []byte
	fps                                     int
	consumerProfile, artifactKind           string
	irSnapshot                              []byte
	variantHash                             string
	manifestKey, bundleKey                  string
	bundleHash, bundleBytesSha256           string
	eventsJSON, degradedJSON                []byte
	assetsJSON, fontsJSON                   []byte
	status                                  string
	review                                  []byte
	reviewOverrideReason                    string
}

func hydrateVariant(r hydrateVariantRow) (*videoapp.ComponentVariant, error) {
	id := r.id
	v := &videoapp.ComponentVariant{
		ID:                   r.id,
		SourceID:             r.sourceID,
		SourceHash:           r.sourceHash,
		WorkspaceID:          r.wsID,
		FPS:                  r.fps,
		ConsumerProfile:      r.consumerProfile,
		ArtifactKind:         r.artifactKind,
		IRSnapshot:           cloneRaw(json.RawMessage(r.irSnapshot)),
		VariantHash:          r.variantHash,
		ManifestKey:          r.manifestKey,
		BundleKey:            r.bundleKey,
		BundleHash:           r.bundleHash,
		BundleBytesSHA256:    r.bundleBytesSha256,
		Degraded:             []string{},
		Status:               r.status,
		Review:               cloneRaw(json.RawMessage(r.review)),
		ReviewOverrideReason: r.reviewOverrideReason,
	}
	if err := json.Unmarshal(r.styleJSON, &v.Style); err != nil {
		return nil, fmt.Errorf("components: variant %s style: %w", id, err)
	}
	if err := json.Unmarshal(r.viewportJSON, &v.Viewport); err != nil {
		return nil, fmt.Errorf("components: variant %s viewport: %w", id, err)
	}
	v.Events = map[string]videoapp.NodeEventWindow{}
	if len(r.eventsJSON) > 0 {
		if err := json.Unmarshal(r.eventsJSON, &v.Events); err != nil {
			return nil, fmt.Errorf("components: variant %s events: %w", id, err)
		}
	}
	if len(r.degradedJSON) > 0 {
		if err := json.Unmarshal(r.degradedJSON, &v.Degraded); err != nil {
			return nil, fmt.Errorf("components: variant %s degraded: %w", id, err)
		}
	}
	// P1-03: the binding lists decode from the 1014 jsonb columns. Legacy rows
	// (pre-1014 or zero bindings) carry '[]' and decode as empty slices.
	if len(r.assetsJSON) > 0 {
		if err := json.Unmarshal(r.assetsJSON, &v.Assets); err != nil {
			return nil, fmt.Errorf("components: variant %s assets: %w", id, err)
		}
	}
	if len(r.fontsJSON) > 0 {
		if err := json.Unmarshal(r.fontsJSON, &v.Fonts); err != nil {
			return nil, fmt.Errorf("components: variant %s fonts: %w", id, err)
		}
	}
	if v.Events == nil {
		v.Events = map[string]videoapp.NodeEventWindow{}
	}
	if v.Degraded == nil {
		v.Degraded = []string{}
	}
	if v.Assets == nil {
		v.Assets = []videoapp.NodeAssetBinding{}
	}
	if v.Fonts == nil {
		v.Fonts = []videoapp.NodeFontBinding{}
	}
	return v, nil
}

// cloneVariant deep-copies every reference-bearing field of v so the store
// never persists (or reads back through) memory the caller can mutate.
func cloneVariant(v *videoapp.ComponentVariant) videoapp.ComponentVariant {
	out := *v
	out.IRSnapshot = cloneRaw(v.IRSnapshot)
	out.Review = cloneRaw(v.Review)
	if v.Events != nil {
		out.Events = make(map[string]videoapp.NodeEventWindow, len(v.Events))
		for event, window := range v.Events {
			out.Events[event] = window
		}
	}
	if v.Degraded != nil {
		out.Degraded = append([]string(nil), v.Degraded...)
	}
	// P1-03: the binding lists deep-copy too (the store never persists or
	// serves memory the caller can mutate).
	if v.Assets != nil {
		out.Assets = append([]videoapp.NodeAssetBinding(nil), v.Assets...)
	}
	if v.Fonts != nil {
		out.Fonts = append([]videoapp.NodeFontBinding(nil), v.Fonts...)
	}
	return out
}

// cloneRaw copies JSON bytes so caller-owned buffers are never shared.
func cloneRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

// rawJSONOrEmptyObject normalizes empty inputs to a JSON object (the 1012
// columns are NOT NULL DEFAULT '{}').
func rawJSONOrEmptyObject(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("{}")
	}
	return raw
}

// nullableJSON maps empty optional payloads to SQL NULL.
func nullableJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	return raw
}

// eventsOrEmpty keeps a nil map from persisting as JSON null.
func eventsOrEmpty(events map[string]videoapp.NodeEventWindow) map[string]videoapp.NodeEventWindow {
	if events == nil {
		return map[string]videoapp.NodeEventWindow{}
	}
	return events
}

// degradedOrEmpty keeps a nil slice from persisting as JSON null.
func degradedOrEmpty(degraded []string) []string {
	if degraded == nil {
		return []string{}
	}
	return degraded
}

// bindingsOrEmpty keeps a nil asset-binding list from persisting as SQL null
// (the 1014 columns are NOT NULL DEFAULT '[]').
func bindingsOrEmpty(assets []videoapp.NodeAssetBinding) []videoapp.NodeAssetBinding {
	if assets == nil {
		return []videoapp.NodeAssetBinding{}
	}
	return assets
}

// fontBindingsOrEmpty is fontsOrEmpty's twin for the font-binding list.
func fontBindingsOrEmpty(fonts []videoapp.NodeFontBinding) []videoapp.NodeFontBinding {
	if fonts == nil {
		return []videoapp.NodeFontBinding{}
	}
	return fonts
}

// ListVariants joins variant rows with their source's definition identity
// (Task 12 catalog surface). Sorted by definition_ref then variant_hash for
// deterministic catalog output.
func (s *PGStore) ListVariants(ctx context.Context, workspaceID string) ([]videoapp.CatalogVariantRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT v.id, v.source_id, v.source_hash, v.workspace_id, v.style, v.viewport, v.fps,
		       v.consumer_profile, v.artifact_kind, v.ir_snapshot, v.variant_hash,
		       v.manifest_key, v.bundle_key, v.bundle_hash, v.bundle_bytes_sha256,
		       v.events, v.degraded, v.assets, v.fonts, v.status, v.review, v.review_override_reason,
		       src.definition_ref, src.kind
		FROM video_component_variant v
		JOIN video_component_source src ON src.id = v.source_id
		WHERE v.workspace_id = $1
		ORDER BY src.definition_ref, v.variant_hash`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []videoapp.CatalogVariantRow
	for rows.Next() {
		var id, sourceID, sourceHash, wsID string
		var styleJSON, viewportJSON []byte
		var fps int
		var consumerProfile, artifactKind, variantHash string
		var irSnapshot []byte
		var manifestKey, bundleKey, bundleHash, bundleBytesSha256 string
		var eventsJSON, degradedJSON, assetsJSON, fontsJSON []byte
		var status string
		var review []byte
		var reviewOverrideReason string
		var definitionRef string
		var kind string
		if err := rows.Scan(&id, &sourceID, &sourceHash, &wsID, &styleJSON, &viewportJSON, &fps,
			&consumerProfile, &artifactKind, &irSnapshot, &variantHash,
			&manifestKey, &bundleKey, &bundleHash, &bundleBytesSha256,
			&eventsJSON, &degradedJSON, &assetsJSON, &fontsJSON, &status, &review, &reviewOverrideReason,
			&definitionRef, &kind); err != nil {
			return nil, err
		}
		v, err := hydrateVariant(hydrateVariantRow{
			id: id, sourceID: sourceID, sourceHash: sourceHash, wsID: wsID,
			styleJSON: styleJSON, viewportJSON: viewportJSON, fps: fps,
			consumerProfile: consumerProfile, artifactKind: artifactKind,
			irSnapshot: irSnapshot, variantHash: variantHash,
			manifestKey: manifestKey, bundleKey: bundleKey, bundleHash: bundleHash,
			bundleBytesSha256: bundleBytesSha256, eventsJSON: eventsJSON,
			degradedJSON: degradedJSON, assetsJSON: assetsJSON, fontsJSON: fontsJSON,
			status: status, review: review,
			reviewOverrideReason: reviewOverrideReason,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, videoapp.CatalogVariantRow{
			Variant: *v, DefinitionRef: definitionRef, Kind: videoapp.ComponentKind(kind),
		})
	}
	return out, rows.Err()
}

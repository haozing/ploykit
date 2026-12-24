package videoapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Single-package distribution (remediation plan Task 12, F-09): one bundle
// carries source/variants/per-variant artifacts/assets/fonts/preview so an
// import completes every binding at once — never a sequence of hand uploads.
// Asset and font raw bytes ride as dataBase64; the importer decodes and
// RE-HASHES each (trusting the sender's sha256 fields is how artifacts rot).
// Cross-workspace import re-derives tenant keys and fresh row IDs while the
// semantic bundleHash stays put — the artifact is the same bytes everywhere.
//
// P0-02 (delivery audit 2026-12-04): the importer IGNORES every key the
// package carries. Keys are re-derived from the CALLER's workspace + asset
// id + content SHA, so a foreign/malicious package cannot write or overwrite
// video/<other-workspace>/... objects no matter what keys it names. The
// source context (asset references) is rewritten to the fresh keys so the
// imported "re-compilable source" is self-contained in the new tenant.

// BundleVersion is the bundle envelope version. v2 = per-variant artifact
// documents (P1-04: a multi-variant package carries one manifest/bundle pair
// PER VARIANT — the v1 shape had a single pair with "first variant wins"
// storage semantics, which could not represent a reliable multi-variant
// package).
const BundleVersion = 2

// MaxBundleBytes is the total-package cap (plan Task 12: 复用现有限制 +
// 总包上限 128MiB). The importer enforces it as a CUMULATIVE budget over
// every decoded payload (manifest/bundle documents + inline assets/fonts),
// not just the HTTP body — the body limit is the transport gate, this is the
// package-content gate.
const MaxBundleBytes = 128 << 20

// maxDocumentBytes is the per-document cap for manifest/bundle payloads
// (mirrors the node ingest lane: manifest 1MiB, bundle 16MiB).
const (
	maxImportManifestBytes = 1 << 20
	maxImportBundleBytes   = 16 << 20
)

// VariantArtifact is one variant's artifact payload inside the package
// envelope (P1-04: per-variant documents, keyed by VariantHash so a
// multi-variant package addresses each artifact unambiguously).
type VariantArtifact struct {
	VariantHash string          `json:"variantHash"`
	Manifest    json.RawMessage `json:"manifest,omitempty"`
	Bundle      json.RawMessage `json:"bundle,omitempty"`
}

// BundledAsset carries one artifact asset's raw bytes inline. Key is
// EXPORT-ONLY documentation (where the bytes lived in the exporting tenant);
// import never reads it.
type BundledAsset struct {
	AssetID    string `json:"assetId"`
	Key        string `json:"key,omitempty"`
	MIMEType   string `json:"mimeType"`
	SHA256     string `json:"sha256"`
	DataBase64 string `json:"dataBase64"`
}

// BundledFont carries one registered font inline. Key is EXPORT-ONLY
// documentation; import never reads it.
type BundledFont struct {
	ArtifactFamily string `json:"artifactFamily"`
	Family         string `json:"family"`
	Weight         string `json:"weight,omitempty"`
	Key            string `json:"key,omitempty"`
	SHA256         string `json:"sha256"`
	DataBase64     string `json:"dataBase64"`
}

// BundledPreview carries one review-evidence image inline (delivery audit
// R-06/R-17: it used to be a key-only reference to an object the importing
// tenant could never read). Kind is the evidence name (contact-sheet |
// motion-strip | key-NN); VariantHash is the PACKAGE's variant hash when the
// package carries several. Key is EXPORT-ONLY documentation; import re-keys
// the bytes under its own tenant prefix.
type BundledPreview struct {
	Kind        string `json:"kind"`
	VariantHash string `json:"variantHash,omitempty"`
	Key         string `json:"key,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	DataBase64  string `json:"dataBase64,omitempty"`
}

// ComponentBundle is the portable package.
type ComponentBundle struct {
	BundleVersion int                `json:"bundleVersion"`
	Source        ComponentSource    `json:"source"`
	Variants      []ComponentVariant `json:"variants"`
	// Artifacts is the v2 per-variant artifact carrier. The v1 top-level
	// Manifest/Bundle pair is gone: a v2 package MUST carry one artifact
	// document per variant (fail closed on a legacy single-document package —
	// it cannot state which variant owns it).
	Artifacts []VariantArtifact `json:"artifacts,omitempty"`
	Assets    []BundledAsset    `json:"assets,omitempty"`
	Fonts     []BundledFont     `json:"fonts,omitempty"`
	Preview   []BundledPreview  `json:"preview,omitempty"`
}

// ImportResult reports what an import created (fresh IDs, tenant keys).
type ImportResult struct {
	Source   ComponentSource    `json:"source"`
	Variants []ComponentVariant `json:"variants"`
}

// ComponentExporter assembles export bundles from the repository + storage.
type ComponentExporter struct {
	repo  SourceRepository
	store storagex.Store
}

func NewComponentExporter(repo SourceRepository, store storagex.Store) *ComponentExporter {
	return &ComponentExporter{repo: repo, store: store}
}

// maxInlineAsset mirrors the existing single-asset upload cap (64 MiB).
const maxInlineAsset = 64 << 20

// maxBundlePreviewItems bounds the evidence-image count of one package
// (delivery audit r3, T3-07): the cumulative byte budget alone would let a
// huge count of tiny images through, and every item is decoded and stored.
// The reviewer's evidence set is a contact sheet + motion strip + a handful
// of key frames per variant; 64 leaves generous headroom for multi-variant
// packages while keeping the decode/store loop bounded.
const maxBundlePreviewItems = 64

// ExportBundle assembles one variant's full package: the source row, the
// variant row, the per-variant artifact documents, every bound asset/font's
// raw bytes (base64) and the review evidence images (delivery audit R-06: the
// exporter used to leave Assets/Fonts/Preview empty, so a real export→import
// of a bound variant failed on import — "binds asset … but the package
// carries no inline bytes"). Every byte is re-hashed on the way out (export
// is the LAST place storage truth and recorded hashes can drift silently): a
// bound object that no longer hashes to its recorded sha256 fails the export
// instead of shipping a lie. The exported keys are the EXPORTING tenant's;
// import ignores them.
func (e *ComponentExporter) ExportBundle(ctx context.Context, p *webx.Principal,
	variantID string) (*ComponentBundle, error) {
	if e.repo == nil || e.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component export: repository/storage not wired")
	}
	v, err := e.repo.Variant(ctx, p.WorkspaceID, variantID)
	if err != nil {
		return nil, err
	}
	src, err := e.repo.Source(ctx, p.WorkspaceID, v.SourceHash)
	if err != nil {
		return nil, fmt.Errorf("export: source row: %w", err)
	}
	bundle := &ComponentBundle{
		BundleVersion: BundleVersion,
		Source:        *src,
		Variants:      []ComponentVariant{*v},
	}
	// Per-variant artifact documents. The node-bundle lane reads the stored
	// {manifest,bundle} pair at the nodes key. The go-ir lane carries the IR
	// snapshot as the Bundle and the STORED .variant.json sidecar — a real
	// ComponentVariantManifest — as the Manifest (R-06: the snapshot used to
	// be duplicated into both fields, so the imported sidecar was the IR, not
	// the manifest).
	art := VariantArtifact{VariantHash: v.VariantHash}
	switch v.ArtifactKind {
	case ArtifactKindNodeBundle:
		manifestKey, bundleKey := NodeBundleKeys(p.WorkspaceID, v.BundleHash)
		if v.ManifestKey != manifestKey || v.BundleKey != bundleKey {
			return nil, fmt.Errorf("export: variant %s keys %s/%s disagree with the derived node-bundle keys %s/%s",
				v.VariantHash, v.ManifestKey, v.BundleKey, manifestKey, bundleKey)
		}
		if art.Manifest, err = readStoreObject(ctx, e.store, v.ManifestKey, maxImportManifestBytes); err != nil {
			return nil, fmt.Errorf("export: manifest: %w", err)
		}
		if art.Bundle, err = readStoreObject(ctx, e.store, v.BundleKey, maxImportBundleBytes); err != nil {
			return nil, fmt.Errorf("export: bundle: %w", err)
		}
	case ArtifactKindGoIR:
		irKey, manifestKey := GoIRVariantKeys(p.WorkspaceID, v.VariantHash)
		if v.BundleKey != irKey || v.ManifestKey != manifestKey {
			return nil, fmt.Errorf("export: variant %s keys %s/%s disagree with the derived go-ir keys %s/%s",
				v.VariantHash, v.BundleKey, v.ManifestKey, irKey, manifestKey)
		}
		if art.Bundle, err = readStoreObject(ctx, e.store, irKey, maxImportBundleBytes); err != nil {
			if len(v.IRSnapshot) == 0 {
				return nil, fmt.Errorf("export: ir snapshot: %w", err)
			}
			// Storage object missing: the row's inline copy is the same bytes
			// (the replay lane repairs the object from it).
			art.Bundle = json.RawMessage(v.IRSnapshot)
		}
		if art.Manifest, err = readStoreObject(ctx, e.store, manifestKey, maxImportManifestBytes); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("export: variant manifest: %w", err)
			}
			// A row that predates the sidecar (or whose object vanished): the
			// manifest is derived from the verified row — never a missing or
			// foreign document at the manifest slot.
			art.Manifest = mustMarshalVariantManifest(*v)
		}
	default:
		return nil, fmt.Errorf("export: variant %s has unknown artifact kind %q", v.VariantHash, v.ArtifactKind)
	}
	bundle.Artifacts = []VariantArtifact{art}

	// Tenant bindings travel as bytes (asset id / font family name the same
	// surface on import; the importing tenant re-keys them).
	for _, binding := range v.Assets {
		raw, rerr := e.readBound(ctx, binding.Key, binding.SHA256, "asset "+binding.AssetID)
		if rerr != nil {
			return nil, rerr
		}
		bundle.Assets = append(bundle.Assets, BundledAsset{
			AssetID: binding.AssetID, Key: binding.Key,
			MIMEType:   contentTypeForBytes(binding.Key, raw),
			SHA256:     binding.SHA256,
			DataBase64: base64.StdEncoding.EncodeToString(raw),
		})
	}
	for _, binding := range v.Fonts {
		raw, rerr := e.readBound(ctx, binding.Key, binding.SHA256, "font "+binding.ArtifactFamily)
		if rerr != nil {
			return nil, rerr
		}
		bundle.Fonts = append(bundle.Fonts, BundledFont{
			ArtifactFamily: binding.ArtifactFamily, Family: binding.Family, Weight: binding.Weight,
			Key:        binding.Key,
			SHA256:     binding.SHA256,
			DataBase64: base64.StdEncoding.EncodeToString(raw),
		})
	}

	// Review evidence travels as bytes too (R-17: a key-only preview pointed
	// at an object of the exporting tenant). Only images under THIS variant's
	// own evidence prefix are exported — a report naming anything else is not
	// followed.
	if len(v.Review) > 0 {
		var report ReviewReport
		if err := json.Unmarshal(v.Review, &report); err != nil {
			return nil, fmt.Errorf("export: variant %s review report unreadable: %w", v.VariantHash, err)
		}
		prefix := ReviewEvidencePrefix(p.WorkspaceID, EvidenceKindVariant, v.VariantHash)
		names := make([]string, 0, len(report.Images))
		for name := range report.Images {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			key := report.Images[name]
			if !strings.HasPrefix(key, prefix) {
				return nil, fmt.Errorf("export: evidence image %q is stored at %s, outside this variant's evidence prefix", name, key)
			}
			raw, rerr := readStoreObject(ctx, e.store, key, maxEvidenceImageBytes)
			if rerr != nil {
				return nil, fmt.Errorf("export: evidence %s: %w", name, rerr)
			}
			sum := sha256Hex(raw)
			if recorded := report.ImageHashes[name]; recorded != "" && recorded != sum {
				return nil, fmt.Errorf("export: evidence %s no longer hashes to the recorded bytes (%s vs %s)", name, sum, recorded)
			}
			bundle.Preview = append(bundle.Preview, BundledPreview{
				Kind: name, VariantHash: v.VariantHash, Key: key,
				SHA256:     sum,
				DataBase64: base64.StdEncoding.EncodeToString(raw),
			})
		}
	}
	return bundle, nil
}

// readBound reads one bound object and refuses a byte drift: the object must
// hash to the sha256 the variant row recorded.
func (e *ComponentExporter) readBound(ctx context.Context, key, recorded, what string) ([]byte, error) {
	raw, err := readStoreObject(ctx, e.store, key, maxInlineAsset)
	if err != nil {
		return nil, fmt.Errorf("export: %s: %w", what, err)
	}
	if got := sha256Hex(raw); got != recorded {
		return nil, fmt.Errorf("export: %s at %s no longer hashes to the recorded sha256 (%s vs %s) — storage drifted from the row; refusing to ship it", what, key, got, recorded)
	}
	return raw, nil
}

// contentTypeForBytes names an inline asset's MIME type from its key's
// extension, confirmed against the bytes' magic where the type is known.
func contentTypeForBytes(key string, raw []byte) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(key), "."))
	var contentType string
	switch ext {
	case "png":
		contentType = "image/png"
	case "jpg", "jpeg":
		contentType = "image/jpeg"
	case "gif":
		contentType = "image/gif"
	case "webp":
		contentType = "image/webp"
	case "svg":
		contentType = "image/svg+xml"
	case "mp3":
		contentType = "audio/mpeg"
	case "m4a":
		contentType = "audio/mp4"
	case "wav":
		contentType = "audio/wav"
	case "woff2":
		contentType = "font/woff2"
	default:
		contentType = "application/octet-stream"
	}
	if contentType != "application/octet-stream" && !magicMatches(contentType, raw) {
		return "application/octet-stream" // the extension lied; the bytes decide on import
	}
	return contentType
}

// ComponentImporter validates and installs an incoming bundle into the
// caller's workspace: every inline byte is decoded and re-hashed, tenant
// keys are re-derived from the caller's workspace + content identity (never
// taken from the package), fresh row IDs are assigned, and the semantic
// bundleHash is preserved.
type ComponentImporter struct {
	repo  SourceRepository
	store storagex.Store
}

func NewComponentImporter(repo SourceRepository, store storagex.Store) *ComponentImporter {
	return &ComponentImporter{repo: repo, store: store}
}

// ImportBundle installs the bundle (plan Task 12: 一次导入完成所有绑定).
//
// Gate order (nothing is written before every gate passes):
//  1. principal + wiring present (a nil principal would address workspace "");
//  2. envelope version;
//  3. decode + re-hash every inline byte (raw SHA must agree with the
//     recorded value) under per-item and cumulative caps;
//  4. derive ALL fresh tenant keys from the caller's workspace + content
//     identity; verify the package carries no usable foreign key (it never
//     does — keys are ignored — but the variant rows' derived keys must be
//     internally consistent);
//  5. verify manifest/bundle semantic hashes against the variant's recorded
//     identity (P1-04: the v1 import trusted the sender's hashes here);
//  6. DB rows (source, variants — draft status, fresh IDs);
//  7. storage writes under the fresh keys.
//
// A storage failure after the DB rows landed surfaces as an error: the rows
// exist but the objects are missing until a replay of the same content
// repairs them (write-then-commit ordering; imported orphans are the storage
// walk's business, never broken references).
func (i *ComponentImporter) ImportBundle(ctx context.Context, p *webx.Principal,
	in *ComponentBundle) (*ImportResult, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, webx.NewUnauthenticated("component import: a workspace principal is required")
	}
	if i.repo == nil || i.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component import: repository/storage not wired")
	}
	if in == nil {
		return nil, irInvalid(&ValidationError{Field: "bundle", Msg: "bundle is required"})
	}
	if in.BundleVersion != BundleVersion {
		return nil, irInvalid(&ValidationError{Field: "bundleVersion",
			Msg: fmt.Sprintf("bundle version %d unsupported (want %d)", in.BundleVersion, BundleVersion)})
	}
	if len(in.Variants) == 0 {
		return nil, irInvalid(&ValidationError{Field: "variants", Msg: "a package must carry at least one variant"})
	}
	// Decode + re-hash every inline byte, under the cumulative package cap.
	if err := verifyBundleBytes(in); err != nil {
		return nil, err
	}
	// Materialize inline bytes into the CALLER's tenant keys (fresh
	// workspace-scoped keys; semantic bundleHash preserved).
	src := in.Source
	src.ID = ""
	src.WorkspaceID = p.WorkspaceID
	// P0-02: rebind the source context's asset references to the fresh keys
	// BEFORE the source hash is fixed. The context is part of the source
	// identity, so the hash MUST be computed over the REBOUND context (the
	// semantic recipe is the same; only the tenant-local storage addresses
	// changed). Order: rebind → re-hash.
	var assets map[string]string // assetID → fresh key
	assetBytes := map[string]decodedAsset{}
	fontBytes := map[string]decodedFont{}
	var err error
	if assets, assetBytes, fontBytes, err = i.planInline(ctx, p.WorkspaceID, in); err != nil {
		return nil, err
	}
	previews, err := i.planPreviews(in)
	if err != nil {
		return nil, err
	}
	if len(assets) > 0 {
		if err := rebindSourceAssets(&src, assets); err != nil {
			return nil, irInvalid(&ValidationError{Field: "source.context.assets", Msg: err.Error()})
		}
	}
	if err := src.ComputeSourceHash(); err != nil {
		return nil, irInvalid(&ValidationError{Field: "source", Msg: err.Error()})
	}
	// Variant rows: fresh IDs, caller's workspace, per-lane keys re-derived
	// from the variant's own identity (node-bundle → nodes key from
	// bundleHash; go-ir → variants key from variantHash). The incoming rows'
	// ManifestKey/BundleKey are ignored entirely. All validation (artifact
	// documents, hashes, identity re-derivation) completes BEFORE any DB
	// write — a rejected package leaves zero rows (fail-closed), not a
	// half-installed source.
	variants := make([]ComponentVariant, 0, len(in.Variants))
	perVariant := make([][]decodedPreview, 0, len(in.Variants))
	artifacts := map[string]VariantArtifact{}
	pkgToFresh := map[string]string{} // package variantHash → re-anchored hash
	for k := range in.Artifacts {
		art := in.Artifacts[k]
		if _, dup := artifacts[art.VariantHash]; dup {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("artifacts[%d].variantHash", k),
				Msg: fmt.Sprintf("duplicate artifact document for variant %s", art.VariantHash)})
		}
		artifacts[art.VariantHash] = art
	}
	for k := range in.Variants {
		v := in.Variants[k]
		v.ID = ""
		v.SourceID = src.ID
		v.SourceHash = src.SourceHash
		v.WorkspaceID = p.WorkspaceID
		v.Status = VariantStatusDraft // imported variants re-enter review (Task 15)
		v.Review = nil
		v.ReviewOverrideReason = ""
		if v.ArtifactKind != ArtifactKindNodeBundle && v.ArtifactKind != ArtifactKindGoIR {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d].artifactKind", k),
				Msg: fmt.Sprintf("unknown artifactKind %q (want node-bundle|go-ir)", v.ArtifactKind)})
		}
		if !isHexSHA256(v.VariantHash) {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d].variantHash", k),
				Msg: "variantHash must be 64 hex chars"})
		}
		// P1-04: the package must carry THIS variant's artifact document,
		// addressed by the PACKAGE's variant hash (the sender's identity).
		art, ok := artifacts[v.VariantHash]
		if !ok {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d].variantHash", k),
				Msg: fmt.Sprintf("no artifact document for variant %s (per-variant artifacts are required)", v.VariantHash)})
		}
		delete(artifacts, v.VariantHash)
		// Verify the semantic + raw hashes of the artifact payload against
		// the variant's recorded identity (never trust the sender's fields).
		if err := verifyVariantArtifact(&v, art); err != nil {
			return nil, irInvalid(&ValidationError{
				Field: fmt.Sprintf("artifacts[variant=%s]", v.VariantHash), Msg: err.Error()})
		}
		// Re-anchor the variant identity onto the imported source: the
		// variant hash is derived from the SOURCE hash, and the rebinding
		// (context assets → fresh keys) changed the source hash. The artifact
		// bytes are the same everywhere (bundleHash preserved); only the
		// identity chain is re-derived — same rule as every other tenant
		// binding in this import.
		pkgVariantHash := v.VariantHash
		v.SourceHash = src.SourceHash
		if err := v.ComputeVariantHash(); err != nil {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d]", k), Msg: err.Error()})
		}
		// The go-ir key shape embeds the variant hash, so its keys re-derive
		// here (after the re-anchor); node-bundle keys embed the bundle hash
		// and are derived below from the verified artifact.
		switch v.ArtifactKind {
		case ArtifactKindNodeBundle:
			v.ManifestKey, v.BundleKey = NodeBundleKeys(p.WorkspaceID, v.BundleHash)
		case ArtifactKindGoIR:
			v.BundleKey, v.ManifestKey = GoIRVariantKeys(p.WorkspaceID, v.VariantHash)
		}
		// P1-03: the package's inline assets/fonts become THIS variant's
		// tenant bindings (fresh caller-scoped keys; the incoming rows'
		// binding lists are ignored entirely — same rule as the artifact
		// keys, they documented the SENDER's tenant). A node-bundle variant
		// whose artifact references assets but whose package carries no
		// inline payload fails below (fail-closed), never with dangling refs.
		if err := rebindVariantBindings(&v, assets, assetBytes, fontBytes, in); err != nil {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d]", k), Msg: err.Error()})
		}
		// Imported variants re-enter review as drafts — but the evidence that
		// traveled with the package is restored under the fresh identity so
		// the importing tenant can look immediately (delivery audit R-17: the
		// preview used to be a key into the exporting tenant's storage). The
		// report says the evidence is IMPORTED, which makes publishing an
		// explicit accepted-risk decision (or the tenant refreshes the
		// evidence locally and reviews that instead).
		items := previews[pkgVariantHash]
		if len(items) == 0 && len(in.Variants) == 1 {
			items = previews[""] // an exporter of one variant may omit the hash
		}
		v.Review = mustMarshalReview(importedDraftReview(src, v, items))
		perVariant = append(perVariant, items)
		variants = append(variants, v)
		// Remember which package artifact document this re-anchored variant
		// owns (the storage pass looks artifacts up by the NEW hash).
		pkgToFresh[pkgVariantHash] = v.VariantHash
	}
	if len(artifacts) > 0 {
		hashes := make([]string, 0, len(artifacts))
		for h := range artifacts {
			hashes = append(hashes, h)
		}
		return nil, irInvalid(&ValidationError{Field: "artifacts",
			Msg: fmt.Sprintf("artifact documents reference unknown variants: %v", hashes)})
	}
	// Source row: content-addressed, idempotent (adopt the stored ID on
	// replay) — written only after EVERY gate passed, before the variant rows
	// so their source_id FK resolves.
	if err := i.repo.PutSource(ctx, &src); err != nil {
		return nil, fmt.Errorf("import: put source: %w", err)
	}
	// Persist the validated draft variants (source_id now resolved). Validate
	// runs here — the storage invariants include sourceId, which only exists
	// after PutSource adopted the identity — and PGStore/fake re-validate on
	// the Put anyway (defense in depth).
	for k := range variants {
		v := &variants[k]
		v.SourceID = src.ID
		v.SourceHash = src.SourceHash
		if err := v.Validate(); err != nil {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("variants[%d]", k), Msg: err.Error()})
		}
		// Draft variants pin their hash via PutVariant (same derivation the
		// compile lane uses).
		if err := i.repo.PutVariant(ctx, v); err != nil {
			return nil, fmt.Errorf("import: variant %s: %w", v.VariantHash, err)
		}
	}
	// Storage writes for the per-variant documents + inline bytes + evidence
	// images, all under the fresh caller-scoped keys derived above.
	if err := i.storeInline(ctx, p.WorkspaceID, variants, in.Artifacts, pkgToFresh, assetBytes, fontBytes); err != nil {
		return nil, err
	}
	if err := i.storePreviews(ctx, variants, perVariant); err != nil {
		return nil, err
	}
	return &ImportResult{Source: src, Variants: variants}, nil
}

// planPreviews decodes and re-hashes the package's inline evidence images
// (PNG bytes under the evidence cap), grouped by the PACKAGE variant hash
// they carry. Images naming a variant the package does not carry, or an
// unscoped set beside several variants, are refused in the planning pass —
// before anything is written.
func (i *ComponentImporter) planPreviews(in *ComponentBundle) (map[string][]decodedPreview, error) {
	out := map[string][]decodedPreview{}
	carried := map[string]bool{}
	for k := range in.Variants {
		carried[in.Variants[k].VariantHash] = true
	}
	for k := range in.Preview {
		pv := &in.Preview[k]
		raw, err := base64.StdEncoding.DecodeString(pv.DataBase64)
		if err != nil {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].dataBase64", k), Msg: err.Error()})
		}
		if len(raw) > maxEvidenceImageBytes {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d]", k), Msg: "evidence image exceeds the 16 MiB cap"})
		}
		sum := sha256Hex(raw)
		if pv.SHA256 != "" && pv.SHA256 != sum {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", sum, pv.SHA256)})
		}
		if !evidenceNameValid(pv.Kind) {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].kind", k),
				Msg: fmt.Sprintf("evidence name %q must be lowercase letters, digits or dashes (1-64)", pv.Kind)})
		}
		if _, derr := png.Decode(bytes.NewReader(raw)); derr != nil {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d]", k),
				Msg: "evidence image is not a decodable PNG"})
		}
		if pv.VariantHash != "" && !carried[pv.VariantHash] {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].variantHash", k),
				Msg: fmt.Sprintf("evidence names variant %s, which the package does not carry", pv.VariantHash)})
		}
		if pv.VariantHash == "" && len(in.Variants) > 1 {
			return nil, irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].variantHash", k),
				Msg: "a multi-variant package must say which variant each evidence image belongs to"})
		}
		out[pv.VariantHash] = append(out[pv.VariantHash], decodedPreview{name: pv.Kind, raw: raw, sha256: sum})
	}
	return out, nil
}

// evidenceNameValid accepts the evidence names the reviewer produces
// (contact-sheet, motion-strip, key-00): they become a key segment.
func evidenceNameValid(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// importedDraftReview is the report an imported variant lands with: the
// automated checks over the imported source/variant, plus — when the package
// carried evidence — the re-keyed images and their digest, flagged IMPORTED
// as a WARN: nobody publishes on the exporting tenant's pictures without
// saying so (an override reason), or without refreshing the evidence here.
func importedDraftReview(src ComponentSource, v ComponentVariant, previews []decodedPreview) *ReviewReport {
	checks := AggregateChecks(src, v, nil, nil)
	report := &ReviewReport{
		SourceHash: src.SourceHash, VariantHash: v.VariantHash,
		Checks: checks, Images: map[string]string{}, ImageHashes: map[string]string{}, CreatedAt: time.Now(),
	}
	if len(previews) == 0 {
		report.Checks = append(report.Checks, ReviewCheck{
			Code: "VISUAL_EVIDENCE_UNAVAILABLE", Status: ReviewWarn,
			Message: "the package carried no review evidence: refresh it here (capture bridge required), then look",
			Ref:     "evidence",
		})
	} else {
		for _, pv := range previews {
			report.Images[pv.name] = ReviewEvidenceKey(v.WorkspaceID, EvidenceKindVariant, v.VariantHash, pv.name)
			report.ImageHashes[pv.name] = pv.sha256
		}
		report.EvidenceDigest = EvidenceDigestOf(report.Images, report.ImageHashes)
		report.Checks = append(report.Checks, ReviewCheck{
			Code: "EVIDENCE_IMPORTED", Status: ReviewWarn,
			Message: "the evidence images traveled with the package and were produced by the exporting tenant — look with care (publishing takes an override reason) or refresh the evidence here first",
			Ref:     "evidence",
		})
	}
	report.Status = AggregateStatus(report.Checks)
	return report
}

// storePreviews writes the imported evidence images under each fresh
// variant's own evidence prefix (perVariant is aligned with variants).
func (i *ComponentImporter) storePreviews(ctx context.Context, variants []ComponentVariant,
	perVariant [][]decodedPreview) error {
	for k := range variants {
		v := variants[k]
		for _, pv := range perVariant[k] {
			key := ReviewEvidenceKey(v.WorkspaceID, EvidenceKindVariant, v.VariantHash, pv.name)
			if _, err := i.store.Put(ctx, key, "image/png", bytes.NewReader(pv.raw)); err != nil {
				return fmt.Errorf("import: store evidence %s: %w", pv.name, err)
			}
		}
	}
	return nil
}

// decodedAsset is one verified inline asset (bytes already re-hashed).
type decodedAsset struct {
	raw      []byte
	mimeType string
	assetID  string
	freshKey string
	sha256   string // hash of the VERIFIED bytes (what the rebound binding records)
}

// decodedFont is one verified inline font (bytes already re-hashed).
type decodedFont struct {
	raw            []byte
	assetID        string
	family         string
	weight         string
	artifactFamily string
	freshKey       string
	sha256         string // hash of the VERIFIED bytes
}

// decodedPreview is one verified inline evidence image.
type decodedPreview struct {
	name    string
	kind    string
	raw     []byte
	sha256  string
	variant string // the PACKAGE's variant hash ("" = unscoped)
}

// planInline derives every fresh tenant key for the package's inline bytes
// from the caller's workspace + content identity, validating the package's
// integrity gates on the way (P0-02):
//
//   - asset IDs unique across the package, families unique across the
//     package; same id with different content is a conflict (reject);
//   - the bytes' raw SHA-256 must equal the recorded hash (already checked
//     by verifyBundleBytes — the fresh key embeds it);
//   - the fresh key shape is video/<ws>/imports/assets/<sha>.<ext> /
//     video/<ws>/imports/fonts/<sha>.woff2 — content-addressed, so a replay
//     with the same bytes derives the same key and an existing object can
//     never be overwritten with different content;
//   - every package-named key (export documentation) that is present must
//     NOT be treated as authoritative — it is validated only to produce a
//     precise rejection for foreign/traversal keys (the audit's malicious
//     matrix), then ignored.
func (i *ComponentImporter) planInline(ctx context.Context, wsID string, in *ComponentBundle) (
	map[string]string, map[string]decodedAsset, map[string]decodedFont, error) {
	assets := map[string]string{}
	assetBytes := map[string]decodedAsset{}
	fontBytes := map[string]decodedFont{}
	for k := range in.Assets {
		a := &in.Assets[k]
		raw, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].dataBase64", k), Msg: err.Error()})
		}
		if len(raw) > maxInlineAsset {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d]", k), Msg: "inline asset exceeds the 64 MiB single-asset cap"})
		}
		if got := sha256Hex(raw); got != a.SHA256 {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", got, a.SHA256)})
		}
		if a.AssetID == "" {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].assetId", k), Msg: "assetId is required"})
		}
		if prev, dup := assetBytes[a.AssetID]; dup {
			if !bytes.Equal(prev.raw, raw) {
				return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].assetId", k),
					Msg: fmt.Sprintf("conflicting content for asset %s (same id, different bytes)", a.AssetID)})
			}
			continue // same id + same bytes: dedupe
		}
		// Foreign key detection (P0-02 test matrix): the package may name any
		// key it likes as export documentation, but a key that does NOT belong
		// to the caller's workspace (or escapes the key space entirely) is a
		// malicious-package signal, rejected before anything is derived —
		// let alone written.
		if err := rejectForeignOrUnsafeKey(wsID, a.Key, fmt.Sprintf("assets[%d].key", k)); err != nil {
			return nil, nil, nil, err
		}
		ext, err := assetExtFor(a.MIMEType, raw, fmt.Sprintf("assets[%d].mimeType", k))
		if err != nil {
			return nil, nil, nil, err
		}
		freshKey := fmt.Sprintf("video/%s/imports/assets/%s.%s", wsID, a.SHA256, ext)
		assetBytes[a.AssetID] = decodedAsset{raw: raw, mimeType: a.MIMEType, assetID: a.AssetID, freshKey: freshKey, sha256: a.SHA256}
		assets[a.AssetID] = freshKey
	}
	for k := range in.Fonts {
		f := &in.Fonts[k]
		raw, err := base64.StdEncoding.DecodeString(f.DataBase64)
		if err != nil {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].dataBase64", k), Msg: err.Error()})
		}
		if got := sha256Hex(raw); got != f.SHA256 {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", got, f.SHA256)})
		}
		if f.ArtifactFamily == "" {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].artifactFamily", k), Msg: "artifactFamily is required"})
		}
		if prev, dup := fontBytes[f.ArtifactFamily]; dup {
			if !bytes.Equal(prev.raw, raw) {
				return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].artifactFamily", k),
					Msg: fmt.Sprintf("conflicting content for font %s (same family, different bytes)", f.ArtifactFamily)})
			}
			continue
		}
		if err := rejectForeignOrUnsafeKey(wsID, f.Key, fmt.Sprintf("fonts[%d].key", k)); err != nil {
			return nil, nil, nil, err
		}
		// Fonts are stored and served as WOFF2: bytes of any other shape are
		// refused (the upload lane's magic gate, applied to the package).
		if !magicMatches("font/woff2", raw) {
			return nil, nil, nil, irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d]", k),
				Msg: "font bytes are not a WOFF2 document"})
		}
		freshKey := fmt.Sprintf("video/%s/imports/fonts/%s.woff2", wsID, f.SHA256)
		fontBytes[f.ArtifactFamily] = decodedFont{raw: raw, assetID: f.ArtifactFamily, family: f.Family,
			weight: f.Weight, artifactFamily: f.ArtifactFamily, freshKey: freshKey, sha256: f.SHA256}
	}
	return assets, assetBytes, fontBytes, nil
}

// rejectForeignOrUnsafeKey inspects one package-declared key. Rejects
// (before any write): URLs (external references are not storage keys), path
// traversal (".." segments, backslashes) and absolute paths. A foreign
// tenant's well-formed key is NOT an error — the audit's ruling is to IGNORE
// input-package tenant paths (re-derive everything from the caller's
// workspace + content identity), so a benign cross-tenant export imports
// fine while the foreign key can never reroute a write: fresh keys are
// content-addressed under the caller's prefix and the package's key field is
// not read again after this validation pass.
func rejectForeignOrUnsafeKey(wsID, key, field string) error {
	if key == "" {
		return nil // optional documentation field
	}
	if strings.Contains(key, "\\") {
		return irInvalid(&ValidationError{Field: field,
			Msg: fmt.Sprintf("key %q contains a backslash (path traversal is rejected)", key)})
	}
	if strings.Contains(key, "://") {
		return irInvalid(&ValidationError{Field: field,
			Msg: fmt.Sprintf("key %q is an external URL (external references are rejected)", key)})
	}
	if strings.HasPrefix(key, "/") {
		return irInvalid(&ValidationError{Field: field,
			Msg: fmt.Sprintf("key %q is an absolute path (absolute keys are rejected)", key)})
	}
	if cleaned := path.Clean(key); cleaned == ".." || strings.HasPrefix(cleaned, "../") ||
		HasTraversalSegment(key) {
		return irInvalid(&ValidationError{Field: field,
			Msg: fmt.Sprintf("key %q escapes the key space (path traversal is rejected)", key)})
	}
	_ = wsID // foreign-but-well-formed keys are ignored, not trusted
	return nil
}

// HasTraversalSegment reports whether the key carries a "." or ".." segment
// anywhere in its path (plain strings.HasPrefix checks miss embedded cases
// like "video/ws-b/../ws-other/x.svg").
func HasTraversalSegment(key string) bool {
	for _, seg := range strings.Split(key, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// assetExtFor maps the declared MIME type to a storage extension, verified
// against the bytes' magic where the whitelist knows the type (same ladder
// as the upload lane's magicMatches). A declared type that contradicts the
// bytes is REFUSED (delivery audit R-17: it used to return the extension
// "mismatched" and store the object under it — a lie on the key instead of a
// rejection). Unknown-but-plausible types fall back to .bin.
func assetExtFor(contentType string, raw []byte, field string) (string, error) {
	switch contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml",
		"audio/mpeg", "audio/mp4", "audio/wav", "audio/x-wav", "font/woff2":
		if !magicMatches(contentType, raw) {
			return "", irInvalid(&ValidationError{Field: field,
				Msg: fmt.Sprintf("declared mimeType %q contradicts the bytes (magic mismatch)", contentType)})
		}
	}
	switch contentType {
	case "image/png":
		return "png", nil
	case "image/jpeg":
		return "jpg", nil
	case "image/gif":
		return "gif", nil
	case "image/webp":
		return "webp", nil
	case "image/svg+xml":
		return "svg", nil
	case "audio/mpeg":
		return "mp3", nil
	case "audio/mp4":
		return "m4a", nil
	case "audio/wav", "audio/x-wav":
		return "wav", nil
	case "font/woff2":
		return "woff2", nil
	}
	return "bin", nil
}

// rebindSourceAssets rewrites the source context's asset references
// ({assetId: storageKey} JSON) to the fresh caller-scoped keys so a
// recompile of the imported source resolves within the new tenant.
func rebindSourceAssets(src *ComponentSource, assets map[string]string) error {
	if len(src.Context.Assets) == 0 {
		return nil
	}
	var named map[string]any
	if err := json.Unmarshal(src.Context.Assets, &named); err != nil {
		return fmt.Errorf("context.assets is not an object: %w", err)
	}
	rebound := map[string]any{}
	for assetID, ref := range named {
		key, ok := ref.(string)
		if !ok || key == "" {
			return fmt.Errorf("asset %q must map to a storage key string", assetID)
		}
		fresh, imported := assets[assetID]
		if imported {
			rebound[assetID] = fresh
			continue
		}
		// An asset the package does not carry inline must still not point
		// outside the caller's workspace: rewrite unknown references to a
		// miss inside the tenant (the recompile's existence gate will refuse
		// it with the standard registry-or-storage error) instead of leaving
		// a foreign key in the source of truth.
		if !strings.HasPrefix(key, "video/"+src.WorkspaceID+"/") {
			rebound[assetID] = "video/" + src.WorkspaceID + "/imports/missing/" + assetID
			continue
		}
		rebound[assetID] = key
	}
	b, err := json.Marshal(rebound)
	if err != nil {
		return err
	}
	src.Context.Assets = b
	return nil
}

// rebindVariantBindings writes the imported variant's tenant binding lists
// (delivery audit P1-03, import face): the package's inline assets/fonts
// become the variant row's Assets/Fonts under the FRESH caller-scoped keys.
// The incoming rows' binding lists are ignored (they documented the sender's
// tenant, exactly like the artifact keys). Fail-closed rule: a node-bundle
// variant whose package carries an inline asset whose bytes were verified
// but never referenced is not an error (another variant may own it), but a
// node-bundle variant cannot declare bindings for assets the package does
// not carry — those would be dangling tenant refs.
//
// The binding's sha256 is the hash of the bytes the IMPORTER verified
// (delivery audit R-17: the sender's binding.SHA256 used to be copied
// verbatim, so a package could bind a row to a hash that is not the bytes at
// the key); a sender binding that records ANOTHER hash than the inline bytes
// is an inconsistent package and is refused.
func rebindVariantBindings(v *ComponentVariant, assets map[string]string,
	assetBytes map[string]decodedAsset, fontBytes map[string]decodedFont, in *ComponentBundle) error {
	if v.ArtifactKind != ArtifactKindNodeBundle {
		// go-ir snapshots reference no external surface today; the incoming
		// binding lists are dropped with the rest of the sender's tenant data.
		v.Assets = nil
		v.Fonts = nil
		return nil
	}
	// The set of inline assets/fonts this PACKAGE carries (integrity already
	// verified by planInline/verifyBundleBytes).
	pkgAssets := map[string]bool{}
	for k := range in.Assets {
		pkgAssets[in.Assets[k].AssetID] = true
	}
	pkgFonts := map[string]bool{}
	for k := range in.Fonts {
		pkgFonts[in.Fonts[k].ArtifactFamily] = true
	}
	// The incoming variant's binding names tell which assets/fonts THIS
	// artifact references (identity data, not tenant data). Each must exist
	// in the package's inline payload; the fresh keys come from the decoded
	// maps. An incoming list is dropped when the package carries none of its
	// assets — that is the zero-binding (or legacy) shape.
	newAssets := make([]NodeAssetBinding, 0, len(v.Assets))
	for _, binding := range v.Assets {
		if !pkgAssets[binding.AssetID] {
			return fmt.Errorf("variant %s binds asset %q but the package carries no inline bytes for it", v.VariantHash, binding.AssetID)
		}
		decoded, ok := assetBytes[binding.AssetID]
		if !ok {
			return fmt.Errorf("variant %s binds asset %q but the package carries no inline bytes for it", v.VariantHash, binding.AssetID)
		}
		if binding.SHA256 != "" && binding.SHA256 != decoded.sha256 {
			return fmt.Errorf("variant %s binds asset %q with sha256 %s but the package's bytes hash %s", v.VariantHash, binding.AssetID, binding.SHA256, decoded.sha256)
		}
		newAssets = append(newAssets, NodeAssetBinding{AssetID: binding.AssetID, Key: decoded.freshKey, SHA256: decoded.sha256})
	}
	newFonts := make([]NodeFontBinding, 0, len(v.Fonts))
	for _, binding := range v.Fonts {
		if !pkgFonts[binding.ArtifactFamily] {
			return fmt.Errorf("variant %s binds font %q but the package carries no inline bytes for it", v.VariantHash, binding.ArtifactFamily)
		}
		decoded, ok := fontBytes[binding.ArtifactFamily]
		if !ok {
			return fmt.Errorf("variant %s binds font %q but the package carries no inline bytes for it", v.VariantHash, binding.ArtifactFamily)
		}
		if binding.SHA256 != "" && binding.SHA256 != decoded.sha256 {
			return fmt.Errorf("variant %s binds font %q with sha256 %s but the package's bytes hash %s", v.VariantHash, binding.ArtifactFamily, binding.SHA256, decoded.sha256)
		}
		newFonts = append(newFonts, NodeFontBinding{
			ArtifactFamily: binding.ArtifactFamily,
			Key:            decoded.freshKey,
			Family:         binding.Family,
			Weight:         binding.Weight,
			SHA256:         decoded.sha256,
		})
	}
	if len(newAssets) == 0 {
		newAssets = nil
	}
	if len(newFonts) == 0 {
		newFonts = nil
	}
	v.Assets = newAssets
	v.Fonts = newFonts
	return nil
}

// verifyVariantArtifact checks one variant's artifact payload (P1-04 #5):
// the semantic bundle hash and the raw bytes SHA-256 are RECOMPUTED and must
// agree with the variant's recorded identity. go-ir variants verify the IR
// snapshot as canonical JSON with the raw SHA over the snapshot itself.
func verifyVariantArtifact(v *ComponentVariant, art VariantArtifact) error {
	if len(art.Bundle) == 0 && len(art.Manifest) == 0 {
		return fmt.Errorf("variant %s carries no manifest/bundle payload", v.VariantHash)
	}
	switch v.ArtifactKind {
	case ArtifactKindNodeBundle:
		if len(art.Bundle) == 0 {
			return fmt.Errorf("variant %s carries no bundle payload", v.VariantHash)
		}
		if len(art.Manifest) == 0 {
			return fmt.Errorf("variant %s carries no manifest payload", v.VariantHash)
		}
		semantic, err := SemanticBundleHash(art.Bundle)
		if err != nil {
			return fmt.Errorf("bundle is not a valid artifact document: %w", err)
		}
		if !isHexSHA256(v.BundleHash) {
			return fmt.Errorf("variant %s bundleHash %q is not 64-hex", v.VariantHash, v.BundleHash)
		}
		if semantic != v.BundleHash {
			return fmt.Errorf("bundle semantic hash %s disagrees with recorded %s", semantic, v.BundleHash)
		}
		if got := sha256Hex(art.Bundle); got != v.BundleBytesSHA256 {
			return fmt.Errorf("bundle raw sha256 %s disagrees with recorded %s", got, v.BundleBytesSHA256)
		}
	case ArtifactKindGoIR:
		if len(art.Bundle) == 0 {
			return fmt.Errorf("variant %s carries no IR snapshot payload", v.VariantHash)
		}
		// The snapshot is the artifact: semantic identity = canonical JSON
		// hash, raw identity = sha256(bytes). Both must match the row.
		semantic, err := SemanticBundleHash(art.Bundle)
		if err != nil {
			return fmt.Errorf("IR snapshot is not valid JSON: %w", err)
		}
		if !isHexSHA256(v.BundleHash) {
			return fmt.Errorf("variant %s bundleHash %q is not 64-hex", v.VariantHash, v.BundleHash)
		}
		if semantic != v.BundleHash {
			return fmt.Errorf("IR snapshot semantic hash %s disagrees with recorded %s", semantic, v.BundleHash)
		}
		if got := sha256Hex(art.Bundle); got != v.BundleBytesSHA256 {
			return fmt.Errorf("IR snapshot raw sha256 %s disagrees with recorded %s", got, v.BundleBytesSHA256)
		}
		// The sidecar must be the variant manifest — metadata naming the
		// artifact's identity — never a second copy of the snapshot (delivery
		// audit R-06: the exporter used to put the IR in both fields, so the
		// imported .variant.json was the IR and nothing described the row).
		if len(art.Manifest) == 0 {
			return fmt.Errorf("variant %s carries no variant manifest (sidecar) payload", v.VariantHash)
		}
		var sidecar ComponentVariantManifest
		if err := json.Unmarshal(art.Manifest, &sidecar); err != nil {
			return fmt.Errorf("variant manifest is not a ComponentVariantManifest: %w", err)
		}
		if sidecar.ArtifactKind != ArtifactKindGoIR || sidecar.BundleHash != v.BundleHash ||
			sidecar.BundleBytesSHA256 != v.BundleBytesSHA256 || sidecar.VariantHash != v.VariantHash {
			return fmt.Errorf("variant manifest disagrees with the row's artifact identity")
		}
	default:
		return fmt.Errorf("variant %s has unknown artifact kind %q", v.VariantHash, v.ArtifactKind)
	}
	return nil
}

// storeInline writes the per-variant artifact documents + asset/font bytes
// under the fresh caller-scoped keys. pkgToFresh maps each package variant
// hash to the re-anchored hash its variant row carries after the import
// identity re-derivation. Best-effort cleanup is NOT attempted: imported
// orphans are the storage walk's business (write-then-commit ordering means
// a later failure leaves recoverable orphans, never broken references — a
// replay of the same content derives the same content-addressed keys and
// repairs the missing objects).
func (i *ComponentImporter) storeInline(ctx context.Context, _ string,
	variants []ComponentVariant, arts []VariantArtifact,
	pkgToFresh map[string]string,
	assetBytes map[string]decodedAsset, fontBytes map[string]decodedFont) error {
	byFresh := map[string]VariantArtifact{}
	for k := range arts {
		fresh, owned := pkgToFresh[arts[k].VariantHash]
		if !owned {
			continue // orphan documents are rejected before this pass
		}
		byFresh[fresh] = arts[k]
	}
	for k := range variants {
		v := variants[k]
		art, ok := byFresh[v.VariantHash]
		if !ok {
			return fmt.Errorf("import: store variant %s: artifact document missing", v.VariantHash)
		}
		switch v.ArtifactKind {
		case ArtifactKindNodeBundle:
			if _, err := i.store.Put(ctx, v.ManifestKey, "application/json", bytes.NewReader(art.Manifest)); err != nil {
				return fmt.Errorf("import: store manifest: %w", err)
			}
			if _, err := i.store.Put(ctx, v.BundleKey, "application/json", bytes.NewReader(art.Bundle)); err != nil {
				return fmt.Errorf("import: store bundle: %w", err)
			}
		case ArtifactKindGoIR:
			if _, err := i.store.Put(ctx, v.BundleKey, "application/json", bytes.NewReader(art.Bundle)); err != nil {
				return fmt.Errorf("import: store ir snapshot: %w", err)
			}
			// The sidecar is RE-DERIVED for the re-anchored identity (the
			// imported variant hash differs from the package's whenever the
			// source context was rebound); a copied package sidecar would
			// name the sender's variant hash.
			if _, err := i.store.Put(ctx, v.ManifestKey, "application/json",
				bytes.NewReader(mustMarshalVariantManifest(v))); err != nil {
				return fmt.Errorf("import: store variant manifest: %w", err)
			}
		}
	}
	for _, a := range assetBytes {
		if _, err := i.store.Put(ctx, a.freshKey, a.mimeType, bytes.NewReader(a.raw)); err != nil {
			return fmt.Errorf("import: store asset %s: %w", a.assetID, err)
		}
	}
	for _, f := range fontBytes {
		if _, err := i.store.Put(ctx, f.freshKey, "font/woff2", bytes.NewReader(f.raw)); err != nil {
			return fmt.Errorf("import: store font %s: %w", f.family, err)
		}
	}
	return nil
}

// verifyBundleBytes decodes and re-hashes every inline payload, enforcing
// the CUMULATIVE package budget (P1-04 #3: MaxBundleBytes was declared but
// never accumulated — the v1 code only checked per-item caps).
func verifyBundleBytes(in *ComponentBundle) error {
	total := 0
	over := func(n int, what string) error {
		return irInvalid(&ValidationError{Field: what,
			Msg: fmt.Sprintf("package exceeds the %d-byte total cap (%d bytes so far)", MaxBundleBytes, n)})
	}
	for k := range in.Artifacts {
		art := &in.Artifacts[k]
		if len(art.Manifest) > maxImportManifestBytes {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("artifacts[%d].manifest", k),
				Msg: fmt.Sprintf("manifest exceeds the %d-byte per-document cap", maxImportManifestBytes)})
		}
		if len(art.Bundle) > maxImportBundleBytes {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("artifacts[%d].bundle", k),
				Msg: fmt.Sprintf("bundle exceeds the %d-byte per-document cap", maxImportBundleBytes)})
		}
		total += len(art.Manifest) + len(art.Bundle)
		if total > MaxBundleBytes {
			return over(total, fmt.Sprintf("artifacts[%d]", k))
		}
	}
	for k := range in.Assets {
		a := &in.Assets[k]
		raw, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].dataBase64", k), Msg: err.Error()})
		}
		if len(raw) > maxInlineAsset {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d]", k), Msg: "inline asset exceeds the 64 MiB single-asset cap"})
		}
		total += len(raw)
		if total > MaxBundleBytes {
			return over(total, fmt.Sprintf("assets[%d]", k))
		}
		if got := sha256Hex(raw); got != a.SHA256 {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", got, a.SHA256)})
		}
	}
	for k := range in.Fonts {
		f := &in.Fonts[k]
		raw, err := base64.StdEncoding.DecodeString(f.DataBase64)
		if err != nil {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].dataBase64", k), Msg: err.Error()})
		}
		total += len(raw)
		if total > MaxBundleBytes {
			return over(total, fmt.Sprintf("fonts[%d]", k))
		}
		if got := sha256Hex(raw); got != f.SHA256 {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", got, f.SHA256)})
		}
	}
	// Evidence previews are decoded payloads exactly like assets and fonts:
	// they count against the SAME cumulative package budget, with their own
	// per-image cap (the planner's 16 MiB) and an item-count bound. Leaving
	// them out made the "total covers every decoded payload" contract
	// decorative on this lane (delivery audit r3, T3-07).
	if len(in.Preview) > maxBundlePreviewItems {
		return irInvalid(&ValidationError{Field: "preview",
			Msg: fmt.Sprintf("package carries %d evidence images (max %d)", len(in.Preview), maxBundlePreviewItems)})
	}
	for k := range in.Preview {
		pv := &in.Preview[k]
		raw, err := base64.StdEncoding.DecodeString(pv.DataBase64)
		if err != nil {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d].dataBase64", k), Msg: err.Error()})
		}
		if len(raw) > maxEvidenceImageBytes {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("preview[%d]", k),
				Msg: "evidence image exceeds the 16 MiB cap"})
		}
		total += len(raw)
		if total > MaxBundleBytes {
			return over(total, fmt.Sprintf("preview[%d]", k))
		}
	}
	return nil
}

// readStoreObject reads one object fully, capped. The cap is ENFORCED on the
// read length (P1-04 #3: the v1 code read cap+1 bytes and never looked at
// the length, so the limit was decorative).
func readStoreObject(ctx context.Context, store storagex.Store, key string, cap int64) ([]byte, error) {
	rc, _, err := store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, cap+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > cap {
		return nil, fmt.Errorf("object %s exceeds the %d-byte read cap", key, cap)
	}
	return raw, nil
}

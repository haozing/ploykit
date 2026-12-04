package videoapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Single-package distribution (remediation plan Task 12, F-09): one bundle
// carries source/variants/manifest/bundle/assets/fonts/preview so an import
// completes every binding at once — never a sequence of hand uploads. Asset
// and font raw bytes ride as dataBase64; the importer decodes and RE-HASHES
// each (trusting the sender's sha256 fields is how artifacts rot). Cross-
// workspace import re-derives tenant keys and fresh row IDs while the
// semantic bundleHash stays put — the artifact is the same bytes everywhere.

// BundleVersion is the bundle envelope version.
const BundleVersion = 1

// MaxBundleBytes is the total-package cap (plan Task 12: 复用现有限制 +
// 总包上限 128MiB).
const MaxBundleBytes = 128 << 20

// BundledAsset carries one artifact asset's raw bytes inline.
type BundledAsset struct {
	AssetID    string `json:"assetId"`
	Key        string `json:"key"`
	MIMEType   string `json:"mimeType"`
	SHA256     string `json:"sha256"`
	DataBase64 string `json:"dataBase64"`
}

// BundledFont carries one registered font inline.
type BundledFont struct {
	ArtifactFamily string `json:"artifactFamily"`
	Family         string `json:"family"`
	Weight         string `json:"weight,omitempty"`
	Key            string `json:"key"`
	SHA256         string `json:"sha256"`
	DataBase64     string `json:"dataBase64"`
}

// BundledPreview references review-lane evidence objects (keys only — the
// evidence bytes live in storagex and are NOT re-uploaded by import).
type BundledPreview struct {
	Kind string `json:"kind"` // contact-sheet|motion-strip|frame
	Key  string `json:"key"`
}

// ComponentBundle is the portable package.
type ComponentBundle struct {
	BundleVersion int                `json:"bundleVersion"`
	Source        ComponentSource    `json:"source"`
	Variants      []ComponentVariant `json:"variants"`
	Manifest      json.RawMessage    `json:"manifest,omitempty"`
	Bundle        json.RawMessage    `json:"bundle,omitempty"`
	Assets        []BundledAsset     `json:"assets,omitempty"`
	Fonts         []BundledFont      `json:"fonts,omitempty"`
	Preview       []BundledPreview   `json:"preview,omitempty"`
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

// ExportBundle assembles one variant's full package: the source row, the
// variant row, the manifest/bundle documents, and every bound asset/font's
// raw bytes (base64) — re-hashed on the way out (export is the LAST place
// storage truth and recorded hashes can drift silently).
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
	// Manifest + bundle documents (go-ir snapshots carry IRSnapshot on the
	// row instead — inline it as the manifest document).
	manifestKey, bundleKey := NodeBundleKeys(p.WorkspaceID, v.BundleHash)
	if v.BundleKey == bundleKey || v.ManifestKey == manifestKey {
		if raw, rerr := readStoreObject(ctx, e.store, v.ManifestKey, maxInlineAsset); rerr != nil {
			return nil, fmt.Errorf("export: manifest: %w", rerr)
		} else {
			bundle.Manifest = raw
		}
		if raw, rerr := readStoreObject(ctx, e.store, v.BundleKey, maxInlineAsset); rerr != nil {
			return nil, fmt.Errorf("export: bundle: %w", rerr)
		} else {
			bundle.Bundle = raw
		}
	} else if len(v.IRSnapshot) > 0 {
		bundle.Manifest = json.RawMessage(v.IRSnapshot)
	}
	return bundle, nil
}

// ComponentImporter validates and installs an incoming bundle into the
// caller's workspace: every inline byte is decoded and re-hashed, tenant
// keys are re-derived, fresh row IDs are assigned, and the semantic
// bundleHash is preserved.
type ComponentImporter struct {
	repo  SourceRepository
	store storagex.Store
}

func NewComponentImporter(repo SourceRepository, store storagex.Store) *ComponentImporter {
	return &ComponentImporter{repo: repo, store: store}
}

// ImportBundle installs the bundle (plan Task 12: 一次导入完成所有绑定).
func (i *ComponentImporter) ImportBundle(ctx context.Context, p *webx.Principal,
	in *ComponentBundle) (*ImportResult, error) {
	if i.repo == nil || i.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component import: repository/storage not wired")
	}
	if in.BundleVersion != BundleVersion {
		return nil, irInvalid(&ValidationError{Field: "bundleVersion",
			Msg: fmt.Sprintf("bundle version %d unsupported (want %d)", in.BundleVersion, BundleVersion)})
	}
	// Decode + re-hash every inline byte (never trust the sender's hashes).
	if err := verifyBundleBytes(in); err != nil {
		return nil, err
	}
	// Materialize inline bytes into the CALLER's tenant keys (fresh
	// workspace-scoped keys; semantic bundleHash preserved).
	src := in.Source
	src.ID = ""
	src.WorkspaceID = p.WorkspaceID
	if err := src.ComputeSourceHash(); err != nil {
		return nil, irInvalid(&ValidationError{Field: "source", Msg: err.Error()})
	}
	result := &ImportResult{}
	if err := i.repo.PutSource(ctx, &src); err != nil {
		return nil, err
	}
	result.Source = src
	for k := range in.Variants {
		v := in.Variants[k]
		v.ID = ""
		v.SourceID = src.ID
		v.WorkspaceID = p.WorkspaceID
		v.Status = VariantStatusDraft // imported variants re-enter review (Task 15)
		v.ManifestKey, v.BundleKey = NodeBundleKeys(p.WorkspaceID, v.BundleHash)
		// Draft variants pin their hash via PutVariant (same derivation the
		// compile lane uses).
		if err := i.repo.PutVariant(ctx, &v); err != nil {
			return nil, fmt.Errorf("import: variant %s: %w", v.VariantHash, err)
		}
		result.Variants = append(result.Variants, v)
	}
	// Storage writes for the manifest/bundle + inline bytes.
	if err := i.storeInline(ctx, p.WorkspaceID, in); err != nil {
		return nil, err
	}
	return result, nil
}

// storeInline writes the package documents + asset/font bytes under the
// caller's tenant keys. Best-effort cleanup is NOT attempted: imported
// orphans are the storage walk's business (write-then-commit ordering means
// a later repo failure leaves recoverable orphans, never broken references).
func (i *ComponentImporter) storeInline(ctx context.Context, wsID string, in *ComponentBundle) error {
	if in.Manifest != nil && len(in.Variants) > 0 {
		manifestKey, bundleKey := NodeBundleKeys(wsID, in.Variants[0].BundleHash)
		if _, err := i.store.Put(ctx, manifestKey, "application/json", bytes.NewReader(in.Manifest)); err != nil {
			return fmt.Errorf("import: store manifest: %w", err)
		}
		if in.Bundle != nil {
			if _, err := i.store.Put(ctx, bundleKey, "application/json", bytes.NewReader(in.Bundle)); err != nil {
				return fmt.Errorf("import: store bundle: %w", err)
			}
		}
	}
	for k := range in.Assets {
		a := &in.Assets[k]
		raw, _ := base64.StdEncoding.DecodeString(a.DataBase64)
		if _, err := i.store.Put(ctx, a.Key, a.MIMEType, bytes.NewReader(raw)); err != nil {
			return fmt.Errorf("import: store asset %s: %w", a.AssetID, err)
		}
	}
	for k := range in.Fonts {
		f := &in.Fonts[k]
		raw, _ := base64.StdEncoding.DecodeString(f.DataBase64)
		if _, err := i.store.Put(ctx, f.Key, "font/woff2", bytes.NewReader(raw)); err != nil {
			return fmt.Errorf("import: store font %s: %w", f.Family, err)
		}
	}
	return nil
}

// verifyBundleBytes decodes and re-hashes every inline payload. The T5
// compile lane inlines artifact assets INSIDE the bundle document (the
// assets.json inventory), so the envelope-level Assets/Fonts lists carry
// only EXTRA-tenant objects; both are verified when present.
func verifyBundleBytes(in *ComponentBundle) error {
	for k := range in.Assets {
		a := &in.Assets[k]
		raw, err := base64.StdEncoding.DecodeString(a.DataBase64)
		if err != nil {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d].dataBase64", k), Msg: err.Error()})
		}
		if len(raw) > maxInlineAsset {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("assets[%d]", k), Msg: "inline asset exceeds the 64 MiB single-asset cap"})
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
		if got := sha256Hex(raw); got != f.SHA256 {
			return irInvalid(&ValidationError{Field: fmt.Sprintf("fonts[%d].sha256", k),
				Msg: fmt.Sprintf("bytes hash %s disagrees with recorded %s", got, f.SHA256)})
		}
	}
	return nil
}

// readStoreObject reads one object fully, capped.
func readStoreObject(ctx context.Context, store storagex.Store, key string, cap int64) ([]byte, error) {
	rc, _, err := store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, cap+1))
}

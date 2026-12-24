package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// Component swaps on a SPEC-AUTHORED project (delivery audit R-14).
//
// Replace used to go through the generic Mutate: on a synced project that
// flipped the row to custom — the SceneSpec (the author truth) still named
// the OLD variant, the next Recompose put it back, and the author had to
// re-adopt the IR to recover. The spec is the truth, so a swap edits the
// spec: the instance's variantId changes and the scene is re-lowered in the
// same transaction — IR, spec and source hash move together and the row
// stays synced.

// ComponentMutator is the transactional component-swap port. *ProjectService
// satisfies it; a ProjectMutator double that does not keeps the IR-only path.
type ComponentMutator interface {
	ProjectMutator
	MutateComponent(ctx context.Context, p *webx.Principal, projectID string, expectedVersion *int,
		elementID, variantID string, fn func(ir *IR) error) (int, error)
}

// MutateComponent swaps the component behind elementID. On a synced project
// whose spec carries that instance, the swap is applied to the spec and the
// scene is re-lowered (one transaction, one version bump, status stays
// synced). Otherwise fn applies to the IR exactly as Mutate would.
func (s *ProjectService) MutateComponent(ctx context.Context, p *webx.Principal, projectID string,
	expectedVersion *int, elementID, variantID string, fn func(ir *IR) error) (int, error) {
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return 0, aerr
	}
	if !ok {
		return 0, ErrForbidden
	}
	if !uuidShape(projectID) {
		return 0, ErrProjectNotFound
	}
	newVersion, handled, err := s.swapInSpec(ctx, p, projectID, expectedVersion, elementID, variantID)
	if err != nil || handled {
		return newVersion, err
	}
	// The spec does not own this element (unsynced project, or a raw-IR
	// embed the spec never described): the IR-level swap, as before.
	newVersion, _, err = s.Mutate(ctx, p, projectID, expectedVersion, fn)
	return newVersion, err
}

// swapInSpec performs the spec-side swap. handled=false (err nil) means the
// spec is not the authority and the caller must mutate the IR directly.
func (s *ProjectService) swapInSpec(ctx context.Context, p *webx.Principal, projectID string,
	expectedVersion *int, elementID, variantID string) (newVersion int, handled bool, err error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx)

	var irJSON, specJSON []byte
	var version int
	var status string
	err = tx.QueryRow(ctx,
		`SELECT ir, version, source_status, scene_spec FROM video_project WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		projectID, p.WorkspaceID).Scan(&irJSON, &version, &status, &specJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, ErrProjectNotFound
	}
	if err != nil {
		return 0, false, err
	}
	if expectedVersion != nil && *expectedVersion != version {
		// The same auditable failure Mutate records for a conflict.
		if s.ports.Audit != nil {
			s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID,
				AuditMutationFailed, "video_project", projectID,
				map[string]any{"reason": "version_conflict",
					"expected": *expectedVersion, "current": version})
		}
		return 0, false, conflict(version)
	}
	if SourceStatus(status) != SourceSynced || len(specJSON) == 0 {
		return 0, false, nil
	}
	var stored SceneSpec
	if uerr := json.Unmarshal(specJSON, &stored); uerr != nil {
		return 0, false, fmt.Errorf("stored scene spec unreadable: %w", uerr)
	}
	// Canonical deep clone first: lowering never mutates the caller's spec
	// and the stored document stays canonical-normalised (RecomposeScene's
	// rule).
	clone, err := stored.Clone()
	if err != nil {
		return 0, false, irInvalid(&ValidationError{Field: "scene", Msg: err.Error()})
	}
	idx := -1
	for i := range clone.Components {
		if clone.Components[i].ID == elementID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, false, nil // a synced scene without this instance: a raw-IR embed
	}
	// Delivery audit r3, T3-04: the IR path's compatibility guard must hold
	// here too. The IR closure compares the EMBEDDED element's native
	// viewport with the target's; a spec instance carries no baked geometry —
	// the geometry its layout was authored against is the INCUMBENT
	// variant's compile identity. Re-lowering would silently adopt the
	// target's aspect/fps, so it is proven before lowering, under the same
	// project row lock.
	incumbentID := clone.Components[idx].VariantID
	if err := s.checkSwapCompatibility(ctx, p.WorkspaceID, elementID, incumbentID, variantID); err != nil {
		return 0, false, err
	}
	clone.Components[idx].VariantID = variantID
	clone.Components[idx].Raw = nil // a lineage-bearing instance replays its variant, never a legacy embed

	ir, err := s.lowerClone(ctx, clone, p.WorkspaceID)
	if err != nil {
		var verr *ValidationError
		if errors.As(err, &verr) {
			return 0, false, irInvalid(verr)
		}
		return 0, false, err
	}
	sourceHash := clone.Hash()
	if sourceHash == "" {
		return 0, false, irInvalid(&ValidationError{Field: "scene",
			Msg: "swapped scene spec is unhashable (non-finite element values)"})
	}
	clone.SourceHash = sourceHash
	if rerr := s.validateAssetRefs(ctx, p.WorkspaceID, projectID, ir); rerr != nil {
		return 0, false, rerr
	}
	ResolveAll(ir, PrevWordIndexes(ir))

	specBytes, err := json.Marshal(clone)
	if err != nil {
		return 0, false, err
	}
	err = tx.QueryRow(ctx,
		`UPDATE video_project
		 SET ir=$3, scene_spec=$4, source_hash=$5, source_status='synced',
		     version=version+1, updated_by=$6, updated_at=$7
		 WHERE id=$1 AND workspace_id=$2 RETURNING version`,
		projectID, p.WorkspaceID, irBytes(ir), specBytes, sourceHash, p.UserID, s.now()).Scan(&newVersion)
	if err != nil {
		return 0, false, err
	}
	if s.ports.Audit != nil {
		meta := map[string]any{"version": newVersion, "sourceHash": sourceHash, "origin": originOf(ctx),
			"component": elementID, "variantId": variantID}
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			"video.project.component_swapped", "video_project", projectID, meta); aerr != nil {
			return 0, false, aerr
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"project_id": projectID, "version": newVersion,
		"source_status": string(SourceSynced), "origin": originOf(ctx),
	})
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	if s.ports.Publish != nil {
		if perr := s.ports.Publish.BroadcastEvent(context.WithoutCancel(ctx), EventIRUpdated, payload, ids.NewV7().String()); perr != nil {
			s.log.Warn("component swap push failed", "project_id", projectID, "err", perr)
		}
	}
	return newVersion, true, nil
}

// checkSwapCompatibility proves a spec-authored swap keeps the compile
// identity its layout was authored against (delivery audit r3, T3-04). The
// IR path compares the embedded NodeRef's native viewport and fps with the
// target's manifest; a spec instance has no baked geometry, so the incumbent
// variant's row viewport/fps are the reference. A change of either is a
// SceneSpec recompile (reflow), never a swap — on BOTH paths, with the same
// error codes. An instance that names no incumbent (first fill through a
// variantId write) has nothing to compare against.
func (s *ProjectService) checkSwapCompatibility(ctx context.Context, ws, elementID, incumbentID, targetID string) error {
	if incumbentID == "" || incumbentID == targetID {
		return nil
	}
	repo, store := s.sceneVariantRepo(), s.sceneStore()
	if repo == nil || store == nil {
		return webx.NewError(503, "E_NOT_CONFIGURED", "component swap: variant repository or storage port not wired")
	}
	incumbent, err := repo.Variant(ctx, ws, incumbentID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return &ValidationError{Field: "components." + elementID + ".variantId",
				Msg: fmt.Sprintf("the instance names variant %s, which is not readable in this workspace; fix the spec before swapping", incumbentID)}
		}
		return fmt.Errorf("component swap: read incumbent variant: %w", err)
	}
	target, err := repo.Variant(ctx, ws, targetID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrVariantNotFound
		}
		return fmt.Errorf("component swap: read target variant: %w", err)
	}
	// The native viewport/fps the layout was authored against (the row's own
	// compile identity; bindings and manifests were verified at publish).
	if incumbent.Viewport.Width > 0 && incumbent.Viewport.Height > 0 {
		if target.Viewport != incumbent.Viewport {
			return webx.NewError(400, "E_VIDEO_VARIANT_VIEWPORT_MISMATCH",
				fmt.Sprintf("variant %s was compiled for %vx%v but the instance's variant %s is %vx%v; changing the aspect ratio is a SceneSpec recompile, not a swap",
					target.ID, target.Viewport.Width, target.Viewport.Height,
					incumbent.ID, incumbent.Viewport.Width, incumbent.Viewport.Height))
		}
	}
	if incumbent.FPS > 0 && target.FPS != incumbent.FPS {
		return webx.NewError(400, "E_VIDEO_VARIANT_FPS_MISMATCH",
			fmt.Sprintf("variant %s was compiled at %d fps but the instance's variant %s runs at %d; retime via SceneSpec recompile, not a swap",
				target.ID, target.FPS, incumbent.ID, incumbent.FPS))
	}
	return nil
}

// lowerClone lowers a scene spec with whatever registries are wired (the
// same choice RecomposeScene makes).
func (s *ProjectService) lowerClone(ctx context.Context, clone SceneSpec, ws string) (*IR, error) {
	opts := lowerOptions{motion: s.motionRecipes}
	if s.sceneElements != nil || s.sceneLayouts != nil {
		return LowerSceneOpts(ctx, clone, s.sceneElements, s.sceneLayouts, s.sceneVariantRepo(), ws, s.sceneStore(), opts)
	}
	return lowerScene(ctx, clone, s.sceneVariantRepo(), ws, s.sceneStore(), opts)
}

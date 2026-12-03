package videoapp

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// ctxBackground is the tests' context source (named to keep call sites short).
func ctxBackground() context.Context { return context.Background() }

// storagexObject aliases the platform object type for the local doubles.
type storagexObject = storagex.Object

// pgxTx aliases the transaction interface for the local doubles.
type pgxTx = pgx.Tx

// fakeComponentCompiler is the ComponentCompiler double for the service
// tests: it returns the plan-shaped CompiledVariant the tests pin, or a
// configured error.
type fakeComponentCompiler struct {
	called   bool
	compiled *CompiledVariant
	err      error
}

func (f *fakeComponentCompiler) Compile(_ context.Context, _ ComponentSource, _ StyleProfile,
	_ Viewport, _ int) (*CompiledVariant, error) {
	f.called = true
	if f.err != nil {
		return nil, f.err
	}
	return f.compiled, nil
}

// fakeSourceRepo is the in-memory SourceRepository double (per the
// component_registry.go contract: workspace-scoped, ErrNotFound on misses).
type fakeSourceRepo struct {
	sources  map[string]*ComponentSource // key: ws|hash
	variants map[string]*ComponentVariant // key: ws|hash
}

func newFakeSourceRepo() *fakeSourceRepo {
	return &fakeSourceRepo{
		sources:  map[string]*ComponentSource{},
		variants: map[string]*ComponentVariant{},
	}
}

func (r *fakeSourceRepo) PutSource(_ context.Context, src *ComponentSource) error {
	stored := *src
	if stored.SourceHash == "" {
		if err := stored.ComputeSourceHash(); err != nil {
			return err
		}
	}
	key := stored.WorkspaceID + "|" + stored.SourceHash
	if existing, ok := r.sources[key]; ok {
		src.ID = existing.ID
		return nil
	}
	if stored.ID == "" {
		stored.ID = "src-" + stored.SourceHash[:12]
	}
	r.sources[key] = &stored
	src.ID = stored.ID
	src.SourceHash = stored.SourceHash
	return nil
}

func (r *fakeSourceRepo) Source(_ context.Context, wsID, hash string) (*ComponentSource, error) {
	if src, ok := r.sources[wsID+"|"+hash]; ok {
		out := *src
		return &out, nil
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) PutVariant(_ context.Context, v *ComponentVariant) error {
	stored := *v
	if stored.VariantHash == "" {
		if err := stored.ComputeVariantHash(); err != nil {
			return err
		}
	}
	key := stored.WorkspaceID + "|" + stored.VariantHash
	if existing, ok := r.variants[key]; ok {
		v.ID = existing.ID
		return nil
	}
	if stored.ID == "" {
		stored.ID = "var-" + stored.VariantHash[:12]
	}
	if stored.SourceID == "" {
		return errors.New("fakeSourceRepo: sourceId required")
	}
	stored.Status = VariantStatusDraft
	r.variants[key] = &stored
	v.ID = stored.ID
	v.VariantHash = stored.VariantHash
	return nil
}

func (r *fakeSourceRepo) Variant(_ context.Context, wsID, id string) (*ComponentVariant, error) {
	for key, v := range r.variants {
		if strings.HasPrefix(key, wsID+"|") && v.ID == id {
			out := *v
			return &out, nil
		}
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) VariantByHash(_ context.Context, wsID, hash string) (*ComponentVariant, error) {
	if v, ok := r.variants[wsID+"|"+hash]; ok {
		out := *v
		return &out, nil
	}
	return nil, ErrNotFound
}

// recordingAuditor captures audit calls.
type recordingAuditor struct {
	actions []string
}

func (a *recordingAuditor) RecordTx(_ context.Context, _ pgx.Tx, _ *string, _, _, _, _ string, _ map[string]any) error {
	return nil
}

func (a *recordingAuditor) Record(_ context.Context, wsID *string, _ string, action, _, _ string, _ map[string]any) {
	_ = wsID
	a.actions = append(a.actions, action)
}

// noopStorageStore is a storagex.Store double that records keys.
type noopStorageStore struct {
	puts []string
}

func (s *noopStorageStore) Put(_ context.Context, key, _ string, _ io.Reader) (storagexObject, error) {
	s.puts = append(s.puts, key)
	return storagexObject{Key: key}, nil
}

func (s *noopStorageStore) Open(_ context.Context, _ string) (io.ReadCloser, storagexObject, error) {
	return nil, storagexObject{}, errors.New("noopStorageStore: Open not supported")
}

func (s *noopStorageStore) List(_ context.Context, _ string) ([]storagexObject, error) { return nil, nil }
func (s *noopStorageStore) Delete(_ context.Context, _ string) error                   { return nil }
func (s *noopStorageStore) DeleteMulti(_ context.Context, _ ...string) error           { return nil }
func (s *noopStorageStore) URL(key string) string                                      { return "/" + key }
func (s *noopStorageStore) Presign(_ context.Context, key string, _ time.Duration) (string, error) {
	return "/" + key, nil
}

func newComponentService(repo SourceRepository, compiler ComponentCompiler, store *noopStorageStore, audit *recordingAuditor) *ComponentService {
	return NewComponentService(repo, compiler, store, audit)
}

func TestCreateVariantUnavailableDegrades(t *testing.T) {
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		err: webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE", "compiler not configured"),
	}, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_COMPONENT_COMPILER_UNAVAILABLE" {
		t.Fatalf("want E_COMPONENT_COMPILER_UNAVAILABLE passthrough, got %v", err)
	}
}

// nodeComponentSource is the §22.1 native fixture switched to the node lane:
// same identity payload (the hash formulas are lane-agnostic), but the
// derived artifact kind is node-bundle, matching the fake compiler below.
func nodeComponentSource() ComponentSource {
	src := validComponentSource()
	src.Kind = ComponentNode
	src.SourceHash = "" // recompute for the changed kind
	return src
}

func TestCreateVariantPersistsSourceAndDraftVariant(t *testing.T) {
	repo := newFakeSourceRepo()
	// The fake compiler returns the identity the Go formulas derive from the
	// same inputs: the service must trust-but-verify via the double hash.
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	bundleHash := remediationNodeHash
	compiled := &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		BundleHash:    bundleHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	}
	compiler := &fakeComponentCompiler{compiled: compiled}
	store := &noopStorageStore{}
	audit := &recordingAuditor{}
	svc := newComponentService(repo, compiler, store, audit)
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}

	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if !compiler.called {
		t.Fatal("compiler was not invoked")
	}
	if out.ID == "" || out.VariantHash != derived.VariantHash {
		t.Fatalf("persisted variant identity mismatch: %+v", out)
	}
	if out.Status != VariantStatusDraft {
		t.Fatalf("variant must persist as draft (review gate is Task 15), got %q", out.Status)
	}
	if out.BundleHash != bundleHash || out.BundleKey == "" || out.ManifestKey == "" {
		t.Fatalf("variant must carry the compiled artifact keys: %+v", out)
	}
	// Asset registration: bundle + manifest written under the workspace prefix.
	if len(store.puts) != 2 {
		t.Fatalf("want bundle+manifest persisted to storage, got %v", store.puts)
	}
	for _, key := range store.puts {
		if !strings.HasPrefix(key, "video/"+src.WorkspaceID+"/") {
			t.Fatalf("storage key %s escapes the workspace prefix", key)
		}
	}
	// Audit: exactly one variant-created event.
	if len(audit.actions) != 1 || audit.actions[0] != AuditComponentVariantCreated {
		t.Fatalf("audit actions = %v, want [AuditComponentVariantCreated]", audit.actions)
	}
}

func TestCreateVariantIsIdempotent(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		SourceHash:    identity.SourceHash,
		VariantHash:   identity.VariantHash,
		BundleHash:    remediationNodeHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	}}
	svc := newComponentService(repo, compiler, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	first, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("first CreateVariant: %v", err)
	}
	second, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("second CreateVariant: %v", err)
	}
	if first.ID != second.ID || first.VariantHash != second.VariantHash {
		t.Fatalf("replay must reuse the persisted identity: %s vs %s", first.ID, second.ID)
	}
}

func TestCreateVariantRefusesForeignWorkspace(t *testing.T) {
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		compiled: &CompiledVariant{ArtifactKind: ArtifactKindNodeBundle},
	}, &noopStorageStore{}, &recordingAuditor{})
	// The principal acts in ws-b, but the source belongs to ws-components:
	// the service must refuse before any compile or write.
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b"}
	_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden for a cross-workspace source, got %v", err)
	}
}

func TestCreateVariantGoIRLaneRefusesUntilTask10(t *testing.T) {
	// Native sources take the go-ir lane: with a compiler that reports the
	// structured pending error, CreateVariant must surface it unchanged.
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		err: webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE",
			"native lowering lands with remediation Task 10 (SceneSpec)"),
	}, &noopStorageStore{}, &recordingAuditor{})
	src := validComponentSource() // kind = native (the go-ir lane)
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	_, err := svc.CreateVariant(ctxBackground(), p, src, midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_COMPONENT_COMPILER_UNAVAILABLE" {
		t.Fatalf("want the structured pending error, got %v", err)
	}
}

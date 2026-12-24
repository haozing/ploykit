package videoapp

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Synthesizer produces voice audio plus word-level timestamps (§4.10.1).
// A nil implementation in Ports means the degrade path (estimated words).
type Synthesizer interface {
	Synthesize(ctx context.Context, text, voice string, speed float64) (VoiceResult, error)
}

// VoiceResult is one successful synthesis. Words may be nil — a vendor that
// returns audio only leaves timing to the Aligner or the estimator. AudioKey
// is a storagex key; when the vendor returns inline bytes instead
// (AudioData), the service persists them via Ports.Store and fills the key.
type VoiceResult struct {
	AudioKey    string  `json:"audio_key"`
	DurationSec float64 `json:"duration_sec"`
	Words       []Word  `json:"words"`
	AudioData   []byte  `json:"-"`
}

// Aligner forces timestamps onto an already-uploaded audio track (WhisperX
// sidecar). Only the "existing audio" flow consumes it.
type Aligner interface {
	Align(ctx context.Context, audioKey, script string) ([]Word, error)
}

// RenderQueue is the dedicated river queue for video renders (§4.9.2:
// isolated from the events and schedule queues).
const RenderQueue = "video"

// RenderKind is the river job kind for RenderArgs.
const RenderKind = "video_render"

// RenderArgs is the river job payload for one render. Declared in app (not
// render) so the service can enqueue it and the worker can consume it without
// an import cycle. It implements river.JobArgs directly (Kind()) — embedding
// river.JobArgs leaves Kind empty, which panics inside river.AddWorker.
type RenderArgs struct {
	RenderID string `json:"render_id"`
}

func (RenderArgs) Kind() string { return RenderKind }

// Enqueuer submits river jobs inside the caller's transaction (adapter wraps
// river.InsertTx with the video queue defaults).
type Enqueuer interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args any, opts *river.InsertOpts) error
}

// Publisher pushes WS frames after commit (adapter wraps wsx broadcast on the
// "video" scope).
type Publisher interface {
	BroadcastEvent(ctx context.Context, event string, payload []byte, eventID string) error
}

// Auditor records audit entries; implementations prefer RecordTx so business
// write and audit live or die together (adapter wraps audit.Recorder).
type Auditor interface {
	RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any) error
	Record(ctx context.Context, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any)
}

// QuotaPort is the quota surface: combined plan+wallet admission (single
// idempotency key, single transaction) for render submission, combined
// release for failure/cancel/window compensation, a read-only wallet balance
// precheck, the read-only Remaining projection, and plan-code resolution for
// free/paid admission limits (adapter wraps quota.Service). Period and
// IsIdemReplay also ride this port (Task 17): the domain never imports the
// quota package — the period format and the idempotency-replay classification
// are quota concerns the adapter owns.
type QuotaPort interface {
	// ConsumeWithTx charges one unit inside the CALLER's transaction with a
	// client idempotency key (audit §4 P2/P7): the charge commits atomically
	// with the render row + river job. ErrIdemReplay = duplicate submission.
	//
	// Deprecated for SubmitRender (which uses ConsumeWithWalletTx); kept on
	// the port for pure-port compatibility and legacy callers.
	ConsumeWithTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, now time.Time, idemKey string) error
	// ReleaseTx releases one unit on the EXPLICIT consumption period inside
	// the caller's transaction (audit §4 P3): month-boundary safe, and the
	// release lands atomically with the terminal state write.
	ReleaseTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, period string) error
	// Release is the non-transactional fallback (pure-port mode / sweep).
	Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error
	// ConsumeWithWalletTx performs combined monthly plan + persistent wallet
	// admission in the CALLER's transaction (ADR 0020 §4.3 / ADR 0021 §3):
	// one idempotency key, plan_first policy, rollback-safe with the caller's
	// render row + lease + budget deduction.
	ConsumeWithWalletTx(ctx context.Context, tx pgx.Tx, req QuotaCombinedConsumeRequest) (QuotaCombinedConsumeResult, error)
	// ReleaseCombined reverses a combined admission identified by its
	// original idempotency key: plan share back to the original monthly
	// period, wallet share back to the original lots (ADR 0020 §4.3).
	ReleaseCombined(ctx context.Context, req QuotaCombinedReleaseRequest) (QuotaCombinedReleaseResult, error)
	// CreditBalance returns the read-only unexpired wallet balance for the
	// cheap admission precheck (never reserves or consumes).
	CreditBalance(ctx context.Context, workspaceID, quotaKey string, now time.Time) (QuotaCreditBalance, error)
	// PlanCode returns the workspace's current plan code so the product-side
	// 24h budget and DB lease limits can choose free vs paid defaults.
	PlanCode(ctx context.Context, workspaceID string) (string, error)
	// Remaining returns the read-only availability projection for key in the
	// workspace's current period (ADR 0021 §1): Available/Unlimited/Mode/
	// OverLimit/Exhausted/ResetsAt plus the base counters. It never reserves
	// or consumes quota, so video_validate can show the real remaining
	// allowance.
	Remaining(ctx context.Context, workspaceID, key string, now time.Time) (QuotaStatus, error)
	// Period formats the consumption period (e.g. "2026-01") the release
	// path must charge against — frozen on the row at submission.
	Period(now time.Time) string
	// IsIdemReplay reports whether a ConsumeWithTx error is the duplicate-
	// submission signal (the replay path returns the first render instead).
	IsIdemReplay(err error) bool
}

// Membership answers "may this user act in this workspace". Platform-admin
// exemption is wiring policy (MembershipImpl), not domain logic; the domain
// only calls the interface and checks Principal.IsPlatformAdmin itself.
//
// RoleOf exists because the MCP face builds its own principal from a PAT:
// unlike the REST face (where wsMW resolves the role into p.Role and
// authz.CanIn enforces the role matrix), a PAT principal carries no role at
// all. Without a role lookup the MCP surface could only check the PAT's
// declared scope, so a workspace member holding a write-scoped PAT could
// drive render-only and role-gated operations (delivery audit P1: REST 403
// vs MCP 200 on the same operation).
type Membership interface {
	IsMember(ctx context.Context, workspaceID, userID string) (bool, error)
	// RoleOf returns the caller's role in workspaceID. ok=false means "not a
	// member" (indistinguishable from a denial, matching IsMember).
	RoleOf(ctx context.Context, workspaceID, userID string) (role string, ok bool, err error)
}

// CapProbe reports whether the render capability is configured (adapter
// wraps capx.Available(); kept behind an interface so nothing here imports
// capx). False = E_NOT_CONFIGURED before any render row or quota spend.
type CapProbe interface {
	CapAvailable() bool
}

// Authorizer answers "does this principal hold this permission in the
// workspace it is acting in". The adapter wraps authz.Authorizer.CanIn, so
// the role matrix (built-in + custom per-workspace overrides) stays the one
// source of truth for what each role may do.
//
// This port exists for the MCP face. The REST face mounts authz.Require()
// behind wsMW, which resolves p.Role; the MCP face builds its own principal
// from a PAT (no role), so it must resolve the role itself and then ask the
// same authorizer instead of trusting the PAT's declared scope alone
// (delivery audit P1: member with a write-scoped PAT could drive render-only
// operations — REST 403 / MCP 200 on the same call).
type Authorizer interface {
	CanIn(ctx context.Context, p *webx.Principal, perm string) bool
}

// RenderCanceler is the user-facing render-cancel surface (plan Task 17):
// the adapters (REST handler / MCP tool) call this port instead of importing
// the render package. The implementation (render.NewCanceler) performs the
// DB CAS (queued|running → interrupted with the one-shot quota-release
// claim), fires the in-flight cancel registry and pushes the WS frame. The
// DB CAS is the cross-instance truth; the in-process registry only
// accelerates the stop.
type RenderCanceler interface {
	CancelByUser(ctx context.Context, workspaceID, renderID, userID string) (bool, error)
}

// ErrRenderNotCancellable is the contract shape for "this render cannot be
// canceled right now" (terminal, missing, or in another workspace) — 409
// E_VIDEO_RENDER_NOT_CANCELLABLE, defined in app so both faces answer with
// the same code without importing the render package.
var ErrRenderNotCancellable = webx.NewError(409, "E_VIDEO_RENDER_NOT_CANCELLABLE",
	"render is not queued/running (terminal, missing, or in another workspace)")

// ErrSnapshotUnwired is what the MCP snapshot/frame-extract tools return when
// no bridge instance was injected at all (nil Deps field).
var ErrSnapshotUnwired = errors.New("video snapshot: capture bridge not wired")

// ErrSnapshotNotConfigured is the capture capability's stable degradation
// signal (Task 17 moved the sentinel into app so the adapters can errors.Is
// against it WITHOUT importing the render package; render aliases it). It
// covers both "capx tag off / bridge nil" and "runtime inert (no Chrome)".
var ErrSnapshotNotConfigured = errors.New("video snapshot: capture capability not configured (build tag capx / no Chrome)")

// --- capture / extraction bridge contracts (plan Task 17) ---
//
// The MCP tools' "eyes" (single-frame snapshot, batch preview, encoded-output
// frame extraction) previously read package-level slots in the render
// package, forcing every adapter to import videorender. The contracts live
// here now (tag-free: no capx types), the render package provides the
// implementations (NewCapxSnapshotter / NewRuntimeFrameExtractor / MultiFor),
// and main injects the instances. The stub build simply leaves the Deps
// fields nil and the tools degrade to E_NOT_CONFIGURED — same observable
// behavior, no package-level state.

// SnapshotDoc is one snapshot job's inputs — everything needed to rebuild the
// projected document deterministically.
//
// CacheScope is the cache-identity component and MUST be unforgeable across
// tenants: callers pass "<workspace_id>/<project_id>/<version>". "" = uncached.
type SnapshotDoc struct {
	HTML       []byte
	TimelineID string
	CacheScope string
}

// SnapshotSpec is the capture geometry + timing (mirrors capx.FrameSpec
// without the import).
type SnapshotSpec struct {
	Width, Height int
	FPS           int
	// Frame is the 0-based target frame (caller already clamped to
	// [0, DurationFrames-1]).
	Frame          int
	DurationFrames int
	// Scale is the output bitmap scale (freefilm P0-6): Width/Height stay the
	// CANVAS, the PNG comes back scaled. 0 = 1:1.
	Scale float64
}

// SnapshotResult is one captured frame. Cached is set by the cache layer on
// a hit.
type SnapshotResult struct {
	PNG            []byte
	Width, Height  int
	Frame          int
	DurationFrames int
	Cached         bool
}

// Snapshotter captures one frame of a projected document (the agent's "eyes"
// for the video studio). The content-keyed cache is an implementation detail
// of the capx bridge; a nil implementation in Deps = capture offline.
type Snapshotter interface {
	Snapshot(ctx context.Context, doc SnapshotDoc, spec SnapshotSpec) (*SnapshotResult, error)
}

// SnapshotMulti renders MANY frames of ONE projected document in a single
// pass: the document projection and the browser page are paid once, the
// per-frame seek is the only per-frame cost. Results come back in the SAME
// order as the frames argument; cached true marks frames served from the
// capture cache. Implementations may fall back to per-frame Snapshot calls —
// the semantics are identical because frame N's pixels depend only on
// (doc, spec, N).
type SnapshotMulti interface {
	SnapshotMulti(ctx context.Context, doc SnapshotDoc, base SnapshotSpec, frames []int) ([]SnapshotResult, error)
}

// MultiFor returns the multi-frame path of a bridge: the capx build's
// snapshotter implements SnapshotMulti natively; anything else (tests,
// exotic bridges) gets the generic loop fallback. nil → nil (the tool
// degrades identically).
func MultiFor(snap Snapshotter) SnapshotMulti {
	switch v := snap.(type) {
	case nil:
		return nil
	case SnapshotMulti:
		return v
	default:
		return loopMultiSnapshotter{snap: v}
	}
}

// loopMultiSnapshotter is the universal fallback: N independent Snapshot
// calls (same pixels, more browser sessions).
type loopMultiSnapshotter struct{ snap Snapshotter }

func (l loopMultiSnapshotter) SnapshotMulti(ctx context.Context, doc SnapshotDoc, base SnapshotSpec, frames []int) ([]SnapshotResult, error) {
	out := make([]SnapshotResult, 0, len(frames))
	for _, f := range frames {
		spec := base
		spec.Frame = f
		res, err := l.snap.Snapshot(ctx, doc, spec)
		if err != nil {
			return nil, err
		}
		out = append(out, *res)
	}
	return out, nil
}

// FrameExtractor pulls one lossless PNG frame at sec seconds out of an
// encoded video FILE (the agent's eye on the real encoded output — IR
// snapshots show the projected document, this sees the encoder's work:
// burned/soft subtitles, muxing, compression artifacts). Implementations
// pipe ffmpeg stdout into memory; nothing touches disk.
type FrameExtractor interface {
	ExtractFrame(ctx context.Context, videoPath string, sec float64) ([]byte, error)
}

// Ports is the full injection surface of the domain (§4.3, plus Store for
// asset persistence and Cap for the render gate — both documented
// deviations).
type Ports struct {
	Synth      Synthesizer // nil = degrade to estimated words
	Aligner    Aligner     // nil = degrade
	Enqueue    Enqueuer    // river InsertTx
	Publish    Publisher   // wsx broadcast
	Audit      Auditor     // audit recorder
	Quota      QuotaPort   // consume/release
	Membership Membership  // (ws, user) → bool, plus the role lookup
	Store      storagex.Store
	Cap        CapProbe
	// Authz enforces the workspace role matrix (authz.CanIn). nil = the MCP
	// face only checks PAT scope (pure-port tests); production always wires it.
	Authz Authorizer
}

package render

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	videoapp "myproduct/internal/video/app"
)

// QuotaReleaser is the compensation port (adapter wraps quota.Service).
type QuotaReleaser interface {
	Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error
}

// quotaKeyAlias re-exports the app quota key (single source of truth).
const quotaKeyAlias = videoapp.QuotaKey

func jsonUnmarshal(b []byte, into any) error { return json.Unmarshal(b, into) }

// storagexStore aliases the store interface for the pipeline files.
type storagexStore = storagex.Store

// --- snapshot bridge (video_snapshot_frame MCP tool) ---
//
// tools.go 是无标签文件，不能 import platform/capx（chromedp 依赖树只在
// capx 标签下编译）。单帧截图与整片渲染走同一条 build-tag 隔离模式：
// 这里声明桥接接口与数据类型，stub 构建返回 ErrSnapshotNotConfigured，
// capx 构建在 snapshot.go 里实现真实捕获。工具层只依赖本文件。
// The capx-tagged files that import platform/capx are render_pipeline.go,
// snapshot.go and probe.go; nothing in the default build imports it.

// SnapshotDoc / SnapshotSpec / SnapshotResult / Snapshotter / SnapshotMulti
// are ALIASES of the app contracts since remediation plan Task 17: the
// bridge types moved to app/ports.go so the adapters never import this
// package. The aliases keep this package's internal call sites (probe.go,
// the cache, the tests) unchanged.
type (
	SnapshotDoc    = videoapp.SnapshotDoc
	SnapshotSpec   = videoapp.SnapshotSpec
	SnapshotResult = videoapp.SnapshotResult
	Snapshotter    = videoapp.Snapshotter
	SnapshotMulti  = videoapp.SnapshotMulti
)

// FrameExtractor rides the same alias treatment (contract in app).
type FrameExtractor = videoapp.FrameExtractor

// MultiFor returns the multi-frame path of a bridge (delegates to the app
// contract helper).
func MultiFor(snap Snapshotter) SnapshotMulti { return videoapp.MultiFor(snap) }

// --- frame extractor bridge (video_render_frames MCP tool, 成品抽帧眼) ---
//
// 成品抽帧与单帧截图走同一条 build-tag 隔离模式：接口在 Task 17 已上移到
// app 包（ports.go 的 Snapshotter / SnapshotMulti / FrameExtractor），本包
// 在 capx 构建下经 NewCapxSnapshotter / NewRuntimeFrameExtractor 产出实现
// 实例（两双眼睛吃同一个 capx.Runtime），由 main.go 显式注入 MCP Deps；
// 默认构建不注入实例，工具层降级 E_NOT_CONFIGURED。无包级状态。

// ErrFrameExtractNotConfigured is what video_render_frames gets when the
// extraction capability is unavailable — capx tag off (stub build) or the
// runtime inert (no ffmpeg). One stable degradation signal for both modes,
// mirroring ErrSnapshotNotConfigured.
var ErrFrameExtractNotConfigured = errors.New("video render frames: extraction unavailable (requires the capx build with the runtime enabled and both Chrome and ffmpeg configured)")

// ErrSnapshotNotConfigured is the capture capability's stable degradation
// signal — ALIASED to the app sentinel since Task 17 (the adapters map it to
// E_NOT_CONFIGURED without importing this package). It covers both "capx tag
// off / bridge not injected" and "runtime inert (no Chrome)".
var ErrSnapshotNotConfigured = videoapp.ErrSnapshotNotConfigured

package sticker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
)

// 进度事件（docs/09 §5.6）：worker 每次状态迁移先写 generation_events 行
// （真相源，id 即序号），再经 hub.BroadcastEvent 向 workspace scope 广播
// sticker.task.progress 帧（加速器）。前端重连/丢事件一律
// GET /api/v1/generations/{id} 全量对账——DB 状态机即真相（决策 D2）。
//
// 事件类型：face_started / sticker_done / face_done / task_done / task_failed
// 五类与 §5.6 事件表一致；task_created / task_started / task_cutting /
// task_canceled 为任务级状态迁移的补充类型（§5.2 状态机要求「每次状态迁移写
// 事件行」，而表内五类覆盖不到创建/启动/切分/取消四个迁移点），payload 形状
// 与表内事件同构（taskId + event + 字段）。
const (
	// WSEventTaskProgress 是 wsx 帧的 event 名（所有进度事件共用，负载内 event 字段区分）。
	WSEventTaskProgress = "sticker.task.progress"

	EvTaskCreated  = "task_created"
	EvTaskStarted  = "task_started"
	EvFaceStarted  = "face_started" // payload: face, sheet(1..4), attempt
	EvStickerDone  = "sticker_done" // payload: face, index, stickerId, w, h
	EvFaceDone     = "face_done"    // payload: face, ok, missing[], regenerated
	EvTaskCutting  = "task_cutting"
	EvTaskDone     = "task_done"     // payload: status("done"|"partial"), projectDocUrl, manifestUrl
	EvTaskFailed   = "task_failed"   // payload: face?, reason, retriable
	EvTaskCanceled = "task_canceled" // payload: taskId

	// ---- docs/10 v2 动态物品流水线新增事件（payload 平铺，同通道广播）----
	EvStyleShellReady    = "style_shell_ready"    // payload: source(custom|preset), url, cached
	EvStyleShellFallback = "style_shell_fallback" // payload: source, reason
	EvSheetPlanned       = "sheet_planned"        // payload: face(=sheet.ID), count
	EvPlanFallback       = "plan_fallback"        // payload: reason
	EvStickersNamed      = "stickers_named"       // payload: face(=sheet.ID), recognized, total

	// ---- Phase 2 主题回写事件（2026-11-10，契约 model.go「管线回写」）----
	// EvThemeDocWritten payload: themeId, ok(bool), reason(失败时)
	EvThemeDocWritten = "theme_doc_written"
)

// HubPort 是 wsx 广播的最小端口（*wsx.Hub 满足）。
type HubPort interface {
	BroadcastEvent(ctx context.Context, scope, event string, payload []byte, eventID string) error
}

// recordEvent 写一行 generation_events 并向 workspace scope 广播。
// 落库失败仅告警（事件是加速器，不阻断任务）；广播失败静默（对账走 GET）。
func (d *Deps) recordEvent(ctx context.Context, wsID, taskID, typ string, fields map[string]any) {
	payload := make(map[string]any, len(fields)+2)
	for k, v := range fields {
		payload[k] = v
	}
	payload["taskId"] = taskID
	payload["event"] = typ
	b, err := json.Marshal(payload)
	if err != nil {
		d.log().Warn("sticker: marshal event payload", "task_id", taskID, "type", typ, "err", err)
		return
	}
	if d.Pool != nil {
		if _, err := d.Pool.Exec(ctx,
			`INSERT INTO generation_events (task_id, type, payload) VALUES ($1, $2, $3)`,
			taskID, typ, b); err != nil {
			d.log().Warn("sticker: persist generation_event", "task_id", taskID, "type", typ, "err", err)
		}
	}
	if d.Hub != nil {
		if err := d.Hub.BroadcastEvent(ctx, wsx.WorkspaceScope(wsID), WSEventTaskProgress, b, ""); err != nil {
			d.log().Debug("sticker: broadcast progress", "task_id", taskID, "type", typ, "err", err)
		}
	}
}

// ReserveTTL 是 quota 预留的存活期（§5.7：goroutine 崩溃由 TTL 兜底）。
const ReserveTTL = time.Hour

// quota 结算幂等键（同键重放 = 幂等）。
const (
	settleIDemKey  = "settle:"  // + taskID
	releaseIDemKey = "release:" // + taskID
)

// QuotaPort 是任务配额的最小端口（*quota.Service 满足）。
// 预扣 → 终态结算：done/partial → Settle(1)；failed/canceled/capped → Release。
type QuotaPort interface {
	Reserve(ctx context.Context, workspaceID, key string, amount int64, idemKey string, opts ReserveOpts) (ReserveResult, error)
	Settle(ctx context.Context, reservationID string, actual int64, idemKey string) (SettleResult, error)
	ReleaseReservation(ctx context.Context, reservationID string, amount int64, idemKey string) (ReleaseResult, error)
}

// ReserveOpts / ReserveResult / SettleResult / ReleaseResult 复用 quota 包的
// 类型定义（类型别名，避免端口签名与 quota.Service 出现结构漂移）。
type (
	ReserveOpts   = quota.ReserveOpts
	ReserveResult = quota.ReserveResult
	SettleResult  = quota.SettleResult
	ReleaseResult = quota.ReleaseResult
)

func (d *Deps) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

// Slog 把 *slog.Logger 适配成 Engine 的 Logger 端口（Printf → Info 级）。
func Slog(l *slog.Logger) Logger { return slogLogger{l: l} }

type slogLogger struct{ l *slog.Logger }

func (s slogLogger) Printf(format string, args ...any) {
	s.l.Info(fmt.Sprintf(format, args...))
}

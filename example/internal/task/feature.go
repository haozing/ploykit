package task

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/platform/wsx"
)

// Feature installs the example task domain through app.SaaSRuntime: the
// reference product's first vertical slice proving the SaaSFeature contract.
// Every dependency comes from the runtime; nothing is captured from main.go.
type Feature struct{}

// NewFeature returns the task Feature.
func NewFeature() *Feature { return &Feature{} }

// Name satisfies app.SaaSFeature.
func (*Feature) Name() string { return "task" }

// Install mounts the 7 task routes and wires the webhook catalog entries the
// domain emits. Owner/membership and authz catalog grants stay product policy
// wired by the profile (Task 1.3 moves them into app.Full).
func (*Feature) Install(ctx context.Context, rt app.SaaSRuntime) error {
	if rt == nil {
		return errors.New("task: nil runtime")
	}

	whk := rt.Webhooks()
	if whk != nil && whk.Catalog() != nil {
		whk.Catalog().Register("task.created", "任务创建")
		whk.Catalog().Register("task.completed", "任务完成")
	}

	quotaSvc := rt.Quota()
	deps := Deps{
		Pool:      rt.Pool(),
		Quota:     quotaSvc,
		Analytics: rt.Analytics(),
		Authz:     rt.Authz(),
		Webhooks:  whk,
		Emitter:   rt.Events(),
	}
	if quotaSvc != nil {
		deps.QuotaReleaser = quotaSvc
	}
	// Webhooks ride the transactional event bus: handlers/data emit inside
	// their commit transaction, this bridge delivers asynchronously via River
	// (retry + stable X-Event-Id from the bus idempotency key).
	if ev := rt.Events(); ev != nil && whk != nil {
		ev.Subscribe(KindTaskCreated, webhookBridge(whk))
		ev.Subscribe(KindTaskCompleted, webhookBridge(whk))
	}
	if hub := rt.Hub(); hub != nil {
		deps.Publish = func(event string, payload any) {
			m, ok := payload.(map[string]any)
			if !ok {
				return
			}
			wsID, _ := m["workspace_id"].(string)
			if wsID == "" {
				return
			}
			data, err := json.Marshal(payload)
			if err != nil {
				return
			}
			_ = hub.BroadcastEvent(context.Background(), wsx.WorkspaceScope(wsID), event, data, "")
		}
	}

	Mount(rt.Mux(), deps, rt.WsMW())
	if wk := rt.Workers(); wk != nil {
		wk.Add(newQuotaReleaseWorker(deps))
	}
	return nil
}

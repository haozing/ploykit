package task

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/events"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
)

func TestTaskEventFor(t *testing.T) {
	tk := Task{ID: "t-1", Number: 7, Title: "写周报"}

	t.Run("create → task.created（payload 含 id/number/title）", func(t *testing.T) {
		ev, ok := taskEventFor(opCreate, tk)
		require.True(t, ok)
		assert.Equal(t, "task.created", ev.Type)
		assert.Equal(t, "t-1", ev.Payload["task_id"])
		assert.EqualValues(t, 7, ev.Payload["number"])
		assert.Equal(t, "写周报", ev.Payload["title"])
	})

	t.Run("complete → task.completed（payload 同形）", func(t *testing.T) {
		ev, ok := taskEventFor(opComplete, tk)
		require.True(t, ok)
		assert.Equal(t, "task.completed", ev.Type)
		assert.Equal(t, "t-1", ev.Payload["task_id"])
		assert.EqualValues(t, 7, ev.Payload["number"])
		assert.Equal(t, "写周报", ev.Payload["title"])
	})

	t.Run("未知操作不发事件", func(t *testing.T) {
		_, ok := taskEventFor("delete", tk)
		assert.False(t, ok)
	})
}

type captureWebhookRepo struct {
	webhooksapp.Repo
	events []webhooksapp.OutboundEvent
	err    error
}

func (r *captureWebhookRepo) EmitForEvent(_ context.Context, _ string, ev webhooksapp.OutboundEvent) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	r.events = append(r.events, ev)
	return 1, nil
}

func newCaptureWebhookService(t *testing.T, repo *captureWebhookRepo) *webhooksapp.WebhookService {
	t.Helper()
	catalog := webhooksapp.NewEventCatalog()
	catalog.Register(KindTaskCreated, "任务创建")
	catalog.Register(KindTaskCompleted, "任务完成")
	return webhooksapp.NewWebhookService(repo, catalog,
		slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
}

func TestWebhookBridgeUsesStableIdempotencyID(t *testing.T) {
	repo := &captureWebhookRepo{}
	svc := newCaptureWebhookService(t, repo)
	ws := uuid.MustParse("00000000-0000-0000-0000-00000000c0de")
	payload := []byte(`{"workspace_id":"` + ws.String() + `","actor_id":"u1","task":{"id":"t-1","number":7,"title":"写周报"}}`)

	for _, kind := range []string{KindTaskCreated, KindTaskCompleted} {
		idem := "task:t-1"
		if kind == KindTaskCompleted {
			idem = "task:t-1:completed"
		}
		require.NoError(t, webhookBridge(svc)(context.Background(), events.Event{
			Kind: kind, WorkspaceID: ws, Payload: payload, IDempotencyKey: idem,
		}))
	}
	require.Len(t, repo.events, 2)
	assert.Equal(t, "task:t-1", repo.events[0].ID, "created delivery ID is the stable bus idempotency key")
	assert.Equal(t, "task:t-1:completed", repo.events[1].ID, "completed delivery ID is stable per task")
	assert.Equal(t, KindTaskCreated, repo.events[0].Type)
	assert.Equal(t, KindTaskCompleted, repo.events[1].Type)
	for _, ev := range repo.events {
		assert.Equal(t, "t-1", ev.Payload["task_id"])
		assert.EqualValues(t, 7, ev.Payload["number"])
		assert.Equal(t, "写周报", ev.Payload["title"])
	}
}

func TestWebhookBridgePropagatesRetryableError(t *testing.T) {
	repo := &captureWebhookRepo{err: errors.New("db down")}
	svc := newCaptureWebhookService(t, repo)
	ws := uuid.MustParse("00000000-0000-0000-0000-00000000c0de")
	err := webhookBridge(svc)(context.Background(), events.Event{
		Kind: KindTaskCompleted, WorkspaceID: ws,
		Payload:        []byte(`{"task":{"id":"t-1","number":1,"title":"x"}}`),
		IDempotencyKey: "task:t-1:completed",
	})
	require.Error(t, err, "a failed emit must bubble up so River retries the delivery")
}

func TestWebhookBridgeNilService(t *testing.T) {
	assert.NotPanics(t, func() {
		_ = webhookBridge(nil)(context.Background(), events.Event{Kind: KindTaskCreated})
	})
}

package events

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatcher_Work_Table(t *testing.T) {
	ws := uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	other := uuid.MustParse("00000000-0000-0000-0000-0000000000b2")

	type call struct {
		kind string
		ev   Event
	}
	t.Run("registered kinds dispatch with decoded fields", func(t *testing.T) {
		reg := NewRegistry()
		var got []call
		reg.Subscribe("task.created", func(_ context.Context, ev Event) error {
			got = append(got, call{kind: "task.created", ev: ev})
			return nil
		})
		reg.Subscribe("task.completed", func(_ context.Context, ev Event) error {
			got = append(got, call{kind: "task.completed", ev: ev})
			return nil
		})
		d := &dispatcher{reg: reg, log: slog.Default()}

		events := []Event{
			{Kind: "task.created", WorkspaceID: ws, Payload: []byte(`{"task":{"id":"t1"}}`), IDempotencyKey: "k1"},
			{Kind: "task.completed", WorkspaceID: other, Payload: nil},
		}
		for _, ev := range events {
			require.NoError(t, d.Work(context.Background(), &river.Job[eventArgs]{
				Args: eventArgs{
					EventKind:      ev.Kind,
					WorkspaceID:    ev.WorkspaceID,
					Payload:        ev.Payload,
					IDempotencyKey: ev.IDempotencyKey,
				},
			}))
		}

		require.Len(t, got, 2, "each registered kind hits exactly its own handler")
		require.Equal(t, "task.created", got[0].kind)
		require.Equal(t, ws, got[0].ev.WorkspaceID)
		require.Equal(t, "k1", got[0].ev.IDempotencyKey)
		require.JSONEq(t, `{"task":{"id":"t1"}}`, string(got[0].ev.Payload))
		require.Equal(t, "task.completed", got[1].kind)
		require.Equal(t, other, got[1].ev.WorkspaceID)
		require.Empty(t, got[1].ev.Payload, "nil payload stays empty")
	})

	t.Run("unregistered kind returns an error for river retry", func(t *testing.T) {
		reg := NewRegistry()
		called := false
		reg.Subscribe("task.created", func(context.Context, Event) error { called = true; return nil })
		d := &dispatcher{reg: reg, log: slog.Default()}

		err := d.Work(context.Background(), &river.Job[eventArgs]{
			Args: eventArgs{EventKind: "task.deleted", WorkspaceID: ws},
		})
		require.Error(t, err, "unregistered kind must stay retryable (discarded after retries) instead of completing silently")
		require.Contains(t, err.Error(), "no subscriber")
		require.False(t, called)
	})

	t.Run("handler error propagates verbatim for river retry", func(t *testing.T) {
		reg := NewRegistry()
		boom := errors.New("projection down")
		reg.Subscribe("task.created", func(context.Context, Event) error { return boom })
		d := &dispatcher{reg: reg, log: slog.Default()}

		err := d.Work(context.Background(), &river.Job[eventArgs]{
			Args: eventArgs{EventKind: "task.created", WorkspaceID: ws},
		})
		require.ErrorIs(t, err, boom, "handler error must reach river unchanged so backoff retry applies")
	})

	t.Run("multiple handlers for one kind fan out in order", func(t *testing.T) {
		reg := NewRegistry()
		var order []string
		reg.Subscribe("task.created", func(context.Context, Event) error {
			order = append(order, "first")
			return nil
		})
		reg.Subscribe("task.created", func(context.Context, Event) error {
			order = append(order, "second")
			return nil
		})
		d := &dispatcher{reg: reg, log: slog.Default()}

		require.NoError(t, d.Work(context.Background(), &river.Job[eventArgs]{
			Args: eventArgs{EventKind: "task.created", WorkspaceID: ws},
		}))
		require.Equal(t, []string{"first", "second"}, order)
	})

	t.Run("all handlers run even when one fails; first error returned", func(t *testing.T) {
		reg := NewRegistry()
		boom := errors.New("first failed")
		var secondRan bool
		reg.Subscribe("task.created", func(context.Context, Event) error { return boom })
		reg.Subscribe("task.created", func(context.Context, Event) error {
			secondRan = true
			return errors.New("second failed")
		})
		d := &dispatcher{reg: reg, log: slog.Default()}

		err := d.Work(context.Background(), &river.Job[eventArgs]{
			Args: eventArgs{EventKind: "task.created", WorkspaceID: ws},
		})
		require.ErrorIs(t, err, boom)
		require.True(t, secondRan, "fanout must attempt every registered handler")
	})
}

func TestDispatcher_InstanceRegistryIsolationAndFallback(t *testing.T) {
	prev := defaultRegistry
	defaultRegistry = NewRegistry()
	t.Cleanup(func() { defaultRegistry = prev })

	regA := NewRegistry()
	regB := NewRegistry()
	var aCalls, bCalls, globalCalls int
	regA.Subscribe("k", func(context.Context, Event) error { aCalls++; return nil })
	regB.Subscribe("k", func(context.Context, Event) error { bCalls++; return nil })
	Subscribe("k", func(context.Context, Event) error { globalCalls++; return nil })

	dA := &dispatcher{reg: regA, fallback: defaultRegistry, log: slog.Default()}
	require.NoError(t, dA.Work(context.Background(), &river.Job[eventArgs]{
		Args: eventArgs{EventKind: "k"},
	}))
	assert.Equal(t, 1, aCalls, "instance registry A handler runs")
	assert.Zero(t, bCalls, "instance registry B handler must stay isolated")
	assert.Equal(t, 1, globalCalls, "process-level default registry handlers still run")

	dB := &dispatcher{reg: regB, fallback: defaultRegistry, log: slog.Default()}
	require.NoError(t, dB.Work(context.Background(), &river.Job[eventArgs]{
		Args: eventArgs{EventKind: "k"},
	}))
	assert.Equal(t, 1, aCalls)
	assert.Equal(t, 1, bCalls)
	assert.Equal(t, 2, globalCalls)
}

func TestRegistry_SubscribeDiscipline(t *testing.T) {
	h := func(context.Context, Event) error { return nil }

	t.Run("empty kind panics", func(t *testing.T) {
		require.PanicsWithValue(t, "events: Subscribe with empty kind", func() { NewRegistry().Subscribe("", h) })
	})
	t.Run("nil handler panics", func(t *testing.T) {
		require.PanicsWithValue(t, "events: Subscribe with nil handler for kind a.b",
			func() { NewRegistry().Subscribe("a.b", nil) })
	})
	t.Run("duplicate kind fans out instead of panicking", func(t *testing.T) {
		reg := NewRegistry()
		reg.Subscribe("a.b", h)
		require.NotPanics(t, func() { reg.Subscribe("a.b", h) })
		require.Len(t, reg.handlersFor("a.b"), 2)
	})
	t.Run("subscribe after freeze panics", func(t *testing.T) {
		reg := NewRegistry()
		reg.Freeze()
		require.Panics(t, func() { reg.Subscribe("a.b", h) })
	})
}

func TestEmitterSubscribeAndFreeze(t *testing.T) {
	t.Run("emitter subscribes to its own registry", func(t *testing.T) {
		reg := NewRegistry()
		e := &Emitter{reg: reg}
		e.Subscribe("k", func(context.Context, Event) error { return nil })
		require.True(t, reg.Has("k"))
	})
	t.Run("freeze closes the instance registry", func(t *testing.T) {
		prev := defaultRegistry
		defaultRegistry = NewRegistry()
		t.Cleanup(func() { defaultRegistry = prev })

		reg := NewRegistry()
		e := &Emitter{reg: reg}
		e.Freeze()
		require.Panics(t, func() { reg.Subscribe("k", func(context.Context, Event) error { return nil }) })
		require.Panics(t, func() { defaultRegistry.Subscribe("k", func(context.Context, Event) error { return nil }) },
			"fallback registry is frozen with the instance registry")
	})
	t.Run("eventRunner BeforeStart freezes synchronously", func(t *testing.T) {
		prev := defaultRegistry
		defaultRegistry = NewRegistry()
		t.Cleanup(func() { defaultRegistry = prev })

		reg := NewRegistry()
		r := &eventRunner{e: &Emitter{reg: reg}}
		r.BeforeStart()
		require.Panics(t, func() { reg.Subscribe("k", func(context.Context, Event) error { return nil }) })
	})
}

func TestEventArgsKind(t *testing.T) {
	require.Equal(t, "ploykit.event", eventArgs{}.Kind())
}

type errLogHandler struct {
	records []string
}

func (h *errLogHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelError }
func (h *errLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r.Message)
	return nil
}
func (h *errLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *errLogHandler) WithGroup(_ string) slog.Handler      { return h }

func TestDispatcher_FinalAttemptErrorLogged(t *testing.T) {
	reg := NewRegistry()
	boom := errors.New("boom")
	reg.Subscribe("k.dead", func(context.Context, Event) error { return boom })

	t.Run("终次尝试失败 → Error 日志", func(t *testing.T) {
		rec := &errLogHandler{}
		d := &dispatcher{reg: reg, log: slog.New(rec)}
		err := d.Work(context.Background(), &river.Job[eventArgs]{
			JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25},
			Args:   eventArgs{EventKind: "k.dead", IDempotencyKey: "k9"},
		})
		require.ErrorIs(t, err, boom, "error 原样透传（River 置 discarded）")
		require.Len(t, rec.records, 1)
		require.Contains(t, rec.records[0], "discarded")
	})
	t.Run("非终次失败 → 不升 Error（重试路径保持安静）", func(t *testing.T) {
		rec := &errLogHandler{}
		d := &dispatcher{reg: reg, log: slog.New(rec)}
		err := d.Work(context.Background(), &river.Job[eventArgs]{
			JobRow: &rivertype.JobRow{Attempt: 2, MaxAttempts: 25},
			Args:   eventArgs{EventKind: "k.dead"},
		})
		require.ErrorIs(t, err, boom)
		require.Empty(t, rec.records)
	})
}

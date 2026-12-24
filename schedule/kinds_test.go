package schedule

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	noop := func(context.Context, SchedulePlan, time.Time) error { return nil }
	RegisterKind("k", noop)
	RegisterKind("task.cleanup", noop)
	RegisterSystemKind("test.system.only", noop)
	os.Exit(m.Run())
}

func TestWorkspaceKindScope(t *testing.T) {
	require.True(t, isWorkspaceKind("k"))
	assert.False(t, isWorkspaceKind("test.system.only"), "system-scoped kinds are not tenant-schedulable")
	assert.False(t, isWorkspaceKind("never.registered"))

	wsKinds := WorkspaceKinds()
	assert.Contains(t, wsKinds, "k")
	assert.Contains(t, wsKinds, "task.cleanup")
	assert.NotContains(t, wsKinds, "test.system.only")

	info := Kinds()
	scopes := map[string]KindScope{}
	for _, k := range info {
		scopes[k.Kind] = k.Scope
	}
	assert.Equal(t, ScopeWorkspace, scopes["k"])
	assert.Equal(t, ScopeSystem, scopes["test.system.only"])
}

func TestCreateRejectsUnregisteredAndSystemKinds(t *testing.T) {
	ctx := context.Background()
	svc := NewService(newFakeRepo(), nil, func() time.Time { return fixedNow })

	_, err := svc.Create(ctx, "ws-1", CreateInput{Kind: "unknown.kind", CronExpr: "0 9 * * *"})
	assert.ErrorIs(t, err, ErrKindNotAllowed)

	_, err = svc.Create(ctx, "ws-1", CreateInput{Kind: "test.system.only", CronExpr: "0 9 * * *"})
	assert.ErrorIs(t, err, ErrKindNotAllowed, "tenants must not schedule system-scoped kinds")

	_, err = svc.Create(ctx, "ws-1", CreateInput{Kind: "", CronExpr: "0 9 * * *"})
	assert.ErrorIs(t, err, ErrInvalidKind)
}

func TestUpdateRejectsUnregisteredAndSystemKinds(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo(SchedulePlan{
		ID: "p1", WorkspaceID: "ws-1", Kind: "k", CronExpr: "0 9 * * *",
		Timezone: "UTC", NextFireAt: fixedNow.Add(time.Hour), Misfire: MisfireSkip, Enabled: true,
	})
	svc := NewService(repo, nil, func() time.Time { return fixedNow })

	_, err := svc.Update(ctx, "ws-1", "p1", UpdateInput{Kind: strPtr("unknown.kind")})
	assert.ErrorIs(t, err, ErrKindNotAllowed)

	_, err = svc.Update(ctx, "ws-1", "p1", UpdateInput{Kind: strPtr("test.system.only")})
	assert.ErrorIs(t, err, ErrKindNotAllowed)

	got, err := svc.Update(ctx, "ws-1", "p1", UpdateInput{Enabled: ptrBool(false)})
	require.NoError(t, err, "updating non-kind fields on an existing plan keeps working")
	assert.False(t, got.Enabled)
}

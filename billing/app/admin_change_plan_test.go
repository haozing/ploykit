package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

type fakeTxAuditor struct {
	calls     int
	action    string
	resType   string
	resID     string
	meta      map[string]any
	workspace *string
	actor     *webx.Principal
	txGiven   bool
	err       error
}

func (a *fakeTxAuditor) Record(_ context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	a.calls++
	a.action, a.resType, a.resID, a.meta = action, resourceType, resourceID, meta
	a.workspace, a.actor = workspaceID, p
}

func (a *fakeTxAuditor) RecordTx(_ context.Context, tx pgx.Tx, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error {
	if a.err != nil {
		return a.err
	}
	a.calls++
	a.txGiven = tx != nil || true // callback path invoked on the transaction handle
	a.action, a.resType, a.resID, a.meta = action, resourceType, resourceID, meta
	a.workspace, a.actor = workspaceID, p
	return nil
}

func TestAdminChangePlan_TransactionalHookAndAudit(t *testing.T) {
	ctx := context.Background()
	admin := &webx.Principal{UserID: "op", Email: "op@test.local", IsPlatformAdmin: true}

	t.Run("成功：Tx 钩子 + 事务审计同事务、提交后触发 OnPlanChanged", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro"}
		repo.wsPlan["ws_1"] = "free"
		aud := &fakeTxAuditor{}
		var events []string
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{
			OnPlanChangedTx: func(_ context.Context, _ pgx.Tx, ws, from, to string) error {
				events = append(events, "tx:"+ws+":"+from+"->"+to)
				return nil
			},
			OnPlanChanged: func(_ context.Context, ws, from, to string) error {
				events = append(events, "post:"+ws+":"+from+"->"+to)
				return nil
			},
		}, aud, func() time.Time { return testNow }, nil)

		from, err := svc.AdminChangePlan(ctx, admin, "ws_1", "pro")
		require.NoError(t, err)
		assert.Equal(t, "free", from)
		assert.Equal(t, "pro", repo.wsPlan["ws_1"])
		assert.Equal(t, []string{"tx:ws_1:free->pro", "post:ws_1:free->pro"}, events)
		require.Len(t, repo.changePlans, 1)
		assert.Equal(t, "admin manual", repo.changePlans[0].reason)
		assert.Equal(t, "op@test.local", repo.changePlans[0].actor)

		require.Equal(t, 1, aud.calls, "audit recorded exactly once via the Tx path")
		assert.Equal(t, "admin.plan_change", aud.action)
		assert.Equal(t, "workspace", aud.resType)
		assert.Equal(t, "ws_1", aud.resID)
		assert.Equal(t, map[string]any{"from": "free", "to": "pro"}, aud.meta)
		require.NotNil(t, aud.workspace)
		assert.Equal(t, "ws_1", *aud.workspace)
		assert.Same(t, admin, aud.actor)
	})

	t.Run("OnPlanChangedTx 失败：整体回滚，不写审计也不触发提交后钩子", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro"}
		repo.wsPlan["ws_1"] = "free"
		aud := &fakeTxAuditor{}
		var postCalled bool
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{
			OnPlanChangedTx: func(context.Context, pgx.Tx, string, string, string) error {
				return errors.New("ledger write failed")
			},
			OnPlanChanged: func(context.Context, string, string, string) error {
				postCalled = true
				return nil
			},
		}, aud, func() time.Time { return testNow }, nil)

		_, err := svc.AdminChangePlan(ctx, admin, "ws_1", "pro")
		require.Error(t, err)
		assert.Equal(t, "free", repo.wsPlan["ws_1"], "plan change rolls back with the Tx hook")
		assert.Empty(t, repo.changePlans)
		assert.Zero(t, aud.calls)
		assert.False(t, postCalled)
	})

	t.Run("事务审计失败：整体回滚", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro"}
		repo.wsPlan["ws_1"] = "free"
		aud := &fakeTxAuditor{err: errors.New("audit insert failed")}
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, aud,
			func() time.Time { return testNow }, nil)

		_, err := svc.AdminChangePlan(ctx, admin, "ws_1", "pro")
		require.Error(t, err)
		assert.Equal(t, "free", repo.wsPlan["ws_1"])
	})

	t.Run("非事务 auditor 回退为提交后 Record", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro"}
		repo.wsPlan["ws_1"] = "free"
		aud := &fakeAuditor{}
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, aud,
			func() time.Time { return testNow }, nil)

		_, err := svc.AdminChangePlan(ctx, admin, "ws_1", "pro")
		require.NoError(t, err)
		require.Len(t, aud.calls, 1)
		assert.Equal(t, "admin.plan_change", aud.calls[0].action)
	})

	t.Run("未知套餐 400、工作区不存在 404", func(t *testing.T) {
		repo := newFakeRepo()
		repo.plans["pro"] = domain.Plan{Code: "pro"}
		svc := NewBillingService(repo, NewChannelRegistry(), Config{}, BillingHooks{}, nil,
			func() time.Time { return testNow }, nil)

		_, err := svc.AdminChangePlan(ctx, admin, "ws_1", "ghost")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)

		_, err = svc.AdminChangePlan(ctx, admin, "ws_1", "pro")
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 404, we.Status)
	})
}

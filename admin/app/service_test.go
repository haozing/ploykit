package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/webx"
)

type fakeRepo struct {
	app.Repo

	gotStatus struct{ userID, status string }
	statusErr error

	users      []app.AdminUser
	wsTotal    int
	userTotal  int
	workspaces []app.AdminWorkspace

	gotWsQ      string
	gotWsCountQ string
}

func (f *fakeRepo) ListUsers(_ context.Context, q, status string, limit, offset int) ([]app.AdminUser, error) {
	return f.users, nil
}

func (f *fakeRepo) CountUsers(_ context.Context, q, status string) (int, error) {
	return f.userTotal, nil
}

func (f *fakeRepo) ListWorkspaces(_ context.Context, q string, limit, offset int) ([]app.AdminWorkspace, error) {
	f.gotWsQ = q
	return f.workspaces, nil
}

func (f *fakeRepo) CountWorkspaces(_ context.Context, q string) (int, error) {
	f.gotWsCountQ = q
	return f.wsTotal, nil
}

func (f *fakeRepo) SetUserStatus(_ context.Context, userID, status string) error {
	f.gotStatus.userID, f.gotStatus.status = userID, status
	return f.statusErr
}

type fakeAuditor struct {
	calls          int
	gotWorkspaceID *string
	gotP           *webx.Principal
	gotAction      string
	gotResType     string
	gotResID       string
	gotMeta        map[string]any
}

func (f *fakeAuditor) Record(_ context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	f.calls++
	f.gotWorkspaceID, f.gotP = workspaceID, p
	f.gotAction, f.gotResType, f.gotResID, f.gotMeta = action, resourceType, resourceID, meta
}

type fakePlanChanger struct {
	calls []struct {
		actor       *webx.Principal
		workspaceID string
		toPlan      string
	}
	err error
}

func (f *fakePlanChanger) ChangePlan(_ context.Context, actor *webx.Principal, workspaceID, toPlan string) error {
	f.calls = append(f.calls, struct {
		actor       *webx.Principal
		workspaceID string
		toPlan      string
	}{actor: actor, workspaceID: workspaceID, toPlan: toPlan})
	return f.err
}

type fakeRevoker struct {
	err   error
	calls int
}

func (f *fakeRevoker) RevokeAllUserSessions(_ context.Context, _ string) error {
	f.calls++
	return f.err
}

func newAdminSvc(repo app.Repo) *app.AdminService {
	return app.NewAdminService(repo, func() time.Time { return time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC) })
}

func TestChangePlan_DelegatesToPlanChanger(t *testing.T) {
	adminP := &webx.Principal{UserID: "op", Email: "op@test.local", IsPlatformAdmin: true}

	t.Run("成功 → 调用 billing PlanChanger 端口（admin 不再自行写 SQL/审计）", func(t *testing.T) {
		changer := &fakePlanChanger{}
		svc := newAdminSvc(&fakeRepo{}).WithPlanChanger(changer)

		require.NoError(t, svc.ChangePlan(t.Context(), adminP, "ws-1", "pro"))

		require.Len(t, changer.calls, 1)
		call := changer.calls[0]
		assert.Same(t, adminP, call.actor)
		assert.Equal(t, "ws-1", call.workspaceID)
		assert.Equal(t, "pro", call.toPlan)
	})

	t.Run("PlanChanger 失败原样上抛", func(t *testing.T) {
		changer := &fakePlanChanger{err: assert.AnError}
		svc := newAdminSvc(&fakeRepo{}).WithPlanChanger(changer)

		require.ErrorIs(t, svc.ChangePlan(t.Context(), adminP, "ws-1", "pro"), assert.AnError)
	})

	t.Run("未接线 PlanChanger → 503 而不是绕过 billing 直写", func(t *testing.T) {
		svc := newAdminSvc(&fakeRepo{})
		err := svc.ChangePlan(t.Context(), adminP, "ws-1", "pro")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 503, we.Status)
	})
}

func TestCountUsersAndWorkspaces(t *testing.T) {
	repo := &fakeRepo{userTotal: 42, wsTotal: 7}
	svc := newAdminSvc(repo)

	n, err := svc.CountUsers(t.Context(), "", "")
	require.NoError(t, err)
	assert.Equal(t, 42, n)

	n, err = svc.CountWorkspaces(t.Context(), "")
	require.NoError(t, err)
	assert.Equal(t, 7, n)
}

func TestListWorkspaces_QPassthrough(t *testing.T) {
	repo := &fakeRepo{}
	svc := newAdminSvc(repo)

	_, err := svc.ListWorkspaces(t.Context(), "  acme  ", 1, 20)
	require.NoError(t, err)
	assert.Equal(t, "acme", repo.gotWsQ, "q 应 trim 后透传")

	_, err = svc.CountWorkspaces(t.Context(), " acme ")
	require.NoError(t, err)
	assert.Equal(t, "acme", repo.gotWsCountQ, "Count 与 List 过滤口径一致")
}

func TestUserDisableEnable_Audit(t *testing.T) {
	adminP := &webx.Principal{UserID: "op", Email: "op@test.local", IsPlatformAdmin: true}

	t.Run("封禁成功 → 审计 admin.user_disable（actor=管理员，目标进 resource/meta）", func(t *testing.T) {
		repo := &fakeRepo{}
		rec := &fakeAuditor{}
		revoker := &fakeRevoker{}
		svc := newAdminSvc(repo).WithAuditor(rec).WithSessionRevoker(revoker)

		require.NoError(t, svc.DisableUser(t.Context(), adminP, "u-42"))

		assert.Equal(t, "u-42", repo.gotStatus.userID)
		assert.Equal(t, "disabled", repo.gotStatus.status)
		assert.Equal(t, 1, revoker.calls, "封禁必须吊销该用户的全部会话")
		require.Equal(t, 1, rec.calls)
		assert.Nil(t, rec.gotWorkspaceID, "平台级事件（与 user_role_change 同款）")
		require.NotNil(t, rec.gotP)
		assert.Equal(t, "op", rec.gotP.UserID, "审计 actor 是管理员本人")
		assert.Equal(t, "admin.user_disable", rec.gotAction)
		assert.Equal(t, "user", rec.gotResType)
		assert.Equal(t, "u-42", rec.gotResID)
		assert.Equal(t, "u-42", rec.gotMeta["user_id"])
	})

	t.Run("解禁成功 → 审计 admin.user_enable", func(t *testing.T) {
		repo := &fakeRepo{}
		rec := &fakeAuditor{}
		svc := newAdminSvc(repo).WithAuditor(rec)

		require.NoError(t, svc.EnableUser(t.Context(), adminP, "u-42"))

		assert.Equal(t, "active", repo.gotStatus.status)
		require.Equal(t, 1, rec.calls)
		assert.Equal(t, "admin.user_enable", rec.gotAction)
		assert.Equal(t, "u-42", rec.gotResID)
		assert.Equal(t, "u-42", rec.gotMeta["user_id"])
	})

	t.Run("自封 400 且不写审计", func(t *testing.T) {
		repo := &fakeRepo{}
		rec := &fakeAuditor{}
		svc := newAdminSvc(repo).WithAuditor(rec)

		err := svc.DisableUser(t.Context(), adminP, "op")
		assert.Equal(t, 400, statusOf(t, err))
		assert.Zero(t, rec.calls)
		assert.Empty(t, repo.gotStatus.userID, "校验拒绝不得触达 repo")
	})

	t.Run("SetUserStatus 失败不写审计", func(t *testing.T) {
		rec := &fakeAuditor{}
		svc := newAdminSvc(&fakeRepo{statusErr: assert.AnError}).WithAuditor(rec)

		require.ErrorIs(t, svc.DisableUser(t.Context(), adminP, "u-42"), assert.AnError)
		require.ErrorIs(t, svc.EnableUser(t.Context(), adminP, "u-42"), assert.AnError)
		assert.Zero(t, rec.calls)
	})

	t.Run("封禁后吊销失败不写审计（操作未完成）", func(t *testing.T) {
		rec := &fakeAuditor{}
		svc := newAdminSvc(&fakeRepo{}).WithAuditor(rec).
			WithSessionRevoker(&fakeRevoker{err: assert.AnError})

		require.ErrorIs(t, svc.DisableUser(t.Context(), adminP, "u-42"), assert.AnError)
		assert.Zero(t, rec.calls)
	})

	t.Run("审计未接线（nil）不 panic（Observational）", func(t *testing.T) {
		svc := newAdminSvc(&fakeRepo{}).WithSessionRevoker(&fakeRevoker{})
		assert.NotPanics(t, func() {
			require.NoError(t, svc.DisableUser(t.Context(), adminP, "u-42"))
		})
		assert.NotPanics(t, func() {
			require.NoError(t, svc.EnableUser(t.Context(), adminP, "u-42"))
		})
	})
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	return we.Status
}

func TestSearchTermBounds(t *testing.T) {
	repo := &fakeRepo{}
	svc := newAdminSvc(repo)
	long := strings.Repeat("a", 101)

	t.Run("users q over bound → 400", func(t *testing.T) {
		_, err := svc.ListUsers(t.Context(), long, "", 1, 20)
		assert.Equal(t, 400, statusOf(t, err))
		_, err = svc.CountUsers(t.Context(), long, "")
		assert.Equal(t, 400, statusOf(t, err))
	})
	t.Run("workspaces q over bound → 400", func(t *testing.T) {
		_, err := svc.ListWorkspaces(t.Context(), long, 1, 20)
		assert.Equal(t, 400, statusOf(t, err))
		_, err = svc.CountWorkspaces(t.Context(), long)
		assert.Equal(t, 400, statusOf(t, err))
	})
	t.Run("CountUsers validates status like ListUsers", func(t *testing.T) {
		_, err := svc.CountUsers(t.Context(), "", "banned")
		assert.Equal(t, 400, statusOf(t, err))
	})
	t.Run("audit actor over bound → 400", func(t *testing.T) {
		_, _, err := svc.QueryAudit(t.Context(), audit.ListQuery{}, strings.Repeat("a", 201))
		assert.Equal(t, 400, statusOf(t, err))
	})
	t.Run("audit filter field over bound → 400", func(t *testing.T) {
		_, _, err := svc.QueryAudit(t.Context(), audit.ListQuery{Action: strings.Repeat("a", 129)}, "")
		assert.Equal(t, 400, statusOf(t, err))
	})
}

// txAuditorFake implements TxAuditor by calling the callback with a nil tx
// (the fake repo does not need a real transaction).
type txAuditorFake struct {
	fakeAuditor
	txCalls int
	txErr   error
}

func (f *txAuditorFake) RecordTx(_ context.Context, _ pgx.Tx, _ *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error {
	f.txCalls++
	f.calls++
	f.gotAction, f.gotResType, f.gotResID, f.gotMeta, f.gotP = action, resourceType, resourceID, meta, p
	return f.txErr
}

type txLifecycleRepo struct {
	*fakeRepo
	txCalls     int
	statusTxErr error
	onStatusTx  func()
}

func (r *txLifecycleRepo) SetUserStatusTx(ctx context.Context, userID, status string, inTx func(context.Context, pgx.Tx) error) error {
	r.txCalls++
	r.gotStatus.userID, r.gotStatus.status = userID, status
	if r.statusTxErr != nil {
		return r.statusTxErr
	}
	if inTx != nil {
		if err := inTx(ctx, nil); err != nil {
			return err
		}
	}
	if r.onStatusTx != nil {
		r.onStatusTx()
	}
	return nil
}

func (r *txLifecycleRepo) SetPlatformAdminTx(ctx context.Context, userID string, isAdmin bool, inTx func(context.Context, pgx.Tx) error) error {
	if inTx != nil {
		return inTx(ctx, nil)
	}
	return nil
}

func TestDisableUser_TransactionalAuditPath(t *testing.T) {
	adminP := &webx.Principal{UserID: "op", Email: "op@test.local", IsPlatformAdmin: true}

	t.Run("tx repo + tx auditor: audit row commits inside the same tx", func(t *testing.T) {
		repo := &txLifecycleRepo{fakeRepo: &fakeRepo{}}
		rec := &txAuditorFake{}
		revoker := &fakeRevoker{}
		repo.onStatusTx = func() {}
		svc := newAdminSvc(repo).WithAuditor(rec).WithSessionRevoker(revoker)

		require.NoError(t, svc.DisableUser(t.Context(), adminP, "u-42"))
		assert.Equal(t, 1, repo.txCalls)
		assert.Equal(t, 1, revoker.calls)
		assert.Equal(t, 1, rec.txCalls)
		assert.Equal(t, "admin.user_disable", rec.gotAction)
	})

	t.Run("audit write failure aborts the lifecycle write (maps to 500)", func(t *testing.T) {
		repo := &txLifecycleRepo{fakeRepo: &fakeRepo{}}
		rec := &txAuditorFake{txErr: assert.AnError}
		svc := newAdminSvc(repo).WithAuditor(rec).WithSessionRevoker(&fakeRevoker{})

		require.ErrorIs(t, svc.DisableUser(t.Context(), adminP, "u-42"), assert.AnError)
	})
}

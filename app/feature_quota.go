package app

import (
	"context"
	"fmt"

	"github.com/haozing/ploykit/authz"
	notifyapp "github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
	quotahttp "github.com/haozing/ploykit/quota/adapters/http"
	quotaworkers "github.com/haozing/ploykit/quota/adapters/workers"
)

// installQuota builds the quota service, wires the owner notifications on
// near-limit/exhausted events, and registers the quota workers.
func (s *fullState) installQuota(_ context.Context) error {
	s.quotaSvc = quota.NewService(s.a.pool)
	s.a.SetQuota(s.quotaSvc)

	notifyOwner := func(ctx context.Context, workspaceID, typ, title, body, dedupKey string) error {
		for page := 1; ; page++ {
			pg, err := s.wsRepo.ListMembers(ctx, workspaceID, page, 200)
			if err != nil {
				return err
			}
			for _, m := range pg.Items {
				if m.Role != authz.RoleOwner {
					continue
				}
				if err := s.notifySvc.Notify(ctx, notifyapp.NotifyInput{
					UserID: m.UserID, Type: typ, Title: title, Body: body, DedupKey: dedupKey,
				}); err != nil {
					return err
				}
			}
			if len(pg.Items) == 0 || page*200 >= pg.Total {
				return nil
			}
		}
	}

	s.quotaSvc.WithHooks(quota.QuotaHooks{
		OnNearLimit: func(ctx context.Context, wsID, key string, used, limit int64) error {
			return notifyOwner(ctx, wsID, "quota_near_limit", "配额即将用尽",
				fmt.Sprintf("%s 已用 %d/%d，接近套餐上限", key, used, limit),
				"quota_near:"+wsID+":"+key+":"+quota.Period(s.now()))
		},
		OnExhausted: func(ctx context.Context, wsID, key string) error {
			return notifyOwner(ctx, wsID, "quota_exhausted", "配额已用尽",
				fmt.Sprintf("%s 已达套餐上限，升级套餐解锁更多用量", key),
				"quota_exhausted:"+wsID+":"+key+":"+quota.Period(s.now()))
		},
	})

	wk := s.a.Workers()
	wk.Add(&quotaworkers.ExpiryWorker{Service: s.quotaSvc})
	wk.Add(&quotaworkers.RefreshWorker{Service: s.quotaSvc})
	return nil
}

func (s *fullState) mountQuota(mux *webx.Mux) {
	quotahttp.Mount(mux, quotahttp.Deps{
		Svc:   s.quotaSvc,
		WsMW:  s.wsMW,
		Authz: s.authorizer,
		AccountScopedDims: map[string]quotahttp.AccountUsageFunc{
			"workspaces": func(ctx context.Context, userID string) (int64, error) {
				n, err := s.wsRepo.CountWorkspacesByUser(ctx, userID)
				return int64(n), err
			},
		},
	})
}

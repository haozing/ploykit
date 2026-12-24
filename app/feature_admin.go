package app

import (
	"context"
	"log/slog"

	admin "github.com/haozing/ploykit/admin"
	"github.com/haozing/ploykit/admin/adapters/bridge"
	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	adminpg "github.com/haozing/ploykit/admin/adapters/pgrepo"
	adminapp "github.com/haozing/ploykit/admin/app"
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/webx"
)

// defaultImpersonationHook is the framework's observational impersonation
// hook shared by the Full and Site admin wirings (one implementation, no
// drift).
func defaultImpersonationHook(log *slog.Logger) func(context.Context, string, string) error {
	return func(_ context.Context, adminUserID, targetUserID string) error {
		log.Info("admin impersonation", "admin", adminUserID, "target", targetUserID)
		return nil
	}
}

// installAdmin bootstraps the first platform admin while zero admins exist.
func (s *fullState) installAdmin(ctx context.Context) error {
	if err := admin.BootstrapPlatformAdmin(ctx, s.a.pool, s.opts.BootstrapAdminEmail, s.a.log); err != nil {
		s.a.log.Error("bootstrap platform admin", "err", err)
		return err
	}
	return nil
}

// mountAdmin mounts the admin domain: stats/users/workspaces/audit/analytics
// plus the user-ops, workspace-ops and billing-ops surfaces.
func (s *fullState) mountAdmin(mux *webx.Mux) {
	log := s.a.log
	adminRepo := adminpg.New(s.a.pool)
	billingAdminSvc := billingapp.NewBillingAdminService(s.billingSvc, billingpg.New(s.a.pool), s.now, log).
		WithUsage(s.quotaSvc.Usage).
		WithChannelSettings(s.a.settings).
		WithChannelRefresher(s.channels).
		WithPlanUpdated(s.planUpdateHook())
	billingOps := &bridge.BillingOps{Svc: billingAdminSvc}
	adminSvc := adminapp.NewAdminService(adminRepo, s.now).
		WithAuditor(s.a.Audit()).
		WithSessionRevoker(s.idRepo).
		WithPlanChanger(billingOps)
	adminhttp.Mount(mux, adminhttp.Deps{
		Svc:             adminSvc,
		Rec:             s.a.auditor,
		Sessions:        s.idRepo,
		AuthCfg:         &s.a.authCfg,
		TrustedProxies:  s.a.trustedProxies,
		AnalyticsRecent: analyticsRecentAdapter{svc: s.analyticsSvc},
		Hooks: &admin.Hooks{
			OnImpersonation: defaultImpersonationHook(log),
		},
	})

	userCreator := bridge.NewUserCreator(s.accountSvc)
	userOpsSvc := adminapp.NewUserOpsService(adminSvc).
		WithUserOps(bridge.NewUserOps(s.sessionsSvc, s.tokenSvc, s.accountSvc, adminRepo)).
		WithWorkspaceLister(bridge.NewWorkspaceLister(adminRepo)).
		WithUserCreator(userCreator)
	adminhttp.MountUserOps(mux, adminhttp.UserOpsDeps{
		Deps:        adminhttp.Deps{Svc: adminSvc},
		Ops:         userOpsSvc,
		UserCreator: userCreator,
	})

	wsOpsSvc := adminapp.NewWsOpsService(adminSvc).
		WithWorkspaceOps(&bridge.WsOps{Svc: s.workspaces}).
		WithQuotaGranter(s.quotaSvc).
		WithAnnouncer(bridge.NewAnnouncer(s.notifySvc, adminRepo)).
		WithAnalyticsEvents(analyticsRecentAdapter{svc: s.analyticsSvc})
	adminhttp.MountWsOps(mux, adminhttp.WsOpsDeps{Svc: wsOpsSvc})

	billingOpsSvc := adminapp.NewBillingOpsService(adminSvc).
		WithBillingOps(billingOps).
		WithWebhookOps(&bridge.WebhookOps{Svc: s.whkSvc})
	adminhttp.MountBillingOps(mux, adminhttp.BillingOpsDeps{Svc: billingOpsSvc})
}

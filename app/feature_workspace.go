package app

import (
	"context"
	"time"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/workspace"
	workspacehttp "github.com/haozing/ploykit/workspace/adapters/http"
	workspacepg "github.com/haozing/ploykit/workspace/adapters/pgrepo"
	workspaceapp "github.com/haozing/ploykit/workspace/app"
	"github.com/jackc/pgx/v5"
)

// installWorkspace builds the workspace repository/service, the teardown hook
// and the X-Workspace-Id header middleware.
func (s *fullState) installWorkspace(_ context.Context) error {
	log := s.a.log
	s.wsRepo = workspacepg.New(s.a.pool)
	s.workspaces = workspaceapp.NewWorkspaceService(
		s.wsRepo, s.authorizer, s.mailer, s.a.auditor,
		workspaceapp.WorkspaceConfig{MaxPerUser: 5}, s.now,
	)
	s.workspaces.WithHooks(workspace.WorkspaceHooks{
		OnTeardown: func(_ context.Context, _ pgx.Tx, workspaceID string) error {
			log.Info("workspace teardown", "ws", workspaceID)
			return nil
		},
	})
	s.wsMW = workspacehttp.WorkspaceHeaderCtx(s.wsRepo)
	s.a.SetWorkspace(s.wsRepo)
	s.a.SetWsMW(s.wsMW)
	return nil
}

func (s *fullState) mountWorkspace(mux *webx.Mux) {
	workspacehttp.Mount(mux, workspacehttp.Deps{
		Svc:         s.workspaces,
		Members:     s.wsRepo,
		Authz:       s.authorizer,
		StepUp:      webx.RequireRecentAuth(15 * time.Minute),
		StrongGuard: s.strongMW,
	})
}

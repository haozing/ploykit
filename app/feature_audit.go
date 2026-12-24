package app

import (
	"context"

	audithttp "github.com/haozing/ploykit/audit/adapters/http"
	auditworkers "github.com/haozing/ploykit/audit/adapters/workers"
	"github.com/haozing/ploykit/platform/pgpart"
	"github.com/haozing/ploykit/platform/webx"
)

// installAudit registers the audit retention worker (the recorder itself is
// created by App.New; EnsurePartitionsWithRetention already ran there).
func (s *fullState) installAudit(_ context.Context) error {
	s.a.Workers().Add(&auditworkers.RetentionWorker{Table: &pgpart.Table{
		Pool:            s.a.pool,
		Parent:          "audit_event",
		RetentionMonths: auditRetentionMonths(s.cfg),
	}})
	return nil
}

func (s *fullState) mountAudit(mux *webx.Mux) {
	audithttp.Mount(mux, audithttp.Deps{Rec: s.a.auditor, WsMW: s.wsMW, Authz: s.authorizer})
}

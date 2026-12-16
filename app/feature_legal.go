package app

import (
	"context"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/legal"
	legalhttp "github.com/haozing/ploykit/legal/adapters/http"
	"github.com/haozing/ploykit/platform/webx"
)

// installLegal registers the legal documents and wires the compliance module
// (settings keys, billing-model reconciliation, acceptance hooks).
func (s *fullState) installLegal(_ context.Context) error {
	log := s.a.log
	if err := legal.RegisterDocs(s.opts.LegalDocs...); err != nil {
		log.Error("legal docs registration", "err", err)
		return err
	}
	channels := s.channels
	legalMod, err := legal.Wire(legal.Config{
		Pool:    s.a.pool,
		Store:   s.a.settings,
		Log:     log,
		Auditor: s.a.auditor,
		ProcessorName: func() string {
			if channels == nil {
				return ""
			}
			ns := channels.OrderedNames()
			if len(ns) == 0 {
				return ""
			}
			return billingapp.ProcessorDisplayName(ns[0])
		},
		SiteURL: func() string { return s.cfg.SiteURL },
	})
	if err != nil {
		log.Error("legal wire", "err", err)
		return err
	}
	s.legalMod = legalMod
	return nil
}

func (s *fullState) mountLegal(mux *webx.Mux) {
	svc := s.legalMod.Service()
	legalhttp.Mount(mux, legalhttp.Deps{Svc: svc})
	legalhttp.MountAdmin(mux, legalhttp.AdminDeps{
		Mod: s.legalMod, Svc: svc, Guard: adminhttp.PlatformAdminGuard(),
	})
}

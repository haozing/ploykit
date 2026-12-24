package app

import (
	"context"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	auditrec "github.com/haozing/ploykit/audit"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/legal"
	legalhttp "github.com/haozing/ploykit/legal/adapters/http"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
)

// Compile-time wiring checks: the composition layer is where legal meets the
// settings/audit implementations (legal itself imports neither domain, A2/A3).
var (
	_ legal.SettingsStore = legalSettingsStore{}
	_ legal.Auditor       = (*auditrec.Recorder)(nil)
)

// legalSettingsStore adapts *settings.Store to the legal module's local
// SettingsStore port, translating legal.KeySpec into settings.KeySpec. It
// keeps the legal package free of a lateral settings import (A3).
type legalSettingsStore struct{ store *settings.Store }

func (a legalSettingsStore) RegisterKeys(specs ...legal.KeySpec) error {
	conv := make([]settings.KeySpec, len(specs))
	for i, s := range specs {
		conv[i] = settings.KeySpec{
			Key:         s.Key,
			Description: s.Description,
			Sensitive:   s.Sensitive,
			Public:      s.Public,
			Env:         s.Env,
			Default:     s.Default,
			Validate:    s.Validate,
			Normalize:   s.Normalize,
		}
	}
	return a.store.RegisterKeys(conv...)
}

func (a legalSettingsStore) EffectiveValues(ctx context.Context, keys ...string) (map[string]string, error) {
	return a.store.EffectiveValues(ctx, keys...)
}

func (a legalSettingsStore) EffectiveKey(ctx context.Context, key string) (string, error) {
	return a.store.EffectiveKey(ctx, key)
}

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
		Store:   legalSettingsStore{store: s.a.settings},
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

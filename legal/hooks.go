package legal

import (
	"context"
	"time"

	"github.com/haozing/ploykit/platform/webx"
)

// Hooks is the local lifecycle hook pair the legal module emits (acceptance
// evidence, LC-3, audit L3). It mirrors the identity domain's IdentityHooks
// fields one-for-one without importing identity (A2): the composition layer
// (app/feature_provisioning.go) adapts it into identity.IdentityHooks and
// chains it with the other hooks a product already wires:
//
//	sessions.WithHooks(identity.ChainHooks(
//		provisioning.PersonalWorkspace(cfg), identity.IdentityHooks{
//			AfterRegister: legalHooks.AfterRegister,
//			AfterLogin:    legalHooks.AfterLogin,
//		}))
//
// Both hooks honor the identity contract verbatim: they are idempotent (the
// (user_id, doc_key, doc_version) unique key + ON CONFLICT DO NOTHING — not
// code discipline), and they return errors instead of logging, letting the
// identity firing sites apply their documented semantics — AfterRegister
// failures become LoginResult.ProvisioningPending and re-fire on the next
// login; AfterLogin failures are logged at WARN and never block the login.
// With no registered active docs both hooks are no-ops.
type Hooks struct {
	AfterRegister func(ctx context.Context, userID string) error
	AfterLogin    func(ctx context.Context, userID, sessionID string) error
}

// Hooks returns the acceptance-evidence hook pair.
func (m *Module) Hooks() Hooks {
	return Hooks{
		AfterRegister: m.afterRegister,
		AfterLogin:    m.afterLogin,
	}
}

// afterRegister records a signup acceptance for EVERY registered doc that is
// already in effect (EffectiveFrom <= now) — registration paths are the
// strongest consent signal and the identity contract fires this hook on all of
// them (password, admin create, OAuth JIT, code JIT).
//
// Admin-provisioned accounts are the exception: when the request ctx carries
// the acting administrator's principal (POST /api/admin/users), the evidence
// would capture the administrator's IP/browser under the new user's name —
// that is not the user's consent. Skip the write until the user signs in
// themselves (AfterLogin backfills non-material docs) or explicitly accepts.
func (m *Module) afterRegister(ctx context.Context, userID string) error {
	docs := activeDocs(RegisteredDocs(), m.nowTime())
	if len(docs) == 0 {
		return nil
	}
	if p := webx.PrincipalFrom(ctx); p != nil && p.IsPlatformAdmin && p.UserID != userID {
		return nil
	}
	_, err := m.repo.InsertAcceptances(ctx, rowsFor(userID, docs, MethodSignup, evidenceFrom(ctx)))
	return err
}

// afterLogin backfills login_implicit acceptances: only docs that are in
// effect now and whose CURRENT version the user has never recorded (any
// method) get a row, so the steady state is one lookup per login and zero
// writes. This is also the convergence path for an AfterRegister failure: the
// next login writes what the registration could not.
//
// MaterialChange docs are excluded on purpose: an implicit "signing in means
// agreeing" inference must never be stretched into acceptance of a material
// change — those require an explicit Reaccept, which upgrades the evidence row.
func (m *Module) afterLogin(ctx context.Context, userID, _ string) error {
	docs := implicitDocs(RegisteredDocs(), m.nowTime())
	if len(docs) == 0 {
		return nil
	}
	missing, err := m.repo.UnacceptedDocs(ctx, userID, docs)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	_, err = m.repo.InsertAcceptances(ctx, rowsFor(userID, missing, MethodLoginImplicit, evidenceFrom(ctx)))
	return err
}

// activeDocs filters docs to those whose EffectiveFrom date has arrived: a
// future-dated version is not current yet and must neither be recorded as
// accepted nor published as the current version.
func activeDocs(docs []Doc, now time.Time) []Doc {
	out := make([]Doc, 0, len(docs))
	for _, d := range docs {
		if !d.EffectiveFrom.After(now) {
			out = append(out, d)
		}
	}
	return out
}

// implicitDocs filters active docs down to the ones implicit login consent can
// cover (MaterialChange requires an explicit acceptance).
func implicitDocs(docs []Doc, now time.Time) []Doc {
	active := activeDocs(docs, now)
	out := make([]Doc, 0, len(active))
	for _, d := range active {
		if d.MaterialChange {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (m *Module) nowTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// evidence captures the request's client environment from the ctx carriers
// injected by the webx middleware: the server-resolved IP
// (webx.ClientMetadata, same source as the access log) and the
// self-reported platform triple. Structured values only — the raw
// User-Agent string is deliberately never stored.
type evidence struct {
	ip, platform, version, os string
}

func evidenceFrom(ctx context.Context) evidence {
	var e evidence
	e.ip = webx.ClientIPFrom(ctx)
	e.platform, e.version, e.os = webx.ClientMetadataFrom(ctx)
	return e
}

// rowsFor builds one evidence row per doc with the same captured client
// environment; the repo's ON CONFLICT DO NOTHING keeps every row idempotent.
func rowsFor(userID string, docs []Doc, method string, env evidence) []Acceptance {
	rows := make([]Acceptance, 0, len(docs))
	for _, d := range docs {
		rows = append(rows, Acceptance{
			UserID:         userID,
			DocKey:         d.Key,
			DocVersion:     d.Version,
			Method:         method,
			IP:             env.ip,
			ClientPlatform: env.platform,
			ClientVersion:  env.version,
			ClientOS:       env.os,
		})
	}
	return rows
}

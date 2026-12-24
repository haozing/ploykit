package legal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SettingsStore is the settings surface the legal module consumes; the
// composition layer (app) adapts *settings.Store to it, and hermetic tests
// substitute a fake. It uses the legal package's own KeySpec type so this
// package never imports the settings domain (A3).
type SettingsStore interface {
	RegisterKeys(specs ...KeySpec) error
	// EffectiveValues is the batched read of the requested keys (DB row >
	// env fallback > default): it only decrypts sensitive keys among the
	// requested set, so an unrelated sealed key that cannot unseal in this
	// environment cannot fail a read of the non-sensitive legal_* group.
	EffectiveValues(ctx context.Context, keys ...string) (map[string]string, error)
	// EffectiveKey is the single-key read the boot-time reconciliation uses:
	// unlike a wholesale Effective it cannot fail because of an UNRELATED
	// sealed key (settings.Store.EffectiveKey doc — the no-SEAL_KEY
	// amplification bug).
	EffectiveKey(ctx context.Context, key string) (string, error)
}

// Config wires the legal module. Pool and Store are required; everything
// else is optional and silently degrades: without Auditor the re-acceptance
// action skips the audit trail, without ProcessorName / SiteURL the
// corresponding placeholders resolve to empty strings (the compliance card
// red-lights them). ProcessorName is a CALLBACK on purpose — this package
// must never import billing; the integrator passes e.g. the current
// merchant-of-record display name, and switching payment channels updates
// every legal text that references the processor without a code change.
type Config struct {
	Pool  *pgxpool.Pool
	Store SettingsStore
	Log   *slog.Logger

	// Auditor optionally receives re-acceptance audit records
	// (*audit.Recorder satisfies the interface).
	Auditor Auditor

	// ProcessorName resolves the payment_processor_name placeholder live
	// (e.g. "Waffo Pancake"); nil = always empty.
	ProcessorName func() string

	// SiteURL resolves the site_url placeholder live; nil = always empty.
	SiteURL func() string
}

// Module is everything legal.Wire mounts. It is inert by itself — the
// integrator decides which pieces to attach: Hooks() onto the identity
// services (via identity.ChainHooks when other hooks already occupy the
// slots), Service() onto the re-acceptance/admin handlers, PublicConfig
// onto the public /config payload.
type Module struct {
	repo          AcceptanceRepo
	store         SettingsStore
	processorName func() string
	siteURL       func() string
	log           *slog.Logger
	now           func() time.Time
	service       *Service
}

// Wire is the one-line product integration (LC-1, the
// provisioning.PersonalWorkspace precedent): it registers the whole
// legal_* settings key group on the store, reconciles every registered doc
// against the legal_billing_model setting (fail-fast — call RegisterDocs
// BEFORE Wire so the reconciliation sees them), warns (never fails) when the
// legal identity values behind the compliance copy are still empty
// placeholders, and returns the mountable pieces. A product that never calls
// Wire keeps today's behavior exactly.
func Wire(cfg Config) (*Module, error) {
	if cfg.Pool == nil {
		return nil, errors.New("legal: Config.Pool is required")
	}
	if cfg.Store == nil {
		return nil, errors.New("legal: Config.Store is required")
	}
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	if err := cfg.Store.RegisterKeys(KeySpecs()...); err != nil {
		return nil, fmt.Errorf("legal: register settings keys: %w", err)
	}
	if err := reconcileBillingModel(cfg.Store); err != nil {
		return nil, err
	}
	// Non-blocking by design: an empty entity name is a legitimate pre-launch
	// state (the admin compliance card red-lights it), so it must never refuse
	// the boot the way the billing-model reconciliation does.
	warnUnfilledLegalIdentity(cfg.Store, log)
	repo := NewAcceptanceRepo(cfg.Pool)
	m := &Module{
		repo:          repo,
		store:         cfg.Store,
		processorName: cfg.ProcessorName,
		siteURL:       cfg.SiteURL,
		log:           log,
		now:           time.Now,
		service: &Service{
			repo:    repo,
			auditor: cfg.Auditor,
			now:     time.Now,
		},
	}
	return m, nil
}

// warnUnfilledLegalIdentity emits ONE non-blocking startup warning when docs
// are registered but any of the three identity values behind the compliance
// copy (entity name, jurisdiction, contact email) is still empty.
//
// Why warn and not fail: unlike the billing-model reconciliation — a mismatch
// there is a regulatory lie and refuses the boot — an empty entity name is a
// legitimate pre-launch state: KeySpecs allows empty everywhere and the admin
// compliance card red-lights it. But "legitimate while developing" silently
// becomes "shipped to paying customers with an empty subject in the terms"
// when nothing speaks up at boot (field report: /config returned
// entity_name/jurisdiction/contact_email all empty with zero startup
// warnings). One log line at Wire time is the loudest non-fatal signal.
//
// Reads use EffectiveKey, same reason as reconcileBillingModel: a single-key
// read cannot be failed by an UNRELATED sealed key (no PLOYKIT_SEAL_KEY).
// Even a genuine read failure only gets its own warning — this helper never
// returns an error, so it can never fail the boot.
func warnUnfilledLegalIdentity(store SettingsStore, log *slog.Logger) {
	docs := RegisteredDocs()
	if len(docs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var missing []string
	for _, key := range []string{KeyEntityName, KeyJurisdiction, KeyContactEmail} {
		v, err := store.EffectiveKey(ctx, key)
		if err != nil {
			log.Warn("legal: startup identity check: read setting", "key", key, "err", err)
			continue
		}
		if strings.TrimSpace(v) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return
	}
	log.Warn("legal: identity is still empty — the compliance copy (terms/privacy) renders empty entity/jurisdiction/contact placeholders; set it via /admin settings or env before commercial launch",
		"missing", strings.Join(missing, ","),
		"docs", len(docs),
	)
}

// reconcileBillingModel enforces the Waffo template's three-way billing
// chapter against the live site: with docs registered, the effective
// legal_billing_model (DB row > env LEGAL_BILLING_MODEL > default) must be
// set and match EVERY doc's declared BillingModel. A doc declaring v1 while
// the site sells v2 credits is a regulatory lie — better a boot error than a
// disputed chargeback (plan F8: the template checklist becomes automated).
func reconcileBillingModel(store SettingsStore) error {
	docs := RegisteredDocs()
	if len(docs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Single-key read on purpose: Effective would fail wholesale when any
	// unrelated sealed key cannot unseal in this environment (no
	// PLOYKIT_SEAL_KEY), amplifying a mailer credential into refusing the
	// whole app startup (found live in the shuijing smoke).
	model, err := store.EffectiveKey(ctx, KeyBillingModel)
	if err != nil {
		return fmt.Errorf("legal: billing-model reconciliation: read %s: %w", KeyBillingModel, err)
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("legal: %s is unset while %d doc(s) are registered — set the key (or env LEGAL_BILLING_MODEL) to one of %s / %s / %s; the billing chapter and the live site must agree",
			KeyBillingModel, len(docs), BillingV1Subscription, BillingV2Credits, BillingV3Hybrid)
	}
	for _, d := range docs {
		if d.BillingModel != model {
			return fmt.Errorf("legal: billing model mismatch: %s = %q but doc %q (version %s) declares %q — fix the setting or the Doc; the billing chapter and the live site must agree",
				KeyBillingModel, model, d.Key, d.Version, d.BillingModel)
		}
	}
	return nil
}

// Service exposes the principal-facing and admin operations (Reaccept,
// AcceptancesByUser).
func (m *Module) Service() *Service { return m.service }

// SiteURL resolves the site_url placeholder live ("" when unwired).
func (m *Module) SiteURL() string {
	if m.siteURL == nil {
		return ""
	}
	return strings.TrimSpace(m.siteURL())
}

// Placeholders resolves every known placeholder to its live value: the six
// legal_* settings keys (DB row > env > default, non-sensitive only) plus the
// payment_processor_name and site_url callbacks. All values are trimmed.
// A settings read failure is logged and degrades to empty values — callers
// (PublicConfig, Compliance) still answer with the rest of their payload.
func (m *Module) Placeholders(ctx context.Context) map[string]string {
	out := map[string]string{
		"payment_processor_name": m.processor(),
		"site_url":               m.SiteURL(),
	}
	keys := []string{KeyEntityName, KeyEntityAddress, KeyJurisdiction, KeyContactEmail, KeyBillingModel, KeyMinAge}
	for _, k := range keys {
		out[k] = ""
	}
	if m.store == nil {
		return out
	}
	vals, err := m.store.EffectiveValues(ctx, keys...)
	if err != nil {
		m.log.Error("legal: read placeholder settings", "err", err)
		return out
	}
	for _, k := range keys {
		out[k] = strings.TrimSpace(vals[k])
	}
	return out
}

// LegalPublic is the `legal` block of the public /config payload (LC-6,
// audit L6 — rides the existing endpoint, no new fetch surface). Unfilled
// keys render as empty strings on purpose: the admin compliance card
// red-lights exactly those gaps, and product legal pages substitute them.
type LegalPublic struct {
	EntityName    string      `json:"entity_name"`
	EntityAddress string      `json:"entity_address"`
	Jurisdiction  string      `json:"jurisdiction"`
	ProcessorName string      `json:"processor_name"`
	ContactEmail  string      `json:"contact_email"`
	MinAge        string      `json:"min_age"`
	BillingModel  string      `json:"billing_model"`
	SiteURL       string      `json:"site_url"`
	Docs          []PublicDoc `json:"docs"`
}

// PublicDoc is one document's published identity inside the legal block.
type PublicDoc struct {
	Key            string `json:"key"`
	Version        string `json:"version"`
	EffectiveFrom  string `json:"effective_from"`
	MaterialChange bool   `json:"material_change"`
}

// PublicConfig resolves the legal block live: settings values (DB row >
// env > default, hot-reloaded per request), the processor-name callback,
// and the registered docs' versions and effective dates. A settings read
// failure degrades honestly: the value fields stay empty, the docs list
// still publishes, and the error is logged — a public config endpoint must
// answer, and the compliance card surfaces the gap.
func (m *Module) PublicConfig(ctx context.Context) LegalPublic {
	ph := m.Placeholders(ctx)
	return LegalPublic{
		EntityName:    ph[KeyEntityName],
		EntityAddress: ph[KeyEntityAddress],
		Jurisdiction:  ph[KeyJurisdiction],
		ProcessorName: ph["payment_processor_name"],
		ContactEmail:  ph[KeyContactEmail],
		MinAge:        ph[KeyMinAge],
		BillingModel:  ph[KeyBillingModel],
		SiteURL:       ph["site_url"],
		Docs:          publicDocs(m.nowTime()),
	}
}

// publicDocs publishes the docs that are in effect at now (a future-dated
// version is not the current version yet), in registration order.
func publicDocs(now time.Time) []PublicDoc {
	docs := activeDocs(RegisteredDocs(), now)
	out := make([]PublicDoc, 0, len(docs))
	for _, d := range docs {
		out = append(out, PublicDoc{
			Key:            d.Key,
			Version:        d.Version,
			EffectiveFrom:  d.EffectiveFrom.UTC().Format("2006-01-02"),
			MaterialChange: d.MaterialChange,
		})
	}
	return out
}

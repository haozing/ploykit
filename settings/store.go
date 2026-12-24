package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/haozing/ploykit/platform/sealx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// storeRepo is the persistence seam behind Store. The shipped implementation
// is Postgres (pgStoreRepo over the shared pool); hermetic tests substitute a
// fake so the validation/sealing/error-isolation logic is covered without a
// live database.
type storeRepo interface {
	get(ctx context.Context, key string) (value string, found bool, err error)
	getMany(ctx context.Context, keys []string) (map[string]string, error)
	all(ctx context.Context) (map[string]string, error)
	upsert(ctx context.Context, key, value, actor string) error
	upsertMany(ctx context.Context, kv map[string]string, actor string) error
}

type pgStoreRepo struct {
	pool *pgxpool.Pool
}

func (r pgStoreRepo) get(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := r.pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// getMany reads the requested keys in ONE round trip (the N+1 fix for
// Effective/EffectiveValues/PublicEffective): keys with no row are simply
// absent from the returned map.
func (r pgStoreRepo) getMany(ctx context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT key, value FROM site_settings WHERE key = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (r pgStoreRepo) all(ctx context.Context) (map[string]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT key, value FROM site_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (r pgStoreRepo) upsert(ctx context.Context, key, value, actor string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO site_settings (key, value, updated_at, updated_by)
		VALUES ($1, $2, now(), $3)
		ON CONFLICT (key) DO UPDATE
		SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by`,
		key, value, actor)
	return err
}

func (r pgStoreRepo) upsertMany(ctx context.Context, kv map[string]string, actor string) error {
	if len(kv) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for k, v := range kv {
		if _, err := tx.Exec(ctx, `
			INSERT INTO site_settings (key, value, updated_at, updated_by)
			VALUES ($1, $2, now(), $3)
			ON CONFLICT (key) DO UPDATE
			SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by`,
			k, v, actor); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type Store struct {
	repo storeRepo
	env  func(string) string
	// sealer encrypts sensitive keys (IsSensitive) at rest; nil = writes of
	// sensitive keys are rejected (fail-closed). See seal.go / WithSealer.
	sealer *sealx.Secrets

	// Product-registered custom keys (registry.go); guarded by mu. Written
	// only at boot via RegisterKeys, read on every settings surface.
	mu        sync.RWMutex
	specByKey map[string]KeySpec
	specOrder []string
}

// NewStore builds a Store over pool. It does NOT enable env fallback: keys
// with no DB row resolve straight to their Default. Use Bootstrap (which also
// seeds legacy keys and wires the env lookup) or chain WithEnvLookup when you
// need DB row > env > Default semantics.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{repo: pgStoreRepo{pool: pool}}
}

// WithEnvLookup attaches the environment lookup used for keys with no DB row
// (DB row > env fallback > Default). Returns the store for chaining.
func (s *Store) WithEnvLookup(lookup func(string) string) *Store {
	s.env = lookup
	return s
}

func (s *Store) Get(ctx context.Context, key string) (value string, found bool, err error) {
	return s.repo.get(ctx, key)
}

// Set validates and normalizes the value before sealing and writing it — the
// store is the single enforcement point, so non-HTTP callers cannot bypass
// the whitelist/validation rules the admin PUT path honors. Sensitive keys
// are never trimmed (credentials may carry meaningful whitespace) and refuse
// the MaskedValue placeholder (a masked read-back must not overwrite a
// credential).
func (s *Store) Set(ctx context.Context, key, value, actor string) error {
	return s.SetMany(ctx, map[string]string{key: value}, actor)
}

// SetMany writes multiple keys in ONE transaction (billing fix #11,
// 2026-10-24): the admin channel-fields save submits a whole card and used to
// loop Set() per key — a mid-loop failure left a half-saved channel for the
// hot-reload registry to pick up. Validation, normalization and sealing of
// every key happen up front so a rejected value/seal never opens (or
// partially commits) the transaction. An empty map is a no-op.
func (s *Store) SetMany(ctx context.Context, kv map[string]string, actor string) error {
	if len(kv) == 0 {
		return nil
	}
	sealed := make(map[string]string, len(kv))
	for k, v := range kv {
		if err := s.Validate(k, v); err != nil {
			return err
		}
		v = s.Normalize(k, v)
		sv, err := s.sealValue(k, v)
		if err != nil {
			return err
		}
		sealed[k] = sv
	}
	return s.repo.upsertMany(ctx, sealed, actor)
}

func (s *Store) All(ctx context.Context) (map[string]string, error) {
	return s.repo.all(ctx)
}

// BillingChannelFields returns every billing_channel.<name>.<field> row with
// values unsealed, grouped by channel name (BC-5 hot-read; same shape as
// SMTPConfig). Rows outside the prefix and malformed keys are skipped. A row
// that fails to unseal is SKIPPED with a warn log naming the key — the read
// still returns a partial map and nil error (billing fix #5, 2026-10-24):
// one poisoned row (legacy plaintext, rotated seal key) used to error the
// whole read and take EVERY channel down with it; now it only leaves that one
// channel unconfigured until the credential is re-saved. The sealx fail-closed
// discipline is unchanged for the row itself: the unreadable value is never
// returned, never fallen back to plaintext — skipping is a refusal, not a
// degradation. A channel with no rows is absent from the map. This is the
// source the hot-reload channel registry polls.
func (s *Store) BillingChannelFields(ctx context.Context) (map[string]map[string]string, error) {
	all, err := s.All(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for k, v := range all {
		rest, ok := strings.CutPrefix(k, BillingChannelKeyPrefix)
		if !ok {
			continue
		}
		name, field, ok := strings.Cut(rest, ".")
		if !ok || name == "" || field == "" || strings.Contains(field, ".") {
			continue
		}
		// Registered keys can never live under the reserved billing_channel.
		// prefix (RegisterKeys rejects it), so the package-level rule is
		// exact here.
		if IsSensitive(k) {
			plain, err := s.sealer.Unseal(v) // nil-receiver safe: errors when no sealer
			if err != nil {
				slog.Default().Warn("settings: skip unreadable billing channel credential row (channel stays unconfigured until re-saved)",
					"key", k, "err", err)
				continue
			}
			v = plain
		}
		if out[name] == nil {
			out[name] = map[string]string{}
		}
		out[name][field] = v
	}
	return out, nil
}

// resolveValue turns one stored (raw) row into the effective value:
// sensitive rows must unseal (fail-closed, no plaintext fallback), then the
// DB row > env > Default merge applies. Not finding a row never triggers the
// sealer — env fallbacks stay plaintext by design.
func (s *Store) resolveValue(key, raw string, found bool) (string, error) {
	if found && s.IsSensitive(key) {
		plain, err := s.sealer.Unseal(raw) // nil-receiver safe: errors when no sealer is configured
		if err != nil {
			return "", fmt.Errorf("settings: read sensitive key %s: %w", key, err)
		}
		raw = plain
	}
	return s.effectiveValue(key, raw, found), nil
}

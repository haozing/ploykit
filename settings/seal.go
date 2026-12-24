package settings

import (
	"errors"
	"fmt"

	"github.com/haozing/ploykit/platform/sealx"
)

// ErrNoSealer is returned when a sensitive key is written without a
// configured sealer. Fail-closed by design: no plaintext credential ever
// lands in the generic site_settings table — PLOYKIT_SEAL_KEY unset means
// sensitive writes are rejected, not degraded (AGENTS.md sealx constraint).
// It wraps sealx.ErrNoKey so callers that cannot import this package (billing
// reaches the store through its own structural port) still classify the error
// with errors.Is(err, sealx.ErrNoKey) and surface a 503 "configure the seal
// key" instead of a 500 (billing fix #10).
var ErrNoSealer = fmt.Errorf("%s: %w",
	"settings: sensitive key requires a configured sealer (PLOYKIT_SEAL_KEY)", sealx.ErrNoKey)

// ErrMaskedValue is returned when a sensitive key is written with the
// MaskedValue placeholder. Masked read-backs mean "unchanged"; sealing
// "******" as a credential would silently replace the stored secret.
var ErrMaskedValue = errors.New("settings: refusing to store the masked placeholder as a sensitive value")

// WithSealer attaches the credential sealer used to encrypt sensitive keys
// (v1: smtp_pass) at rest. Call it once after Bootstrap/NewStore and before
// the first admin write; returns the store for chaining. Build the argument
// with sealx.NewSecretsFromEnv() (nil when PLOYKIT_SEAL_KEY is unset —
// sensitive writes then stay rejected and reads of stored rows error, which
// is the intended posture).
//
// Sealing lives on the Store rather than on the HTTP adapter on purpose: it
// is a storage property, and every writer (admin UI today, product code
// tomorrow) gets the same guarantee.
func (s *Store) WithSealer(secrets *sealx.Secrets) *Store {
	s.sealer = secrets
	return s
}

// sealValue seals value when key is sensitive (built-ins per the package-level
// rule, registered keys per the store registry); plain keys pass through.
func (s *Store) sealValue(key, value string) (string, error) {
	if !s.IsSensitive(key) {
		return value, nil
	}
	if value == MaskedValue {
		return "", fmt.Errorf("%w: key %s", ErrMaskedValue, key)
	}
	if s.sealer == nil {
		return "", ErrNoSealer
	}
	sealed, err := s.sealer.Seal(value)
	if err != nil {
		return "", fmt.Errorf("settings: seal %s: %w", key, err)
	}
	return sealed, nil
}

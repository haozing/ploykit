package webx

import "testing"

// TestErrorCodeVocabulary pins the product-facing error-code strings. These
// constants are the single source of truth for the cross-stack contract
// (docs/openapi.yaml Error schema, packages/ui/src/lib/api-error.ts, and the
// docs in docs/api-conventions.md): external product modules cannot import
// internal packages, so nothing here may drift silently. This replaces the
// former parity comparison against the retired internal/contract/apierr
// package (docs/architecture.md §2.3).
func TestErrorCodeVocabulary(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"CodeUnauthenticated", CodeUnauthenticated, "E_UNAUTHENTICATED"},
		{"CodeForbidden", CodeForbidden, "E_FORBIDDEN"},
		{"CodeNotFound", CodeNotFound, "E_NOT_FOUND"},
		{"CodeValidation", CodeValidation, "E_VALIDATION"},
		{"CodeConflict", CodeConflict, "E_CONFLICT"},
		{"CodeRateLimited", CodeRateLimited, "E_RATE_LIMITED"},
		{"CodeQuotaExceeded", CodeQuotaExceeded, "E_QUOTA_EXCEEDED"},
		{"CodeInternal", CodeInternal, "E_INTERNAL"},
		{"CodeTimeout", CodeTimeout, "E_TIMEOUT"},
		{"CodePayloadTooLarge", CodePayloadTooLarge, "E_PAYLOAD_TOO_LARGE"},
		{"CodeUnavailable", CodeUnavailable, "E_UNAVAILABLE"},
		{"CodeReauthRequired", CodeReauthRequired, "E_REAUTH_REQUIRED"},
		{"CodeAuthTransportConflict", CodeAuthTransportConflict, "E_AUTH_TRANSPORT_CONFLICT"},
		{"CodeTurnstile", CodeTurnstile, "E_TURNSTILE"},
	}
	seen := make(map[string]string, len(cases))
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q (wire-format contract: update docs/openapi.yaml + packages/ui/src/lib/api-error.ts together)",
				c.name, c.got, c.want)
		}
		if prev, dup := seen[c.got]; dup {
			t.Errorf("%s duplicates %s with code %q: each error code must be unique", c.name, prev, c.got)
		}
		seen[c.got] = c.name
	}
}

// TestCodeConflictIsNotRevisionConflict preserves the ruling behind the
// deleted apierr.Conflict alias: optimistic-lock conflicts use the shared
// E_CONFLICT wire code. The old duplicate E_REVISION_CONFLICT spelling is not
// part of the vocabulary and must not creep back as a parallel constant.
func TestCodeConflictIsNotRevisionConflict(t *testing.T) {
	if CodeConflict != "E_CONFLICT" {
		t.Errorf("CodeConflict = %q, want E_CONFLICT", CodeConflict)
	}
	if CodeConflict == "E_REVISION_CONFLICT" {
		t.Error("CodeConflict must stay E_CONFLICT; E_REVISION_CONFLICT was retired with internal/contract/apierr")
	}
}

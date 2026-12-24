package arch

import (
	"testing"

	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wsx"
)

// TestPATPrefixParity pins the default PAT token prefix across its three
// package-level constants. The PAT chain spans three layers: identity/domain
// mints the token, webx parses the Bearer header, and wsx authenticates the
// first WebSocket control frame. If any default constant drifts, tokens minted
// by one layer under the default are silently rejected by another — a break
// with no compile-time signal.
//
// Scope note: this test covers the unconfigured constants only. The runtime
// prefix is configurable in five independent places, and a product that
// customizes it must keep all five in sync itself (the app composition layer
// does not currently derive them from a single source):
//   - identity/app TokenService.WithPATPrefix (mint)
//   - identity/adapters/pgrepo Config.PATPrefix (ResolvePAT)
//   - webx.AuthConfig.PATPrefix (ClassifyTransport)
//   - webx.CSRFConfig.PATPrefix (CSRF transport classification)
//   - wsx.Hub.PATPrefix (first-frame auth)
//
// See docs/platform-api-index.md (DefaultPATPrefix row).
//
// webx.DefaultPATPrefix is the canonical constant (lowest layer, importable by
// everyone who needs it). identity/domain keeps a mirrored const because the
// domain layer is deliberately pure stdlib (no framework imports), and wsx
// aliases webx. Pinning the defaults still turns accidental drift into a build
// failure.
//
// The "tk_" anchor is asserted separately: renaming the prefix is a wire-format
// change (every stored token hash and every deployed client is affected), not
// a refactor — it must be a conscious decision, not collateral drift.
// (orkome field feedback F6.)
func TestPATPrefixParity(t *testing.T) {
	const anchor = "tk_"

	if webx.DefaultPATPrefix != anchor {
		t.Errorf("webx.DefaultPATPrefix = %q, want anchor %q: the canonical constant drifted; renaming the prefix is a wire-format change affecting all stored tokens", webx.DefaultPATPrefix, anchor)
	}
	if domain.DefaultPATPrefix != webx.DefaultPATPrefix {
		t.Errorf("identity/domain.DefaultPATPrefix = %q, want %q: the mint side must mirror the canonical webx constant (PAT chain: mint -> parse -> ws auth)", domain.DefaultPATPrefix, webx.DefaultPATPrefix)
	}
	if wsx.DefaultPATPrefix != webx.DefaultPATPrefix {
		t.Errorf("wsx.DefaultPATPrefix = %q, want %q: the ws auth gate must mirror the canonical webx constant (PAT chain: mint -> parse -> ws auth)", wsx.DefaultPATPrefix, webx.DefaultPATPrefix)
	}
}

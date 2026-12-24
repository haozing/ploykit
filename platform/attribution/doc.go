// Package attribution implements server-side first-touch attribution
// primitives: UTM/referrer parsing with a strict length and character
// whitelist, a signed (versioned, HMAC-SHA256 authenticated) first-touch
// cookie, a document response middleware that captures the first landing, and
// small hook helpers for persisting the touch at registration/login.
//
// The package has zero business dependencies (it imports only the standard
// library). Persistence lives in the analytics domain; the platform package
// talks to it through the narrow Store interface.
//
// Privacy and security boundaries:
//   - Only the whitelisted marketing fields (utm_source, utm_medium,
//     utm_campaign, utm_term, utm_content, gclid), the landing path (no query
//     string), the referrer hostname (no scheme/path/query), and first_seen_at
//     are retained. Raw query strings, client IP addresses and user agents are
//     never stored.
//   - All values pass a length and character whitelist; invalid values are
//     dropped and a request with no valid attributable signal produces no
//     cookie at all.
//   - The cookie is HttpOnly, SameSite=Lax by default, and Secure follows the
//     configured SecureCookie flag (or an HTTPS request). Max-Age/Expires come
//     from the configured TTL.
//   - Cookie values are versioned and signed:
//     v1.<base64url(version||payload)>.<base64url(hmac-sha256)>. The signing
//     key comes from Config.SignKey, derived from the server authentication
//     secret with DeriveKey (domain-separated; never the raw secret).
//     Constant-time verification rejects unsigned/legacy Base64-JSON cookies,
//     tampered payloads/versions and cookies signed with another key. An empty
//     signing key fails closed: Capture writes no cookie, RequestContext
//     accepts none and Encode/WriteCookie return ErrMissingSignKey.
//   - When Capture emits Set-Cookie on a document response, it replaces the
//     response Cache-Control with a private policy (default "private,
//     no-store") so a shared cache cannot store and replay one visitor's
//     first-touch cookie to another. Existing valid cookies are never
//     overwritten; subsequent responses keep the handler's own cache policy.
//
// OAuth: the default SameSite=Lax cookie is sent on the top-level GET
// navigation back from the OAuth provider to the callback, and Path "/" makes
// it visible to both the document surface and /auth/ routes. A product must
// mount RequestContext on its /auth/ routes (or a configured prefix) so the
// cookie reaches AfterRegister/AfterLogin hooks through the context, and must
// set Config.Secure when serving behind a TLS-terminating proxy.
//
// Profile boundary: the framework composition layer chains the attribution
// hooks into the FULL profile (provisioning identity wiring) only. The SITE
// profile captures the cookie on document responses but never persists
// user_attribution rows — products deploying Site that want attribution must
// wire their own store/hooks (or do not mount Capture).
//
// Intended use: first-touch attribution is statistics/funnel data only. It is
// client-supplied marketing metadata; do not use it as the basis for
// commissions, billing, or settlement without an independent proof of
// provenance.
package attribution

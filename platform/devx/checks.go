package devx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// Check constructors for the framework's classic boot failures. Each returns
// a Check the product registers into its Doctor; all are opt-in per wiring —
// a product that genuinely doesn't use a feature skips that check.

// RiverSchemaCheck verifies the river schema was migrated (events.Migrate was
// called at boot). Symptom when skipped: the first transactional event dies
// with `relation "river_job" does not exist`, two layers away from the cause.
// conn is a plain *sql.DB (or anything running SQL) — devx does not depend on
// pgx directly here so any driver works.
func RiverSchemaCheck(conn *sql.DB) Check {
	return Check{
		Name:    "river_schema",
		Summary: "river job-queue schema is migrated (events.Migrate ran at boot)",
		Run: func(ctx context.Context) Result {
			var n int
			err := conn.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'river_job'`).Scan(&n)
			if err != nil {
				return Result{Pass: false, Detail: "cannot query the schema: " + err.Error(), FixHint: "check the database connection; the check needs SELECT on information_schema"}
			}
			if n == 0 {
				return Result{Pass: false, Detail: `table "river_job" does not exist`, FixHint: "call events.Migrate(ctx, pool) at boot after events.New and before workers start"}
			}
			return Result{Pass: true, Detail: "river_job present"}
		},
	}
}

// SealKeyCheck verifies tenant-credential encryption is configured. Without
// PLOYKIT_SEAL_KEY, new secret writes are rejected and legacy plaintext rows
// error on read — surfaced to the product as a confusing runtime failure,
// never as a boot error.
func SealKeyCheck(keyEnv string) Check {
	if keyEnv == "" {
		keyEnv = "PLOYKIT_SEAL_KEY"
	}
	return Check{
		Name:    "seal_key",
		Summary: fmt.Sprintf(sealKeyCheckSummaryFmt, keyEnv),
		Run: func(ctx context.Context) Result {
			sealKey := os.Getenv(keyEnv)
			masterSecret := os.Getenv("PLOYKIT_MASTER_SECRET")
			issue := CheckSealKey(ConfigInput{SealKey: sealKey, MasterSecret: masterSecret})
			if issue != nil {
				return Result{Pass: false, Detail: keyEnv + " is not set (and PLOYKIT_MASTER_SECRET is not set either)", FixHint: issue.Fix}
			}
			if strings.TrimSpace(sealKey) == "" {
				return Result{Pass: true, Detail: "derived from PLOYKIT_MASTER_SECRET (" + keyEnv + " is not set)"}
			}
			return Result{Pass: true, Detail: "set"}
		},
	}
}

// CookieSecureCheck catches the production trap of Secure=false cookies behind
// HTTPS (session cookies leaked over plain HTTP) and the inverse dev trap of
// forcing Secure on local HTTP (logins fail with an opaque CSRF error).
func CookieSecureCheck(secureCookie, production bool) Check {
	in := ConfigInput{Production: production, SecureCookie: secureCookie}
	return Check{
		Name:    "cookie_secure",
		Summary: cookieSecureCheckSummary,
		Run: func(ctx context.Context) Result {
			return cookieSecureCheckResult(in)
		},
	}
}

// DrainWindowCheck verifies the graceful-shutdown drain window covers the
// events soft-stop window (SoftStopTimeout + margin). A shorter Drain
// force-kills in-flight event handlers mid-work.
func DrainWindowCheck(drain, softStop time.Duration) Check {
	if softStop <= 0 {
		softStop = 30 * time.Second
	}
	margin := 15 * time.Second
	return Check{
		Name:    "drain_window",
		Summary: "workers.Drain timeout covers the events soft-stop window",
		Run: func(ctx context.Context) Result {
			need := softStop + margin
			if drain < need {
				return Result{
					Pass:    false,
					Detail:  fmt.Sprintf("Drain(%s) truncates the design window (soft-stop %s + %s margin = %s)", drain, softStop, margin, need),
					FixHint: fmt.Sprintf("drain for at least %s: wk.Drain(%d * time.Second)", need, int(need.Seconds())),
				}
			}
			return Result{Pass: true, Detail: fmt.Sprintf("Drain(%s) >= %s", drain, need)}
		},
	}
}

// HealthProbesCheck verifies the readiness endpoint actually probes
// dependencies (a bare-200 readiness check stays green through a database
// outage and the LB keeps routing to a dead instance).
func HealthProbesCheck(readyChecks int) Check {
	return Check{
		Name:    "health_probes",
		Summary: "readiness endpoint probes critical dependencies",
		Run: func(ctx context.Context) Result {
			if readyChecks == 0 {
				return Result{Pass: false, Detail: "no dependency probes registered on readiness", FixHint: "webx.NewHealth().AddCheck per critical dependency (pool ping, workers.AllHealthy); liveness stays a trivial 200"}
			}
			return Result{Pass: true, Detail: fmt.Sprintf("%d probes registered", readyChecks)}
		},
	}
}

// RLSCheck is the boot-time guardrail tying "RLS-enabled tables" to "the query
// path sets the tenant GUCs". It probes behavior, not policy text: it checks
// the connection's role first (SUPERUSER or BYPASSRLS makes every policy dead
// code — the shape behind "worked for years on the old machine", then 42501
// the day a fresh machine deployed a non-bypass role), then reads EVERY
// ENABLE+FORCE RLS table without tenant context. A GUC-based policy fails that
// read (fail-closed); rows coming back mean the policy does not reference the
// session variable or is permissive, and the RLS layer is dead weight on this
// role.
//
// Honest limits: passing proves the tables deny anonymous reads to THIS role,
// not that the policies are tenant-correct (a policy keyed to the wrong GUC,
// or a permissive OR-ed branch, can still pass). A probe error is only counted
// as protected when the table's policy raised it (classifyProbeError); an ACL
// "permission denied" error is reported as a failure because the probe could
// not verify RLS (and the table becomes visible the moment SELECT is granted).
// conn is a plain *sql.DB — devx does not depend on pgx here, so any driver
// works. Pass the same connection the application queries through; a check
// against the admin role proves nothing.

// probeVerdict sorts one failed FORCE-RLS probe.
type probeVerdict int

const (
	// probeProtected: the policy refused to answer, so the row stayed invisible.
	probeProtected probeVerdict = iota
	// probeACL: the role lacks a privilege, so RLS could not be verified.
	probeACL
	// probeFailed: the probe could not run, so RLS could not be verified.
	probeFailed
)

// rlsErrorSignatures are the policy-raised error texts matched when the driver
// exposes no SQLSTATE.
var rlsErrorSignatures = []string{
	"row-level security",
	"current_setting",
	// What current_setting('app.x') WITHOUT missing_ok actually raises on an
	// unset GUC (SQLSTATE 42704) — the canonical fail-closed policy form. The
	// message names neither the function nor "row-level security".
	"unrecognized configuration parameter",
}

// classifyProbeError decides what a failed `SELECT EXISTS (SELECT 1 FROM t)`
// probe means. The probe names no column and casts nothing, so the only
// user-defined expression the server evaluates for it is the table's RLS
// policy: an error that only an evaluated expression can raise is that policy
// refusing to answer (the protected outcome). Everything else — a missing
// privilege, a vanished relation, a canceled statement, a transport or
// context failure — proves nothing about RLS and is reported as such.
func classifyProbeError(err error) probeVerdict {
	if err == nil {
		return probeProtected
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "permission denied") {
		return probeACL
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		if policyRaised(state.SQLState()) {
			return probeProtected
		}
		return probeFailed
	}
	for _, sig := range rlsErrorSignatures {
		if strings.Contains(msg, sig) {
			return probeProtected
		}
	}
	return probeFailed
}

// policyRaised reports whether SQLSTATE code belongs to a class only an
// evaluated expression or routine can raise: data exceptions (22xxx — e.g. a
// tenant GUC holding "" failing a ::uuid cast), unrecognized configuration
// parameter (42704), RAISE EXCEPTION (P0xxx) and routine exceptions
// (2Fxxx / 38xxx / 39xxx). Connection (08), resource (53), operator
// intervention (57), privilege (42) and internal (XX) classes are excluded on
// purpose: they say nothing about the policy.
func policyRaised(code string) bool {
	if len(code) != 5 {
		return false
	}
	switch {
	case code == "42704",
		strings.HasPrefix(code, "22"),
		strings.HasPrefix(code, "2F"),
		strings.HasPrefix(code, "38"),
		strings.HasPrefix(code, "39"),
		strings.HasPrefix(code, "P0"):
		return true
	}
	return false
}
func RLSCheck(conn *sql.DB) Check {
	return Check{
		Name:    "rls_guardrail",
		Summary: "RLS-enabled tables actually reject reads without tenant context on this connection's role",
		Run: func(ctx context.Context) Result {
			// Step 1: the role must not bypass RLS, or every policy below is
			// unreachable and the probe would be theater.
			var role string
			var roleSuper, roleBypass bool
			err := conn.QueryRowContext(ctx,
				`SELECT current_user, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&role, &roleSuper, &roleBypass)
			if err != nil {
				return Result{Pass: false, Detail: "cannot inspect the connection role: " + err.Error(), FixHint: "check the database connection; the check needs SELECT on pg_roles"}
			}
			if roleSuper || roleBypass {
				return Result{
					Pass:    false,
					Detail:  fmt.Sprintf("connection role %q is superuser or BYPASSRLS: the app connection role bypasses RLS entirely; every RLS policy is dead code and tenant isolation rests on SQL WHERE alone", role),
					FixHint: "connect the app as a NOSUPERUSER NOBYPASSRLS role and route queries through pg.WithTenant",
				}
			}

			// Step 2: find the tables that demand tenant context (FORCE RLS).
			rows, err := conn.QueryContext(ctx, `SELECT n.nspname, c.relname
				FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE c.relrowsecurity AND c.relforcerowsecurity
				  AND c.relkind = 'r'
				  AND n.nspname NOT IN ('pg_catalog','information_schema')
				ORDER BY n.nspname, c.relname`)
			if err != nil {
				return Result{Pass: false, Detail: "cannot enumerate FORCE RLS tables: " + err.Error(), FixHint: "the check needs SELECT on pg_class/pg_namespace"}
			}
			type table struct{ schema, name string }
			var tables []table
			for rows.Next() {
				var t table
				if err := rows.Scan(&t.schema, &t.name); err != nil {
					rows.Close()
					return Result{Pass: false, Detail: "cannot read FORCE RLS table list: " + err.Error()}
				}
				tables = append(tables, t)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return Result{Pass: false, Detail: "cannot read FORCE RLS table list: " + err.Error()}
			}
			if len(tables) == 0 {
				return Result{Pass: true, Detail: "no FORCE RLS tables (RLS guardrail not applicable)"}
			}

			// Step 3: probe EVERY table as-is, with no tenant GUCs set. A
			// policy-raised error is the good outcome: the row stayed
			// invisible. Rows coming back is the incident shape. An ACL
			// "permission denied" error is NOT proof of RLS — the role simply
			// has no SELECT grant — so it fails the check explicitly instead
			// of reporting green, and so does any error the policy cannot have
			// raised (transport, canceled statement, vanished relation).
			var visible, aclDenied, probeErrs []string
			for _, t := range tables {
				fq := t.schema + "." + t.name
				var exists bool
				probe := fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s.%s)`, quoteIdent(t.schema), quoteIdent(t.name))
				switch err := conn.QueryRowContext(ctx, probe).Scan(&exists); {
				case err != nil:
					switch classifyProbeError(err) {
					case probeACL:
						aclDenied = append(aclDenied, fq)
					case probeFailed:
						probeErrs = append(probeErrs, fq+": "+err.Error())
					}
					// probeProtected: the policy refused to answer.
				case exists:
					visible = append(visible, fq)
				}
				// exists == false: fail-closed policy, protected.
			}
			if len(visible) > 0 {
				return Result{
					Pass:    false,
					Detail:  fmt.Sprintf("FORCE-RLS table(s) %v return rows to a non-bypass role with no tenant context: the policy does not reference the tenant session variables or is permissive; the RLS layer is dead weight and a live 42501 mine on role changes", visible),
					FixHint: "write each policy against current_setting('app.workspace_id', true) / 'app.user_id' and query these tables only through pg.WithTenant / pg.TenantExec / pg.TenantScan",
				}
			}
			if len(aclDenied) > 0 {
				return Result{
					Pass:    false,
					Detail:  fmt.Sprintf("FORCE-RLS table(s) %v could not be verified: the connection role lacks SELECT permission (permission denied, not an RLS rejection)", aclDenied),
					FixHint: "grant SELECT on these tables to the application role so the guardrail can prove RLS filters them, or fix the role's grants",
				}
			}
			if len(probeErrs) > 0 {
				return Result{
					Pass:    false,
					Detail:  fmt.Sprintf("FORCE-RLS table probe(s) failed to run: %v", probeErrs),
					FixHint: "inspect the database connection / permissions; the RLS guardrail could not verify these tables",
				}
			}
			probed := make([]string, 0, len(tables))
			for _, t := range tables {
				probed = append(probed, t.schema+"."+t.name)
			}
			return Result{Pass: true, Detail: fmt.Sprintf("%d/%d FORCE-RLS table(s) probed, all deny reads without tenant context: %v", len(probed), len(tables), probed)}
		},
	}
}

// quoteIdent defends the probe's %-spliced identifier: table and schema names
// come from the catalog itself, but the probe rejects anything outside plain
// identifier characters rather than trusting that. Returns the double-quoted
// form either way (validated names need no escaping; anything else gets the
// standard quote-doubling).
func quoteIdent(s string) string {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		}
	}
	return `"` + s + `"`
}

// ---------- Production-posture checks (identity wiring) ----------
//
// The three below share one failure shape: a deployment that "works" in every
// observable way while a security-relevant setting silently holds its
// development value. CookieSecureCheck already covers that shape for the
// cookie flag; these cover the rest of the auth configuration.
//
// All three take the resolved values (not env names) because the product may
// read configuration from anywhere; the check's job is to judge the value, not
// to re-implement env plumbing.

// DevCodeCheck flags a universal login code outside production. The framework
// hard-fails when Production=true AND DevCode is set (I15), so the dangerous
// configuration is the inverse: a deployment that forgot PRODUCTION=true and
// therefore silently accepts the dev code for any email. That state is
// otherwise completely silent.
func DevCodeCheck(devCode string, production bool) Check {
	in := ConfigInput{Production: production, DevCode: devCode}
	return Check{
		Name:    "dev_code",
		Summary: devCodeCheckSummary,
		Run: func(ctx context.Context) Result {
			return devCodeCheckResult(in)
		},
	}
}

// IPHashSaltCheck flags an empty AuthConfig.IPHashSecret in production. The
// salt keys the IP fingerprint used by login throttling and step-up
// re-authentication; without it the fingerprints are enumerable by rainbow
// table, weakening both. Outside production an empty salt is expected.
func IPHashSaltCheck(salt string, production bool) Check {
	in := ConfigInput{Production: production, IPHashSalt: salt}
	return Check{
		Name:    "ip_hash_salt",
		Summary: ipHashSaltCheckSummary,
		Run: func(ctx context.Context) Result {
			return ipHashSaltCheckResult(in)
		},
	}
}

// AuthSecretCheck flags a session pepper that still holds its documented
// development default in production. The pepper feeds both session
// verification and the CSRF key derivation, so a public default means leaked
// tokens can be forged offline and CSRF tokens are predictable.
//
// devDefault is the exact string the deployment falls back to (pass the same
// literal the wiring uses); comparison is exact so a rotated secret that merely
// looks similar does not trip the check.
func AuthSecretCheck(secret, devDefault string, production bool) Check {
	in := ConfigInput{Production: production, AuthSecret: secret, DevSecretDefault: devDefault}
	return Check{
		Name:    "auth_secret",
		Summary: authSecretCheckSummary,
		Run: func(ctx context.Context) Result {
			return authSecretCheckResult(in)
		},
	}
}

// ---------- Deployment-posture checks (edge / proxy wiring) ----------
//
// Same failure shape as the auth-posture trio above, one layer out: the
// deployment sits behind a reverse proxy (the documented production topology)
// and a setting that only matters there silently holds its empty value.

// TrustedProxyCheck flags a production deployment that trusts no reverse
// proxy. Behind the proxy RemoteAddr is the proxy's own address; the real
// client travels only in X-Forwarded-For, which webx.ClientIP honours solely
// for listed proxies. With an empty list every caller shares the proxy's IP
// fingerprint: the login limiter is keyed per IP + account, so ten bad
// passwords from anyone lock a known account out for the whole window, and
// every per-IP rate limit throttles all users as one (zhanoo.com walkthrough,
// 2026-12-13: the compose template shipped `TRUSTED_PROXIES: ${TRUSTED_PROXIES:-}`).
//
// Skip the check only for a deployment that receives real client addresses on
// the socket (an L4 passthrough), where there is no proxy to trust.
func TrustedProxyCheck(trusted []*net.IPNet, production bool) Check {
	in := ConfigInput{Production: production, TrustedProxyCount: len(trusted)}
	return Check{
		Name:    "trusted_proxies",
		Summary: trustedProxyCheckSummary,
		Run: func(ctx context.Context) Result {
			return trustedProxyCheckResult(in)
		},
	}
}

// MetricsExposureCheck flags a production deployment that serves the metrics
// endpoint without an access token. The mount's gate is opt-in — an empty
// token is "open" — so an endpoint added for a scraper quietly publishes
// process and business counters to anyone who finds the URL. Products that
// publish their metrics deliberately skip the check.
func MetricsExposureCheck(enabled bool, token string, production bool) Check {
	in := ConfigInput{Production: production, MetricsEnabled: enabled, MetricsToken: token}
	return Check{
		Name:    "metrics_exposure",
		Summary: metricsExposureCheckSummary,
		Run: func(ctx context.Context) Result {
			return metricsExposureCheckResult(in)
		},
	}
}

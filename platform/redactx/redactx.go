package redactx

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type rule struct {
	kind string
	re   *regexp.Regexp
	// repl optionally overrides the default "[REDACTED:<kind>]" replacement
	// (uses Capture-group expansion, e.g. "${1}[REDACTED:...]" to keep context).
	repl string
	// validate optionally filters matches; returning false leaves the match
	// untouched. Used where a syntactically-shaped match needs a content check
	// (Basic credentials must base64-decode to "user:pass").
	validate func(match string) bool
}

var rules = []rule{
	{"aws_access_key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "", nil},
	{"aws_secret", regexp.MustCompile(`(?i)aws.{0,20}?(?:secret|sk).{0,20}?['"=:\s]([A-Za-z0-9/+=]{40})['"\s]?`), "", nil},
	// Closed PEM private-key block: redact the whole BEGIN..END region (body
	// included). The lazy body stops at the matching END marker, so a missing
	// END falls through to the bounded unclosed rule below instead of
	// swallowing arbitrary text.
	{"pem_private_key", regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----.*?-----END (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`), "", nil},
	// Unclosed PEM header (or a bare BEGIN line): remove the header plus any
	// following base64-looking lines, capped at 200 lines (~40KB).
	{"pem_private_key", regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----(?:\r?\n[A-Za-z0-9+/=]+\r?(?:\n|$)){0,200}`), "", nil},
	{"github_token", regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`), "", nil},
	{"anthropic_key", regexp.MustCompile(`\bsk-ant-(?:api|admin)03-[A-Za-z0-9_-]{24,}\b`), "", nil},
	{"openai_key", regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}\b`), "", nil},
	{"slack_token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}\b`), "", nil},
	{"gitlab_token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`), "", nil},
	{"google_api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`), "", nil},
	{"stripe_key", regexp.MustCompile(`\b(?:sk|pk)_(?:live|test)_[A-Za-z0-9]{24,}\b`), "", nil},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "", nil},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._+/=-]{16,}`), "", nil},
	// Basic auth: only redact when the token decodes to "user:pass" so prose
	// like "basic authentication" is not swallowed.
	{"basic_auth", regexp.MustCompile(`(?i)\bBasic[ \t]+[A-Za-z0-9+/=]{4,}`), "", validBasicAuth},
	// Generic URL userinfo (any scheme: https, rediss, amqps, ...): keep
	// scheme/user/@ and replace only the password segment. The greedy password
	// group backtracks to the LAST @ before the host so passwords containing
	// @ are fully covered.
	{"conn_string", regexp.MustCompile(`(?i)\b([A-Za-z][A-Za-z0-9+.-]*://[^\s:@/]*:)([^\s/]+)(@[^\s@/]+)`), "${1}[REDACTED:conn_string]${3}", nil},
	// Key/value secrets: key name (with arbitrary env prefix, e.g. APP_SECRET,
	// OPENAI_API_KEY) is preserved; value can be quoted or bare, any length
	// and any punctuation, ending at whitespace/comma/semicolon/newline.
	{"generic_secret_env", regexp.MustCompile(`(?i)([A-Za-z0-9_]*(?:SECRET_?KEY|SECRET|TOKEN|PASSWORD|API_?KEY|PRIVATE_?KEY|ACCESS_?KEY|SESSION(?:_?ID)?)["']?\s*[:=]\s*)(?:"[^"\r\n]*"?|'[^'\r\n]*'?|[^\s,;'"]+)`), "${1}[REDACTED:generic_secret_env]", nil},
	{"private_key_block", regexp.MustCompile(`(?i)\b(?:rsa|ec|ed25519)?\s*(?:private\s*key)\s*[:=]\s*['"]?[A-Za-z0-9/+=]{32,}`), "", nil},
	// Cookie / Set-Cookie header values (requires an "=" so plain prose
	// "cookie: ..." is not redacted).
	{"cookie", regexp.MustCompile(`(?i)\b((?:set-)?cookie[ \t]*:[ \t]*)[^\r\n;=]+=[^\r\n]*`), "${1}[REDACTED:cookie]", nil},
	{"heroku_slack_webhook", regexp.MustCompile(`\bhttps://hooks\.slack\.com/services/T[A-Za-z0-9]+/B[A-Za-z0-9]+/[A-Za-z0-9]+`), "", nil},
}

// validBasicAuth accepts a "Basic <base64>" match only when the token decodes
// to credentials (contains ":") — this keeps "basic authentication" untouched.
func validBasicAuth(match string) bool {
	i := strings.LastIndexAny(match, " \t")
	if i < 0 {
		return false
	}
	token := strings.TrimSpace(match[i+1:])
	if len(token) < 4 {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(token)
	}
	return err == nil && bytes.IndexByte(decoded, ':') >= 0
}

const maxDepth = 32

const depthCapSentinel = "[REDACTED:depth-limit]"

func String(s string) string {
	for _, r := range rules {
		repl := r.repl
		if repl == "" {
			repl = "[REDACTED:" + r.kind + "]"
		}
		if r.validate == nil {
			s = r.re.ReplaceAllString(s, repl)
			continue
		}
		s = r.re.ReplaceAllStringFunc(s, func(match string) string {
			if !r.validate(match) {
				return match
			}
			return repl
		})
	}
	return s
}

func Sanitize(s string) string {
	if !strings.ContainsRune(s, 0) && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x00:
			i++
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			i++
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				b.WriteRune(utf8.RuneError)
				i++
				continue
			}
			b.WriteString(s[i : i+size])
			i += size
		}
	}
	return b.String()
}

func Any(v any) any { return anyDepth(v, 0) }

func anyDepth(v any, depth int) any {
	switch t := v.(type) {
	case string:
		return String(t)
	case error:

		return String(t.Error())
	case fmt.Stringer:
		return String(t.String())
	case map[string]any:
		if depth >= maxDepth {
			return depthCapSentinel
		}

		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = anyDepth(val, depth+1)
		}
		return out
	case []any:
		if depth >= maxDepth {
			return depthCapSentinel
		}
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = anyDepth(val, depth+1)
		}
		return out
	default:
		return v
	}
}

func SanitizeDeep(v any) any { return sanitizeDepth(v, 0) }

func sanitizeDepth(v any, depth int) any {
	switch t := v.(type) {
	case string:
		return Sanitize(t)
	case error:

		return Sanitize(t.Error())
	case map[string]any:
		if depth >= maxDepth {
			return depthCapSentinel
		}
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[Sanitize(k)] = sanitizeDepth(val, depth+1)
		}
		return out
	case []any:
		if depth >= maxDepth {
			return depthCapSentinel
		}
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = sanitizeDepth(val, depth+1)
		}
		return out
	default:
		return v
	}
}

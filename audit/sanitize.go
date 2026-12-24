package audit

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/haozing/ploykit/platform/redactx"
)

// MaxMetadataBytes caps the serialized metadata stored on one audit row.
// Larger metadata is replaced by a small marker object instead of rejecting
// the audit event (which would roll back a caller's RecordTx transaction) or
// writing an unbounded jsonb value.
const MaxMetadataBytes = 32 << 10

const maxSanitizeDepth = 32

const redactedSensitiveValue = "[REDACTED:sensitive_key]"

// querySecretRe complements redactx's generic secret rules for URL query
// parameters such as access_token=..., where the '_' before the keyword
// prevents redactx's word-boundary rule from matching.
var querySecretRe = regexp.MustCompile(`(?i)([?&](?:access_token|id_token|refresh_token|token|api_key|apikey|secret|password|signature)=)([^&\s#]+)`)

func sanitizeText(s string) string { return redactx.Sanitize(s) }

func redactText(s string) string {
	s = redactx.String(redactx.Sanitize(s))
	return querySecretRe.ReplaceAllString(s, "${1}[REDACTED:query_secret]")
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(redactx.Sanitize(key))
	k = strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(k)
	if k == "" {
		return false
	}
	for _, seg := range []string{
		"password", "passwd", "passphrase", "secret", "token", "apikey",
		"credential", "credentials", "authorization", "cookie",
	} {
		if k == seg || strings.HasSuffix(k, "_"+seg) || strings.HasPrefix(k, seg+"_") || strings.Contains(k, "_"+seg+"_") {
			return true
		}
	}
	for _, pref := range []string{
		"api", "access", "secret", "private", "signing", "encryption",
		"aws", "openai", "github", "stripe", "anthropic",
	} {
		if k == pref+"_key" || strings.HasSuffix(k, "_"+pref+"_key") {
			return true
		}
	}
	return false
}

// sanitizeValue returns a copy of v with strings scrubbed (NUL stripped,
// invalid UTF-8 repaired) and, when redact is true, secret-shaped values
// redacted. Common nested collection types are handled explicitly because
// redactx.Any/SanitizeDeep only recurse into map[string]any and []any.
func sanitizeValue(v any, redact bool, depth int) any {
	if depth >= maxSanitizeDepth {
		return "[REDACTED:depth-limit]"
	}
	text := sanitizeText
	if redact {
		text = redactText
	}
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return text(t)
	case error:
		return text(t.Error())
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			ck := sanitizeText(k)
			out[ck] = sanitizeField(ck, val, redact, depth+1)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(t))
		for k, val := range t {
			ck := sanitizeText(k)
			out[ck] = sanitizeFieldString(ck, val, redact)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = sanitizeValue(val, redact, depth+1)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, val := range t {
			out[i] = text(val)
		}
		return out
	default:
		return sanitizeReflect(v, redact, depth)
	}
}

// sanitizeReflect handles typed collections (for example []map[string]any or
// map[string][]string) that would otherwise bypass the type switch above.
// Values are converted to JSON-friendly map[string]any / []any.
func sanitizeReflect(v any, redact bool, depth int) any {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return v
	}
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String || rv.IsNil() {
			return v
		}
		out := make(map[string]any, rv.Len())
		for _, k := range rv.MapKeys() {
			ck := sanitizeText(k.String())
			out[ck] = sanitizeField(ck, rv.MapIndex(k).Interface(), redact, depth+1)
		}
		return out
	case reflect.Slice:
		if rv.IsNil() || rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = sanitizeValue(rv.Index(i).Interface(), redact, depth+1)
		}
		return out
	default:
		return v
	}
}

func sanitizeField(key string, v any, redact bool, depth int) any {
	out := sanitizeValue(v, redact, depth)
	if !redact || !isSensitiveKey(key) {
		return out
	}
	if s, ok := out.(string); ok && s != "" && !strings.Contains(s, "[REDACTED:") {
		return redactedSensitiveValue
	}
	return out
}

func sanitizeFieldString(key, val string, redact bool) string {
	if !redact {
		return sanitizeText(val)
	}
	out := redactText(val)
	if out != "" && !strings.Contains(out, "[REDACTED:") && isSensitiveKey(key) {
		return redactedSensitiveValue
	}
	return out
}

// prepareMeta sanitizes and redacts caller metadata, rejects values that
// cannot be encoded as JSON, and caps the serialized size.
func prepareMeta(m map[string]any) (any, error) {
	if len(m) == 0 {
		return nil, nil
	}
	cleaned, ok := sanitizeValue(m, true, 0).(map[string]any)
	if !ok {
		return nil, nil
	}
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return nil, fmt.Errorf("audit metadata is not JSON-serializable: %w", err)
	}
	if len(raw) > MaxMetadataBytes {
		return map[string]any{
			"truncated":      true,
			"limit_bytes":    MaxMetadataBytes,
			"original_bytes": len(raw),
		}, nil
	}
	return cleaned, nil
}

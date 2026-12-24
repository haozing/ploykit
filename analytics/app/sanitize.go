package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/haozing/ploykit/platform/redactx"
	"github.com/haozing/ploykit/platform/webx"
)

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
// invalid UTF-8 repaired) and secret-shaped values redacted. Common nested
// collection types are handled explicitly because redactx.Any/SanitizeDeep
// only recurse into map[string]any and []any.
func sanitizeValue(v any, depth int) any {
	if depth >= maxSanitizeDepth {
		return "[REDACTED:depth-limit]"
	}
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return redactText(t)
	case error:
		return redactText(t.Error())
	case fmt.Stringer:
		return redactText(t.String())
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			ck := sanitizeText(k)
			out[ck] = sanitizeField(ck, val, depth+1)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(t))
		for k, val := range t {
			ck := sanitizeText(k)
			out[ck] = sanitizeFieldString(ck, val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = sanitizeValue(val, depth+1)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, val := range t {
			out[i] = redactText(val)
		}
		return out
	default:
		return sanitizeReflect(v, depth)
	}
}

// sanitizeReflect handles typed collections (for example []map[string]any or
// map[string][]string) that would otherwise bypass the type switch above.
// Values are converted to JSON-friendly map[string]any / []any.
func sanitizeReflect(v any, depth int) any {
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
			out[ck] = sanitizeField(ck, rv.MapIndex(k).Interface(), depth+1)
		}
		return out
	case reflect.Slice:
		if rv.IsNil() || rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = sanitizeValue(rv.Index(i).Interface(), depth+1)
		}
		return out
	default:
		return v
	}
}

func sanitizeField(key string, v any, depth int) any {
	out := sanitizeValue(v, depth)
	if !isSensitiveKey(key) {
		return out
	}
	if s, ok := out.(string); ok && s != "" && !strings.Contains(s, "[REDACTED:") {
		return redactedSensitiveValue
	}
	return out
}

func sanitizeFieldString(key, val string) string {
	out := redactText(val)
	if out != "" && !strings.Contains(out, "[REDACTED:") && isSensitiveKey(key) {
		return redactedSensitiveValue
	}
	return out
}

// preparePayload sanitizes/redacts the payload and enforces the serialized
// size limit on the *result* (not the raw input), returning a validation
// error when the value cannot be encoded as JSON.
func preparePayload(p map[string]any) (map[string]any, error) {
	if p == nil {
		return nil, nil
	}
	cleaned, ok := sanitizeValue(p, 0).(map[string]any)
	if !ok {
		return nil, webx.NewValidation("payload must be a JSON object")
	}
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return nil, webx.NewValidation("payload is not JSON-serializable")
	}
	if len(raw) > maxPayloadBytes {
		return nil, webx.NewValidation("payload too large (max 16KiB serialized)")
	}
	return cleaned, nil
}

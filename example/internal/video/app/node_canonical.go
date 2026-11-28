package videoapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Canonical JSON + semantic bundle hash.
//
// Must match node-compiler's `stableStringify`: object keys sorted (UTF-16
// order for the ASCII ABI), array order preserved, JSON.stringify string
// escaping, numbers in ECMAScript shortest form. The hash is sha256 of that
// canonical text, identical to `bundleHash(bundle)` on the TS side.

func writeJSONString(buf *bytes.Buffer, value string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	text := string(raw)
	// Go's encoder HTML-escapes <, >, &; JSON.stringify does not.
	text = strings.ReplaceAll(text, `\u003c`, "<")
	text = strings.ReplaceAll(text, `\u003e`, ">")
	text = strings.ReplaceAll(text, `\u0026`, "&")
	// Go escapes the JS line separators; JSON.stringify leaves them literal.
	text = strings.ReplaceAll(text, `\u2028`, "\u2028")
	text = strings.ReplaceAll(text, `\u2029`, "\u2029")
	buf.WriteString(text)
	return nil
}

func writeJSNumber(buf *bytes.Buffer, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("non-finite number in canonical JSON")
	}
	if value == 0 {
		buf.WriteByte('0') // -0 serializes as 0
		return nil
	}
	abs := math.Abs(value)
	if abs >= 1e-6 && abs < 1e21 {
		buf.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
		return nil
	}
	// Exponent form: normalize Go's exponent to ECMAScript's (no leading
	// zero, explicit sign).
	s := strconv.FormatFloat(value, 'e', -1, 64)
	mantissa, exponent, found := strings.Cut(s, "e")
	if !found {
		buf.WriteString(s)
		return nil
	}
	sign := "+"
	if strings.HasPrefix(exponent, "-") {
		sign = "-"
		exponent = exponent[1:]
	} else {
		exponent = strings.TrimPrefix(exponent, "+")
	}
	exponent = strings.TrimLeft(exponent, "0")
	if exponent == "" {
		exponent = "0"
	}
	buf.WriteString(mantissa)
	buf.WriteString("e")
	buf.WriteString(sign)
	buf.WriteString(exponent)
	return nil
}

func canonicalizeJSONValue(buf *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case nil:
		buf.WriteString("null")
		return nil
	case bool:
		if typed {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return nil
	case string:
		return writeJSONString(buf, typed)
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return fmt.Errorf("invalid JSON number %q: %w", typed.String(), err)
		}
		return writeJSNumber(buf, number)
	case float64:
		return writeJSNumber(buf, typed)
	case []any:
		buf.WriteByte('[')
		for index, item := range typed {
			if index > 0 {
				buf.WriteByte(',')
			}
			if err := canonicalizeJSONValue(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for index, key := range keys {
			if index > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSONString(buf, key); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := canonicalizeJSONValue(buf, typed[key]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	default:
		return fmt.Errorf("unsupported JSON value type %T", value)
	}
}

// CanonicalBundleJSON returns the byte-for-byte stable JSON used for hashing.
func CanonicalBundleJSON(data []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return "", fmt.Errorf("trailing JSON value")
	}
	var buf bytes.Buffer
	if err := canonicalizeJSONValue(&buf, value); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// SemanticBundleHash recomputes node-compiler's bundleHash from raw bundle
// bytes: sha256(stableStringify(bundle)). This authenticates the semantic
// content, not just the storage bytes.
func SemanticBundleHash(data []byte) (string, error) {
	canonical, err := CanonicalBundleJSON(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:]), nil
}

package videoapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Canonical JSON + semantic bundle hash.
//
// Must match node-compiler's `stableStringify`: object keys sorted (UTF-16
// code-unit order, as JS Object.keys().sort() does), array order preserved,
// JSON.stringify string escaping, numbers in ECMAScript shortest form. The
// hash is sha256 of that canonical text, identical to `bundleHash(bundle)` on
// the TS side.

// writeJSONString emits a JSON string the way JSON.stringify does: `<`, `>`,
// `&`, U+2028 and U+2029 stay literal (Go's encoding/json html/line-separator
// escaping does not match); control characters use JSON's short escapes or
// \u00XX. Implemented directly instead of post-rewriting json.Marshal output,
// which corrupted literal `\u003c` text into invalid JSON.
func writeJSONString(buf *bytes.Buffer, value string) error {
	buf.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return nil
}

// lessUTF16 orders keys by UTF-16 code units, matching JS Array#sort on
// strings (UTF-8 byte order disagrees for non-BMP vs U+E000..U+FFFF keys).
func lessUTF16(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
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
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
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
	} else if err != io.EOF {
		return "", fmt.Errorf("trailing data after JSON value: %w", err)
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

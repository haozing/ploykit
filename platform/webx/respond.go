package webx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ErrorBody struct {
	Code    string `json:"error"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// WriteError writes the canonical JSON error body. The body is encoded into
// memory BEFORE the status line is committed: encoding can fail (e.g. Details
// holding math.NaN or an unsupported type), and writing the status first used
// to leave a status with a zero-byte body. On encode failure the real cause is
// logged and a minimal body without Details is sent under the same status.
func WriteError(w http.ResponseWriter, status int, code, message string, details any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(ErrorBody{Code: code, Message: message, Details: details}); err != nil {
		slog.Error("webx: encode error response failed", "err", err, "code", code)
		buf.Reset()
		_ = json.NewEncoder(&buf).Encode(ErrorBody{Code: code, Message: message})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// WriteJSON writes v as a JSON response. The value is encoded into memory
// before the status is committed; an encoding failure logs the cause and
// answers a clean 500 E_INTERNAL instead of a 200 with an empty body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		slog.Error("webx: encode JSON response failed", "err", err)
		WriteError(w, http.StatusInternalServerError, CodeInternal, "internal error", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// decodeTrailing reports whether the decoder still has a non-whitespace token
// after the first value. A second Decode must hit io.EOF; dec.More() only
// inspects a leading `]`/`}` and silently accepts trailing closers such as
// `{"a":1}]`.
func decodeTrailing(dec *json.Decoder) bool {
	var extra struct{}
	err := dec.Decode(&extra)
	return !errors.Is(err, io.EOF)
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeDecodeError(w, err)
		return false
	}
	if decodeTrailing(dec) {
		WriteError(w, http.StatusBadRequest, "E_BAD_JSON", "invalid request body", "trailing data")
		return false
	}
	return true
}

// writeDecodeError answers a failed request-body decode: 413 when the body
// exceeded the read limit, 400 for everything else. Both carry a client-safe
// detail from decodeErrorDetail.
func writeDecodeError(w http.ResponseWriter, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		WriteError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "request body too large", decodeErrorDetail(err))
		return
	}
	WriteError(w, http.StatusBadRequest, "E_BAD_JSON", "invalid request body", decodeErrorDetail(err))
}

// decodeErrorDetail turns a request-body decoding failure into a detail string
// an API client can act on, WITHOUT exposing Go internals.
//
// The raw error used to go out verbatim. encoding/json composes it from the
// destination's Go type names — "json: cannot unmarshal number into Go struct
// field LoginRequest.password of type string" — so every malformed request
// was a probe for the server's internal type names (zhanoo.com walkthrough,
// 2026-12-13: the login endpoint answered with the Go field name). What the
// client legitimately needs is the JSON view of the same fact: which field,
// what was expected, what arrived. The detail stays a string because
// @ploykit/ui renders `details` verbatim when it is one.
//
//   - type mismatch   → `field "password": expected string, got number`
//   - unknown field   → `unknown field "extra"` (strict decoding)
//   - syntax          → the decoder's position message (offending character
//     and position only; never a type name)
//   - too large       → the read limit in bytes
//   - anything else   → a fixed sentence; the raw error goes to the debug log
func decodeErrorDetail(err error) string {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		if maxBytesErr.Limit > 0 {
			return "request body too large (limit " + strconv.FormatInt(maxBytesErr.Limit, 10) + " bytes)"
		}
		return "request body too large"
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return typeMismatchDetail(typeErr)
	}
	if name, ok := unknownFieldName(err); ok {
		return "unknown field " + strconv.Quote(name)
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return syntaxErr.Error()
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected end of JSON input"
	case errors.Is(err, io.EOF):
		return "empty request body"
	}
	// Read failures and anything unrecognized: fixed sentence on the wire, the
	// real cause in the debug log.
	slog.Debug("webx: request body could not be decoded", "err", err)
	return "request body could not be read"
}

// typeMismatchDetail names a JSON type mismatch in JSON terms. UnmarshalTypeError
// carries the Go view (Struct = Go type name, Type.String() = possibly a
// package-qualified type); only Field — the path built from JSON key names the
// client itself sent — and the kind words survive.
func typeMismatchDetail(e *json.UnmarshalTypeError) string {
	// Value is a kind word, optionally followed by the literal ("number -5").
	got := e.Value
	if i := strings.IndexByte(got, ' '); i >= 0 {
		got = got[:i]
	}
	if got == "bool" {
		got = "boolean"
	}
	msg := "expected " + jsonTypeName(e.Type)
	if got != "" {
		msg += ", got " + got
	}
	if e.Field != "" {
		msg = "field " + strconv.Quote(e.Field) + ": " + msg
	}
	return msg
}

// jsonTypeName maps a Go type to the JSON type a client must send for it.
func jsonTypeName(t reflect.Type) string {
	if t == nil {
		return "value"
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
		return "string" // []byte encodes as a base64 JSON string
	}
	if t == reflect.TypeOf(time.Time{}) {
		return "string" // RFC3339 JSON string
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64:
		return "number"
	case reflect.String:
		return "string"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Struct, reflect.Map:
		return "object"
	}
	return "value"
}

// unknownFieldName extracts the key from the strict decoder's unknown-field
// error ("json: unknown field \"extra\""). ok is false for every other error.
func unknownFieldName(err error) (name string, ok bool) {
	rest, ok := strings.CutPrefix(err.Error(), "json: unknown field ")
	if !ok {
		return "", false
	}
	name, qerr := strconv.Unquote(strings.TrimSpace(rest))
	if qerr != nil {
		return "", false
	}
	return name, true
}

// DecodeJSONKnown is the evolution-friendly counterpart of DecodeJSON
// (aifengkong #3): valid JSON is decoded into dst leniently — type mismatches
// still fail with 400 — but UNKNOWN field names are captured into the
// returned slice instead of rejected, so a handler can accept a client that
// started sending extra data (shadow-field rollout) while still seeing
// exactly what it ignored. Handlers wanting unknown = 400 keep DecodeJSON.
func DecodeJSONKnown(w http.ResponseWriter, r *http.Request, dst any) (unknown []string, ok bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeDecodeError(w, err)
		return nil, false
	}

	strict := json.NewDecoder(bytes.NewReader(body))
	if err := strict.Decode(dst); err != nil {
		writeDecodeError(w, err)
		return nil, false
	}
	if decodeTrailing(strict) {
		WriteError(w, http.StatusBadRequest, "E_BAD_JSON", "invalid request body", "trailing data")
		return nil, false
	}

	// Only a top-level JSON object has named fields to classify. A slice or
	// scalar destination (e.g. *[]string) decodes validly above and has no
	// unknown-key concept — probing it into a map used to reject valid arrays
	// after dst had already been populated.
	var probe map[string]json.RawMessage
	known := map[string]struct{}{}
	if dst != nil {
		t := reflect.TypeOf(dst)
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return nil, true
		}
		if err := json.Unmarshal(body, &probe); err != nil {
			writeDecodeError(w, err)
			return nil, false
		}
		for _, f := range reflect.VisibleFields(t) {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" {
				name = f.Name
			}
			if name != "-" {
				// encoding/json matches field names case-insensitively, so a
				// known field must not be reported as unknown just because the
				// client sent "Name" instead of the tag's "name".
				known[strings.ToLower(name)] = struct{}{}
			}
		}
	}
	for k := range probe {
		if _, ok := known[strings.ToLower(k)]; !ok {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	return unknown, true
}

const (
	CodeUnauthenticated = "E_UNAUTHENTICATED"
	CodeForbidden       = "E_FORBIDDEN"
	CodeNotFound        = "E_NOT_FOUND"
	CodeValidation      = "E_VALIDATION"
	CodeConflict        = "E_CONFLICT"
	CodeRateLimited     = "E_RATE_LIMITED"
	CodeQuotaExceeded   = "E_QUOTA_EXCEEDED"
	CodeInternal        = "E_INTERNAL"
	CodeTimeout         = "E_TIMEOUT"
	CodePayloadTooLarge = "E_PAYLOAD_TOO_LARGE"
	CodeUnavailable     = "E_UNAVAILABLE"

	// CodeReauthRequired is the step-up challenge (RequireRecentAuth): the
	// caller is authenticated but the password confirmation is stale — confirm
	// via POST /auth/confirm-password, then retry. 403, never 401.
	CodeReauthRequired = "E_REAUTH_REQUIRED"

	// CodeAuthTransportConflict rejects mixed-transport requests (session
	// cookie AND bearer credential on one request — or an ambiguous duplicate
	// of either): which credential authenticated and which transport the
	// gates inspected must never diverge (GitLab #22435 class). 401, and
	// logged as a security signal, never silently disambiguated.
	CodeAuthTransportConflict = "E_AUTH_TRANSPORT_CONFLICT"

	// CodeTurnstile is the human-verification rejection (the Turnstile
	// middleware): the request carried no X-Turnstile-Token, or Cloudflare
	// siteverify answered success=false. 400; the client re-runs the
	// challenge and retries. Only ever produced while the middleware is
	// ENABLED — a CF-side outage fails open (log.Error), never as this code.
	CodeTurnstile = "E_TURNSTILE"
)

func ErrUnauthenticated(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusUnauthorized, CodeUnauthenticated, msg, nil)
}
func ErrForbidden(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusForbidden, CodeForbidden, msg, nil)
}
func ErrNotFound(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusNotFound, CodeNotFound, msg, nil)
}
func ErrValidation(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusBadRequest, CodeValidation, msg, nil)
}
func ErrConflict(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusConflict, CodeConflict, msg, nil)
}
func ErrInternal(w http.ResponseWriter) {
	WriteError(w, http.StatusInternalServerError, CodeInternal, "internal error", nil)
}
func ErrTimeout(w http.ResponseWriter) {
	WriteError(w, http.StatusGatewayTimeout, CodeTimeout, "request timeout", nil)
}
func ErrPayloadTooLarge(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, msg, nil)
}
func ErrUnavailable(w http.ResponseWriter, msg string) {
	WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, msg, nil)
}

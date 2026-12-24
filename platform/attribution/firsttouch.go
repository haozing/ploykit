package attribution

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Field length limits (runes). The database migration enforces the same
// bounds so a value accepted by Parse is always storable.
const (
	MaxValueLen        = 128
	MaxGCLIDLen        = 256
	MaxLandingPathLen  = 512
	MaxReferrerHostLen = 255
)

// ErrInvalidFirstTouch reports a value that failed the length/character
// whitelist or is missing first_seen_at.
var ErrInvalidFirstTouch = errors.New("attribution: invalid first touch")

// FirstTouch is the minimal first-touch record retained for a visitor.
// FirstSeenAt is captured on the first attributable landing and travels with
// the cookie; it is the proof used by the login backfill.
type FirstTouch struct {
	Source       string    `json:"source,omitempty"`
	Medium       string    `json:"medium,omitempty"`
	Campaign     string    `json:"campaign,omitempty"`
	Term         string    `json:"term,omitempty"`
	Content      string    `json:"content,omitempty"`
	GCLID        string    `json:"gclid,omitempty"`
	LandingPath  string    `json:"landing_path,omitempty"`
	ReferrerHost string    `json:"referrer_host,omitempty"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
}

// IsEmpty reports whether the touch carries no attributable signal. A touch
// with only landing_path/first_seen_at is not attributable and is never
// persisted as a first-touch row.
func (t FirstTouch) IsEmpty() bool {
	return t.Source == "" && t.Medium == "" && t.Campaign == "" &&
		t.Term == "" && t.Content == "" && t.GCLID == "" && t.ReferrerHost == ""
}

// Validate checks every set field against the length/character whitelist and
// requires a non-zero FirstSeenAt. It does not require a signal field.
func (t FirstTouch) Validate() error {
	if err := validateTextValue("source", t.Source, MaxValueLen); err != nil {
		return err
	}
	if err := validateTextValue("medium", t.Medium, MaxValueLen); err != nil {
		return err
	}
	if err := validateTextValue("campaign", t.Campaign, MaxValueLen); err != nil {
		return err
	}
	if err := validateTextValue("term", t.Term, MaxValueLen); err != nil {
		return err
	}
	if err := validateTextValue("content", t.Content, MaxValueLen); err != nil {
		return err
	}
	if err := validateTextValue("gclid", t.GCLID, MaxGCLIDLen); err != nil {
		return err
	}
	if err := validateLandingPath(t.LandingPath); err != nil {
		return err
	}
	if t.ReferrerHost != "" {
		if utf8.RuneCountInString(t.ReferrerHost) > MaxReferrerHostLen || normalizeHost(t.ReferrerHost) != t.ReferrerHost {
			return fmt.Errorf("%w: referrer_host is invalid", ErrInvalidFirstTouch)
		}
	}
	if t.FirstSeenAt.IsZero() {
		return fmt.Errorf("%w: first_seen_at is required", ErrInvalidFirstTouch)
	}
	if !firstTouchFitsCookie(t) {
		return fmt.Errorf("%w: %w", ErrInvalidFirstTouch, ErrCookieTooLarge)
	}
	return nil
}

// ParseRequest parses the whitelisted attribution fields out of an HTTP
// request. Query values are percent-decoded by net/url; values failing the
// whitelist are dropped. The referrer is reduced to its hostname and ignored
// when it points at the same host as the request. The returned bool is false
// (and the FirstTouch zero) when no valid attributable signal remains.
func ParseRequest(r *http.Request, now time.Time) (FirstTouch, bool) {
	if r == nil {
		return FirstTouch{}, false
	}
	q := url.Values{}
	var path, requestHost string
	if r.URL != nil {
		// Malformed escape sequences invalidate the query component; reject
		// the whole query rather than decoding a partial attacker-shaped map.
		if parsed, err := url.ParseQuery(r.URL.RawQuery); err == nil {
			q = parsed
		}
		path = r.URL.Path
	}
	requestHost = r.Host
	referer := r.Header.Get("Referer")
	return ParseValues(q, referer, path, requestHost, now)
}

// Parse is an alias for ParseRequest.
//
// Deprecated: use ParseRequest.
func Parse(r *http.Request, now time.Time) (FirstTouch, bool) {
	return ParseRequest(r, now)
}

// ParseValues parses explicit components (useful for tests and non-HTTP
// callers). requestHost is used only to discard same-origin referrers.
func ParseValues(q url.Values, referer, path, requestHost string, now time.Time) (FirstTouch, bool) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if q == nil {
		q = url.Values{}
	}
	touch := FirstTouch{
		Source:       cleanTextValue(q.Get("utm_source"), MaxValueLen),
		Medium:       cleanTextValue(q.Get("utm_medium"), MaxValueLen),
		Campaign:     cleanTextValue(q.Get("utm_campaign"), MaxValueLen),
		Term:         cleanTextValue(q.Get("utm_term"), MaxValueLen),
		Content:      cleanTextValue(q.Get("utm_content"), MaxValueLen),
		GCLID:        cleanTextValue(q.Get("gclid"), MaxGCLIDLen),
		LandingPath:  normalizeLandingPath(path),
		ReferrerHost: referrerHost(referer, requestHost),
		FirstSeenAt:  now,
	}
	touch = fitFirstTouchCookie(touch)
	if touch.IsEmpty() {
		return FirstTouch{}, false
	}
	return touch, true
}

// fitFirstTouchCookie trims a parsed touch until its signed encoding fits in
// MaxCookieBytes. Marketing signal fields (source/medium) are preserved the
// longest: landing_path and secondary fields are shortened/cleared first so a
// long URL or CJK-heavy campaign never silently produces an unencodable touch.
func fitFirstTouchCookie(t FirstTouch) FirstTouch {
	if firstTouchFitsCookie(t) {
		return t
	}
	// Longest landing path down first (it is not part of IsEmpty).
	for _, limit := range []int{256, 128, 64, 0} {
		t.LandingPath = truncateRunes(t.LandingPath, limit)
		if firstTouchFitsCookie(t) {
			return t
		}
	}
	for _, field := range []*string{&t.Content, &t.Term, &t.Campaign, &t.GCLID} {
		*field = ""
		if firstTouchFitsCookie(t) {
			return t
		}
	}
	for _, limit := range []int{64, 32, 16, 0} {
		t.Medium = truncateRunes(t.Medium, limit)
		if firstTouchFitsCookie(t) {
			return t
		}
	}
	for _, limit := range []int{64, 32, 16, 0} {
		t.Source = truncateRunes(t.Source, limit)
		if firstTouchFitsCookie(t) {
			return t
		}
	}
	t.Source, t.Medium = "", ""
	return t
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// validTextRune is the whitelist for UTM/gclid values: Unicode letters,
// digits and marks, plus a small set of harmless punctuation and ASCII space.
// Control characters, angle brackets, quotes, backslashes, semicolons,
// parentheses, braces and pipes are rejected.
func validTextRune(r rune) bool {
	if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
		return true
	}
	switch r {
	case ' ', '.', '_', '-', '~', ':', '@', '/', '+', ',', '%', '!', '$', '&', '=', '*':
		return true
	default:
		return false
	}
}

func validateTextValue(name, s string, max int) error {
	if s == "" {
		return nil
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s is not valid UTF-8", ErrInvalidFirstTouch, name)
	}
	if utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%w: %s exceeds %d characters", ErrInvalidFirstTouch, name, max)
	}
	for _, r := range s {
		if !validTextRune(r) {
			return fmt.Errorf("%w: %s contains a disallowed character", ErrInvalidFirstTouch, name)
		}
	}
	return nil
}

func cleanTextValue(raw string, max int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if validateTextValue("value", s, max) != nil {
		return ""
	}
	return s
}

func validateLandingPath(s string) error {
	if s == "" {
		return nil
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: landing_path is not valid UTF-8", ErrInvalidFirstTouch)
	}
	if !strings.HasPrefix(s, "/") {
		return fmt.Errorf("%w: landing_path must start with /", ErrInvalidFirstTouch)
	}
	if utf8.RuneCountInString(s) > MaxLandingPathLen {
		return fmt.Errorf("%w: landing_path exceeds %d characters", ErrInvalidFirstTouch, MaxLandingPathLen)
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u007f' {
			return fmt.Errorf("%w: landing_path contains a control character", ErrInvalidFirstTouch)
		}
		switch r {
		case '?', '#', '\\', '<', '>', '"', '\'', '`':
			return fmt.Errorf("%w: landing_path contains a disallowed character", ErrInvalidFirstTouch)
		}
	}
	return nil
}

// normalizeLandingPath keeps only the path component: any query or fragment
// suffix is dropped so raw query text can never enter the cookie or database.
func normalizeLandingPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if s == "" || validateLandingPath(s) != nil {
		return ""
	}
	return s
}

// normalizeHost lowercases a hostname, strips a trailing dot and validates
// labels (or an IP literal). It returns "" for anything invalid.
func normalizeHost(raw string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if h == "" || utf8.RuneCountInString(h) > MaxReferrerHostLen {
		return ""
	}
	if ip := net.ParseIP(h); ip != nil {
		return h
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return ""
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return ""
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
	}
	return h
}

func referrerHost(referer, requestHost string) string {
	referer = strings.TrimSpace(referer)
	if referer == "" {
		return ""
	}
	u, err := url.Parse(referer)
	if err != nil || u.User != nil {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	h := normalizeHost(u.Hostname())
	if h == "" {
		return ""
	}
	if req := normalizeHost(hostnameOnly(requestHost)); req != "" && req == h {
		return ""
	}
	return h
}

func hostnameOnly(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return strings.Trim(host, "[]")
	}
	return host
}

package content

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	MaxTitleRunes       = 200
	MaxExcerptRunes     = 300
	MaxSeoTitleRunes    = 80
	MaxKeywordsRunes    = 200
	MaxDescriptionRunes = 250
	MaxContentBytes     = 64 << 10
	// MaxDataBytes caps the serialized `data` object. The rendered HTML budget
	// (MaxRenderedHTMLBytes) only measures the sanitized body, while the detail
	// loader ships `data` (twice) inside renderx's 512KB props budget; without
	// a cap an oversized data object is storable but makes the public page fail
	// with ErrPropsTooLarge.
	MaxDataBytes     = 32 << 10
	MaxTags          = 8
	MaxTagRunes      = 30
	MaxSlugRunes     = 120
	MaxRedirects     = 16
	MaxStableIDRunes = 128
	MaxTemplateRunes = 64
	DefaultTemplate  = "article"
	DefaultLang      = "zh-CN"
)

var (
	// slugRE excludes dots, so feed files (<base>/feed.xml, feed.json) can
	// never collide with a detail slug.
	slugRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	// Normalized BCP47-ish shape: lowercase language, uppercase region. The DB
	// CHECK constraints pin the same expression.
	langRE = regexp.MustCompile(`^[a-z]{2,8}(?:-[A-Z]{2,8})?$`)
	// Template names select the page shell on the frontend. Lowercase ASCII
	// identifier so it can be safely used as a registry key / class token.
	templateRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// NormalizeLang canonicalizes a language tag so zh-cn and zh-CN are one
// language, not two rows that each hold half the translations.
func NormalizeLang(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", "-"))
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "-")
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i])
	}
	return strings.Join(parts, "-")
}

var reservedSlugs = map[string]bool{"page": true, "tag": true, "lang": true}

// StringList accepts either a YAML sequence or a comma-separated scalar.
// AI front matter frequently writes `tags: guides, sizing`; rejecting that
// shape would send agents into a formatting loop for no product reason.
type StringList []string

func (l *StringList) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		raw := strings.TrimSpace(value.Value)
		if raw == "" {
			*l = nil
			return nil
		}
		*l = splitCommaList(raw)
		return nil
	}
	var out []string
	if err := value.Decode(&out); err != nil {
		return err
	}
	*l = out
	return nil
}

func splitCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Slugify derives an ASCII slug from an ASCII title. Non-ASCII titles yield
// "" on purpose: silently transliterating Chinese into pinyin would produce
// unstable URLs; the caller must provide an explicit slug.
func Slugify(title string) string {
	var b strings.Builder
	lastHyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if utf8.RuneCountInString(s) > MaxSlugRunes {
		s = strings.Trim(s[:MaxSlugRunes], "-")
	}
	return s
}

func validSlug(s string) bool {
	return utf8.RuneCountInString(s) <= MaxSlugRunes && slugRE.MatchString(s)
}

// NormalizeTags lowercases, hyphenates spaces/underscores, drops non-ASCII
// characters, dedupes, and enforces the count/length caps. An empty result is
// an error: tag URLs are path segments, so a Chinese-only tag cannot be
// addressed without a separate slug map (out of scope).
func NormalizeTags(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		s := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(item, "#")))
		var b strings.Builder
		lastHyphen := false
		for _, r := range s {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				b.WriteRune(r)
				lastHyphen = false
			case r == ' ' || r == '-' || r == '_' || r == '.':
				if b.Len() > 0 && !lastHyphen {
					b.WriteByte('-')
					lastHyphen = true
				}
			}
		}
		tag := strings.Trim(b.String(), "-")
		if tag == "" {
			return nil, fmt.Errorf("tag %q is not ASCII slug-like (tags are URL path segments)", item)
		}
		if utf8.RuneCountInString(tag) > MaxTagRunes {
			return nil, fmt.Errorf("tag %q exceeds %d characters", tag, MaxTagRunes)
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	if len(out) > MaxTags {
		return nil, fmt.Errorf("too many tags: %d (max %d)", len(out), MaxTags)
	}
	return out, nil
}

func validLang(s string) bool { return langRE.MatchString(s) }

// ValidateLang is a deprecated alias of ValidLang. It is kept for existing
// product code; new callers should use ValidLang.
//
// Deprecated: use ValidLang.
func ValidateLang(s string) bool { return ValidLang(s) }

// ValidateCover accepts empty, a local uploads path, or an absolute https URL.
// http is refused because the site CSP's img-src carries no http: source, and
// data:/javascript: are rejected by construction.
func ValidateCover(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	if strings.HasPrefix(s, "/uploads/") {
		return !strings.Contains(s, "..") && !strings.ContainsAny(s, "\r\n")
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != ""
}

func validateStableID(name, s string, required bool) error {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return fmt.Errorf("%s is required", name)
		}
		return nil
	}
	if len(s) > MaxStableIDRunes {
		return fmt.Errorf("%s exceeds %d characters", name, MaxStableIDRunes)
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return fmt.Errorf("%s must not contain whitespace", name)
	}
	return nil
}

func normalizeTemplate(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return DefaultTemplate, nil
	}
	if utf8.RuneCountInString(s) > MaxTemplateRunes || !templateRE.MatchString(s) {
		return "", fmt.Errorf("template %q must be lowercase a-z/0-9/-_ and at most %d characters", s, MaxTemplateRunes)
	}
	return s, nil
}

// ValidateFront normalizes a Front in place and validates it. defaultLang is
// applied when the front matter omits lang.
func ValidateFront(f *Front, defaultLang string) error {
	if defaultLang == "" {
		defaultLang = DefaultLang
	}
	f.Title = strings.TrimSpace(f.Title)
	f.Excerpt = strings.TrimSpace(f.Excerpt)
	f.SeoTitle = strings.TrimSpace(f.SeoTitle)
	f.Keywords = strings.TrimSpace(f.Keywords)
	f.Description = strings.TrimSpace(f.Description)
	f.Cover = strings.TrimSpace(f.Cover)
	f.Slug = strings.TrimSpace(f.Slug)
	f.Lang = strings.TrimSpace(f.Lang)
	f.TranslationKey = strings.TrimSpace(f.TranslationKey)
	f.ExternalID = strings.TrimSpace(f.ExternalID)
	f.BodyFormat = strings.TrimSpace(strings.ToLower(f.BodyFormat))
	f.Template = strings.TrimSpace(f.Template)

	if f.Title == "" {
		return fmt.Errorf("title is required")
	}
	if n := utf8.RuneCountInString(f.Title); n > MaxTitleRunes {
		return fmt.Errorf("title exceeds %d characters", MaxTitleRunes)
	}
	if f.Slug == "" {
		f.Slug = Slugify(f.Title)
	}
	if f.Slug == "" {
		return fmt.Errorf("slug is required (title has no ASCII characters to derive from)")
	}
	if !validSlug(f.Slug) {
		return fmt.Errorf("slug %q must be lowercase a-z/0-9/hyphen and at most %d characters", f.Slug, MaxSlugRunes)
	}
	if reservedSlugs[f.Slug] {
		return fmt.Errorf("slug %q is reserved by a content route prefix", f.Slug)
	}
	if n := utf8.RuneCountInString(f.Excerpt); n > MaxExcerptRunes {
		return fmt.Errorf("excerpt exceeds %d characters", MaxExcerptRunes)
	}
	if n := utf8.RuneCountInString(f.SeoTitle); n > MaxSeoTitleRunes {
		return fmt.Errorf("seo_title exceeds %d characters", MaxSeoTitleRunes)
	}
	if n := utf8.RuneCountInString(f.Keywords); n > MaxKeywordsRunes {
		return fmt.Errorf("keywords exceed %d characters", MaxKeywordsRunes)
	}
	if n := utf8.RuneCountInString(f.Description); n > MaxDescriptionRunes {
		return fmt.Errorf("description exceeds %d characters", MaxDescriptionRunes)
	}
	if !ValidateCover(f.Cover) {
		return fmt.Errorf("cover must be empty, /uploads/..., or an absolute https URL")
	}
	if f.Lang == "" {
		f.Lang = defaultLang
	}
	f.Lang = NormalizeLang(f.Lang)
	if !validLang(f.Lang) {
		return fmt.Errorf("lang %q must look like en or zh-CN", f.Lang)
	}
	if err := validateStableID("translation_key", f.TranslationKey, false); err != nil {
		return err
	}
	if err := validateStableID("external_id", f.ExternalID, false); err != nil {
		return err
	}
	if f.BodyFormat == "" {
		f.BodyFormat = "markdown"
	}
	if f.BodyFormat != "markdown" && f.BodyFormat != "html" {
		return fmt.Errorf("body_format must be markdown or html")
	}
	tmpl, err := normalizeTemplate(f.Template)
	if err != nil {
		return err
	}
	f.Template = tmpl
	if f.Data == nil {
		f.Data = map[string]any{}
	}
	// The value lands in a jsonb column; validate it serializes now instead of
	// producing a 500 at the SQL boundary. Keep the error free of Go type
	// names (it is returned to API/ingest clients).
	dataJSON, err := json.Marshal(f.Data)
	if err != nil {
		return fmt.Errorf("data must be a JSON object of serializable values")
	}
	if len(dataJSON) > MaxDataBytes {
		return fmt.Errorf("data exceeds %d bytes", MaxDataBytes)
	}
	tags, err := NormalizeTags(f.Tags)
	if err != nil {
		return err
	}
	f.Tags = tags
	redirects, err := NormalizeRedirectFrom(f.RedirectFrom, f.Slug)
	if err != nil {
		return err
	}
	f.RedirectFrom = redirects
	return nil
}

// NormalizeRedirectFrom validates old slugs and dedupes them. The current slug
// cannot be its own redirect source. A nil input stays nil so update paths can
// distinguish "field omitted" (keep the accumulated list) from an explicit
// empty list (clear it).
func NormalizeRedirectFrom(raw []string, currentSlug string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		s := strings.TrimSpace(strings.TrimPrefix(item, "#"))
		if s == "" {
			continue
		}
		if !validSlug(s) {
			return nil, fmt.Errorf("%w: %q must be a lowercase ASCII slug", ErrInvalidRedirect, s)
		}
		if reservedSlugs[s] {
			return nil, fmt.Errorf("%w: %q is reserved by a content route prefix", ErrInvalidRedirect, s)
		}
		if s == currentSlug || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) > MaxRedirects {
		return nil, fmt.Errorf("%w: redirect_from has %d entries (max %d)", ErrRedirectLimit, len(out), MaxRedirects)
	}
	return out, nil
}

func ValidateContent(content, bodyFormat string) error {
	if len(content) > MaxContentBytes {
		return fmt.Errorf("content exceeds %d bytes", MaxContentBytes)
	}
	if bodyFormat != "markdown" && bodyFormat != "html" {
		return fmt.Errorf("body_format must be markdown or html")
	}
	return nil
}

// canonicalDataJSON renders the data object as canonical JSON: encoding/json
// sorts map keys recursively, so two objects that differ only in key insertion
// order serialize identically. nil and {} both canonicalize to "{}".
func canonicalDataJSON(v map[string]any) json.RawMessage {
	if len(v) == 0 {
		return json.RawMessage("{}")
	}
	b, err := json.Marshal(v)
	if err != nil {
		// ValidateFront rejects unserializable data before it reaches the DB;
		// fall back to the empty object so the hash stays deterministic.
		return json.RawMessage("{}")
	}
	return json.RawMessage(b)
}

// CanonicalHash makes idempotency independent of field order and map
// iteration: sorted tags/redirects + fixed struct field order + canonical
// template/data, then SHA256. Nil and empty slices hash the same, so an absent
// list and an explicit [] are one delivery. The copies keep sort away from the
// caller's slices.
func CanonicalHash(f Front, body string) string {
	tags := append([]string{}, f.Tags...)
	sort.Strings(tags)
	redirects := append([]string{}, f.RedirectFrom...)
	sort.Strings(redirects)
	template := strings.TrimSpace(f.Template)
	if template == "" {
		template = DefaultTemplate
	}
	data := canonicalDataJSON(f.Data)
	in := struct {
		Title          string          `json:"title"`
		Slug           string          `json:"slug"`
		Excerpt        string          `json:"excerpt"`
		Tags           []string        `json:"tags"`
		SeoTitle       string          `json:"seo_title"`
		Keywords       string          `json:"keywords"`
		Description    string          `json:"description"`
		Cover          string          `json:"cover"`
		Lang           string          `json:"lang"`
		TranslationKey string          `json:"translation_key"`
		ExternalID     string          `json:"external_id"`
		BodyFormat     string          `json:"body_format"`
		RedirectFrom   []string        `json:"redirect_from"`
		Template       string          `json:"template"`
		Data           json.RawMessage `json:"data"`
		Body           string          `json:"body"`
	}{
		Title: f.Title, Slug: f.Slug, Excerpt: f.Excerpt, Tags: tags,
		SeoTitle: f.SeoTitle, Keywords: f.Keywords, Description: f.Description,
		Cover: f.Cover, Lang: f.Lang, TranslationKey: f.TranslationKey,
		ExternalID: f.ExternalID, BodyFormat: f.BodyFormat,
		RedirectFrom: redirects, Template: template, Data: data, Body: body,
	}
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

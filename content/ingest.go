package content

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Front is the structured half of an AI entry. YAML front matter and the
// `front` object of a JSON ingest both decode into this shape.
//
// Collection is deliberately absent: the collection always comes from the
// request path (POST /api/content/{collection}/ingest) and a `collection` key
// in the front matter is ignored (yaml/json decoding into this struct drops
// unknown fields).
type Front struct {
	Title          string         `yaml:"title" json:"title"`
	Slug           string         `yaml:"slug" json:"slug"`
	Excerpt        string         `yaml:"excerpt" json:"excerpt"`
	Tags           StringList     `yaml:"tags" json:"tags"`
	SeoTitle       string         `yaml:"seo_title" json:"seo_title"`
	Keywords       string         `yaml:"keywords" json:"keywords"`
	Description    string         `yaml:"description" json:"description"`
	Cover          string         `yaml:"cover" json:"cover"`
	Lang           string         `yaml:"lang" json:"lang"`
	TranslationKey string         `yaml:"translation_key" json:"translation_key"`
	ExternalID     string         `yaml:"external_id" json:"external_id"`
	RedirectFrom   StringList     `yaml:"redirect_from" json:"redirect_from"`
	BodyFormat     string         `yaml:"body_format" json:"body_format"`
	Template       string         `yaml:"template" json:"template"`
	Data           map[string]any `yaml:"data" json:"data"`
}

// UnmarshalJSON makes tags/redirect_from accept either a JSON array or the
// same comma-separated string the YAML path accepts.
func (l *StringList) UnmarshalJSON(b []byte) error {
	var arr []string
	if err := json.Unmarshal(b, &arr); err == nil {
		*l = arr
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*l = splitCommaList(s)
	return nil
}

// ParseIngest parses either Markdown with YAML front matter (text/markdown,
// text/plain, or an empty content type) or a JSON envelope
// {"front":{...},"content":"..."}. It returns the front matter and the raw
// Markdown/HTML body; validation happens separately in ValidateFront so the
// HTTP layer can report field-level errors.
func ParseIngest(contentType string, body []byte) (Front, string, error) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch ct {
	case "", "text/markdown", "text/plain", "text/x-markdown":
		return parseFrontMatter(body)
	case "application/json":
		return parseJSONIngest(body)
	default:
		return Front{}, "", fmt.Errorf("unsupported content type %q (use text/markdown or application/json)", contentType)
	}
}

func parseJSONIngest(body []byte) (Front, string, error) {
	var env struct {
		Front   Front  `json:"front"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return Front{}, "", fmt.Errorf("invalid JSON ingest body: %w", err)
	}
	if env.Content == "" && env.Front.Title == "" {
		return Front{}, "", fmt.Errorf("JSON ingest body must carry front.title and content")
	}
	return env.Front, env.Content, nil
}

// parseFrontMatter splits the first `---` fenced block. A later `---` line in
// the body (a Markdown horizontal rule) is preserved because only the first
// closing delimiter is consumed. CRLF and a UTF-8 BOM are tolerated.
func parseFrontMatter(body []byte) (Front, string, error) {
	s, err := decodeUTF8(body)
	if err != nil {
		return Front{}, "", err
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimPrefix(s, "\uFEFF")

	lines := strings.Split(s, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return Front{}, "", fmt.Errorf("front matter is required: the first line must be ---")
	}
	close := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			close = i
			break
		}
	}
	if close < 0 {
		return Front{}, "", fmt.Errorf("front matter is not closed: add a --- line")
	}
	fm := strings.Join(lines[1:close], "\n")
	content := strings.Join(lines[close+1:], "\n")
	content = strings.TrimPrefix(content, "\n")

	var f Front
	if err := yaml.Unmarshal([]byte(fm), &f); err != nil {
		return Front{}, "", fmt.Errorf("invalid front matter YAML: %w", err)
	}
	return f, content, nil
}

func decodeUTF8(b []byte) (string, error) {
	// A leading UTF-8 BOM is common in files exported by editors; strip it
	// before any parsing so the first-line check sees `---`.
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	// Reject invalid UTF-8 early instead of letting YAML produce cryptic
	// offset errors or storing mojibake in the database.
	if !utf8.Valid(b) {
		return "", fmt.Errorf("body is not valid UTF-8")
	}
	return string(b), nil
}

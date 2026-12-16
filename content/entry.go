package content

import (
	"time"

	"github.com/google/uuid"
)

// Entry is one content row (admin/ingest view). Public loader props are
// projected by props.go and never expose the Markdown source or internal
// source/external_id/content_hash fields.
type Entry struct {
	ID             uuid.UUID      `json:"id"`
	Collection     string         `json:"collection"`
	Slug           string         `json:"slug"`
	Lang           string         `json:"lang"`
	TranslationKey string         `json:"translation_key"`
	Status         string         `json:"status"`
	Title          string         `json:"title"`
	Excerpt        string         `json:"excerpt"`
	Content        string         `json:"content"`
	BodyFormat     string         `json:"body_format"`
	SeoTitle       string         `json:"seo_title"`
	Keywords       string         `json:"keywords"`
	Description    string         `json:"description"`
	CoverURL       string         `json:"cover_url"`
	Tags           []string       `json:"tags"`
	Template       string         `json:"template"`
	Data           map[string]any `json:"data"`
	Source         string         `json:"source"`
	ExternalID     string         `json:"external_id"`
	ContentHash    string         `json:"content_hash"`
	RedirectFrom   []string       `json:"redirect_from"`
	PublishedAt    *time.Time     `json:"published_at"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// Card is the public list-page projection (no body, no template/data).
type Card struct {
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Excerpt     string     `json:"excerpt"`
	CoverURL    string     `json:"cover_url"`
	Tags        []string   `json:"tags"`
	Lang        string     `json:"lang"`
	PublishedAt *time.Time `json:"published_at"`
}

// Detail is the public detail projection: rendered, sanitized HTML plus the
// template/data used by the page shell. The Markdown source never leaves the
// admin surface.
type Detail struct {
	Collection  string         `json:"collection"`
	Slug        string         `json:"slug"`
	Title       string         `json:"title"`
	Excerpt     string         `json:"excerpt"`
	ContentHTML string         `json:"content_html"`
	SeoTitle    string         `json:"seo_title"`
	Keywords    string         `json:"keywords"`
	Description string         `json:"description"`
	CoverURL    string         `json:"cover_url"`
	Tags        []string       `json:"tags"`
	Lang        string         `json:"lang"`
	Template    string         `json:"template"`
	Data        map[string]any `json:"data"`
	PublishedAt *time.Time     `json:"published_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// AdminRow is the admin list projection (no body).
type AdminRow struct {
	ID             uuid.UUID  `json:"id"`
	Collection     string     `json:"collection"`
	Slug           string     `json:"slug"`
	Title          string     `json:"title"`
	Status         string     `json:"status"`
	Lang           string     `json:"lang"`
	Tags           []string   `json:"tags"`
	Source         string     `json:"source"`
	Template       string     `json:"template"`
	TranslationKey string     `json:"translation_key"`
	PublishedAt    *time.Time `json:"published_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Translation is one language version of a translation group.
type Translation struct {
	Lang string `json:"lang"`
	Slug string `json:"slug"`
}

// EntryInput is the admin create/update payload. Lang is only honored on
// create; slug changes on a published entry produce a 301. On update, English
// handler code pins Lang to the existing row's language.
type EntryInput struct {
	Title          string         `json:"title"`
	Slug           string         `json:"slug"`
	Excerpt        string         `json:"excerpt"`
	Content        string         `json:"content"`
	BodyFormat     string         `json:"body_format"`
	SeoTitle       string         `json:"seo_title"`
	Keywords       string         `json:"keywords"`
	Description    string         `json:"description"`
	CoverURL       string         `json:"cover_url"`
	Tags           []string       `json:"tags"`
	Lang           string         `json:"lang"`
	TranslationKey string         `json:"translation_key"`
	RedirectFrom   []string       `json:"redirect_from"`
	Template       string         `json:"template"`
	Data           map[string]any `json:"data"`
}

// IngestResult reports what an AI ingest call did.
type IngestResult struct {
	Entry     Entry
	Created   bool
	Updated   bool
	Unchanged bool
}

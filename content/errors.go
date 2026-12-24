// Package content is the framework's optional content domain: collection-scoped
// entries (drafts/published), translations, tags, template/data fields, slug
// 301 redirects, Markdown/HTML rendering with an allowlist sanitizer, public
// renderx loaders/paths, AI ingest, and an admin HTTP surface.
//
// Dependency rules (AGENTS.md A2/A3): content never imports identity or audit
// or any other business domain. Authorization arrives through webx.Principal
// plus a closure-injected admin guard; audit goes through the narrow
// AuditRecorder port declared in http.go.
package content

import "errors"

const (
	StatusDraft     = "draft"
	StatusPublished = "published"
)

var (
	ErrNotFound         = errors.New("content: entry not found")
	ErrAlreadyPublished = errors.New("content: entry is already published; unpublish it first or edit it in the admin console")
	// ErrRedirectConflict: a redirect_from slug is already declared by another
	// entry. Silently rewriting the mapping could steal another entry's old
	// URL, so the write is refused and a human decides.
	ErrRedirectConflict = errors.New("content: redirect_from slug is already claimed by another entry")
	// ErrUnknownCollection is returned when a collection key is not declared in
	// the configured Collection set.
	ErrUnknownCollection = errors.New("content: unknown collection")
	// ErrInvalidCollection is returned by collection normalization/validation.
	ErrInvalidCollection = errors.New("content: invalid collection")
	// ErrRedirectLimit: a redirect_from list exceeds MaxRedirects. Wrapped with
	// the count so the HTTP/MCP surfaces can answer 400 instead of a bare 500.
	ErrRedirectLimit = errors.New("content: too many redirect_from entries")
	// ErrInvalidRedirect: a redirect_from value is not a valid slug (or is a
	// reserved route prefix).
	ErrInvalidRedirect = errors.New("content: invalid redirect_from")
)

// ConflictError describes a unique-key collision with the field that caused
// it, so the HTTP layer can return a precise 409 message.
type ConflictError struct {
	Field   string
	Message string
}

func (e *ConflictError) Error() string { return e.Message }

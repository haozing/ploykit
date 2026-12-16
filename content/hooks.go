package content

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ChangeKind tells the product composition root what happened, so it can
// invalidate the right renderx patterns and (optionally) push IndexNow.
type ChangeKind string

const (
	ChangeCreated     ChangeKind = "created"
	ChangeUpdated     ChangeKind = "updated"
	ChangePublished   ChangeKind = "published"
	ChangeUnpublished ChangeKind = "unpublished"
	ChangeDeleted     ChangeKind = "deleted"
)

// Change is the unified mutation event emitted after commit by every write
// path (admin create/update/publish/unpublish/delete and ingest writes).
// It carries old and new snapshots so the product OnChanged handler can
// compute the old/new published URL sets without extra queries:
//
//   - update:  OldSlug/OldTags/OldTranslationKey describe the previous row;
//     Slug/NewSlug/Tags/TranslationKey describe the new row.
//   - delete:  Slug/Tags/TranslationKey keep the deleted entry's last values
//     (so old tag pages / hreflang siblings are invalidated uniformly);
//     Status is empty, OldSlug == Slug, NewSlug == "".
//   - created: old fields are empty; Slug == NewSlug.
type Change struct {
	Kind              ChangeKind
	Collection        string
	Lang              string
	Slug              string
	Status            string // new status (empty when deleted)
	Tags              []string
	OldTags           []string
	TranslationKey    string
	OldTranslationKey string
	OldSlug           string
	NewSlug           string
}

// Hooks are the content domain extension points.
//
//   - OnChanged (Observational, post-commit): fired after every committed
//     write. The callback cannot fail the operation; errors are the
//     implementation's responsibility.
//   - AfterIngestTx (Transactional): runs inside the ingest transaction after
//     the entry write and before commit. Returning an error rolls the whole
//     ingest back. Only called for actual writes (created/updated), not for an
//     unchanged idempotent re-delivery.
type Hooks struct {
	OnChanged     func(ctx context.Context, c Change)
	AfterIngestTx func(ctx context.Context, tx pgx.Tx, e Entry) error
}

func (h Hooks) emitChanged(ctx context.Context, c Change) {
	if h.OnChanged != nil {
		h.OnChanged(ctx, c)
	}
}

func copyStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// buildChange constructs a Change from an optional old snapshot and an
// optional new snapshot. At least one must be non-nil.
func buildChange(kind ChangeKind, colKey string, old, next *Entry) Change {
	var c Change
	c.Kind = kind
	switch {
	case next != nil:
		c.Collection = next.Collection
		c.Lang = next.Lang
		c.Slug = next.Slug
		c.Status = next.Status
		c.Tags = copyStrings(next.Tags)
		c.TranslationKey = next.TranslationKey
		c.NewSlug = next.Slug
	case old != nil:
		c.Collection = old.Collection
		c.Lang = old.Lang
		c.Slug = old.Slug
		c.Tags = copyStrings(old.Tags)
		c.TranslationKey = old.TranslationKey
	}
	if c.Collection == "" {
		c.Collection = colKey
	}
	if old != nil {
		c.OldSlug = old.Slug
		c.OldTags = copyStrings(old.Tags)
		c.OldTranslationKey = old.TranslationKey
	}
	return c
}

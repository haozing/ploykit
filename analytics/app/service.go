// Package app holds the analytics domain services: event ingestion
// (TrackService.Track) and the analytics read APIs consumed by admin and
// product features. Event types are product-defined; payloads are sanitized,
// redacted and size-capped before persistence.
package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/haozing/ploykit/platform/webx"
)

// DefaultTrackTimeout bounds the detached write TrackService.Track performs.
const DefaultTrackTimeout = 2 * time.Second

const maxPayloadBytes = 16 << 10

const recentWindow = 30 * 24 * time.Hour

// Event is one analytics event to record. WorkspaceID and UserID are optional
// (public/anonymous events may leave them empty) but must be valid UUIDs when
// set.
type Event struct {
	WorkspaceID string
	UserID      string
	Type        string
	EntityType  string
	EntityID    string
	Payload     map[string]any
}

// Repo is the persistence port of the analytics domain.
type Repo interface {
	// Track persists one event. Implementations may report write failures via
	// the optional TrackingRepo extension; a plain Repo is treated as
	// best-effort (TrackService.Track returns nil after calling it).
	Track(ctx context.Context, e Event, now time.Time)

	// RecentByType returns platform-wide recent events of one type, newest
	// first. Repositories may implement RecentByTypeSinceRepo to apply the
	// recent time window and partition-pruning predicate.
	RecentByType(ctx context.Context, eventType string, limit int) ([]EventRow, error)

	// Recent returns platform-wide recent events inside the requested window,
	// newest first.
	Recent(ctx context.Context, since time.Time, limit int) ([]EventRow, error)

	// CountByType counts events of one type across ALL workspaces since the
	// given time. Platform-wide read: callers MUST enforce platform-admin
	// authorization.
	CountByType(ctx context.Context, eventType string, since time.Time) (int, error)

	// CountByTypeInWorkspace counts events of one type for a single workspace
	// since the given time. Safe for workspace-scoped callers.
	CountByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, since time.Time) (int, error)
}

// TrackingRepo is an optional Repo extension for repositories that surface
// INSERT failures. pgrepo implements it; TrackService.Track returns the
// storage error so callers (and the MCP observer) can log it rather than
// reporting success for a lost event. Legacy Repo implementations and test
// fakes keep compiling unchanged.
type TrackingRepo interface {
	TrackErr(ctx context.Context, e Event, now time.Time) error
}

// RecentByTypeSinceRepo is an optional Repo extension that adds the recent
// time window to RecentByType (partition pruning and a stable timestamp/id
// ordering). pgrepo implements it.
type RecentByTypeSinceRepo interface {
	RecentByTypeSince(ctx context.Context, eventType string, since time.Time, limit int) ([]EventRow, error)
}

// WorkspaceRecentRepo is an optional Repo extension for workspace-scoped
// recent-event reads. pgrepo implements it; TrackService's workspace read
// methods require it.
type WorkspaceRecentRepo interface {
	RecentInWorkspace(ctx context.Context, workspaceID string, since time.Time, limit int) ([]EventRow, error)
	RecentByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, since time.Time, limit int) ([]EventRow, error)
}

// EventRow is one stored analytics event.
type EventRow struct {
	ID          int64          `json:"id"`
	WorkspaceID string         `json:"workspace_id,omitempty"`
	UserID      string         `json:"user_id,omitempty"`
	Type        string         `json:"event_type"`
	EntityType  string         `json:"entity_type,omitempty"`
	EntityID    string         `json:"entity_id,omitempty"`
	Payload     map[string]any `json:"payload"`
	CreatedAt   time.Time      `json:"created_at"`
}

// TrackService is the analytics application service.
type TrackService struct {
	repo         Repo
	log          *slog.Logger
	now          func() time.Time
	writeTimeout time.Duration
}

// NewTrackService builds the service over repo. A nil logger falls back to
// slog.Default().
func NewTrackService(repo Repo, log *slog.Logger) *TrackService {
	if log == nil {
		log = slog.Default()
	}
	return &TrackService{repo: repo, log: log, now: time.Now, writeTimeout: DefaultTrackTimeout}
}

// SetWriteTimeout overrides the bound Track applies to its detached write.
// Values <= 0 restore DefaultTrackTimeout. Configure it at boot before the
// service is shared; do not call it concurrently with Track.
func (s *TrackService) SetWriteTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultTrackTimeout
	}
	s.writeTimeout = d
}

// Track validates and stores one analytics event synchronously.
//
// The write is detached from the caller's cancellation/deadline and bounded
// by the service's own write timeout (DefaultTrackTimeout unless overridden),
// so a client disconnect after business commit cannot drop the event and a
// stuck database cannot hold the caller forever. Validation failures return a
// 400 webx.Error; storage failures are returned when the repo implements
// TrackingRepo. Callers exposing Track behind an HTTP endpoint MUST derive
// WorkspaceID/UserID from the authenticated principal and apply their own
// rate limiting.
func (s *TrackService) Track(ctx context.Context, e Event) error {
	if err := validateEvent(e); err != nil {
		return err
	}
	payload, err := preparePayload(e.Payload)
	if err != nil {
		return err
	}
	e.Payload = payload
	timeout := s.writeTimeout
	if timeout <= 0 {
		timeout = DefaultTrackTimeout
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if tr, ok := s.repo.(TrackingRepo); ok {
		if err := tr.TrackErr(wctx, e, s.now()); err != nil {
			s.log.Warn("analytics track failed", "event", e.Type, "err", err)
			return err
		}
		return nil
	}
	s.repo.Track(wctx, e, s.now())
	return nil
}

func validateEvent(e Event) error {
	if e.Type == "" {
		return webx.NewValidation("event type required")
	}
	if utf8.RuneCountInString(e.Type) > 64 {
		return webx.NewValidation("event type too long (max 64 chars)")
	}
	if utf8.RuneCountInString(e.EntityType) > 64 {
		return webx.NewValidation("entity_type too long (max 64 chars)")
	}
	if utf8.RuneCountInString(e.EntityID) > 128 {
		return webx.NewValidation("entity_id too long (max 128 chars)")
	}
	if e.WorkspaceID != "" {
		if _, err := uuid.Parse(e.WorkspaceID); err != nil {
			return webx.NewValidation("workspace_id must be a valid UUID when set")
		}
	}
	if e.UserID != "" {
		if _, err := uuid.Parse(e.UserID); err != nil {
			return webx.NewValidation("user_id must be a valid UUID when set")
		}
	}
	return nil
}

// RecentByType returns platform-wide recent events of one type, newest first.
// Platform-wide cross-workspace read: callers MUST enforce platform-admin
// authorization. Workspace features should use RecentByTypeInWorkspace.
func (s *TrackService) RecentByType(ctx context.Context, eventType string, limit int) ([]EventRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if repo, ok := s.repo.(RecentByTypeSinceRepo); ok {
		return repo.RecentByTypeSince(ctx, eventType, s.now().Add(-recentWindow), limit)
	}
	return s.repo.RecentByType(ctx, eventType, limit)
}

// Recent returns platform-wide recent events inside the recent window (30
// days), newest first. Platform-wide cross-workspace read: callers MUST
// enforce platform-admin authorization. Workspace features should use
// RecentInWorkspace.
func (s *TrackService) Recent(ctx context.Context, limit int) ([]EventRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.repo.Recent(ctx, s.now().Add(-recentWindow), limit)
}

// RecentInWorkspace returns recent events for one workspace inside the recent
// window (30 days), newest first. It requires a repo implementing
// WorkspaceRecentRepo (pgrepo does).
func (s *TrackService) RecentInWorkspace(ctx context.Context, workspaceID string, limit int) ([]EventRow, error) {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return nil, webx.NewValidation("workspace_id must be a valid UUID")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	repo, ok := s.repo.(WorkspaceRecentRepo)
	if !ok {
		return nil, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
			"analytics workspace read is not configured")
	}
	return repo.RecentInWorkspace(ctx, workspaceID, s.now().Add(-recentWindow), limit)
}

// RecentByTypeInWorkspace returns recent events of one type for one workspace
// inside the recent window (30 days), newest first. It requires a repo
// implementing WorkspaceRecentRepo (pgrepo does).
func (s *TrackService) RecentByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, limit int) ([]EventRow, error) {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return nil, webx.NewValidation("workspace_id must be a valid UUID")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	repo, ok := s.repo.(WorkspaceRecentRepo)
	if !ok {
		return nil, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
			"analytics workspace read is not configured")
	}
	return repo.RecentByTypeInWorkspace(ctx, workspaceID, eventType, s.now().Add(-recentWindow), limit)
}

// CountByType counts events of one type across ALL workspaces since the given
// time. Platform-wide cross-workspace read: callers MUST enforce
// platform-admin authorization. Workspace features should use
// CountByTypeInWorkspace.
func (s *TrackService) CountByType(ctx context.Context, eventType string, since time.Time) (int, error) {
	return s.repo.CountByType(ctx, eventType, since)
}

// CountByTypeInWorkspace counts events of one type for a single workspace
// since the given time. Safe for workspace-scoped callers.
func (s *TrackService) CountByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, since time.Time) (int, error) {
	return s.repo.CountByTypeInWorkspace(ctx, workspaceID, eventType, since)
}

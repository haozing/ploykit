package app

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/haozing/ploykit/platform/attribution"
	"github.com/haozing/ploykit/platform/webx"
)

// AttributionRepo is the persistence port for user_attribution rows. The
// analytics pgrepo implements it alongside Repo; TrackService discovers it by
// type assertion so existing Repo implementations (and test fakes) keep
// compiling unchanged.
type AttributionRepo interface {
	// RecordFirstTouch inserts the user's first-touch row idempotently
	// (ON CONFLICT (user_id) DO NOTHING); an existing row is never overwritten.
	RecordFirstTouch(ctx context.Context, userID string, touch attribution.FirstTouch, now time.Time) error
	GetFirstTouch(ctx context.Context, userID string) (attribution.FirstTouch, bool, error)
	// AggregateFirstTouch groups rows by source/medium, optionally filtered to
	// rows with first_seen_at >= since (zero since = all time).
	AggregateFirstTouch(ctx context.Context, since time.Time) ([]FirstTouchAggregate, error)
}

// AttributionRangeRepo is an optional AttributionRepo extension that supports
// a half-open [from, to) first-seen window. pgrepo implements it; the window
// matches the cohort definition used by funnel queries.
type AttributionRangeRepo interface {
	AggregateFirstTouchRange(ctx context.Context, from, to time.Time) ([]FirstTouchAggregate, error)
}

// FirstTouchAggregate is one grouped first-touch count for funnel queries.
type FirstTouchAggregate struct {
	Source string `json:"source"`
	Medium string `json:"medium"`
	Users  int    `json:"users"`
}

// TrackService satisfies platform/attribution's hook Store port.
var _ attribution.Store = (*TrackService)(nil)

func (s *TrackService) attributionRepo() (AttributionRepo, error) {
	if repo, ok := s.repo.(AttributionRepo); ok && repo != nil {
		return repo, nil
	}
	return nil, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
		"analytic attribution storage is not configured")
}

func validateAttributionUserID(userID string) error {
	if _, err := uuid.Parse(userID); err != nil {
		return webx.NewValidation("user_id must be a valid UUID")
	}
	return nil
}

// RecordFirstTouch persists a user's first-touch attribution row
// idempotently. A duplicate call for the same user leaves the stored row
// untouched. The touch's first_seen_at defaults to the service clock when
// zero and all fields are validated against the platform/attribution
// whitelist.
func (s *TrackService) RecordFirstTouch(ctx context.Context, userID string, touch attribution.FirstTouch) error {
	if err := validateAttributionUserID(userID); err != nil {
		return err
	}
	repo, err := s.attributionRepo()
	if err != nil {
		return err
	}
	now := s.now().UTC()
	if touch.FirstSeenAt.IsZero() {
		touch.FirstSeenAt = now
	} else {
		touch.FirstSeenAt = touch.FirstSeenAt.UTC()
	}
	if touch.IsEmpty() {
		return webx.NewValidation("first touch has no attribution fields")
	}
	if err := touch.Validate(); err != nil {
		return webx.NewValidation(err.Error())
	}
	return repo.RecordFirstTouch(ctx, userID, touch, now)
}

// GetFirstTouch returns the stored first-touch row for a user. A missing row
// reports found=false and a nil error.
func (s *TrackService) GetFirstTouch(ctx context.Context, userID string) (attribution.FirstTouch, bool, error) {
	if err := validateAttributionUserID(userID); err != nil {
		return attribution.FirstTouch{}, false, err
	}
	repo, err := s.attributionRepo()
	if err != nil {
		return attribution.FirstTouch{}, false, err
	}
	return repo.GetFirstTouch(ctx, userID)
}

// AggregateFirstTouch returns per-(source, medium) user counts, optionally
// limited to rows first seen at or after since. A zero since aggregates all
// time. The result is never nil (empty slice when there are no rows).
//
// This is a single-table convenience aggregate; cross-table funnels
// (registrations + PAT + MCP activity + paid revenue) belong in the product /
// composition layer that owns those tables. Use AggregateFirstTouchRange for
// a closed cohort window.
func (s *TrackService) AggregateFirstTouch(ctx context.Context, since time.Time) ([]FirstTouchAggregate, error) {
	return s.AggregateFirstTouchRange(ctx, since, time.Time{})
}

// AggregateFirstTouchRange returns per-(source, medium) user counts for rows
// with first_seen_at in the half-open interval [from, to). A zero from is
// open-ended in the past; a zero to is open-ended in the future. Both zero
// aggregates all time. The result is never nil.
func (s *TrackService) AggregateFirstTouchRange(ctx context.Context, from, to time.Time) ([]FirstTouchAggregate, error) {
	repo, err := s.attributionRepo()
	if err != nil {
		return nil, err
	}
	if !from.IsZero() {
		from = from.UTC()
	}
	if !to.IsZero() {
		to = to.UTC()
	}
	if !from.IsZero() && !to.IsZero() && !to.After(from) {
		return nil, webx.NewValidation("to must be after from")
	}
	var rows []FirstTouchAggregate
	if rr, ok := repo.(AttributionRangeRepo); ok {
		rows, err = rr.AggregateFirstTouchRange(ctx, from, to)
	} else {
		if !to.IsZero() {
			return nil, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
				"analytic attribution storage does not support ranged aggregates")
		}
		rows, err = repo.AggregateFirstTouch(ctx, from)
	}
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []FirstTouchAggregate{}
	}
	return rows, nil
}

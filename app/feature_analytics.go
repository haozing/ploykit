package app

import (
	"context"

	adminapp "github.com/haozing/ploykit/admin/app"
	analyticspg "github.com/haozing/ploykit/analytics/adapters/pgrepo"
	analyticsworkers "github.com/haozing/ploykit/analytics/adapters/workers"
	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/platform/pgpart"
)

// installAnalytics builds the analytics tracking service and registers its
// retention worker.
func (s *fullState) installAnalytics(_ context.Context) error {
	repo := analyticspg.New(s.a.pool, s.a.log)
	s.analyticsSvc = analyticsapp.NewTrackService(repo, s.a.log)
	s.a.SetAnalytics(s.analyticsSvc)

	s.a.Workers().Add(&analyticsworkers.RetentionWorker{Table: &pgpart.Table{
		Pool:            s.a.pool,
		Parent:          "analytics_event",
		RetentionMonths: envIntLookup(s.cfg, "ANALYTICS_RETENTION_MONTHS", pgpart.DefaultRetentionMonths),
	}})
	return nil
}

// analyticsRecentAdapter bridges analytics' event rows to the admin domain's
// narrow Recent query port.
type analyticsRecentAdapter struct{ svc *analyticsapp.TrackService }

func (a analyticsRecentAdapter) Recent(ctx context.Context, eventType string, limit int) ([]adminapp.AnalyticsEventRow, error) {
	var rows []analyticsapp.EventRow
	var err error
	if eventType == "" {
		rows, err = a.svc.Recent(ctx, limit)
	} else {
		rows, err = a.svc.RecentByType(ctx, eventType, limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]adminapp.AnalyticsEventRow, len(rows))
	for i, r := range rows {
		out[i] = adminapp.AnalyticsEventRow{
			ID: r.ID, WorkspaceID: r.WorkspaceID, UserID: r.UserID,
			Type: r.Type, EntityType: r.EntityType, EntityID: r.EntityID,
			Payload: r.Payload, CreatedAt: r.CreatedAt,
		}
	}
	return out, nil
}

var _ adminapp.AnalyticsRecentEvents = analyticsRecentAdapter{}

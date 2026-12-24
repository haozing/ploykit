package app

import (
	"context"

	adminapp "github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/analytics"
	analyticspg "github.com/haozing/ploykit/analytics/adapters/pgrepo"
	analyticsworkers "github.com/haozing/ploykit/analytics/adapters/workers"
	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/platform/pgpart"
)

// installAnalyticsCore builds the analytics tracking service, catches up the
// monthly partitions at boot (matching the configured retention window) and
// registers the retention worker. Shared by the Full profile and Site (whose
// admin analytics endpoints and MCP observer consume the same service).
func installAnalyticsCore(a *App, cfg Config) (*analyticsapp.TrackService, error) {
	months := analyticsRetentionMonths(cfg)
	if err := analytics.EnsurePartitionsWithRetention(context.Background(), a.pool, months); err != nil {
		return nil, err
	}
	repo := analyticspg.New(a.pool, a.log)
	svc := analyticsapp.NewTrackService(repo, a.log)
	a.SetAnalytics(svc)
	a.Workers().Add(&analyticsworkers.RetentionWorker{Table: &pgpart.Table{
		Pool:            a.pool,
		Parent:          "analytics_event",
		RetentionMonths: months,
	}})
	return svc, nil
}

// installAnalytics builds the analytics tracking service and registers its
// retention worker.
func (s *fullState) installAnalytics(_ context.Context) error {
	svc, err := installAnalyticsCore(s.a, s.cfg)
	if err != nil {
		return err
	}
	s.analyticsSvc = svc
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

// siteAnalyticsRecent supplies the admin core's recent-events port for the
// Site profile (which does not install the Full SaaS feature set). Site now
// installs the shared TrackService too, so MCP observation and admin reads
// share one writer; the fallback keeps direct unit tests working.
func siteAnalyticsRecent(a *App) adminapp.AnalyticsRecentEvents {
	if a.analyticsSvc != nil {
		return analyticsRecentAdapter{svc: a.analyticsSvc}
	}
	return analyticsRecentAdapter{svc: analyticsapp.NewTrackService(analyticspg.New(a.pool, a.log), a.log)}
}

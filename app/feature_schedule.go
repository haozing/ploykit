package app

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/schedule"
	schedulehttp "github.com/haozing/ploykit/schedule/adapters/http"
)

// newScheduleFireConfig builds the river config for the schedule fire client.
// The fire client is a partial-registry client (only schedule.FireWorker): it
// must not participate in leader election (the events client is the single
// river leader for the schema), only fetch known kinds, listen on its
// dedicated queue, and keep a soft-stop window aligned with the 45s drain
// budget (SoftStopTimeout 30s + 15s margin).
func newScheduleFireConfig(pool *pgxpool.Pool, log *slog.Logger) *river.Config {
	fireWorkers := river.NewWorkers()
	river.AddWorker(fireWorkers, schedule.NewFireWorker(pool, log))
	return &river.Config{
		Queues:                 map[string]river.QueueConfig{schedule.QueueFire: {MaxWorkers: 5}},
		Workers:                fireWorkers,
		LeaderElectionDisabled: true,
		FetchOnlyKnownKinds:    true,
		SoftStopTimeout:        schedule.FireSoftStopTimeout,
		JobTimeout:             schedule.FireJobTimeout,
		MaxAttempts:            schedule.FireMaxAttempts,
	}
}

// installSchedule builds the schedule service, its river fire queue and the
// scanner/fire workers. Product schedule kinds are registered by product
// wiring (schedule.RegisterKind) before workers start.
func (s *fullState) installSchedule(_ context.Context) error {
	log := s.a.log
	fireClient, err := river.NewClient(riverpgxv5.New(s.a.pool), newScheduleFireConfig(s.a.pool, log))
	if err != nil {
		log.Error("schedule river client", "err", err)
		return err
	}
	s.scheduleSvc = schedule.NewService(schedule.NewPGRepo(s.a.pool), fireClient, s.now)

	// Register the schedule fire worker on the events leader client too, so
	// the leader's rescuer can retry stuck schedule jobs instead of discarding
	// them as an unhandled kind. The events client only fetches from the
	// events queue, so it will not execute schedule_fire jobs.
	events.AddWorker(s.a.Events(), schedule.NewFireWorker(s.a.pool, log))

	wk := s.a.Workers()
	wk.Add(&schedule.ScannerWorker{
		Repo:   schedule.NewPGRepo(s.a.pool),
		Fire:   s.scheduleSvc.Fire,
		FireTx: s.scheduleSvc.FireTx,
	})
	wk.Add(schedule.NewFireRunner(fireClient))
	wk.SetDrainBudget("schedule_fire", schedule.FireStopWait)
	return nil
}

func (s *fullState) mountSchedule(mux *webx.Mux) {
	schedulehttp.Mount(mux, schedulehttp.Deps{
		Service: s.scheduleSvc,
		Guard: func(next http.Handler) http.Handler {
			return s.wsMW(authz.Require(s.authorizer, "schedules:manage")(next.ServeHTTP))
		},
	})
}

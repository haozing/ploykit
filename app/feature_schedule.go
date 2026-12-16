package app

import (
	"context"
	"net/http"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/schedule"
	schedulehttp "github.com/haozing/ploykit/schedule/adapters/http"
)

// installSchedule builds the schedule service, its river fire queue and the
// scanner/fire workers. Product schedule kinds are registered by product
// wiring (schedule.RegisterKind) before workers start.
func (s *fullState) installSchedule(_ context.Context) error {
	log := s.a.log
	fireWorkers := river.NewWorkers()
	river.AddWorker(fireWorkers, schedule.NewFireWorker(s.a.pool, log))
	fireClient, err := river.NewClient(riverpgxv5.New(s.a.pool), &river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 5}},
		Workers: fireWorkers,
	})
	if err != nil {
		log.Error("schedule river client", "err", err)
		return err
	}
	s.scheduleSvc = schedule.NewService(schedule.NewPGRepo(s.a.pool), fireClient, s.now)

	wk := s.a.Workers()
	wk.Add(&schedule.ScannerWorker{Repo: schedule.NewPGRepo(s.a.pool), Fire: s.scheduleSvc.Fire})
	wk.Add(schedule.NewFireRunner(fireClient))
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

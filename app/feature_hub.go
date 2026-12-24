package app

import (
	"context"
	"time"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/redisx"
	"github.com/haozing/ploykit/platform/relayx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wsx"
)

// installHub builds the WebSocket hub (workspace membership gate + PAT
// resolution) and optionally wires the Redis cross-instance relay.
func (s *fullState) installHub(ctx context.Context) error {
	log := s.a.log
	hub := wsx.NewHub(log)
	hub.AllowedOrigins = []string{s.cfg.FrontendOrigin}
	hub.WorkspaceMember = wsx.MemberGate(func(ctx context.Context, wsID, uid string) (bool, error) {
		_, ok, err := s.wsRepo.GetMember(ctx, wsID, uid)
		return ok, err
	})
	hub.PATResolve = func(ctx context.Context, token string) (*webx.Principal, error) {
		return s.idRepo.ResolvePAT(ctx, token, time.Now())
	}
	s.hub = hub
	s.a.SetHub(hub)

	if ru := s.opts.RedisURL; ru != "" {
		if rclient, ok := redisx.New(ctx, ru); ok {
			relay := relayx.NewRelay(ids.NewV7().String(), relayx.NewRedisTransport(rclient), log)
			hub.Relay = relay
			go relay.Run(ctx, func(env relayx.Envelope) {
				hub.DeliverRemote(env.Scope, env.Frame)
			})
			log.Info("ws relay enabled", "channel", relayx.Channel)
		} else {
			log.Warn("REDIS_URL set but redis unreachable, running single-instance")
		}
	}
	return nil
}

// finalizeHub snapshots the WS scope capabilities (after Features registered
// their scopes) and mounts GET /ws.
func (s *fullState) finalizeHub() {
	s.hub.Capabilities = wsx.Capabilities()
	s.a.mux.HandleFunc("GET /ws", s.hub.ServeWS)
}

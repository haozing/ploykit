package app

import (
	"context"
	"encoding/json"
	"log/slog"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/webx"
	webhookhttp "github.com/haozing/ploykit/webhooks/adapters/http"
	webhookpg "github.com/haozing/ploykit/webhooks/adapters/pgrepo"
	webhookworkers "github.com/haozing/ploykit/webhooks/adapters/workers"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
)

// installWebhooks builds the webhook service (catalog includes billing's
// domain events plus product-registered extras), wires the billing-event
// bridge onto the event bus and registers the delivery worker.
func (s *fullState) installWebhooks(_ context.Context) error {
	log := s.a.log
	catalog := webhooksapp.NewEventCatalog()
	catalog.Register(billingapp.KindPaymentFailed, "支付失败")
	catalog.Register(billingapp.KindOrderMarkedPaid, "订单核销（manual 标记已付）")
	for eventType, desc := range s.opts.WebhookCatalogEvents {
		catalog.Register(eventType, desc)
	}
	s.whkSvc = webhooksapp.NewWebhookService(webhookpg.New(s.a.pool), catalog, log, s.now)
	if s.a.secrets != nil {
		s.whkSvc = s.whkSvc.WithSecrets(s.a.secrets)
	}
	s.a.SetWebhooks(s.whkSvc)
	s.a.Workers().Add(&webhookworkers.DeliveryWorker{Service: s.whkSvc})

	whkSvc := s.whkSvc
	for _, kind := range []string{billingapp.KindPaymentFailed, billingapp.KindOrderMarkedPaid} {
		events.Subscribe(kind, func(ctx context.Context, ev events.Event) error {
			var payload map[string]any
			if len(ev.Payload) > 0 {
				if err := json.Unmarshal(ev.Payload, &payload); err != nil {
					slog.Warn("billing webhook bridge: bad payload", "kind", ev.Kind, "err", err)
					return nil
				}
			}
			if ev.IDempotencyKey == "" {
				slog.Warn("billing webhook bridge: event without idempotency key — not deliverable as a webhook",
					"kind", ev.Kind, "workspace_id", ev.WorkspaceID)
				return nil
			}
			_, err := whkSvc.Emit(ctx, ev.WorkspaceID.String(), webhooksapp.OutboundEvent{
				ID: ev.IDempotencyKey, Type: ev.Kind, Payload: payload,
			})
			return err
		})
	}
	return nil
}

func (s *fullState) mountWebhooks(mux *webx.Mux) {
	members := func(ctx context.Context, workspaceID, userID string) (string, bool, error) {
		m, ok, err := s.wsRepo.GetMember(ctx, workspaceID, userID)
		if err != nil || !ok {
			return "", false, err
		}
		return m.Role, true, nil
	}
	webhookhttp.Mount(mux, webhookhttp.Deps{
		Service: s.whkSvc, MemberCheck: members, Log: s.a.log, Authz: s.authorizer,
	})
}

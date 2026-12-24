package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/haozing/ploykit/webhooks"
)

func TestStaleMarkRetrySkipsHooksAndAutoDisable(t *testing.T) {
	repo := &deliverRepo{fakeRepo: newFakeRepo(), stale: true}
	repo.subs["sub-9"] = Subscription{ID: "sub-9", WorkspaceID: fakeWS, IsActive: true}
	repo.firstFailure["sub-9"] = nil

	var failedHooks, disabledHooks int
	svc := newDeliverSvc(repo, NewEventCatalog()).WithHooks(webhooks.WebhookHooks{
		OnDeliveryFailed: func(context.Context, string, string, string, string, string) error {
			failedHooks++
			return nil
		},
		OnSubscriptionDisabled: func(context.Context, string, string) error {
			disabledHooks++
			return nil
		},
	})

	svc.markRetry(context.Background(), PendingDelivery{
		DeliveryID: "dlv-9", SubscriptionID: "sub-9", WorkspaceID: fakeWS,
		EventType: "task.created", Attempts: 2,
	}, 500, "HTTP 500", frozen.Add(6*time.Hour), true)

	assert.Len(t, repo.retries, 1, "repo update was attempted")
	assert.Equal(t, 2, repo.retries[0].attempts, "expected claim generation is passed to the CAS")
	assert.Zero(t, failedHooks, "stale mark must not fire OnDeliveryFailed")
	assert.Zero(t, disabledHooks, "stale mark must not auto-disable the subscription")
	assert.Empty(t, repo.setTo, "stale mark must not change subscription active state")
}

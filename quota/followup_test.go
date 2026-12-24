package quota

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestRelease_InputValidation(t *testing.T) {
	svc := NewService(nil)
	ctx := context.Background()
	now := time.Now().UTC()

	for _, err := range []error{
		svc.Release(ctx, "ws-1", "k", 0, now),
		svc.Release(ctx, "ws-1", "k", -1, now),
		svc.ReleasePeriod(ctx, "ws-1", "k", 0, "2026-10"),
		svc.ReleasePeriod(ctx, "ws-1", "k", -2, "2026-10"),
		svc.ReleasePeriod(ctx, "ws-1", "k", 1, "2026-13"),
		svc.ReleasePeriod(ctx, "", "k", 1, "2026-10"),
	} {
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)
	}
}

func TestConsume_InputValidation(t *testing.T) {
	svc := NewService(nil)
	ctx := context.Background()
	now := time.Now().UTC()

	cases := []error{
		svc.Consume(ctx, "", "k", 1, now),
		svc.Consume(ctx, "ws-1", "  ", 1, now),
		svc.Consume(ctx, "ws-1", "k", maxConsumeAmount+1, now),
	}
	for _, err := range cases {
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, 400, we.Status)
	}
	_, err := svc.ConsumeWith(ctx, "", "k", 1, now, ConsumeOpts{IdemKey: "i"})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
}

func TestGrant_InputValidation(t *testing.T) {
	svc := NewService(nil)
	ctx := context.Background()
	now := time.Now().UTC()

	_, err := svc.Grant(ctx, "ws-1", "tasks_monthly", "milestone", "ref", 0, now)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status, "amount <= 0 must be a validation error, not a DB CHECK violation")

	_, err = svc.Grant(ctx, "ws-1", "", "milestone", "ref", 1, now)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)

	_, err = svc.GrantPeriodic(ctx, "ws-1", "tasks_monthly", "bonus", "ref", 0, GrantCycleMonthly, now)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
}

func TestQuotaExhausted_UsesUnified402(t *testing.T) {
	err := errQuotaExhausted("tasks_monthly", 3, 5)
	assert.Equal(t, 402, err.Status)
	assert.Equal(t, webx.CodeQuotaExceeded, err.Code)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
}

func TestDerivedIdempotencyKeys_ReservedNamespace(t *testing.T) {
	seq := &creditEntryKeySeq{base: "user-key"}
	k1, k2, k3 := seq.next(), seq.next(), seq.next()
	assert.Equal(t, "user-key", k1)
	assert.True(t, strings.HasPrefix(k2, "user-key"+internalKeySep))
	assert.NotEqual(t, k2, k3)

	require.NoError(t, validateExternalIdemKey("normal-key:123"))
	err := validateExternalIdemKey("bad\x1fkey")
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)

	req := CombinedConsumeRequest{
		WorkspaceID: "ws-1", Key: "tasks_monthly", Amount: 1,
		Policy: WalletPolicyPlanFirst, IdemKey: "bad\x1f",
	}
	require.ErrorAs(t, validateCombinedRequest(req), &we)
	require.ErrorAs(t, validateCombinedReleaseRequest(CombinedReleaseRequest{
		WorkspaceID: "ws-1", Key: "tasks_monthly", IdemKey: "bad\x1f",
	}), &we)
}

func TestCombinedRelease_Validation(t *testing.T) {
	svc := NewService(nil)
	_, err := svc.ReleaseCombinedConsume(context.Background(), CombinedReleaseRequest{
		WorkspaceID: "ws-1", Key: "k", IdemKey: "idem", Period: "2026-99",
	})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
}

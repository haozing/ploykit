package quota

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestReleaseReservation_RejectsNegativeAmount(t *testing.T) {
	svc := NewService(nil)
	_, err := svc.ReleaseReservation(context.Background(), "rsv", -1, "idem")
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	assert.Equal(t, webx.CodeValidation, we.Code)
	assert.Contains(t, we.Message, "release amount must be >= 0")
}

func TestReserve_IdemKeyAmountMismatchAndTerminalReplay_DB(t *testing.T) {
	svc := reservationTestDB(t)
	pool := svc.pool
	ws := seedWS(t, pool)
	ctx := context.Background()

	r1, err := svc.Reserve(ctx, ws, "tasks_monthly", 10, "idem-amt", ReserveOpts{})
	require.NoError(t, err)

	_, err = svc.Reserve(ctx, ws, "tasks_monthly", 999, "idem-amt", ReserveOpts{})
	var we *webx.Error
	require.ErrorAs(t, err, &we, "same idem key with different amount must conflict")
	assert.Equal(t, 409, we.Status)

	_, err = svc.ReleaseReservation(ctx, r1.ReservationID, 0, "rel-amt")
	require.NoError(t, err)

	_, err = svc.Reserve(ctx, ws, "tasks_monthly", 10, "idem-amt", ReserveOpts{})
	require.ErrorAs(t, err, &we, "terminal reservation must not be replayed as an active hold")
	assert.Equal(t, 409, we.Status)
}

func TestConsumeWith_IdemKeyAmountMismatch_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC()
	svc := NewService(pool)

	_, err := svc.ConsumeWith(ctx, ws, "tasks_monthly", 3, now, ConsumeOpts{IdemKey: "amt-key"})
	require.NoError(t, err)

	_, err = svc.ConsumeWith(ctx, ws, "tasks_monthly", 30, now, ConsumeOpts{IdemKey: "amt-key"})
	var we *webx.Error
	require.ErrorAs(t, err, &we, "same idem key with a different amount must not replay as success")
	assert.Equal(t, 409, we.Status)

	used, _, err := svc.Usage(ctx, ws, "tasks_monthly", Period(now))
	require.NoError(t, err)
	assert.Equal(t, int64(3), used, "rejected mismatch must not charge extra")
}

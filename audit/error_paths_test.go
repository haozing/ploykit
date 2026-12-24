package audit

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

type captureExecer struct {
	mu          sync.Mutex
	calls       int
	ctxErr      error
	hasDeadline bool
	deadline    time.Time
	args        []any
}

func (c *captureExecer) Exec(ctx context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.ctxErr = ctx.Err()
	c.deadline, c.hasDeadline = ctx.Deadline()
	c.args = append([]any(nil), args...)
	return pgconn.CommandTag{}, nil
}

type blockingExecer struct {
	calls atomic.Int32
}

func (b *blockingExecer) Exec(ctx context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	b.calls.Add(1)
	<-ctx.Done()
	return pgconn.CommandTag{}, ctx.Err()
}

func unreachableRecorder(t *testing.T) *Recorder {
	t.Helper()
	pool, err := pgxpool.New(context.Background(),
		"postgres://nouser@127.0.0.1:1/nowhere?sslmode=disable&connect_timeout=2")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return NewRecorder(pool, nil)
}

func TestQuery_DBErrorPropagates_P3_28(t *testing.T) {
	r := unreachableRecorder(t)
	items, total, err := r.Query(context.Background(), ListQuery{WorkspaceID: "ws"})
	require.Error(t, err, "DB 故障必须上抛（修复前无错误路径覆盖）")
	assert.Zero(t, total)
	assert.Nil(t, items)
}

func TestExportCSV_DBErrorPropagates_P3_28(t *testing.T) {
	r := unreachableRecorder(t)
	var buf bytes.Buffer
	_, err := r.ExportCSV(context.Background(), ListQuery{}, &buf)
	require.Error(t, err)
	assert.Zero(t, buf.Len(), "失败导出不得产出半截内容")
}

func TestRecord_SurvivesCallerCancel_P3_26(t *testing.T) {
	fake := &captureExecer{}
	r := NewRecorder(nil, nil)
	r.writer = fake

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.NotPanics(t, func() {
		r.Record(ctx, nil, &webx.Principal{UserID: "u1"}, "action", "order", "o1", nil)
	})
	require.Equal(t, 1, fake.calls, "a canceled caller ctx must not skip the audit write")
	assert.NoError(t, fake.ctxErr, "the write ctx must be detached from caller cancellation")
	assert.True(t, fake.hasDeadline, "the detached write must carry a bounded deadline")
	assert.WithinDuration(t, time.Now().Add(DefaultRecordTimeout), fake.deadline, time.Second)
}

func TestRecord_BoundsStuckWrite(t *testing.T) {
	fake := &blockingExecer{}
	r := NewRecorder(nil, nil)
	r.writer = fake
	r.SetWriteTimeout(40 * time.Millisecond)

	start := time.Now()
	r.Record(context.Background(), nil, nil, "action", "order", "o1", nil)
	elapsed := time.Since(start)

	assert.Equal(t, int32(1), fake.calls.Load(), "the write must be attempted")
	assert.GreaterOrEqual(t, elapsed, 15*time.Millisecond)
	assert.Less(t, elapsed, 2*time.Second, "a stuck database must not hold the caller past the write timeout")
}

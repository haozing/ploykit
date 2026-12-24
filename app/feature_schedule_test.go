package app

import (
	"testing"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/schedule"
)

func TestNewScheduleFireConfig(t *testing.T) {
	cfg := newScheduleFireConfig(nil, nil)
	require.NotNil(t, cfg)

	assert.True(t, cfg.LeaderElectionDisabled,
		"schedule fire client is a partial registry: events client owns river leader maintenance")
	assert.True(t, cfg.FetchOnlyKnownKinds,
		"partial client must only fetch its known kind")
	assert.Equal(t, schedule.FireSoftStopTimeout, cfg.SoftStopTimeout,
		"soft stop must be 30s so the 45s drain window protects in-flight handlers")
	assert.Equal(t, schedule.FireJobTimeout, cfg.JobTimeout)
	assert.Equal(t, schedule.FireMaxAttempts, cfg.MaxAttempts)

	q, ok := cfg.Queues[schedule.QueueFire]
	require.True(t, ok, "fire client listens on the dedicated schedule_fire queue")
	assert.Equal(t, 5, q.MaxWorkers)
	_, hasDefault := cfg.Queues[river.QueueDefault]
	assert.False(t, hasDefault, "fire client must not listen on shared river default queue")
}

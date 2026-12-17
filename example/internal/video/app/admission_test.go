package videoapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

func TestAdmissionPolicy_TierSelection(t *testing.T) {
	p := DefaultAdmissionPolicy()
	assert.Equal(t, AdmissionLimits{MaxConcurrent: 1, Budget24h: 5}, p.limitsFor(p.isPaidPlan("free")))
	assert.Equal(t, p.Paid, p.limitsFor(p.isPaidPlan("pro")))

	custom := AdmissionPolicy{
		Free:          AdmissionLimits{MaxConcurrent: 1, Budget24h: 2},
		Paid:          AdmissionLimits{MaxConcurrent: 5, Budget24h: 20},
		PaidPlanCodes: map[string]bool{"pro": true},
	}
	assert.False(t, custom.isPaidPlan("free"))
	assert.True(t, custom.isPaidPlan("pro"))
	assert.Equal(t, custom.Paid, custom.limitsFor(custom.isPaidPlan("pro")))
}

func TestPrecheckAdmission_QuotaAndWallet(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	limits := AdmissionLimits{MaxConcurrent: 10, Budget24h: 10} // no pool → budget check skipped

	t.Run("hard plan exhausted, wallet empty → quota exceeded", func(t *testing.T) {
		fq := &fakeQuota{
			remainingStatus: quota.Status{
				Key: QuotaKey, Limit: 1, Used: 1, Available: 0,
				Mode: quota.LimitModeHard, Exhausted: true,
			},
		}
		svc := NewProjectService(nil, Ports{Quota: fq}, testLogger())
		err := svc.precheckAdmission(context.Background(), "ws1", now, limits)
		require.Error(t, err)
		var we *webx.Error
		require.True(t, errors.As(err, &we))
		assert.Equal(t, webx.CodeQuotaExceeded, we.Code)
		assert.Equal(t, 402, we.Status)
	})

	t.Run("hard plan exhausted, wallet has credit → precheck passes", func(t *testing.T) {
		fq := &fakeQuota{
			remainingStatus: quota.Status{
				Key: QuotaKey, Limit: 1, Used: 1, Available: 0,
				Mode: quota.LimitModeHard, Exhausted: true,
			},
			creditBalance: quota.CreditBalance{Available: 1},
		}
		svc := NewProjectService(nil, Ports{Quota: fq}, testLogger())
		require.NoError(t, svc.precheckAdmission(context.Background(), "ws1", now, limits))
	})

	t.Run("soft mode overrun allowed without wallet", func(t *testing.T) {
		fq := &fakeQuota{
			remainingStatus: quota.Status{
				Key: QuotaKey, Limit: 1, Used: 5, Available: 0, Mode: quota.LimitModeSoft,
			},
		}
		svc := NewProjectService(nil, Ports{Quota: fq}, testLogger())
		require.NoError(t, svc.precheckAdmission(context.Background(), "ws1", now, limits))
		assert.Empty(t, fq.combinedCalls)
	})

	t.Run("unlimited plan passes", func(t *testing.T) {
		fq := &fakeQuota{
			remainingStatus: quota.Status{
				Key: QuotaKey, Limit: -1, Unlimited: true, Mode: quota.LimitModeHard,
			},
		}
		svc := NewProjectService(nil, Ports{Quota: fq}, testLogger())
		require.NoError(t, svc.precheckAdmission(context.Background(), "ws1", now, limits))
	})

	t.Run("read-only precheck failure degrades to transactional admission", func(t *testing.T) {
		fq := &fakeQuota{remainingErr: errors.New("db down")}
		svc := NewProjectService(nil, Ports{Quota: fq}, testLogger())
		require.NoError(t, svc.precheckAdmission(context.Background(), "ws1", now, limits))
	})
}

func TestAdmissionPolicy_Normalization(t *testing.T) {
	p := AdmissionPolicy{}.normalized()
	assert.Equal(t, 2*time.Hour, p.LeaseTTL)
	assert.Equal(t, 24*time.Hour, p.Window)

	svc := NewProjectService(nil, Ports{}, testLogger())
	svc.SetAdmissionPolicy(AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 2, Budget24h: 3},
		LeaseTTL: 30 * time.Minute,
		Window:   time.Hour,
	})
	assert.Equal(t, 30*time.Minute, svc.admission.LeaseTTL)
	assert.Equal(t, time.Hour, svc.admission.Window)
}

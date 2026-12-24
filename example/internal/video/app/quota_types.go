package videoapp

import "time"

// Local port-boundary quota types (remediation plan Task 17, architecture
// boundary V1): the video domain talks to quota only through QuotaPort and
// never imports the business quota package. The composition-root adapter in
// feature.go converts quota.Service values to/from these shapes; the JSON tags
// mirror the quota package wire contract for the read-only projection that
// video_validate returns.

const (
	QuotaLimitModeHard         = "hard"
	QuotaLimitModeSoft         = "soft"
	QuotaWalletPolicyPlanFirst = "plan_first"
	QuotaCodeUnavailable       = "E_QUOTA_UNAVAILABLE"
)

type QuotaReservationBrief struct {
	ID        string    `json:"id"`
	Amount    int64     `json:"amount"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

// QuotaStatus is the read-only availability projection for a quota key in the
// workspace's current period.
type QuotaStatus struct {
	Key          string                  `json:"key"`
	Limit        int64                   `json:"limit"`
	Used         int64                   `json:"used"`
	Granted      int64                   `json:"granted"`
	Reserved     int64                   `json:"reserved"`
	Available    int64                   `json:"available"`
	Unlimited    bool                    `json:"unlimited"`
	Mode         string                  `json:"mode"`
	OverLimit    bool                    `json:"over_limit"`
	Exhausted    bool                    `json:"exhausted"`
	ResetsAt     *time.Time              `json:"resets_at,omitempty"`
	Reservations []QuotaReservationBrief `json:"reservations,omitempty"`
	Period       string                  `json:"period"`
}

// QuotaCreditBalance is the read-only wallet balance used by the admission
// precheck.
type QuotaCreditBalance struct {
	WorkspaceID string `json:"workspace_id"`
	QuotaKey    string `json:"quota_key"`
	Available   int64  `json:"available"`
}

// QuotaCombinedConsumeRequest is the port-local form of a combined monthly
// plan + wallet admission request.
type QuotaCombinedConsumeRequest struct {
	WorkspaceID          string
	Key                  string
	Amount               int64
	Policy               string
	AllowSoftPlanOverrun bool
	IdemKey              string
	RefOrderID           string
	Now                  time.Time
}

// QuotaCombinedConsumeResult is the port-local form of a combined admission
// result.
type QuotaCombinedConsumeResult struct {
	Replay          bool
	WorkspaceID     string
	Key             string
	Period          string
	Amount          int64
	PlanAmount      int64
	WalletAmount    int64
	Policy          string
	Soft            bool
	PlanUnlimited   bool
	PlanOverrun     bool
	WalletBypassed  bool
	PlanLimit       int64
	PlanUsed        int64
	PlanGranted     int64
	PlanReserved    int64
	PlanRemaining   int64
	WalletRemaining int64
}

// QuotaCombinedReleaseRequest is the port-local form of a combined release
// request.
type QuotaCombinedReleaseRequest struct {
	WorkspaceID        string
	Key                string
	IdemKey            string
	FallbackPlanAmount int64
	Period             string
	LegacyFallback     bool
	Now                time.Time
}

// QuotaCombinedReleaseResult is the port-local form of a combined release
// result.
type QuotaCombinedReleaseResult struct {
	Replay         bool
	PlanReleased   int64
	WalletReleased int64
	WalletExpired  int64
}

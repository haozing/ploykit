package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/webx"
)

// WalletPolicy declares which funding source is charged first by combined
// plan+wallet admission (ADR 0020 §4.3). Every caller declares it explicitly.
type WalletPolicy string

const (
	WalletPolicyPlanFirst   WalletPolicy = "plan_first"
	WalletPolicyWalletFirst WalletPolicy = "wallet_first"
)

func (p WalletPolicy) valid() bool {
	return p == WalletPolicyPlanFirst || p == WalletPolicyWalletFirst
}

type CombinedConsumeRequest struct {
	WorkspaceID string
	Key         string
	Amount      int64
	Policy      WalletPolicy
	// AllowSoftPlanOverrun is the explicit per-key declaration that soft mode
	// may let the plan absorb the whole request over capacity without dipping
	// into wallet (a declared wallet bypass). Default false: soft mode only
	// relaxes the plan's own limit rejection after the wallet share required
	// by Policy has been honored.
	AllowSoftPlanOverrun bool
	IdemKey              string
	RefOrderID           string
	Now                  time.Time
}

type CombinedConsumeResult struct {
	Replay            bool               `json:"replay"`
	WorkspaceID       string             `json:"workspace_id"`
	Key               string             `json:"key"`
	Period            string             `json:"period"`
	Amount            int64              `json:"amount"`
	PlanAmount        int64              `json:"plan_amount"`
	WalletAmount      int64              `json:"wallet_amount"`
	WalletAllocations []CreditAllocation `json:"wallet_allocations"`
	Policy            WalletPolicy       `json:"policy"`
	Soft              bool               `json:"soft"`
	PlanUnlimited     bool               `json:"plan_unlimited"`
	PlanOverrun       bool               `json:"plan_overrun"`
	WalletBypassed    bool               `json:"wallet_bypassed"`
	PlanLimit         int64              `json:"plan_limit"`
	PlanUsed          int64              `json:"plan_used"`
	PlanGranted       int64              `json:"plan_granted"`
	PlanReserved      int64              `json:"plan_reserved"`
	PlanRemaining     int64              `json:"plan_remaining"`
	WalletRemaining   int64              `json:"wallet_remaining"`
}

// CombinedShareDecision is the pure result of splitting a charge across the
// monthly plan allowance and wallet credits under a WalletPolicy.
type CombinedShareDecision struct {
	PlanShare      int64
	WalletShare    int64
	Shortfall      int64
	Exhausted      bool
	PlanOverrun    bool
	WalletBypassed bool
}

// computeCombinedShares splits amount between plan and wallet. Locking and
// persistence happen in the caller; this function is pure and unit-tested.
//
// Rules:
//   - Hard mode: plan+wallet must cover the whole amount, respecting the
//     policy ordering; otherwise Exhausted=true.
//   - Soft mode default: the policy share is computed first (the wallet share
//     is never skipped), then any shortfall is covered by a plan overrun.
//   - Soft mode + allowSoftPlanOverrun: declared bypass — plan covers the
//     whole amount and wallet is not touched.
func computeCombinedShares(amount, planAvailable, walletAvailable int64, policy WalletPolicy, soft, allowSoftPlanOverrun bool) CombinedShareDecision {
	if amount < 0 {
		amount = 0
	}
	if planAvailable < 0 {
		planAvailable = 0
	}
	if walletAvailable < 0 {
		walletAvailable = 0
	}
	if soft && allowSoftPlanOverrun {
		return CombinedShareDecision{
			PlanShare:      amount,
			WalletShare:    0,
			PlanOverrun:    amount > planAvailable,
			WalletBypassed: true,
		}
	}

	min := func(a, b int64) int64 {
		if a < b {
			return a
		}
		return b
	}

	var d CombinedShareDecision
	switch policy {
	case WalletPolicyPlanFirst:
		d.PlanShare = min(amount, planAvailable)
		rem := amount - d.PlanShare
		d.WalletShare = min(rem, walletAvailable)
		d.Shortfall = rem - d.WalletShare
	case WalletPolicyWalletFirst:
		d.WalletShare = min(amount, walletAvailable)
		rem := amount - d.WalletShare
		d.PlanShare = min(rem, planAvailable)
		d.Shortfall = rem - d.PlanShare
	default:
		d.Exhausted = true
		d.Shortfall = amount
		return d
	}
	if d.Shortfall > 0 {
		if soft {
			d.PlanShare += d.Shortfall
			d.PlanOverrun = true
			d.Shortfall = 0
		} else {
			d.Exhausted = true
		}
	}
	return d
}

// ConsumeWithWalletTx performs combined plan+wallet admission inside the
// caller's transaction. Contract (ADR 0020 §4.3):
//   - One idempotency key (req.IdemKey), one transaction.
//   - Fixed lock order: advisory lock(workspace,key) -> quota_counter row ->
//     wallet lots in FEFO order.
//   - Returns the plan/wallet split and remaining balances.
//   - Exhausted only when hard-mode plan+wallet capacity cannot cover the
//     request (soft mode relaxes the plan rejection per computeCombinedShares).
//   - Observation hooks are NOT fired here: the caller owns Commit/Rollback
//     and must run post-commit observation itself (the non-Tx wrapper
//     ConsumeWithWallet does it after commit/rollback). On error the caller
//     must roll back.
func (s *Service) ConsumeWithWalletTx(ctx context.Context, tx pgx.Tx, req CombinedConsumeRequest) (CombinedConsumeResult, error) {
	if tx == nil {
		return CombinedConsumeResult{}, errors.New("quota: ConsumeWithWalletTx requires a transaction")
	}
	res, _, err := s.consumeWithWalletTx(ctx, tx, req)
	return res, err
}

// ConsumeWithWallet runs combined admission in a service-owned transaction
// and fires OnExhausted/OnNearLimit only after the transaction outcome is
// final (post-rollback for exhausted, post-commit for near-limit). It never
// fires a hook inside the open transaction or before wallet fallback.
func (s *Service) ConsumeWithWallet(ctx context.Context, req CombinedConsumeRequest) (CombinedConsumeResult, error) {
	if err := validateCombinedRequest(req); err != nil {
		return CombinedConsumeResult{}, err
	}
	now := normalizeCreditNow(req.Now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CombinedConsumeResult{}, err
	}
	res, exhausted, err := s.consumeWithWalletTx(ctx, tx, req)
	if err != nil {
		_ = tx.Rollback(ctx)
		if exhausted {
			s.fireExhaustedPostResult(ctx, req.WorkspaceID, req.Key)
		}
		return CombinedConsumeResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CombinedConsumeResult{}, err
	}
	s.nearLimit(ctx, req.WorkspaceID, req.Key, now)
	return res, nil
}

func validateCombinedRequest(req CombinedConsumeRequest) error {
	if strings.TrimSpace(req.WorkspaceID) == "" {
		return webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(req.Key) == "" {
		return webx.NewValidation("quota key is required")
	}
	if req.Amount <= 0 {
		return webx.NewValidation("consume amount must be > 0")
	}
	if req.Amount > maxConsumeAmount {
		return webx.NewValidation("consume amount is too large")
	}
	if strings.TrimSpace(req.IdemKey) == "" {
		return webx.NewValidation("idempotency key is required")
	}
	if err := validateExternalIdemKey(req.IdemKey); err != nil {
		return err
	}
	if !req.Policy.valid() {
		return webx.NewValidation(fmt.Sprintf("invalid wallet policy %q (want plan_first or wallet_first)", req.Policy))
	}
	return nil
}

func (s *Service) fireExhaustedPostResult(ctx context.Context, workspaceID, key string) {
	if s.hooks.OnExhausted == nil {
		return
	}
	if err := s.hooks.OnExhausted(ctx, workspaceID, key); err != nil {
		slog.Warn("quota OnExhausted hook failed", "workspace", workspaceID, "key", key, "err", err)
	}
}

func (s *Service) consumeWithWalletTx(ctx context.Context, tx pgx.Tx, req CombinedConsumeRequest) (CombinedConsumeResult, bool, error) {
	if err := validateCombinedRequest(req); err != nil {
		return CombinedConsumeResult{}, false, err
	}
	now := normalizeCreditNow(req.Now)
	period := Period(now)
	refOrder, err := uuidOrNil(req.RefOrderID)
	if err != nil {
		return CombinedConsumeResult{}, false, err
	}

	if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, req.Key); err != nil {
		return CombinedConsumeResult{}, false, err
	}

	// Idempotent replay: the stored operation result is authoritative, but
	// only when the replay carries the same normalized request parameters.
	requestHash := creditCombinedFingerprint(req)
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey); err != nil {
		return CombinedConsumeResult{}, false, err
	} else if ok {
		if err := requireCreditOpMatch(op, req.IdemKey, "combined", requestHash); err != nil {
			return CombinedConsumeResult{}, false, err
		}
		var stored CombinedConsumeResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CombinedConsumeResult{}, false, err
		}
		stored.Replay = true
		return stored, false, nil
	}

	// Claim the shared quota_consume_idem key. A conflicting row means the
	// key was already consumed by plain ConsumeWithTx (or a concurrent
	// combined call that committed first).
	ct, err := tx.Exec(ctx, `
		INSERT INTO quota_consume_idem (workspace_id, counter_key, idem_key, period, amount)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`,
		req.WorkspaceID, req.Key, req.IdemKey, period, req.Amount)
	if err != nil {
		return CombinedConsumeResult{}, false, err
	}
	if ct.RowsAffected() == 0 {
		var existingPeriod string
		var existingAmount int64
		if err := tx.QueryRow(ctx, `
			SELECT period, amount FROM quota_consume_idem
			WHERE workspace_id = $1 AND counter_key = $2 AND idem_key = $3`,
			req.WorkspaceID, req.Key, req.IdemKey).Scan(&existingPeriod, &existingAmount); err != nil {
			return CombinedConsumeResult{}, false, err
		}
		if existingAmount != req.Amount {
			return CombinedConsumeResult{}, false, replayRequestMismatch(req.IdemKey, "combined")
		}
		// The key is claimed in the shared quota_consume_idem namespace but
		// getCreditOp found no committed combined admission: this collided
		// with plain Consume/ConsumeWithTx (or a concurrent call). Never
		// fabricate a Replay success — the plan/wallet split was not applied
		// by this operation.
		return CombinedConsumeResult{}, false, webx.NewConflict(fmt.Sprintf(
			"idempotency key %q is already claimed by another consume operation for period %s", req.IdemKey, existingPeriod))
	}

	// 2) Monthly plan counter row (fixed lock order: counter before wallet lots).
	var used, reserved int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO quota_counter (workspace_id, period, counter_key, used, reserved, updated_at)
		VALUES ($1, $2, $3, 0, 0, now())
		ON CONFLICT (workspace_id, period, counter_key)
		DO UPDATE SET updated_at = now()
		RETURNING used, reserved`, req.WorkspaceID, period, req.Key).Scan(&used, &reserved); err != nil {
		return CombinedConsumeResult{}, false, err
	}
	limits, _, mode, err := planLimitsFor(ctx, tx, req.WorkspaceID)
	if err != nil {
		return CombinedConsumeResult{}, false, err
	}
	limit := limits[req.Key]
	unlimited := limit < 0
	var granted int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(sum(amount), 0) FROM quota_grant
		WHERE workspace_id = $1 AND period = $2 AND counter_key = $3`,
		req.WorkspaceID, period, req.Key).Scan(&granted); err != nil {
		return CombinedConsumeResult{}, false, err
	}
	soft := mode == LimitModeSoft
	var planAvailable int64
	if unlimited {
		planAvailable = req.Amount
	} else {
		planAvailable = limit + granted - used - reserved
		if planAvailable < 0 {
			planAvailable = 0
		}
	}

	// 3) Wallet lots in FEFO order.
	lots, err := lockCreditLots(ctx, tx,
		`workspace_id = $1 AND quota_key = $2 AND remaining > 0
		 AND (expires_at IS NULL OR expires_at > $3)`, req.WorkspaceID, req.Key, now)
	if err != nil {
		return CombinedConsumeResult{}, false, err
	}
	var walletAvailable int64
	for _, l := range lots {
		walletAvailable += l.Remaining
	}

	decision := computeCombinedShares(req.Amount, planAvailable, walletAvailable, req.Policy, soft, req.AllowSoftPlanOverrun)
	if decision.Exhausted {
		return CombinedConsumeResult{}, true,
			webx.NewQuotaExceeded(fmt.Sprintf("quota exceeded for %s: plan available %d, wallet available %d, want %d",
				req.Key, planAvailable, walletAvailable, req.Amount))
	}

	// Apply the decision atomically.
	if decision.PlanShare > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE quota_counter
			SET used = used + $4, updated_at = now()
			WHERE workspace_id = $1 AND period = $2 AND counter_key = $3`,
			req.WorkspaceID, period, req.Key, decision.PlanShare); err != nil {
			return CombinedConsumeResult{}, false, err
		}
	}
	allocations := make([]CreditAllocation, 0)
	if decision.WalletShare > 0 {
		need := decision.WalletShare
		seq := &creditEntryKeySeq{base: req.IdemKey}
		for _, l := range lots {
			if need == 0 {
				break
			}
			take := l.Remaining
			if take > need {
				take = need
			}
			if take <= 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `
				UPDATE quota_credit_lot SET remaining = remaining - $2 WHERE id = $1`, l.ID, take); err != nil {
				return CombinedConsumeResult{}, false, err
			}
			if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.Key, l.ID,
				CreditKindSpend, -take, seq.next(), refOrder, req.IdemKey, now); err != nil {
				return CombinedConsumeResult{}, false, err
			}
			allocations = append(allocations, CreditAllocation{LotID: l.ID, Amount: take, ExpiresAt: l.ExpiresAt})
			need -= take
		}
	}

	newUsed := used + decision.PlanShare
	planRemaining := int64(0)
	if !unlimited {
		planRemaining = limit + granted - newUsed - reserved
		if planRemaining < 0 {
			planRemaining = 0
		}
	}
	res := CombinedConsumeResult{
		WorkspaceID: req.WorkspaceID, Key: req.Key, Period: period, Amount: req.Amount,
		PlanAmount: decision.PlanShare, WalletAmount: decision.WalletShare,
		WalletAllocations: allocations, Policy: req.Policy, Soft: soft,
		PlanUnlimited: unlimited, PlanOverrun: decision.PlanOverrun, WalletBypassed: decision.WalletBypassed,
		PlanLimit: limit, PlanUsed: newUsed, PlanGranted: granted, PlanReserved: reserved,
		PlanRemaining: planRemaining, WalletRemaining: walletAvailable - decision.WalletShare,
	}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "combined", req.Key, requestHash, res); err != nil {
		return CombinedConsumeResult{}, false, err
	}
	return res, false, nil
}

type CombinedReleaseRequest struct {
	WorkspaceID string
	Key         string
	// IdemKey is the ORIGINAL combined admission idempotency key.
	IdemKey string
	// FallbackPlanAmount is released from the monthly plan counter when no
	// combined admission record exists for IdemKey (legacy tasks that predate
	// wallet admission). 0 disables the fallback.
	FallbackPlanAmount int64
	// Period is the consumption-time monthly period (YYYY-MM) for the
	// fallback release. When empty the period is derived from Now (caller
	// supplied), never from the wall clock; explicit Period is preferred.
	Period string
	// LegacyFallback permits a fallback release for a pre-combined admission
	// that has no quota_consume_idem row (one-time product compensation paths
	// such as migration 1018 legacy render releases). New code must leave it
	// false; the fallback still writes a per-IdemKey idempotency op so the same
	// legacy admission cannot be released twice.
	LegacyFallback bool
	Now            time.Time
}

type CombinedReleaseResult struct {
	Replay            bool                      `json:"replay"`
	PlanReleased      int64                     `json:"plan_released"`
	WalletReleased    int64                     `json:"wallet_released"`
	WalletExpired     int64                     `json:"wallet_expired"`
	WalletAllocations []CreditReleaseAllocation `json:"wallet_allocations"`
}

func validateCombinedReleaseRequest(req CombinedReleaseRequest) error {
	if strings.TrimSpace(req.WorkspaceID) == "" {
		return webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(req.Key) == "" {
		return webx.NewValidation("quota key is required")
	}
	if strings.TrimSpace(req.IdemKey) == "" {
		return webx.NewValidation("idempotency key is required")
	}
	if err := validateExternalIdemKey(req.IdemKey); err != nil {
		return err
	}
	if p := strings.TrimSpace(req.Period); p != "" && !validPeriod(p) {
		return webx.NewValidation("release period must be YYYY-MM: " + p)
	}
	if req.FallbackPlanAmount < 0 {
		return webx.NewValidation("fallback plan amount must be >= 0")
	}
	return nil
}

// verifyFallbackConsume proves that the plan fallback reverses a consume that
// actually happened: quota_consume_idem must contain a matching recorded
// (workspace, counter_key, idem_key, period, amount) row. A missing or
// mismatched record is a 409 conflict, never an unconditional counter credit.
func (s *Service) verifyFallbackConsume(ctx context.Context, q rowQuerier, req CombinedReleaseRequest, period string) error {
	var recordedPeriod string
	var recordedAmount int64
	err := q.QueryRow(ctx, `
		SELECT period, amount FROM quota_consume_idem
		WHERE workspace_id = $1 AND counter_key = $2 AND idem_key = $3`,
		req.WorkspaceID, req.Key, req.IdemKey).Scan(&recordedPeriod, &recordedAmount)
	if errors.Is(err, pgx.ErrNoRows) {
		if req.LegacyFallback {
			return nil
		}
		return webx.NewConflict("no original consume record for fallback release")
	}
	if err != nil {
		return err
	}
	if recordedPeriod != period || recordedAmount != req.FallbackPlanAmount {
		return webx.NewConflict("fallback release does not match the recorded consume (period/amount)")
	}
	return nil
}

// ReleaseCombinedConsume reverses a successful combined admission: it returns
// the plan share to the original monthly counter period and the wallet share
// to the original lots (CreditReleaseTx semantics, including expired-lot
// write-off). Idempotent on the original IdemKey.
func (s *Service) ReleaseCombinedConsume(ctx context.Context, req CombinedReleaseRequest) (CombinedReleaseResult, error) {
	if err := validateCombinedReleaseRequest(req); err != nil {
		return CombinedReleaseResult{}, err
	}
	now := normalizeCreditNow(req.Now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CombinedReleaseResult{}, err
	}
	defer tx.Rollback(ctx)

	if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, req.Key); err != nil {
		return CombinedReleaseResult{}, err
	}
	releaseKey := derivedKey(req.IdemKey, "release")
	legacyReleaseKey := req.IdemKey + ":release"
	requestHash := creditCombinedReleaseFingerprint(req)
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, releaseKey); err != nil {
		return CombinedReleaseResult{}, err
	} else if ok {
		if err := requireCreditOpMatch(op, releaseKey, "combined_release", requestHash); err != nil {
			return CombinedReleaseResult{}, err
		}
		var stored CombinedReleaseResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CombinedReleaseResult{}, err
		}
		stored.Replay = true
		return stored, nil
	} else if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, legacyReleaseKey); err != nil {
		return CombinedReleaseResult{}, err
	} else if ok && op.Kind == "combined_release" {
		// Pre-upgrade release key (<idem>:release, fingerprint without Period):
		// treat as the same release so an upgrade cannot double-release an
		// already-released admission.
		legacyHash := creditRequestFingerprint("combined_release",
			req.Key, req.IdemKey, creditFingerprintInt(req.FallbackPlanAmount))
		if err := requireCreditOpMatch(op, legacyReleaseKey, "combined_release", legacyHash); err != nil {
			return CombinedReleaseResult{}, err
		}
		var stored CombinedReleaseResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CombinedReleaseResult{}, err
		}
		stored.Replay = true
		return stored, nil
	}

	res := CombinedReleaseResult{WalletAllocations: []CreditReleaseAllocation{}}
	origOp, found, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey)
	if err != nil {
		return CombinedReleaseResult{}, err
	}
	releasedCombined := false
	if found && origOp.Kind == "combined" {
		var orig CombinedConsumeResult
		if err := json.Unmarshal(origOp.Result, &orig); err != nil {
			return CombinedReleaseResult{}, err
		}
		releasedCombined = true
		if orig.PlanAmount > 0 {
			p := orig.Period
			if p == "" {
				p = Period(now)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE quota_counter
				SET used = GREATEST(0, used - $4), updated_at = now()
				WHERE workspace_id = $1 AND period = $2 AND counter_key = $3`,
				req.WorkspaceID, p, req.Key, orig.PlanAmount); err != nil {
				return CombinedReleaseResult{}, err
			}
			res.PlanReleased = orig.PlanAmount
		}
		if orig.WalletAmount > 0 {
			wr, err := s.creditReleaseTx(ctx, tx, CreditReleaseRequest{
				WorkspaceID: req.WorkspaceID, QuotaKey: req.Key,
				RefKey: req.IdemKey, IdemKey: derivedKey(releaseKey, "wallet"), Now: now,
			})
			if err != nil {
				return CombinedReleaseResult{}, err
			}
			res.WalletReleased = wr.ReleasedAmount
			res.WalletExpired = wr.ExpiredAmount
			res.WalletAllocations = wr.Allocations
		}
	}
	if !releasedCombined && req.FallbackPlanAmount > 0 {
		period := strings.TrimSpace(req.Period)
		if period == "" {
			period = Period(now)
		}
		if !validPeriod(period) {
			return CombinedReleaseResult{}, webx.NewValidation("release period must be YYYY-MM: " + period)
		}
		if err := s.verifyFallbackConsume(ctx, tx, req, period); err != nil {
			return CombinedReleaseResult{}, err
		}
		fallbackKey := derivedKey(req.IdemKey, "fallback_release")
		if op, done, err := getCreditOp(ctx, tx, req.WorkspaceID, fallbackKey); err != nil {
			return CombinedReleaseResult{}, err
		} else if done && op.Kind == "combined_fallback_release" {
			return CombinedReleaseResult{}, webx.NewConflict("the original plan consume was already released by a fallback")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE quota_counter
			SET used = GREATEST(0, used - $4), updated_at = now()
			WHERE workspace_id = $1 AND period = $2 AND counter_key = $3`,
			req.WorkspaceID, period, req.Key, req.FallbackPlanAmount); err != nil {
			return CombinedReleaseResult{}, err
		}
		if err := putCreditOp(ctx, tx, req.WorkspaceID, fallbackKey, "combined_fallback_release", req.Key, requestHash,
			map[string]any{"period": period, "amount": req.FallbackPlanAmount}); err != nil {
			return CombinedReleaseResult{}, err
		}
		res.PlanReleased = req.FallbackPlanAmount
	}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, releaseKey, "combined_release", req.Key, requestHash, res); err != nil {
		return CombinedReleaseResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CombinedReleaseResult{}, err
	}
	return res, nil
}

package quota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/webx"
)

// Credit wallet ledger kinds (ADR 0020 §4.1). Entry.amount is the signed
// delta applied to its lot's remaining balance:
//
//	grant   +amount
//	spend   -amount
//	release +amount (reverses an original spend; paired with expire when the lot expired)
//	refund  -amount (revokes unconsumed credits attributable to an order)
//	expire  -amount (write-off)
//	adjust  signed (negative = explicit consumed-credit clawback debt)
const (
	CreditKindGrant   = "grant"
	CreditKindSpend   = "spend"
	CreditKindRelease = "release"
	CreditKindRefund  = "refund"
	CreditKindExpire  = "expire"
	CreditKindAdjust  = "adjust"
)

// CreditLot is one granted lot of persistent wallet credits. Remaining is a
// materialized cache of the ledger; it only changes under FOR UPDATE in the
// same transaction as the corresponding quota_credit_entry row.
type CreditLot struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	QuotaKey    string     `json:"quota_key"`
	Amount      int64      `json:"amount"`
	Remaining   int64      `json:"remaining"`
	Reason      string     `json:"reason"`
	RefID       string     `json:"ref_id"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// CreditAllocation is the per-lot slice of a spend operation.
type CreditAllocation struct {
	LotID     string     `json:"lot_id"`
	Amount    int64      `json:"amount"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type CreditGrantRequest struct {
	WorkspaceID string
	QuotaKey    string
	Amount      int64
	Reason      string
	RefID       string
	ExpiresAt   *time.Time
	// IdemKey is required. Replaying the same key returns the stored result
	// without granting twice. The lot unique key (workspace, quota_key,
	// reason, ref_id) is a second idempotency guard.
	IdemKey    string
	RefOrderID string
	Now        time.Time
}

type CreditGrantResult struct {
	Lot     CreditLot `json:"lot"`
	Granted bool      `json:"granted"`
	Replay  bool      `json:"replay"`
}

type CreditSpendRequest struct {
	WorkspaceID string
	QuotaKey    string
	Amount      int64
	IdemKey     string
	RefOrderID  string
	Now         time.Time
}

type CreditSpendResult struct {
	Replay      bool               `json:"replay"`
	Amount      int64              `json:"amount"`
	Allocations []CreditAllocation `json:"allocations"`
	Available   int64              `json:"available"`
}

type CreditReleaseRequest struct {
	WorkspaceID string
	QuotaKey    string
	// RefKey identifies the original spend operation whose per-lot
	// allocation is being reversed (the spend request's IdemKey).
	RefKey  string
	IdemKey string
	Now     time.Time
	Reason  string
}

type CreditReleaseAllocation struct {
	LotID     string     `json:"lot_id"`
	Amount    int64      `json:"amount"`
	Expired   bool       `json:"expired"`
	Remaining int64      `json:"remaining"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Note      string     `json:"note,omitempty"`
}

type CreditReleaseResult struct {
	Replay         bool                      `json:"replay"`
	ReleasedAmount int64                     `json:"released_amount"`
	ExpiredAmount  int64                     `json:"expired_amount"`
	Allocations    []CreditReleaseAllocation `json:"allocations"`
}

type CreditRefundPolicy string

const (
	// CreditRefundPolicyRevokeUnspent revokes only the unconsumed remainder of
	// the lot(s) attributable to the order; consumed credits are not clawed
	// back and are reported in ConsumedAmount.
	CreditRefundPolicyRevokeUnspent CreditRefundPolicy = "revoke_unspent"
	// CreditRefundPolicyClawbackConsumed additionally writes a negative
	// adjust entry for the consumed portion (debt), never a negative balance.
	CreditRefundPolicyClawbackConsumed CreditRefundPolicy = "clawback_consumed"
)

type CreditRefundRequest struct {
	WorkspaceID string
	QuotaKey    string
	RefID       string
	RefOrderID  string
	Policy      CreditRefundPolicy
	IdemKey     string
	Now         time.Time
	Reason      string
}

type CreditRefundLot struct {
	LotID            string `json:"lot_id"`
	Amount           int64  `json:"amount"`
	RemainingBefore  int64  `json:"remaining_before"`
	RefundedAmount   int64  `json:"refunded_amount"`
	ConsumedAmount   int64  `json:"consumed_amount"`
	ClawedBackAmount int64  `json:"clawed_back_amount,omitempty"`
}

type CreditRefundResult struct {
	Replay           bool               `json:"replay"`
	RefundedAmount   int64              `json:"refunded_amount"`
	ConsumedAmount   int64              `json:"consumed_amount"`
	ClawedBackAmount int64              `json:"clawed_back_amount"`
	Policy           CreditRefundPolicy `json:"policy"`
	Lots             []CreditRefundLot  `json:"lots"`
}

// CreditBalance is the read projection over unexpired lots plus the
// outstanding clawback debt recorded by negative adjust entries.
type CreditBalance struct {
	WorkspaceID    string                `json:"workspace_id"`
	QuotaKey       string                `json:"quota_key"`
	Available      int64                 `json:"available"`
	EarliestExpiry *time.Time            `json:"earliest_expiry,omitempty"`
	Debt           int64                 `json:"debt"`
	Lots           []CreditBalanceLot    `json:"lots"`
	Sources        []CreditSourceBalance `json:"sources"`
}

type CreditBalanceLot struct {
	LotID     string     `json:"lot_id"`
	Amount    int64      `json:"amount"`
	Remaining int64      `json:"remaining"`
	Reason    string     `json:"reason"`
	RefID     string     `json:"ref_id"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type CreditSourceBalance struct {
	Reason    string     `json:"reason"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Remaining int64      `json:"remaining"`
	LotCount  int        `json:"lot_count"`
}

type CreditExpireResult struct {
	LotsExpired   int   `json:"lots_expired"`
	AmountExpired int64 `json:"amount_expired"`
}

type CreditReconciliationMismatch struct {
	LotID         string `json:"lot_id"`
	Materialized  int64  `json:"materialized"`
	LedgerNet     int64  `json:"ledger_net"`
	ExpectedValue int64  `json:"expected_materialized"`
}

type CreditReconciliation struct {
	WorkspaceID        string                         `json:"workspace_id"`
	QuotaKey           string                         `json:"quota_key"`
	LotsChecked        int                            `json:"lots_checked"`
	UnexpiredRemaining int64                          `json:"unexpired_remaining"`
	LedgerAvailable    int64                          `json:"ledger_available"`
	Debt               int64                          `json:"debt"`
	Mismatches         []CreditReconciliationMismatch `json:"mismatches,omitempty"`
	OK                 bool                           `json:"ok"`
}

const creditLotCols = `id, workspace_id, quota_key, amount, remaining, reason, ref_id, expires_at, created_at`

func scanCreditLot(row pgx.Row) (CreditLot, error) {
	var l CreditLot
	err := row.Scan(&l.ID, &l.WorkspaceID, &l.QuotaKey, &l.Amount, &l.Remaining,
		&l.Reason, &l.RefID, &l.ExpiresAt, &l.CreatedAt)
	if err != nil {
		return l, err
	}
	// Normalize timestamps to UTC so direct DB reads and JSON replay results
	// carry identical time values (pgx may scan timestamptz in time.Local).
	l.CreatedAt = l.CreatedAt.UTC()
	if l.ExpiresAt != nil {
		t := l.ExpiresAt.UTC()
		l.ExpiresAt = &t
	}
	return l, nil
}

func normalizeCreditNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now.UTC()
}

// internalKeySep separates framework-derived idempotency keys (multi-lot
// entry keys, release keys) from caller-supplied keys. External keys are
// validated to reject control characters, so a derived key can never collide
// with a caller key in the shared unique namespaces.
const internalKeySep = "\x1f"

// derivedKey builds an internal idempotency key under base. Caller keys must
// have passed validateExternalIdemKey (no control characters).
func derivedKey(base string, parts ...string) string {
	if len(parts) == 0 {
		return base
	}
	return base + internalKeySep + strings.Join(parts, internalKeySep)
}

// validateExternalIdemKey rejects caller-supplied idempotency keys containing
// control characters (including the internal derived-key separator).
func validateExternalIdemKey(idemKey string) error {
	for _, r := range idemKey {
		if r < 0x20 || r == 0x7f {
			return webx.NewValidation("idempotency key must not contain control characters")
		}
	}
	return nil
}

func requireCreditFields(workspaceID, quotaKey, idemKey string) error {
	if err := requireCreditFieldsBasic(workspaceID, quotaKey, idemKey); err != nil {
		return err
	}
	return validateExternalIdemKey(idemKey)
}

// requireCreditFieldsBasic validates the non-empty fields without the
// external-key character check: framework-derived internal keys legitimately
// contain the reserved separator.
func requireCreditFieldsBasic(workspaceID, quotaKey, idemKey string) error {
	if strings.TrimSpace(workspaceID) == "" {
		return webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(quotaKey) == "" {
		return webx.NewValidation("quota_key is required")
	}
	if strings.TrimSpace(idemKey) == "" {
		return webx.NewValidation("idempotency key is required")
	}
	return nil
}

func uuidOrNil(s string) (any, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, webx.NewValidation(fmt.Sprintf("invalid uuid %q", s))
	}
	return id, nil
}

// creditAdvisoryLock serializes wallet operations for one (workspace, key).
// Fixed lock order for every wallet/combined operation:
//
//	advisory lock(workspace, quota_key) -> monthly quota_counter row (combined
//	only) -> quota_credit_lot rows in FEFO order (expires_at NULLS LAST,
//	created_at, id).
func creditAdvisoryLock(ctx context.Context, tx pgx.Tx, workspaceID, quotaKey string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"quota_credit:"+workspaceID+":"+quotaKey)
	return err
}

func lockCreditLots(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]CreditLot, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+creditLotCols+` FROM quota_credit_lot
		WHERE `+where+`
		ORDER BY expires_at ASC NULLS LAST, created_at ASC, id ASC
		FOR UPDATE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CreditLot
	for rows.Next() {
		l, err := scanCreditLot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type creditOpRecord struct {
	Kind        string
	RequestHash string
	Result      []byte
}

// creditRequestFingerprint builds a stable SHA-256 digest over the normalized
// request parameters of a wallet operation. Each field is length-prefixed so
// concatenation cannot collide. The digest is persisted in
// quota_credit_op.request_hash and compared on replay: an idempotency key
// reused with different parameters returns 409 E_CONFLICT instead of replaying
// an unrelated stored result.
func creditRequestFingerprint(kind string, fields ...string) string {
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
		h.Write([]byte{'\n'})
	}
	write(kind)
	for _, f := range fields {
		write(f)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func creditFingerprintInt(v int64) string { return strconv.FormatInt(v, 10) }

func creditFingerprintBool(v bool) string { return strconv.FormatBool(v) }

func creditFingerprintTime(t *time.Time) string {
	if t == nil {
		return "nil"
	}
	return "t:" + t.UTC().Format(time.RFC3339Nano)
}

func creditFingerprintUUIDOrRaw(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if id, err := uuid.Parse(s); err == nil {
		return id.String()
	}
	return s
}

func creditGrantFingerprint(req CreditGrantRequest) string {
	return creditRequestFingerprint("grant",
		req.QuotaKey,
		creditFingerprintInt(req.Amount),
		req.Reason,
		req.RefID,
		creditFingerprintUUIDOrRaw(req.RefOrderID),
		creditFingerprintTime(req.ExpiresAt),
	)
}

func creditSpendFingerprint(req CreditSpendRequest) string {
	return creditRequestFingerprint("spend",
		req.QuotaKey,
		creditFingerprintInt(req.Amount),
		creditFingerprintUUIDOrRaw(req.RefOrderID),
	)
}

func creditReleaseFingerprint(req CreditReleaseRequest) string {
	return creditRequestFingerprint("release",
		req.QuotaKey,
		req.RefKey,
		req.Reason,
	)
}

func creditRefundFingerprint(req CreditRefundRequest, policy CreditRefundPolicy, refOrder string) string {
	return creditRequestFingerprint("refund",
		req.QuotaKey,
		req.RefID,
		creditFingerprintUUIDOrRaw(refOrder),
		string(policy),
		req.Reason,
	)
}

func creditCombinedFingerprint(req CombinedConsumeRequest) string {
	return creditRequestFingerprint("combined",
		req.Key,
		creditFingerprintInt(req.Amount),
		string(req.Policy),
		creditFingerprintBool(req.AllowSoftPlanOverrun),
		creditFingerprintUUIDOrRaw(req.RefOrderID),
	)
}

func creditCombinedReleaseFingerprint(req CombinedReleaseRequest) string {
	fields := []string{
		req.Key,
		req.IdemKey,
		creditFingerprintInt(req.FallbackPlanAmount),
	}
	if p := strings.TrimSpace(req.Period); p != "" {
		fields = append(fields, "period:"+p)
	}
	return creditRequestFingerprint("combined_release", fields...)
}

func getCreditOp(ctx context.Context, tx pgx.Tx, workspaceID, idemKey string) (creditOpRecord, bool, error) {
	var op creditOpRecord
	err := tx.QueryRow(ctx, `
		SELECT kind, request_hash, result FROM quota_credit_op
		WHERE workspace_id = $1 AND idem_key = $2
		FOR UPDATE`, workspaceID, idemKey).Scan(&op.Kind, &op.RequestHash, &op.Result)
	if errors.Is(err, pgx.ErrNoRows) {
		return creditOpRecord{}, false, nil
	}
	if err != nil {
		return creditOpRecord{}, false, err
	}
	return op, true, nil
}

func putCreditOp(ctx context.Context, tx pgx.Tx, workspaceID, idemKey, kind, quotaKey, requestHash string, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO quota_credit_op (workspace_id, idem_key, kind, quota_key, request_hash, result)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
		ON CONFLICT (workspace_id, idem_key) DO NOTHING`,
		workspaceID, idemKey, kind, quotaKey, requestHash, raw)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// Another operation owns this key (e.g. a concurrent call on a
		// different quota key that the advisory lock did not serialize). Fail
		// the whole transaction instead of overwriting or silently continuing.
		return webx.NewConflict(fmt.Sprintf("idempotency key %q was claimed concurrently by another operation", idemKey))
	}
	return nil
}

func replayKindMismatch(idemKey, want, got string) error {
	return webx.NewConflict(fmt.Sprintf("idempotency key %q already used by %s operation (want %s)", idemKey, got, want))
}

func replayRequestMismatch(idemKey, kind string) error {
	return webx.NewConflict(fmt.Sprintf("idempotency key %q already used by %s operation with different request parameters", idemKey, kind))
}

func requireCreditOpMatch(op creditOpRecord, idemKey, wantKind, wantHash string) error {
	if op.Kind != wantKind {
		return replayKindMismatch(idemKey, wantKind, op.Kind)
	}
	if op.RequestHash != wantHash {
		return replayRequestMismatch(idemKey, wantKind)
	}
	return nil
}

type creditEntryKeySeq struct {
	base string
	n    int
}

func (s *creditEntryKeySeq) next() string {
	if s.n == 0 {
		s.n = 1
		return s.base
	}
	k := derivedKey(s.base, strconv.Itoa(s.n))
	s.n++
	return k
}

func insertCreditEntry(ctx context.Context, tx pgx.Tx, workspaceID, quotaKey, lotID, kind string,
	amount int64, idemKey string, refOrderID any, refKey string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO quota_credit_entry
			(workspace_id, quota_key, lot_id, kind, amount, idempotency_key, ref_order_id, ref_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		workspaceID, quotaKey, lotID, kind, amount, idemKey, refOrderID, refKey, now)
	return err
}

func (s *Service) withCreditTx(ctx context.Context, tx pgx.Tx, fn func(tx pgx.Tx) error) error {
	if tx != nil {
		return fn(tx)
	}
	owned, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer owned.Rollback(ctx)
	if err := fn(owned); err != nil {
		return err
	}
	return owned.Commit(ctx)
}

// CreditGrantTx creates a credit lot and its grant ledger entry inside the
// caller's transaction (or a service-owned transaction when tx is nil).
// Replaying the same idempotency key — or the same lot natural key
// (workspace, quota_key, reason, ref_id) — returns the existing lot without
// granting again.
func (s *Service) CreditGrantTx(ctx context.Context, tx pgx.Tx, req CreditGrantRequest) (CreditGrantResult, error) {
	var out CreditGrantResult
	err := s.withCreditTx(ctx, tx, func(tx pgx.Tx) error {
		res, err := s.creditGrantTx(ctx, tx, req)
		out = res
		return err
	})
	return out, err
}

// CreditGrant is the service-owned-transaction convenience wrapper.
func (s *Service) CreditGrant(ctx context.Context, req CreditGrantRequest) (CreditGrantResult, error) {
	return s.CreditGrantTx(ctx, nil, req)
}

func (s *Service) creditGrantTx(ctx context.Context, tx pgx.Tx, req CreditGrantRequest) (CreditGrantResult, error) {
	if err := requireCreditFields(req.WorkspaceID, req.QuotaKey, req.IdemKey); err != nil {
		return CreditGrantResult{}, err
	}
	if req.Amount <= 0 {
		return CreditGrantResult{}, webx.NewValidation("credit grant amount must be > 0")
	}
	if strings.TrimSpace(req.Reason) == "" || strings.TrimSpace(req.RefID) == "" {
		return CreditGrantResult{}, webx.NewValidation("credit grant reason and ref_id are required")
	}
	now := normalizeCreditNow(req.Now)
	refOrder, err := uuidOrNil(req.RefOrderID)
	if err != nil {
		return CreditGrantResult{}, err
	}
	if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, req.QuotaKey); err != nil {
		return CreditGrantResult{}, err
	}
	requestHash := creditGrantFingerprint(req)
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey); err != nil {
		return CreditGrantResult{}, err
	} else if ok {
		if err := requireCreditOpMatch(op, req.IdemKey, "grant", requestHash); err != nil {
			return CreditGrantResult{}, err
		}
		var stored CreditGrantResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CreditGrantResult{}, err
		}
		stored.Replay = true
		stored.Granted = false
		return stored, nil
	}

	// Natural-key replay: the same order/reference lot already exists. The
	// replay must match the original amount and expiry — a different amount or
	// expiry for the same natural key is a configuration drift/conflict, not a
	// replay, and must not poison quota_credit_op with a mismatched hash.
	existing, err := scanCreditLot(tx.QueryRow(ctx, `
		SELECT `+creditLotCols+` FROM quota_credit_lot
		WHERE workspace_id = $1 AND quota_key = $2 AND reason = $3 AND ref_id = $4
		FOR UPDATE`, req.WorkspaceID, req.QuotaKey, req.Reason, req.RefID))
	if err == nil {
		if existing.Amount != req.Amount ||
			creditFingerprintTime(existing.ExpiresAt) != creditFingerprintTime(req.ExpiresAt) {
			return CreditGrantResult{}, replayRequestMismatch(req.IdemKey, "grant")
		}
		res := CreditGrantResult{Lot: existing, Granted: false, Replay: true}
		if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "grant", req.QuotaKey, requestHash, res); err != nil {
			return CreditGrantResult{}, err
		}
		return res, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return CreditGrantResult{}, err
	}

	lot, err := scanCreditLot(tx.QueryRow(ctx, `
		INSERT INTO quota_credit_lot (workspace_id, quota_key, amount, remaining, reason, ref_id, expires_at, created_at)
		VALUES ($1, $2, $3, $3, $4, $5, $6, $7)
		RETURNING `+creditLotCols,
		req.WorkspaceID, req.QuotaKey, req.Amount, req.Reason, req.RefID, req.ExpiresAt, now))
	if err != nil {
		return CreditGrantResult{}, err
	}
	seq := &creditEntryKeySeq{base: req.IdemKey}
	if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.QuotaKey, lot.ID,
		CreditKindGrant, req.Amount, seq.next(), refOrder, req.IdemKey, now); err != nil {
		return CreditGrantResult{}, err
	}
	res := CreditGrantResult{Lot: lot, Granted: true}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "grant", req.QuotaKey, requestHash, res); err != nil {
		return CreditGrantResult{}, err
	}
	return res, nil
}

// CreditSpendTx spends across lots FEFO (earliest expiry first, permanent lots
// last, ties by created_at/id). Insufficient balance fails the whole spend with
// no partial deduction. Replaying the same idempotency key returns the stored
// result without charging again.
func (s *Service) CreditSpendTx(ctx context.Context, tx pgx.Tx, req CreditSpendRequest) (CreditSpendResult, error) {
	var out CreditSpendResult
	err := s.withCreditTx(ctx, tx, func(tx pgx.Tx) error {
		res, err := s.creditSpendTx(ctx, tx, req)
		out = res
		return err
	})
	return out, err
}

func (s *Service) CreditSpend(ctx context.Context, req CreditSpendRequest) (CreditSpendResult, error) {
	return s.CreditSpendTx(ctx, nil, req)
}

func (s *Service) creditSpendTx(ctx context.Context, tx pgx.Tx, req CreditSpendRequest) (CreditSpendResult, error) {
	if err := requireCreditFields(req.WorkspaceID, req.QuotaKey, req.IdemKey); err != nil {
		return CreditSpendResult{}, err
	}
	if req.Amount <= 0 {
		return CreditSpendResult{}, webx.NewValidation("credit spend amount must be > 0")
	}
	now := normalizeCreditNow(req.Now)
	refOrder, err := uuidOrNil(req.RefOrderID)
	if err != nil {
		return CreditSpendResult{}, err
	}
	if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, req.QuotaKey); err != nil {
		return CreditSpendResult{}, err
	}
	requestHash := creditSpendFingerprint(req)
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey); err != nil {
		return CreditSpendResult{}, err
	} else if ok {
		if err := requireCreditOpMatch(op, req.IdemKey, "spend", requestHash); err != nil {
			return CreditSpendResult{}, err
		}
		var stored CreditSpendResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CreditSpendResult{}, err
		}
		stored.Replay = true
		return stored, nil
	}

	lots, err := lockCreditLots(ctx, tx,
		`workspace_id = $1 AND quota_key = $2 AND remaining > 0
		 AND (expires_at IS NULL OR expires_at > $3)`, req.WorkspaceID, req.QuotaKey, now)
	if err != nil {
		return CreditSpendResult{}, err
	}
	var total int64
	for _, l := range lots {
		total += l.Remaining
	}
	if total < req.Amount {
		return CreditSpendResult{}, webx.NewQuotaExceeded("credit wallet balance insufficient for " + req.QuotaKey)
	}

	remainingNeed := req.Amount
	allocations := make([]CreditAllocation, 0, len(lots))
	seq := &creditEntryKeySeq{base: req.IdemKey}
	for _, l := range lots {
		if remainingNeed == 0 {
			break
		}
		take := l.Remaining
		if take > remainingNeed {
			take = remainingNeed
		}
		if take <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE quota_credit_lot SET remaining = remaining - $2 WHERE id = $1`, l.ID, take); err != nil {
			return CreditSpendResult{}, err
		}
		if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.QuotaKey, l.ID,
			CreditKindSpend, -take, seq.next(), refOrder, req.IdemKey, now); err != nil {
			return CreditSpendResult{}, err
		}
		allocations = append(allocations, CreditAllocation{LotID: l.ID, Amount: take, ExpiresAt: l.ExpiresAt})
		remainingNeed -= take
	}
	res := CreditSpendResult{Amount: req.Amount, Allocations: allocations, Available: total - req.Amount}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "spend", req.QuotaKey, requestHash, res); err != nil {
		return CreditSpendResult{}, err
	}
	return res, nil
}

// CreditReleaseTx returns previously spent credits to their original lots by
// reversing the original spend allocation identified by RefKey. Replays are
// idempotent via IdemKey; partial releases accumulate against the original
// allocation. An expired original lot is never revived: the release obligation
// is recorded as a release entry plus a paired expire write-off entry, leaving
// lot.remaining unchanged and reporting the amount as expired/lost.
func (s *Service) CreditReleaseTx(ctx context.Context, tx pgx.Tx, req CreditReleaseRequest) (CreditReleaseResult, error) {
	if err := requireCreditFields(req.WorkspaceID, req.QuotaKey, req.IdemKey); err != nil {
		return CreditReleaseResult{}, err
	}
	var out CreditReleaseResult
	err := s.withCreditTx(ctx, tx, func(tx pgx.Tx) error {
		res, err := s.creditReleaseTx(ctx, tx, req)
		out = res
		return err
	})
	return out, err
}

func (s *Service) CreditRelease(ctx context.Context, req CreditReleaseRequest) (CreditReleaseResult, error) {
	return s.CreditReleaseTx(ctx, nil, req)
}

type spendAllocation struct {
	LotID    string
	QuotaKey string
	Spent    int64
}

func (s *Service) creditReleaseTx(ctx context.Context, tx pgx.Tx, req CreditReleaseRequest) (CreditReleaseResult, error) {
	// Internal entry point: the combined release path passes a derived key
	// containing the reserved separator, so only the basic non-empty checks
	// run here; the public CreditReleaseTx wrapper validates external keys.
	if err := requireCreditFieldsBasic(req.WorkspaceID, req.QuotaKey, req.IdemKey); err != nil {
		return CreditReleaseResult{}, err
	}
	if strings.TrimSpace(req.RefKey) == "" {
		return CreditReleaseResult{}, webx.NewValidation("release ref_key (original spend key) is required")
	}
	now := normalizeCreditNow(req.Now)
	if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, req.QuotaKey); err != nil {
		return CreditReleaseResult{}, err
	}
	requestHash := creditReleaseFingerprint(req)
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey); err != nil {
		return CreditReleaseResult{}, err
	} else if ok {
		if err := requireCreditOpMatch(op, req.IdemKey, "release", requestHash); err != nil {
			return CreditReleaseResult{}, err
		}
		var stored CreditReleaseResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CreditReleaseResult{}, err
		}
		stored.Replay = true
		return stored, nil
	}

	spends, err := s.loadSpendAllocations(ctx, tx, req.WorkspaceID, req.RefKey, req.QuotaKey)
	if err != nil {
		return CreditReleaseResult{}, err
	}
	if len(spends) == 0 {
		res := CreditReleaseResult{Allocations: []CreditReleaseAllocation{}}
		if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "release", req.QuotaKey, requestHash, res); err != nil {
			return CreditReleaseResult{}, err
		}
		return res, nil
	}

	alreadyReleased, err := s.loadReleasedByLot(ctx, tx, req.WorkspaceID, req.RefKey, req.QuotaKey)
	if err != nil {
		return CreditReleaseResult{}, err
	}

	lotIDs := make([]string, 0, len(spends))
	for _, a := range spends {
		lotIDs = append(lotIDs, a.LotID)
	}
	lots, err := lockCreditLots(ctx, tx,
		`workspace_id = $1 AND quota_key = $2 AND id = ANY($3::uuid[])`,
		req.WorkspaceID, req.QuotaKey, lotIDs)
	if err != nil {
		return CreditReleaseResult{}, err
	}
	byID := make(map[string]CreditLot, len(lots))
	for _, l := range lots {
		byID[l.ID] = l
	}

	seq := &creditEntryKeySeq{base: req.IdemKey}
	res := CreditReleaseResult{Allocations: make([]CreditReleaseAllocation, 0, len(spends))}
	for _, a := range spends {
		lot, ok := byID[a.LotID]
		if !ok {
			continue
		}
		toRelease := a.Spent - alreadyReleased[a.LotID]
		if toRelease <= 0 {
			continue
		}
		if toRelease > a.Spent {
			toRelease = a.Spent
		}
		expired := lot.ExpiresAt != nil && !lot.ExpiresAt.After(now)
		if expired {
			if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.QuotaKey, lot.ID,
				CreditKindRelease, toRelease, seq.next(), nil, req.RefKey, now); err != nil {
				return CreditReleaseResult{}, err
			}
			if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.QuotaKey, lot.ID,
				CreditKindExpire, -toRelease, seq.next(), nil, req.RefKey, now); err != nil {
				return CreditReleaseResult{}, err
			}
			res.ExpiredAmount += toRelease
			res.Allocations = append(res.Allocations, CreditReleaseAllocation{
				LotID: lot.ID, Amount: toRelease, Expired: true, Remaining: lot.Remaining,
				ExpiresAt: lot.ExpiresAt,
				Note:      "original lot expired; release recorded as write-off, expired credit not revived",
			})
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE quota_credit_lot SET remaining = remaining + $2 WHERE id = $1`, lot.ID, toRelease); err != nil {
			return CreditReleaseResult{}, err
		}
		if err := insertCreditEntry(ctx, tx, req.WorkspaceID, req.QuotaKey, lot.ID,
			CreditKindRelease, toRelease, seq.next(), nil, req.RefKey, now); err != nil {
			return CreditReleaseResult{}, err
		}
		res.ReleasedAmount += toRelease
		res.Allocations = append(res.Allocations, CreditReleaseAllocation{
			LotID: lot.ID, Amount: toRelease, Expired: false, Remaining: lot.Remaining + toRelease,
			ExpiresAt: lot.ExpiresAt,
		})
	}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "release", req.QuotaKey, requestHash, res); err != nil {
		return CreditReleaseResult{}, err
	}
	return res, nil
}

func (s *Service) loadSpendAllocations(ctx context.Context, tx pgx.Tx, workspaceID, refKey, quotaKey string) ([]spendAllocation, error) {
	rows, err := tx.Query(ctx, `
		SELECT lot_id, quota_key, COALESCE(sum(-amount), 0) AS spent
		FROM quota_credit_entry
		WHERE workspace_id = $1 AND kind = 'spend' AND ref_key = $2
		  AND ($3 = '' OR quota_key = $3)
		GROUP BY lot_id, quota_key
		ORDER BY min(created_at) ASC, lot_id::text ASC`, workspaceID, refKey, quotaKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []spendAllocation
	for rows.Next() {
		var a spendAllocation
		if err := rows.Scan(&a.LotID, &a.QuotaKey, &a.Spent); err != nil {
			return nil, err
		}
		if a.Spent > 0 {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

func (s *Service) loadReleasedByLot(ctx context.Context, tx pgx.Tx, workspaceID, refKey, quotaKey string) (map[string]int64, error) {
	rows, err := tx.Query(ctx, `
		SELECT lot_id, COALESCE(sum(amount), 0)
		FROM quota_credit_entry
		WHERE workspace_id = $1 AND kind = 'release' AND ref_key = $2
		  AND ($3 = '' OR quota_key = $3)
		GROUP BY lot_id`, workspaceID, refKey, quotaKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var lotID string
		var amt int64
		if err := rows.Scan(&lotID, &amt); err != nil {
			return nil, err
		}
		out[lotID] = amt
	}
	return out, rows.Err()
}

// CreditRefundTx recovers the unconsumed portion of lots attributable to the
// original order / reference (lot.ref_id). By default consumed credits are not
// clawed back and are reported in ConsumedAmount. With
// CreditRefundPolicyClawbackConsumed a negative adjust entry records the
// consumed amount as debt (lot.remaining is never driven negative).
func (s *Service) CreditRefundTx(ctx context.Context, tx pgx.Tx, req CreditRefundRequest) (CreditRefundResult, error) {
	var out CreditRefundResult
	err := s.withCreditTx(ctx, tx, func(tx pgx.Tx) error {
		res, err := s.creditRefundTx(ctx, tx, req)
		out = res
		return err
	})
	return out, err
}

func (s *Service) CreditRefund(ctx context.Context, req CreditRefundRequest) (CreditRefundResult, error) {
	return s.CreditRefundTx(ctx, nil, req)
}

func (s *Service) creditRefundTx(ctx context.Context, tx pgx.Tx, req CreditRefundRequest) (CreditRefundResult, error) {
	if strings.TrimSpace(req.WorkspaceID) == "" {
		return CreditRefundResult{}, webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(req.IdemKey) == "" {
		return CreditRefundResult{}, webx.NewValidation("idempotency key is required")
	}
	if err := validateExternalIdemKey(req.IdemKey); err != nil {
		return CreditRefundResult{}, err
	}
	if strings.TrimSpace(req.RefID) == "" {
		return CreditRefundResult{}, webx.NewValidation("ref_id (original order/grant reference) is required")
	}
	policy := req.Policy
	if policy == "" {
		policy = CreditRefundPolicyRevokeUnspent
	}
	switch policy {
	case CreditRefundPolicyRevokeUnspent, CreditRefundPolicyClawbackConsumed:
	default:
		return CreditRefundResult{}, webx.NewValidation("unsupported credit refund policy: " + string(policy))
	}
	now := normalizeCreditNow(req.Now)
	refOrderStr := req.RefOrderID
	if strings.TrimSpace(refOrderStr) == "" {
		refOrderStr = req.RefID
	}
	refOrder, err := uuidOrNil(refOrderStr)
	if err != nil {
		refOrder = nil
	}
	requestHash := creditRefundFingerprint(req, policy, refOrderStr)

	keys := []string{req.QuotaKey}
	if strings.TrimSpace(req.QuotaKey) == "" {
		rows, err := tx.Query(ctx, `
			SELECT DISTINCT quota_key FROM quota_credit_lot
			WHERE workspace_id = $1 AND ref_id = $2
			ORDER BY quota_key`, req.WorkspaceID, req.RefID)
		if err != nil {
			return CreditRefundResult{}, err
		}
		keys = keys[:0]
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				rows.Close()
				return CreditRefundResult{}, err
			}
			keys = append(keys, k)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return CreditRefundResult{}, err
		}
	}
	for _, k := range keys {
		if err := creditAdvisoryLock(ctx, tx, req.WorkspaceID, k); err != nil {
			return CreditRefundResult{}, err
		}
	}
	if op, ok, err := getCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey); err != nil {
		return CreditRefundResult{}, err
	} else if ok {
		if err := requireCreditOpMatch(op, req.IdemKey, "refund", requestHash); err != nil {
			return CreditRefundResult{}, err
		}
		var stored CreditRefundResult
		if err := json.Unmarshal(op.Result, &stored); err != nil {
			return CreditRefundResult{}, err
		}
		stored.Replay = true
		return stored, nil
	}

	where := `workspace_id = $1 AND ref_id = $2`
	args := []any{req.WorkspaceID, req.RefID}
	if strings.TrimSpace(req.QuotaKey) != "" {
		where += ` AND quota_key = $3`
		args = append(args, req.QuotaKey)
	}
	lots, err := lockCreditLots(ctx, tx, where, args...)
	if err != nil {
		return CreditRefundResult{}, err
	}

	lotIDs := make([]string, 0, len(lots))
	for _, lot := range lots {
		lotIDs = append(lotIDs, lot.ID)
	}
	consumedByLot, err := s.loadConsumedByLot(ctx, tx, req.WorkspaceID, lotIDs)
	if err != nil {
		return CreditRefundResult{}, err
	}

	seq := &creditEntryKeySeq{base: req.IdemKey}
	res := CreditRefundResult{Policy: policy, Lots: make([]CreditRefundLot, 0, len(lots))}
	for _, lot := range lots {
		// Consumed is the ledger spend/release net for this lot. Do not derive
		// it from amount-remaining: ExpireDueCredits zeros an expired lot's
		// unconsumed remainder, which would otherwise look like consumption
		// and turn expired, unused credits into clawback debt.
		consumed := consumedByLot[lot.ID]
		if consumed < 0 {
			consumed = 0
		}
		if consumed > lot.Amount {
			consumed = lot.Amount
		}
		// Only unexpired lots are refundable: a remaining balance on an
		// expired lot is already unavailable to the user, so reporting it as
		// refunded would inflate RefundedAmount and mislabel expiry as a
		// refund recovery. The consumed part of an expired lot is still
		// clawback-eligible below.
		refundable := lot.ExpiresAt == nil || lot.ExpiresAt.After(now)
		var refunded int64
		if refundable && lot.Remaining > 0 {
			refunded = lot.Remaining
			if _, err := tx.Exec(ctx, `
				UPDATE quota_credit_lot SET remaining = 0 WHERE id = $1`, lot.ID); err != nil {
				return CreditRefundResult{}, err
			}
			if err := insertCreditEntry(ctx, tx, req.WorkspaceID, lot.QuotaKey, lot.ID,
				CreditKindRefund, -refunded, seq.next(), refOrder, req.IdemKey, now); err != nil {
				return CreditRefundResult{}, err
			}
		}
		clawed := int64(0)
		if policy == CreditRefundPolicyClawbackConsumed && consumed > 0 {
			if err := insertCreditEntry(ctx, tx, req.WorkspaceID, lot.QuotaKey, lot.ID,
				CreditKindAdjust, -consumed, seq.next(), refOrder, req.IdemKey, now); err != nil {
				return CreditRefundResult{}, err
			}
			clawed = consumed
			res.ClawedBackAmount += consumed
		}
		res.RefundedAmount += refunded
		res.ConsumedAmount += consumed
		res.Lots = append(res.Lots, CreditRefundLot{
			LotID: lot.ID, Amount: lot.Amount, RemainingBefore: lot.Remaining,
			RefundedAmount: refunded, ConsumedAmount: consumed, ClawedBackAmount: clawed,
		})
	}
	if err := putCreditOp(ctx, tx, req.WorkspaceID, req.IdemKey, "refund", req.QuotaKey, requestHash, res); err != nil {
		return CreditRefundResult{}, err
	}
	return res, nil
}

// loadConsumedByLot returns the ledger-derived net consumed amount per lot.
// Spend entries are negative and normal release entries positive, so
// consumption is -sum(amount) over both kinds. An expired-lot release writes
// a release entry paired with an expire write-off entry (same ref_key, non
// 'expire' ref_key marker): both are included so the write-off cancels the
// release — the credits did not return to the wallet and remain consumed.
// Batch expiry write-offs (ref_key='expire') are excluded. Prior negative
// adjust (clawback) entries reduce the remaining clawbackable amount so a
// repeated refund with a fresh IdemKey cannot record the same debt twice.
func (s *Service) loadConsumedByLot(ctx context.Context, tx pgx.Tx, workspaceID string, lotIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(lotIDs))
	if len(lotIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT lot_id,
		       -COALESCE(SUM(CASE
		           WHEN kind IN ('spend', 'release') THEN amount
		           WHEN kind = 'expire' AND ref_key <> 'expire' THEN amount
		       END), 0)
		       + COALESCE(SUM(CASE WHEN kind = 'adjust' THEN amount END), 0)
		FROM quota_credit_entry
		WHERE workspace_id = $1 AND lot_id = ANY($2::uuid[])
		  AND (kind IN ('spend', 'release') OR kind = 'adjust'
		       OR (kind = 'expire' AND ref_key <> 'expire'))
		GROUP BY lot_id`, workspaceID, lotIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lotID string
		var consumed int64
		if err := rows.Scan(&lotID, &consumed); err != nil {
			return nil, err
		}
		out[lotID] = consumed
	}
	return out, rows.Err()
}

type creditSourceKey struct {
	reason  string
	expires string
}

type creditBalanceAccumulator struct {
	out     CreditBalance
	sources map[creditSourceKey]*CreditSourceBalance
	order   []creditSourceKey
}

func newCreditBalanceAccumulator(workspaceID, quotaKey string) *creditBalanceAccumulator {
	return &creditBalanceAccumulator{
		out: CreditBalance{
			WorkspaceID: workspaceID, QuotaKey: quotaKey,
			Lots: []CreditBalanceLot{}, Sources: []CreditSourceBalance{},
		},
		sources: map[creditSourceKey]*CreditSourceBalance{},
	}
}

func (a *creditBalanceAccumulator) addLot(lot CreditLot) {
	a.out.Available += lot.Remaining
	if lot.ExpiresAt != nil && (a.out.EarliestExpiry == nil || lot.ExpiresAt.Before(*a.out.EarliestExpiry)) {
		t := *lot.ExpiresAt
		a.out.EarliestExpiry = &t
	}
	a.out.Lots = append(a.out.Lots, CreditBalanceLot{
		LotID: lot.ID, Amount: lot.Amount, Remaining: lot.Remaining,
		Reason: lot.Reason, RefID: lot.RefID, ExpiresAt: lot.ExpiresAt, CreatedAt: lot.CreatedAt,
	})
	expKey := ""
	if lot.ExpiresAt != nil {
		expKey = lot.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	sk := creditSourceKey{reason: lot.Reason, expires: expKey}
	src, ok := a.sources[sk]
	if !ok {
		src = &CreditSourceBalance{Reason: lot.Reason, ExpiresAt: lot.ExpiresAt}
		a.sources[sk] = src
		a.order = append(a.order, sk)
	}
	src.Remaining += lot.Remaining
	src.LotCount++
}

func (a *creditBalanceAccumulator) result() CreditBalance {
	for _, sk := range a.order {
		a.out.Sources = append(a.out.Sources, *a.sources[sk])
	}
	return a.out
}

// CreditBalance returns the available balance over unexpired lots, the
// earliest expiry, a per-lot and per-source breakdown, and any outstanding
// clawback debt recorded by negative adjust entries. An empty quotaKey
// aggregates every key for the workspace. Only active lots (remaining > 0 and
// not expired at now) are fetched; historical lots stay in the database.
func (s *Service) CreditBalance(ctx context.Context, workspaceID, quotaKey string, now time.Time) (CreditBalance, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return CreditBalance{}, webx.NewValidation("workspace_id is required")
	}
	now = normalizeCreditNow(now)
	acc := newCreditBalanceAccumulator(workspaceID, quotaKey)

	var (
		rows pgx.Rows
		err  error
	)
	if quotaKey == "" {
		rows, err = s.pool.Query(ctx, `
			SELECT `+creditLotCols+` FROM quota_credit_lot
			WHERE workspace_id = $1
			  AND remaining > 0
			  AND (expires_at IS NULL OR expires_at > $2)
			ORDER BY expires_at ASC NULLS LAST, created_at ASC, id ASC`, workspaceID, now)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT `+creditLotCols+` FROM quota_credit_lot
			WHERE workspace_id = $1 AND quota_key = $2
			  AND remaining > 0
			  AND (expires_at IS NULL OR expires_at > $3)
			ORDER BY expires_at ASC NULLS LAST, created_at ASC, id ASC`, workspaceID, quotaKey, now)
	}
	if err != nil {
		return CreditBalance{}, err
	}
	defer rows.Close()
	for rows.Next() {
		lot, err := scanCreditLot(rows)
		if err != nil {
			return CreditBalance{}, err
		}
		acc.addLot(lot)
	}
	if err := rows.Err(); err != nil {
		return CreditBalance{}, err
	}

	debt, err := s.creditDebt(ctx, workspaceID, quotaKey)
	if err != nil {
		return CreditBalance{}, err
	}
	acc.out.Debt = debt
	return acc.result(), nil
}

// CreditBalances returns active wallet projections for every requested quota
// key with a fixed number of queries (one active-lot query and one aggregate
// debt query), independent of the number of keys or historical lots. Every
// requested key is present in the returned map, zero-valued when it has no
// active lots or debt.
func (s *Service) CreditBalances(ctx context.Context, workspaceID string, quotaKeys []string, now time.Time) (map[string]CreditBalance, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return nil, webx.NewValidation("workspace_id is required")
	}
	now = normalizeCreditNow(now)
	keys := make([]string, 0, len(quotaKeys))
	seen := make(map[string]struct{}, len(quotaKeys))
	for _, k := range quotaKeys {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	out := make(map[string]CreditBalance, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	accs := make(map[string]*creditBalanceAccumulator, len(keys))
	for _, k := range keys {
		accs[k] = newCreditBalanceAccumulator(workspaceID, k)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT `+creditLotCols+` FROM quota_credit_lot
		WHERE workspace_id = $1 AND quota_key = ANY($2::text[])
		  AND remaining > 0
		  AND (expires_at IS NULL OR expires_at > $3)
		ORDER BY expires_at ASC NULLS LAST, created_at ASC, id ASC`, workspaceID, keys, now)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		lot, err := scanCreditLot(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if acc, ok := accs[lot.QuotaKey]; ok {
			acc.addLot(lot)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	debts, err := s.creditDebtByKey(ctx, workspaceID, keys)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		acc := accs[k]
		acc.out.Debt = debts[k]
		out[k] = acc.result()
	}
	return out, nil
}

// creditDebt returns the outstanding clawback debt for one key (or the whole
// workspace when quotaKey is empty). Debt is the sum over lots of negative
// ledger net, computed with one aggregate query.
func (s *Service) creditDebt(ctx context.Context, workspaceID, quotaKey string) (int64, error) {
	var row pgx.Row
	if quotaKey == "" {
		row = s.pool.QueryRow(ctx, `
			SELECT COALESCE(-sum(net), 0)
			FROM (
				SELECT lot_id, sum(amount) AS net
				FROM quota_credit_entry
				WHERE workspace_id = $1
				GROUP BY lot_id
				HAVING sum(amount) < 0
			) x`, workspaceID)
	} else {
		row = s.pool.QueryRow(ctx, `
			SELECT COALESCE(-sum(net), 0)
			FROM (
				SELECT lot_id, sum(amount) AS net
				FROM quota_credit_entry
				WHERE workspace_id = $1 AND quota_key = $2
				GROUP BY lot_id
				HAVING sum(amount) < 0
			) x`, workspaceID, quotaKey)
	}
	var debt int64
	if err := row.Scan(&debt); err != nil {
		return 0, err
	}
	return debt, nil
}

// creditDebtByKey returns outstanding clawback debt grouped by quota key in
// one aggregate query for a batch of keys.
func (s *Service) creditDebtByKey(ctx context.Context, workspaceID string, keys []string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT x.quota_key, -sum(x.net)
		FROM (
			SELECT quota_key, lot_id, sum(amount) AS net
			FROM quota_credit_entry
			WHERE workspace_id = $1 AND quota_key = ANY($2::text[])
			GROUP BY quota_key, lot_id
			HAVING sum(amount) < 0
		) x
		GROUP BY x.quota_key`, workspaceID, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var key string
		var debt int64
		if err := rows.Scan(&key, &debt); err != nil {
			return nil, err
		}
		out[key] = debt
	}
	return out, rows.Err()
}

// ExpireDueCredits writes expire entries for lots whose expires_at has passed
// and zeros their materialized remaining.
//
// Boundary: this is an OPTIONAL scheduled cleanup. The framework app and
// example do not schedule it; lazy spend/balance checks already skip expired
// lots, so balances stay correct without it. Products that want physical
// cleanup / reconciliation tidiness must call it on their own schedule
// (bounded batches). It is safe to run concurrently with wallet operations:
// rows are locked in the same FEFO order as lockCreditLots
// (expires_at, created_at, id) to avoid AB-BA deadlocks.
func (s *Service) ExpireDueCredits(ctx context.Context, now time.Time, limit int) (CreditExpireResult, error) {
	if limit <= 0 {
		limit = 100
	}
	now = normalizeCreditNow(now)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreditExpireResult{}, err
	}
	defer tx.Rollback(ctx)

	// Lock order must match lockCreditLots (expires_at NULLS LAST, created_at,
	// id) so a concurrent wallet transaction cannot deadlock with this sweep.
	rows, err := tx.Query(ctx, `
		SELECT `+creditLotCols+` FROM quota_credit_lot
		WHERE remaining > 0 AND expires_at IS NOT NULL AND expires_at <= $1
		ORDER BY expires_at ASC NULLS LAST, created_at ASC, id ASC
		LIMIT $2
		FOR UPDATE SKIP LOCKED`, now, limit)
	if err != nil {
		return CreditExpireResult{}, err
	}
	var lots []CreditLot
	for rows.Next() {
		l, err := scanCreditLot(rows)
		if err != nil {
			rows.Close()
			return CreditExpireResult{}, err
		}
		lots = append(lots, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return CreditExpireResult{}, err
	}
	res := CreditExpireResult{}
	for _, l := range lots {
		amt := l.Remaining
		if amt <= 0 {
			continue
		}
		// Write the ledger entry first: lot.remaining must never be zeroed
		// without the matching expire entry. An idempotency-key collision with
		// a caller-supplied entry is not a safe reason to skip the ledger row.
		entryKey := "expire:" + l.ID
		tag, err := tx.Exec(ctx, `
			INSERT INTO quota_credit_entry
				(workspace_id, quota_key, lot_id, kind, amount, idempotency_key, ref_key, created_at)
			VALUES ($1, $2, $3, 'expire', $4, $5, 'expire', $6)
			ON CONFLICT (workspace_id, idempotency_key) DO NOTHING`,
			l.WorkspaceID, l.QuotaKey, l.ID, -amt, entryKey, now)
		if err != nil {
			return CreditExpireResult{}, err
		}
		if tag.RowsAffected() == 0 {
			var existingLot, existingKind string
			var existingAmt int64
			if err := tx.QueryRow(ctx, `
				SELECT lot_id::text, kind, amount FROM quota_credit_entry
				WHERE workspace_id = $1 AND idempotency_key = $2`,
				l.WorkspaceID, entryKey).Scan(&existingLot, &existingKind, &existingAmt); err != nil {
				return CreditExpireResult{}, err
			}
			if existingKind != CreditKindExpire || existingLot != l.ID || existingAmt != -amt {
				slog.Warn("quota credit expire skipped: idempotency key collision",
					"workspace", l.WorkspaceID, "lot", l.ID, "key", entryKey)
				continue
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE quota_credit_lot SET remaining = 0 WHERE id = $1`, l.ID); err != nil {
			return CreditExpireResult{}, err
		}
		res.LotsExpired++
		res.AmountExpired += amt
	}
	if err := tx.Commit(ctx); err != nil {
		return CreditExpireResult{}, err
	}
	return res, nil
}

// ReconcileCreditWallet verifies the materialized cache against the ledger:
// for every lot, lot.remaining must equal GREATEST(0, sum(entry.amount)); the
// unexpired remaining sum must equal the ledger-derived available balance.
// Negative ledger net is reported as debt (explicit clawback adjustments).
func (s *Service) ReconcileCreditWallet(ctx context.Context, workspaceID, quotaKey string, now time.Time) (CreditReconciliation, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return CreditReconciliation{}, webx.NewValidation("workspace_id is required")
	}
	now = normalizeCreditNow(now)
	out := CreditReconciliation{WorkspaceID: workspaceID, QuotaKey: quotaKey, OK: true}

	rows, err := s.pool.Query(ctx, `
		SELECT l.id, l.remaining, l.expires_at,
		       COALESCE((SELECT sum(e.amount) FROM quota_credit_entry e WHERE e.lot_id = l.id), 0) AS ledger_net
		FROM quota_credit_lot l
		WHERE l.workspace_id = $1 AND ($2 = '' OR l.quota_key = $2)
		ORDER BY l.created_at, l.id`, workspaceID, quotaKey)
	if err != nil {
		return CreditReconciliation{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var lotID string
		var remaining int64
		var expiresAt *time.Time
		var net int64
		if err := rows.Scan(&lotID, &remaining, &expiresAt, &net); err != nil {
			return CreditReconciliation{}, err
		}
		out.LotsChecked++
		expected := net
		if expected < 0 {
			out.Debt += -expected
			expected = 0
		}
		if remaining != expected {
			out.Mismatches = append(out.Mismatches, CreditReconciliationMismatch{
				LotID: lotID, Materialized: remaining, LedgerNet: net, ExpectedValue: expected,
			})
			out.OK = false
		}
		unexpired := expiresAt == nil || expiresAt.After(now)
		if unexpired {
			out.UnexpiredRemaining += remaining
			out.LedgerAvailable += expected
		}
	}
	if err := rows.Err(); err != nil {
		return CreditReconciliation{}, err
	}
	if out.UnexpiredRemaining != out.LedgerAvailable {
		out.OK = false
	}
	return out, nil
}

package app

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/haozing/ploykit/billing/domain"
)

type fakeOrderSnapshot struct {
	orders       map[string]domain.Order
	byPI         map[string]string
	piAnchor     []string
	events       map[string]string
	processed    map[string]bool
	eventErrors  map[string]string
	wsPlan       map[string]string
	wsSub        map[string]subState
	wsCancelReq  map[string]time.Time
	setCancelReq []string
	clearCancel  []string
	setSubs      []setSubCall
	changePlans  []changePlanCall
	canceledBy   map[string]string
	bySub        map[string]string
}

func copyMap[K comparable, V any](in map[K]V) map[K]V {
	out := make(map[K]V, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (f *fakeRepo) snapshotLocked() fakeOrderSnapshot {
	orders := make(map[string]domain.Order, len(f.orders))
	for id, o := range f.orders {
		cp := *o
		if o.Metadata != nil {
			cp.Metadata = map[string]any{}
			for k, v := range o.Metadata {
				cp.Metadata[k] = v
			}
		}
		orders[id] = cp
	}
	return fakeOrderSnapshot{
		orders:       orders,
		byPI:         copyMap(f.byPI),
		piAnchor:     append([]string(nil), f.piAnchor...),
		events:       copyMap(f.events),
		processed:    copyMap(f.processed),
		eventErrors:  copyMap(f.eventErrors),
		wsPlan:       copyMap(f.wsPlan),
		wsSub:        copyMap(f.wsSub),
		wsCancelReq:  copyMap(f.wsCancelReq),
		setCancelReq: append([]string(nil), f.setCancelReqs...),
		clearCancel:  append([]string(nil), f.clearCancelReqs...),
		setSubs:      append([]setSubCall(nil), f.setSubs...),
		changePlans:  append([]changePlanCall(nil), f.changePlans...),
		canceledBy:   copyMap(f.canceledBy),
		bySub:        copyMap(f.bySub),
	}
}

func (f *fakeRepo) restoreLocked(s fakeOrderSnapshot) {
	f.orders = map[string]*domain.Order{}
	for id, o := range s.orders {
		cp := o
		f.orders[id] = &cp
	}
	f.byPI = copyMap(s.byPI)
	f.piAnchor = append([]string(nil), s.piAnchor...)
	f.events = copyMap(s.events)
	f.processed = copyMap(s.processed)
	f.eventErrors = copyMap(s.eventErrors)
	f.wsPlan = copyMap(s.wsPlan)
	f.wsSub = copyMap(s.wsSub)
	f.wsCancelReq = copyMap(s.wsCancelReq)
	f.setCancelReqs = append([]string(nil), s.setCancelReq...)
	f.clearCancelReqs = append([]string(nil), s.clearCancel...)
	f.setSubs = append([]setSubCall(nil), s.setSubs...)
	f.changePlans = append([]changePlanCall(nil), s.changePlans...)
	f.canceledBy = copyMap(s.canceledBy)
	f.bySub = copyMap(s.bySub)
}

// PayOrderTx mirrors the pgrepo transaction contract in memory: snapshot on
// entry, mutate + run the fulfillment callback, roll back to the snapshot when
// the callback fails, and mark the supplied payment event processed in the
// same transaction.
func (f *fakeRepo) PayOrderTx(_ context.Context, id string, now time.Time, opts OrderTxOpts, fulfill OrderFulfillFunc) (OrderTxResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ord, ok := f.orders[id]
	if !ok {
		return OrderTxResult{}, fmt.Errorf("order not found: %s", id)
	}
	f.ensureLocked()
	snap := f.snapshotLocked()
	res := OrderTxResult{Order: *ord}
	if f.updateStatusErr != nil {
		return OrderTxResult{}, f.updateStatusErr
	}
	apply := false
	switch ord.Status {
	case domain.OrderPending:
		apply = true
	case domain.OrderCanceled:
		if f.canceledBy[id] == "expiry" {
			apply = true
			res.Revived = true
		} else {
			res.Ignored = true
		}
	case domain.OrderFailed:
		apply = true
		res.RevivedFromFailed = true
	case domain.OrderPaid:
		res.AlreadyPaid = true
	default:
		res.Ignored = true
	}
	if apply {
		ord.Status = domain.OrderPaid
		t := now
		ord.PaidAt = &t
		delete(f.canceledBy, id)
		if opts.PaymentIntentRef != "" {
			if ord.Metadata == nil {
				ord.Metadata = map[string]any{}
			}
			ord.Metadata["payment_intent"] = opts.PaymentIntentRef
			ord.Metadata["payment_intents"] = appendPIHistory(ord.Metadata["payment_intents"], opts.PaymentIntentRef)
			f.piAnchor = append(f.piAnchor, id)
			f.byPI[opts.PaymentIntentRef] = id
		}
		if opts.SubscriptionRef != "" {
			if ord.Metadata == nil {
				ord.Metadata = map[string]any{}
			}
			ord.Metadata["subscription_ref"] = opts.SubscriptionRef
		}
		paid := *ord
		if fulfill != nil {
			if err := fulfill(nil, &fakeOrderTxRepo{f: f}, paid); err != nil {
				f.restoreLocked(snap)
				return OrderTxResult{}, err
			}
		}
		res.Applied = true
		res.Order = *ord
	}
	if opts.Event != nil {
		key := opts.Event.Channel + ":" + opts.Event.ChannelEventID
		f.events[key] = "processed"
		f.processed[key] = true
	}
	return res, nil
}

func (f *fakeRepo) RefundOrderTx(_ context.Context, id string, now time.Time, opts OrderTxOpts, fulfill OrderFulfillFunc) (OrderTxResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ord, ok := f.orders[id]
	if !ok {
		return OrderTxResult{}, fmt.Errorf("order not found: %s", id)
	}
	f.ensureLocked()
	snap := f.snapshotLocked()
	res := OrderTxResult{Order: *ord}
	if f.updateStatusErr != nil {
		return OrderTxResult{}, f.updateStatusErr
	}
	apply := false
	switch ord.Status {
	case domain.OrderPending:
		return OrderTxResult{}, ErrRefundBeforePayment
	case domain.OrderPaid:
		apply = true
	case domain.OrderRefunded:
		res.AlreadyRefunded = true
	default:
		res.Ignored = true
	}
	if apply {
		ord.Status = domain.OrderRefunded
		t := now
		ord.RefundedAt = &t
		refunded := *ord
		if fulfill != nil {
			if err := fulfill(nil, &fakeOrderTxRepo{f: f}, refunded); err != nil {
				f.restoreLocked(snap)
				return OrderTxResult{}, err
			}
		}
		res.Applied = true
		res.Order = *ord
	}
	if opts.Event != nil {
		key := opts.Event.Channel + ":" + opts.Event.ChannelEventID
		f.events[key] = "processed"
		f.processed[key] = true
	}
	return res, nil
}

func (f *fakeRepo) ensureLocked() {
	if f.canceledBy == nil {
		f.canceledBy = map[string]string{}
	}
	if f.bySub == nil {
		f.bySub = map[string]string{}
	}
	if f.wsSub == nil {
		f.wsSub = map[string]subState{}
	}
	if f.wsPlan == nil {
		f.wsPlan = map[string]string{}
	}
	if f.byPI == nil {
		f.byPI = map[string]string{}
	}
	if f.wsCancelReq == nil {
		f.wsCancelReq = map[string]time.Time{}
	}
}

type fakeOrderTxRepo struct{ f *fakeRepo }

var _ OrderTxRepo = (*fakeOrderTxRepo)(nil)

func (t *fakeOrderTxRepo) GetWorkspacePlan(_ context.Context, workspaceID string) (string, error) {
	if p, ok := t.f.wsPlan[workspaceID]; ok {
		return p, nil
	}
	return "free", nil
}

func (t *fakeOrderTxRepo) ChangeWorkspacePlan(_ context.Context, workspaceID, toPlan, actor, reason string, _ time.Time) (string, error) {
	if t.f.changePlanErr != nil {
		return "", t.f.changePlanErr
	}
	from := "free"
	if p, ok := t.f.wsPlan[workspaceID]; ok {
		from = p
	}
	t.f.changePlans = append(t.f.changePlans, changePlanCall{ws: workspaceID, to: toPlan, actor: actor, reason: reason})
	t.f.wsPlan[workspaceID] = toPlan
	return from, nil
}

func (t *fakeOrderTxRepo) GetWorkspaceSubscription(_ context.Context, workspaceID string) (string, bool, error) {
	if st, ok := t.f.wsSub[workspaceID]; ok {
		return st.ref, true, nil
	}
	if !t.f.wsExists[workspaceID] {
		return "", false, nil
	}
	return "", true, nil
}

func (t *fakeOrderTxRepo) SetWorkspaceSubscription(_ context.Context, workspaceID, subscriptionRef string, expiresAt, _ time.Time) error {
	t.f.setSubs = append(t.f.setSubs, setSubCall{ws: workspaceID, ref: subscriptionRef, expiresAt: expiresAt})
	if old, ok := t.f.wsSub[workspaceID]; ok && old.ref != "" {
		delete(t.f.bySub, old.ref)
	}
	if subscriptionRef == "" {
		delete(t.f.wsSub, workspaceID)
		return nil
	}
	t.f.wsSub[workspaceID] = subState{ref: subscriptionRef, expiresAt: expiresAt}
	t.f.bySub[subscriptionRef] = workspaceID
	return nil
}

func (t *fakeOrderTxRepo) ClearWorkspaceCancelRequested(_ context.Context, workspaceID string) error {
	t.f.clearCancelReqs = append(t.f.clearCancelReqs, workspaceID)
	delete(t.f.wsCancelReq, workspaceID)
	return nil
}

func (t *fakeOrderTxRepo) ListOrdersByWorkspace(_ context.Context, workspaceID string, limit int) ([]domain.Order, error) {
	out := []domain.Order{}
	for _, o := range t.f.orders {
		if o.WorkspaceID == workspaceID {
			out = append(out, *o)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

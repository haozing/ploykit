package quotahttp

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

type Deps struct {
	Svc *quota.Service

	WsMW func(http.Handler) http.Handler

	Authz *authz.Authorizer

	AccountScopedDims map[string]AccountUsageFunc
}

type AccountUsageFunc func(ctx context.Context, userID string) (int64, error)

// usageItem keeps the legacy flat UsageItem fields at the top level while
// carrying the availability projection in an additive nested "remaining"
// object. The flat top-level shape is pinned by compatibility tests and
// existing clients; the projection lives under remaining so adding it does
// not change the decoded legacy quota.Status fields.
type usageItem struct {
	Key          string                   `json:"key"`
	Limit        int64                    `json:"limit"`
	Used         int64                    `json:"used"`
	Granted      int64                    `json:"granted"`
	Reserved     int64                    `json:"reserved"`
	Remaining    usageRemaining           `json:"remaining"`
	Reservations []quota.ReservationBrief `json:"reservations,omitempty"`
	Period       string                   `json:"period"`
}

// usageRemaining is the read-only availability projection (ADR 0021 §1).
type usageRemaining struct {
	Available int64      `json:"available"`
	Unlimited bool       `json:"unlimited"`
	Mode      string     `json:"mode"`
	OverLimit bool       `json:"over_limit"`
	Exhausted bool       `json:"exhausted"`
	ResetsAt  *time.Time `json:"resets_at,omitempty"`
}

func toUsageItem(st quota.Status) usageItem {
	return usageItem{
		Key: st.Key, Limit: st.Limit, Used: st.Used, Granted: st.Granted, Reserved: st.Reserved,
		Remaining: usageRemaining{
			Available: st.Available, Unlimited: st.Unlimited, Mode: st.Mode,
			OverLimit: st.OverLimit, Exhausted: st.Exhausted, ResetsAt: st.ResetsAt,
		},
		Period: st.Period,
	}
}

func Mount(mux webx.Router, d Deps) {
	h := http.Handler(webx.P(d.usage))
	if d.WsMW != nil {
		h = d.WsMW(h)
	}
	mux.Handle("GET /api/usage", h)
}

func (d Deps) usage(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if p.WorkspaceID == "" {
		webx.ErrUnauthenticated(w, "workspace context required")
		return
	}

	if d.Authz != nil {
		if !d.Authz.CanIn(r.Context(), p, "usage:read") {
			webx.ErrForbidden(w, "usage:read permission required")
			return
		}
	} else if p.Role != "owner" && p.Role != "admin" && p.Role != "member" {
		webx.ErrForbidden(w, "usage:read permission required")
		return
	}
	limits, planCode, mode, err := d.Svc.LimitsAndModeFor(r.Context(), p.WorkspaceID)
	if err != nil {
		webx.WriteErr(w, err)
		return
	}
	now := time.Now().UTC()
	keys := make([]string, 0, len(limits))
	for k := range limits {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	statuses, _, err := d.Svc.Statuses(r.Context(), p.WorkspaceID, keys, now)
	if err != nil {
		webx.WriteErr(w, err)
		return
	}
	items := make([]usageItem, 0, len(keys))
	for _, k := range keys {
		st := statuses[k]
		if resolve, ok := d.AccountScopedDims[k]; ok {
			used, err := resolve(r.Context(), p.UserID)
			if err != nil {
				webx.WriteErr(w, err)
				return
			}
			// Account-scoped dimension: used comes from the account-wide
			// count; granted/reserved still come from the workspace counter
			// snapshot and the projection is recomputed from them.
			st.Key = k
			st.Limit = limits[k]
			st.Used = used
			st.Period = quota.Period(now)
			st.Project(mode, now)
		}
		items = append(items, toUsageItem(st))
	}

	if briefs, err := d.Svc.ActiveReservations(r.Context(), p.WorkspaceID, quota.Period(now)); err != nil {
		slog.Warn("quota usage reservations detail unavailable", "workspace", p.WorkspaceID, "err", err)
	} else {
		for i := range items {
			if _, accountScoped := d.AccountScopedDims[items[i].Key]; accountScoped {
				// Account-scoped dimensions do not own workspace reservations.
				continue
			}
			if bs := briefs[items[i].Key]; len(bs) > 0 {
				items[i].Reservations = bs
			}
		}
	}
	// Persistent credit wallet projection (ADR 0020 §4.2): additive top-level
	// map keyed by quota key so /api/usage displays both monthly remaining and
	// wallet credits. One batch call fetches every key with a fixed query
	// count (no per-key N+1). A wallet read failure fails the whole response
	// instead of masquerading as an empty balance.
	wallet, err := d.Svc.CreditBalances(r.Context(), p.WorkspaceID, keys, now)
	if err != nil {
		webx.WriteErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"workspace_id": p.WorkspaceID,
		"plan_code":    planCode,
		"period":       quota.Period(now),
		"items":        items,
		"wallet":       wallet,
	})
}

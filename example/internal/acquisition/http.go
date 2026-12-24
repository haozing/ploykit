package acquisition

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/haozing/ploykit/platform/webx"
)

// Handler serves GET /api/admin/acquisition. Mount it behind the framework
// platform-admin guard (adminhttp.PlatformAdminGuard) — the handler itself
// performs no authorization check; the wiring helper owns that.
type Handler struct {
	Querier Querier
	// Now is injectable for deterministic tests; nil means time.Now.
	Now func() time.Time
	// Log receives internal query errors; the response body stays a stable
	// E_INTERNAL error code (never err.Error()).
	Log *slog.Logger
}

// ServeHTTP parses and validates ?days (default 30, range 1..365), runs the
// read-only query for the rolling UTC window, and writes the Report JSON.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	days, err := ParseDays(r.URL.Query().Get("days"))
	if err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if h.Querier == nil {
		if h.Log != nil {
			h.Log.Error("acquisition: querier not wired")
		}
		webx.ErrUnavailable(w, "acquisition query not wired")
		return
	}

	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	window := NewWindow(now, days)

	rows, err := h.Querier.AcquisitionRows(r.Context(), window)
	if err != nil {
		if h.Log != nil {
			h.Log.Error("acquisition query failed", "err", err)
		}
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, buildReport(window, rows))
}

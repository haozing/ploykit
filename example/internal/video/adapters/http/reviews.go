package videohttp

import (
	"net/http"

	"github.com/haozing/ploykit/platform/webx"
)

// Advisory scene / render review surface (delivery audit r3, T3-13).
//
// Component publication is the only review-gated state machine; these four
// routes generate and read back ADVISORY evidence reports — a scene review
// photographs the project's lowered IR, a render review pulls early/middle/
// late frames out of the encoded MP4. Generation persists the report (tenant,
// subject, project version, evidence digest); the GET returns the newest one.
// Both faces (HTTP here, MCP video_review_scene / video_review_render) call
// the same ProjectService methods.

// handleReviewScene is POST /api/video/projects/{id}/scene/review.
func (d Deps) handleReviewScene(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	rec, err := d.Svc.ReviewSceneNow(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, rec)
}

// handleGetSceneReview is GET /api/video/projects/{id}/scene/review.
func (d Deps) handleGetSceneReview(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	rec, err := d.Svc.LatestSceneReview(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, rec)
}

// handleReviewRender is POST /api/video/renders/{id}/review.
func (d Deps) handleReviewRender(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	rec, err := d.Svc.ReviewRenderNow(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, rec)
}

// handleGetRenderReview is GET /api/video/renders/{id}/review.
func (d Deps) handleGetRenderReview(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	rec, err := d.Svc.LatestRenderReview(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, rec)
}

package videohttp

import (
	"net/http"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// Tempo analysis (delivery audit R-11): the optional beat-analysis lane's
// controlled entry. The route lives under its own prefix — the project id
// rides in the body — so the composition root can give it its own
// request-timeout tier: analyzing up to ten minutes of audio outlives the
// 5s REST default. With no analyzer configured the answer is the structured
// E_BEAT_ANALYSIS_UNAVAILABLE; the manual beat map never needed this route.
func (d Deps) handleAnalyzeTempo(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var in struct {
		ProjectID       string `json:"project_id"`
		Track           string `json:"track"`
		Adopt           bool   `json:"adopt"`
		ExpectedVersion *int   `json:"expected_version"`
	}
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if in.ProjectID == "" {
		webx.ErrValidation(w, "project_id is required")
		return
	}
	// Beat analysis of the music bed is the usual request; the track can
	// still be named ("voice" to align against the narration).
	if in.Track == "" {
		in.Track = videoapp.AudioTrackBGM
	}
	out, err := d.Svc.AnalyzeTempo(r.Context(), p, in.ProjectID, in.Track, in.Adopt, in.ExpectedVersion)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, out)
}

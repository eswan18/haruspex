package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerScores adds E46 and E47.
func registerScores(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/competitions/{competition_id}/scores", h.getCompetitionScores)
	route(mux, "GET", "/competitions/{competition_id}/scores/users/{user_id}", h.getUserScoreBreakdown)
}

// E46 GET /competitions/{competition_id}/scores?exclude_incomplete=.
func (h *Handlers) getCompetitionScores(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	exclude, err := queryBool(r, "exclude_incomplete")
	if err != nil {
		return nil, err
	}
	return h.svc.GetCompetitionScores(r.Context(), caller, id, exclude != nil && *exclude)
}

// E47 GET /competitions/{competition_id}/scores/users/{user_id}.
func (h *Handlers) getUserScoreBreakdown(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	competitionID, userID, err := memberPath(r)
	if err != nil {
		return nil, err
	}
	return h.svc.GetUserScoreBreakdown(r.Context(), caller, competitionID, userID)
}

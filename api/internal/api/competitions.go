package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerCompetitions adds E1 to E6. "/competitions/writable" is a literal
// segment beside the {competition_id} wildcard; the mux prefers the literal.
func registerCompetitions(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/competitions", h.listCompetitions)
	route(mux, "GET", "/competitions/writable", h.listWritableCompetitions)
	route(mux, "GET", "/competitions/{competition_id}", h.getCompetition)
	route(mux, "POST", "/competitions", h.createCompetition)
	route(mux, "PATCH", "/competitions/{competition_id}", h.updateCompetition)
	route(mux, "DELETE", "/competitions/{competition_id}", h.deleteCompetition)
}

// E1 GET /competitions.
func (h *Handlers) listCompetitions(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.ListCompetitions(r.Context(), caller)
}

// E2 GET /competitions/writable.
func (h *Handlers) listWritableCompetitions(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.ListWritableCompetitions(r.Context(), caller)
}

// E3 GET /competitions/{competition_id}.
func (h *Handlers) getCompetition(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	return h.svc.GetCompetition(r.Context(), caller, id)
}

// E4 POST /competitions. 204: the old operation did not return the new id.
func (h *Handlers) createCompetition(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.CompetitionCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.CreateCompetition(r.Context(), caller, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E5 PATCH /competitions/{competition_id}.
func (h *Handlers) updateCompetition(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	var in ops.CompetitionUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.UpdateCompetition(r.Context(), caller, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E6 DELETE /competitions/{competition_id}.
func (h *Handlers) deleteCompetition(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	if err := h.svc.DeleteCompetition(r.Context(), caller, id); err != nil {
		return nil, err
	}
	return noContent, nil
}

package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerCompetitionMembers adds E7 to E13.
func registerCompetitionMembers(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/competitions/{competition_id}/members", h.listCompetitionMembers)
	route(mux, "GET", "/competitions/{competition_id}/role", h.getCurrentUserRole)
	route(mux, "GET", "/competitions/{competition_id}/member-count", h.getMemberCount)
	route(mux, "GET", "/competitions/{competition_id}/eligible-members", h.listEligibleMembers)
	route(mux, "POST", "/competitions/{competition_id}/members", h.addCompetitionMember)
	route(mux, "DELETE", "/competitions/{competition_id}/members/{user_id}", h.removeCompetitionMember)
	route(mux, "PATCH", "/competitions/{competition_id}/members/{user_id}", h.updateMemberRole)
}

// E7 GET /competitions/{competition_id}/members.
func (h *Handlers) listCompetitionMembers(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListCompetitionMembers(r.Context(), caller, id)
}

// E8 GET /competitions/{competition_id}/role. The bare role is wrapped so
// the response is an object.
func (h *Handlers) getCurrentUserRole(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	role, err := h.svc.GetCurrentUserRole(r.Context(), caller, id)
	if err != nil {
		return nil, err
	}
	return ops.RoleResponse{Role: role}, nil
}

// E9 GET /competitions/{competition_id}/member-count.
func (h *Handlers) getMemberCount(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	count, err := h.svc.GetMemberCount(r.Context(), caller, id)
	if err != nil {
		return nil, err
	}
	return ops.CountResponse{Count: count}, nil
}

// E10 GET /competitions/{competition_id}/eligible-members.
func (h *Handlers) listEligibleMembers(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListEligibleMembers(r.Context(), caller, id)
}

// E11 POST /competitions/{competition_id}/members. 200 with the new row.
func (h *Handlers) addCompetitionMember(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	var in ops.MemberAdd
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.AddCompetitionMember(r.Context(), caller, id, in)
}

// memberPath reads both ids of a /members/{user_id} path.
func memberPath(r *http.Request) (competitionID, userID int64, err error) {
	if competitionID, err = pathID(r, "competition_id"); err != nil {
		return 0, 0, err
	}
	if userID, err = pathID(r, "user_id"); err != nil {
		return 0, 0, err
	}
	return competitionID, userID, nil
}

// E12 DELETE /competitions/{competition_id}/members/{user_id}.
func (h *Handlers) removeCompetitionMember(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	competitionID, userID, err := memberPath(r)
	if err != nil {
		return nil, err
	}
	if err := h.svc.RemoveCompetitionMember(r.Context(), caller, competitionID, userID); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E13 PATCH /competitions/{competition_id}/members/{user_id}.
func (h *Handlers) updateMemberRole(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	competitionID, userID, err := memberPath(r)
	if err != nil {
		return nil, err
	}
	var in ops.MemberRoleUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.UpdateMemberRole(r.Context(), caller, competitionID, userID, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

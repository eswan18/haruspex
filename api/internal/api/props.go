package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerProps adds E14 to E19. "/props/with-forecasts" (E25, registered
// with the forecasts) is a literal segment beside the {prop_id} wildcard;
// the mux prefers the literal.
func registerProps(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/props", h.listProps)
	route(mux, "GET", "/props/{prop_id}", h.getProp)
	route(mux, "POST", "/props", h.createProp)
	route(mux, "PATCH", "/props/{prop_id}", h.updateProp)
	route(mux, "DELETE", "/props/{prop_id}", h.deleteProp)
	route(mux, "PUT", "/props/{prop_id}/options", h.updatePropOptions)
}

// E14 GET /props.
func (h *Handlers) listProps(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	competitionIDs, err := queryNullableInts(r, "competition_id")
	if err != nil {
		return nil, err
	}
	userIDs, err := queryNullableInts(r, "user_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListProps(r.Context(), caller, competitionIDs, userIDs)
}

// E15 GET /props/{prop_id}. 200 with the body null when there is no such
// prop for this caller; there is no 404 here.
func (h *Handlers) getProp(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	prop, err := h.svc.GetProp(r.Context(), caller, id)
	if err != nil {
		return nil, err
	}
	if prop == nil {
		return nil, nil // encoded as the JSON literal null
	}
	return prop, nil
}

// E16 POST /props. 200 with the new prop's id.
func (h *Handlers) createProp(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.PropCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.CreateProp(r.Context(), caller, in)
}

// E17 PATCH /props/{prop_id}. The operation is given the body's member
// names: a member called "kind" is refused whatever its value, which the
// typed input cannot show. That is also why the body is decoded with httpx
// directly: a null here is PATCH's "set to NULL", for the operation (and
// the database) to judge.
func (h *Handlers) updateProp(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	var in ops.PropUpdate
	members, err := httpx.DecodeJSONMembers(w, r, &in)
	if err != nil {
		return nil, err
	}
	if err := h.svc.UpdateProp(r.Context(), caller, id, in, members); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E18 DELETE /props/{prop_id}.
func (h *Handlers) deleteProp(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	if err := h.svc.DeleteProp(r.Context(), caller, id); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E19 PUT /props/{prop_id}/options.
func (h *Handlers) updatePropOptions(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	var in ops.PropOptionsUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.UpdatePropOptions(r.Context(), caller, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

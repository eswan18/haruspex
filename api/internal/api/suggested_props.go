package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerSuggestedProps adds E36 to E39.
func registerSuggestedProps(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/suggested-props", h.listSuggestedProps)
	route(mux, "GET", "/suggested-props/{suggested_prop_id}", h.getSuggestedProp)
	route(mux, "POST", "/suggested-props", h.createSuggestedProp)
	route(mux, "PUT", "/suggested-props/{suggested_prop_id}/status", h.setSuggestedPropStatus)
}

// E36 GET /suggested-props.
func (h *Handlers) listSuggestedProps(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.ListSuggestedProps(r.Context(), caller)
}

// E37 GET /suggested-props/{suggested_prop_id}. 200 null when there is none.
func (h *Handlers) getSuggestedProp(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "suggested_prop_id")
	if err != nil {
		return nil, err
	}
	return h.svc.GetSuggestedProp(r.Context(), caller, id)
}

// E38 POST /suggested-props.
func (h *Handlers) createSuggestedProp(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.SuggestedPropCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.CreateSuggestedProp(r.Context(), caller, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E39 PUT /suggested-props/{suggested_prop_id}/status.
func (h *Handlers) setSuggestedPropStatus(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "suggested_prop_id")
	if err != nil {
		return nil, err
	}
	var in ops.SuggestedPropStatusUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.SetSuggestedPropStatus(r.Context(), caller, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

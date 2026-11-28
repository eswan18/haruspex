package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerResolutions adds E27 to E29.
func registerResolutions(mux *http.ServeMux, h *Handlers) {
	route(mux, "PUT", "/props/{prop_id}/resolution", h.resolveProp)
	route(mux, "DELETE", "/props/{prop_id}/resolution", h.unresolveProp)
	route(mux, "DELETE", "/resolutions/{resolution_id}", h.deleteResolution)
}

// E27 PUT /props/{prop_id}/resolution. A voided member that is not a JSON
// boolean is let through to the operation, which has its own message for
// it.
func (h *Handlers) resolveProp(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	var in ops.ResolveRequest
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.ResolveProp(r.Context(), caller, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E28 DELETE /props/{prop_id}/resolution.
func (h *Handlers) unresolveProp(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	if err := h.svc.UnresolveProp(r.Context(), caller, id); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E29 DELETE /resolutions/{resolution_id}.
func (h *Handlers) deleteResolution(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "resolution_id")
	if err != nil {
		return nil, err
	}
	if err := h.svc.DeleteResolution(r.Context(), caller, id); err != nil {
		return nil, err
	}
	return noContent, nil
}

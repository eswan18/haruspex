package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerFeatureFlags adds E40 to E43.
func registerFeatureFlags(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/me/feature-flags/{feature_name}", h.getMyFeatureFlag)
	route(mux, "GET", "/feature-flags", h.listFeatureFlags)
	route(mux, "POST", "/feature-flags", h.createFeatureFlag)
	route(mux, "PATCH", "/feature-flags/{feature_flag_id}", h.updateFeatureFlag)
}

// E40 GET /me/feature-flags/{feature_name}. The flag is always the caller's.
func (h *Handlers) getMyFeatureFlag(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	enabled, err := h.svc.FeatureEnabled(r.Context(), caller, r.PathValue("feature_name"))
	if err != nil {
		return nil, err
	}
	return ops.EnabledResponse{Enabled: enabled}, nil
}

// E41 GET /feature-flags.
func (h *Handlers) listFeatureFlags(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.ListFeatureFlags(r.Context(), caller)
}

// E42 POST /feature-flags. 200 with the new row's id.
func (h *Handlers) createFeatureFlag(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.FeatureFlagCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	id, err := h.svc.CreateFeatureFlag(r.Context(), caller, in)
	if err != nil {
		return nil, err
	}
	return ops.IdResponse{ID: id}, nil
}

// E43 PATCH /feature-flags/{feature_flag_id}.
func (h *Handlers) updateFeatureFlag(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "feature_flag_id")
	if err != nil {
		return nil, err
	}
	var in ops.FeatureFlagUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.UpdateFeatureFlag(r.Context(), caller, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

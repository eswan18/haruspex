package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerNotificationPreferences adds E44 and E45.
func registerNotificationPreferences(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/me/notification-preferences", h.getNotificationPreferences)
	route(mux, "PUT", "/me/notification-preferences/{notification_type}", h.setNotificationPreference)
}

// E44 GET /me/notification-preferences.
func (h *Handlers) getNotificationPreferences(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.GetNotificationPreferences(r.Context(), caller)
}

// E45 PUT /me/notification-preferences/{notification_type}. The path segment
// is the type string itself, dots included; the operation decides whether it
// may be turned off.
func (h *Handlers) setNotificationPreference(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.NotificationPreferenceUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.SetNotificationPreference(r.Context(), caller, r.PathValue("notification_type"), in); err != nil {
		return nil, err
	}
	return noContent, nil
}

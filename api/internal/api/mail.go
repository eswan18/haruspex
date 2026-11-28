package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerMail adds E48 to E50.
func registerMail(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/announcements/audience-size", h.getAnnouncementAudienceSize)
	route(mux, "POST", "/announcements", h.sendAnnouncement)
	route(mux, "POST", "/users/{user_id}/email", h.sendManualEmail)
}

// E48 GET /announcements/audience-size.
func (h *Handlers) getAnnouncementAudienceSize(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	n, err := h.svc.AnnouncementAudienceSize(r.Context(), caller)
	if err != nil {
		return nil, err
	}
	return ops.CountResponse{Count: n}, nil
}

// E49 POST /announcements. 200 with the counts.
func (h *Handlers) sendAnnouncement(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.AnnouncementSend
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.SendAnnouncement(r.Context(), caller, in)
}

// E50 POST /users/{user_id}/email. 200 with the address it was queued for.
func (h *Handlers) sendManualEmail(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "user_id")
	if err != nil {
		return nil, err
	}
	var in ops.ManualEmailSend
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.SendManualEmail(r.Context(), caller, id, in)
}

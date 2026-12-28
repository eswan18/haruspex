package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerUsers adds E31 to E35 and E57.
func registerUsers(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/users", h.listUsers)
	route(mux, "GET", "/users/{user_id}", h.getUser)
	route(mux, "PUT", "/users/{user_id}/active", h.setUserActive)
	route(mux, "PUT", "/users/{user_id}/test", h.setUserIsTest)
	route(mux, "PATCH", "/users/{user_id}", h.updateUser)
	route(mux, "GET", "/stats", h.getAdminStats)
}

// E31 GET /users?sort=&order=.
func (h *Handlers) listUsers(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	sort, _, err := single(r, "sort")
	if err != nil {
		return nil, err
	}
	order, _, err := single(r, "order")
	if err != nil {
		return nil, err
	}
	s, ok := ops.ParseUserSort(sort, order)
	if !ok {
		return nil, ops.Validation(msgUnknownSortKey)
	}
	return h.svc.ListUsers(r.Context(), caller, s)
}

// E32 GET /users/{user_id}. 200 null when there is no such user.
func (h *Handlers) getUser(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "user_id")
	if err != nil {
		return nil, err
	}
	return h.svc.GetUser(r.Context(), caller, id)
}

// E33 PUT /users/{user_id}/active. 200 with the user, or null for an id that
// does not exist.
func (h *Handlers) setUserActive(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "user_id")
	if err != nil {
		return nil, err
	}
	var in ops.UserActiveUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.SetUserActive(r.Context(), caller, id, in)
}

// E57 PUT /users/{user_id}/test. 200 with the user.
func (h *Handlers) setUserIsTest(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "user_id")
	if err != nil {
		return nil, err
	}
	var in ops.UserTestUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.SetUserIsTest(r.Context(), caller, id, in)
}

// E34 PATCH /users/{user_id}. The operation needs the body's raw member
// names (any member but name refuses the whole update; email included, see
// ops.UpdateUser), so the body is decoded with httpx directly, and a null
// reaches the operation as "set NULL". ops.UserUpdate has no email member:
// an email in the body is not decoded at all, and the member check refuses
// it whatever its value.
func (h *Handlers) updateUser(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "user_id")
	if err != nil {
		return nil, err
	}
	var in ops.UserUpdate
	members, err := httpx.DecodeJSONMembers(w, r, &in)
	if err != nil {
		return nil, err
	}
	if err := h.svc.UpdateUser(r.Context(), caller, id, in, members); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E35 GET /stats.
func (h *Handlers) getAdminStats(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.GetAdminStats(r.Context(), caller)
}

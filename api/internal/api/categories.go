package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerCategories adds E30. There are no category writes anywhere.
func registerCategories(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/categories", h.listCategories)
}

// E30 GET /categories.
func (h *Handlers) listCategories(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	return h.svc.ListCategories(r.Context(), caller)
}

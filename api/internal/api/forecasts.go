package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// registerForecasts adds E20 to E26.
func registerForecasts(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/forecasts", h.listForecasts)
	route(mux, "POST", "/forecasts", h.createForecast)
	route(mux, "PATCH", "/forecasts/{forecast_id}", h.updateForecast)
	route(mux, "PUT", "/props/{prop_id}/choice-forecast", h.saveChoiceForecast)
	route(mux, "GET", "/competitions/{competition_id}/unforecasted-props", h.listUnforecastedProps)
	route(mux, "GET", "/props/with-forecasts", h.listPropsWithUserForecasts)
	route(mux, "GET", "/forecasts/recently-resolved", h.listRecentlyResolvedForecasts)
}

// E20 GET /forecasts. At least one of user_id, competition_id (null counts)
// and prop_id is required: with none of them the answer would be every
// forecast the caller can see, and there is no limit to stop it growing.
func (h *Handlers) listForecasts(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var filter ops.ForecastFilter
	var err error
	if filter.UserID, err = queryInt(r, "user_id"); err != nil {
		return nil, err
	}
	if filter.Competition, err = queryNullableInt(r, "competition_id"); err != nil {
		return nil, err
	}
	if filter.PropID, err = queryInt(r, "prop_id"); err != nil {
		return nil, err
	}
	if filter.Resolution, err = queryNullableBools(r, "resolution"); err != nil {
		return nil, err
	}
	sort, _, err := single(r, "sort")
	if err != nil {
		return nil, err
	}
	order, _, err := single(r, "order")
	if err != nil {
		return nil, err
	}
	var ok bool
	if filter.Sort, ok = ops.ParseForecastSort(sort, order); !ok {
		return nil, ops.Validation(msgUnknownSortKey)
	}
	if filter.UserID == nil && filter.Competition == nil && filter.PropID == nil {
		return nil, invalidParameters()
	}
	return h.svc.ListForecasts(r.Context(), caller, filter)
}

// E21 POST /forecasts. 200 with the new forecast's id.
func (h *Handlers) createForecast(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	var in ops.ForecastCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	id, err := h.svc.CreateForecast(r.Context(), caller, in)
	if err != nil {
		return nil, err
	}
	return ops.IdResponse{ID: id}, nil
}

// E22 PATCH /forecasts/{forecast_id}. The operation is given the body's
// member names, because the body must have exactly one, "forecast"; so the
// body is decoded with httpx directly and no member is required here.
func (h *Handlers) updateForecast(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	id, err := pathID(r, "forecast_id")
	if err != nil {
		return nil, err
	}
	var in ops.ForecastUpdate
	members, err := httpx.DecodeJSONMembers(w, r, &in)
	if err != nil {
		return nil, err
	}
	if err := h.svc.UpdateForecast(r.Context(), caller, id, in, members); err != nil {
		return nil, err
	}
	return noContent, nil
}

// E23 PUT /props/{prop_id}/choice-forecast. 200 with the header forecast's
// id.
func (h *Handlers) saveChoiceForecast(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	propID, err := pathID(r, "prop_id")
	if err != nil {
		return nil, err
	}
	var in ops.ChoiceForecastSave
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	id, err := h.svc.SaveChoiceForecast(r.Context(), caller, propID, in)
	if err != nil {
		return nil, err
	}
	return ops.IdResponse{ID: id}, nil
}

// E24 GET /competitions/{competition_id}/unforecasted-props?user_id=.
func (h *Handlers) listUnforecastedProps(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	competitionID, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	userID, err := queryIntRequired(r, "user_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListUnforecastedProps(r.Context(), caller, competitionID, userID)
}

// E25 GET /props/with-forecasts?user_id=&competition_id=.
func (h *Handlers) listPropsWithUserForecasts(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	userID, err := queryIntRequired(r, "user_id")
	if err != nil {
		return nil, err
	}
	competition, err := queryNullableIntRequired(r, "competition_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListPropsWithUserForecasts(r.Context(), caller, userID, competition)
}

// E26 GET /forecasts/recently-resolved?user_id=&limit=. limit is 1 to
// ops.MaxRecentlyResolvedLimit.
func (h *Handlers) listRecentlyResolvedForecasts(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	userID, err := queryIntRequired(r, "user_id")
	if err != nil {
		return nil, err
	}
	limit, err := queryPositiveInt(r, "limit", ops.DefaultRecentlyResolvedLimit, ops.MaxRecentlyResolvedLimit)
	if err != nil {
		return nil, err
	}
	return h.svc.ListRecentlyResolvedForecasts(r.Context(), caller, userID, limit)
}

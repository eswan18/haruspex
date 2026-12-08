package api

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func registerBenchmarks(mux *http.ServeMux, h *Handlers) {
	route(mux, "GET", "/competitions/{competition_id}/benchmarks", h.listBenchmarks)
	route(mux, "POST", "/competitions/{competition_id}/benchmarks", h.createBenchmark)
	route(mux, "PATCH", "/competitions/{competition_id}/benchmarks/{benchmark_id}", h.updateBenchmark)
	route(mux, "PUT", "/competitions/{competition_id}/benchmarks/{benchmark_id}/forecasts", h.saveBenchmarkBatch)
}

func (h *Handlers) listBenchmarks(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	cid, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	return h.svc.ListBenchmarks(r.Context(), caller, cid, r.URL.Query().Get("manage") == "true")
}

func (h *Handlers) createBenchmark(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	cid, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	var in ops.BenchmarkCreate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	return h.svc.CreateBenchmark(r.Context(), caller, cid, in)
}

func (h *Handlers) updateBenchmark(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	cid, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	id, err := pathID(r, "benchmark_id")
	if err != nil {
		return nil, err
	}
	var in ops.BenchmarkUpdate
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.UpdateBenchmark(r.Context(), caller, cid, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

func (h *Handlers) saveBenchmarkBatch(w http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
	cid, err := pathID(r, "competition_id")
	if err != nil {
		return nil, err
	}
	id, err := pathID(r, "benchmark_id")
	if err != nil {
		return nil, err
	}
	var in ops.BenchmarkBatch
	if err := decodeBody(w, r, &in); err != nil {
		return nil, err
	}
	if err := h.svc.SaveBenchmarkBatch(r.Context(), caller, cid, id, in); err != nil {
		return nil, err
	}
	return noContent, nil
}

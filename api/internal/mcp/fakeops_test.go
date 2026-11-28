package mcp

import (
	"context"
	"sync"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// fakeOps is an in-memory Operations for the tests that are about the
// transport and the result shapes rather than the rules; the rules are
// tested against the real service in tools_test.go.
type fakeOps struct {
	mu           sync.Mutex
	competitions []ops.CompetitionWithRole
	categories   []ops.Category
	props        []ops.VProp
	prop         *ops.PropWithOptions
	forecasts    []ops.VForecast
	err          error
	created      []ops.PropCreate
	calls        []string
}

var _ Operations = (*fakeOps)(nil)

func (f *fakeOps) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
}

func (f *fakeOps) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeOps) ListCompetitions(context.Context, *ops.Caller) ([]ops.CompetitionWithRole, error) {
	f.record("ListCompetitions")
	return f.competitions, f.err
}

func (f *fakeOps) ListCategories(context.Context, *ops.Caller) ([]ops.Category, error) {
	f.record("ListCategories")
	return f.categories, f.err
}

func (f *fakeOps) ListProps(context.Context, *ops.Caller, []ops.NullableID, []ops.NullableID) ([]ops.VProp, error) {
	f.record("ListProps")
	return f.props, f.err
}

func (f *fakeOps) GetProp(context.Context, *ops.Caller, int64) (*ops.PropWithOptions, error) {
	f.record("GetProp")
	return f.prop, f.err
}

func (f *fakeOps) ListForecasts(context.Context, *ops.Caller, ops.ForecastFilter) ([]ops.VForecast, error) {
	f.record("ListForecasts")
	return f.forecasts, f.err
}

func (f *fakeOps) CreateProp(_ context.Context, _ *ops.Caller, in ops.PropCreate) (*ops.PropCreated, error) {
	f.record("CreateProp")
	f.mu.Lock()
	f.created = append(f.created, in)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return &ops.PropCreated{PropID: 42}, nil
}

func (f *fakeOps) ResolveProp(context.Context, *ops.Caller, int64, ops.ResolveRequest) error {
	f.record("ResolveProp")
	return f.err
}

// emptySuggestions is a wired suggestions source with nothing in it.
func emptySuggestions(context.Context, *ops.Caller) ([]Suggestion, error) { return nil, nil }

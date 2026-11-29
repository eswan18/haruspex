package ops

import (
	"context"

	"github.com/eswan18/haruspex/api/internal/store"
)

// ListCategories returns every category, in no particular order (E30,
// A/getCategories over C/listCategories).
//
// It requires a caller, then reads on the bare pool with no transaction and
// no current user, as the old code did: categories has no row-level
// security.
func (s *Service) ListCategories(ctx context.Context, caller *Caller) ([]Category, error) {
	const operation = "listCategories"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to view categories")
	}
	rows, err := store.ListCategories(ctx, s.pool)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch categories", err)
	}
	out := make([]Category, 0, len(rows))
	for _, r := range rows {
		out = append(out, categoryFromRow(r))
	}
	return out, nil
}

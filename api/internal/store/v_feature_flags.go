package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VFeatureFlag is a v_feature_flags row: a flag row with the targeted user's
// name, email and admin bit (all NULL for the blanket row). The view, like
// its table, has no row-level security.
type VFeatureFlag struct {
	ID          int64
	Name        string
	UserID      *int64
	Enabled     bool
	UserName    *string
	UserEmail   *string
	UserIsAdmin *bool
}

// ListFeatureFlags returns every flag row, in no particular order (the old
// query had no ORDER BY).
func ListFeatureFlags(ctx context.Context, q db.Querier) ([]VFeatureFlag, error) {
	rows, err := q.Query(ctx,
		`SELECT id, name, user_id, enabled, user_name, user_email, user_is_admin FROM v_feature_flags`)
	if err != nil {
		return nil, fmt.Errorf("listing feature flags: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (VFeatureFlag, error) {
		var f VFeatureFlag
		err := row.Scan(&f.ID, &f.Name, &f.UserID, &f.Enabled, &f.UserName, &f.UserEmail, &f.UserIsAdmin)
		return f, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing feature flags: %w", err)
	}
	return out, nil
}

package store

import (
	"context"
	"fmt"

	"github.com/eswan18/haruspex/api/internal/db"
)

// The feature_flags table has no row-level security.

// FeatureEnabled reports whether a feature is on for a user (the old
// featureEnabled): the user's own row beats the blanket row (user_id NULL),
// and a flag with no row is off.
func FeatureEnabled(ctx context.Context, q db.Querier, userID int64, name string) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx,
		`SELECT enabled FROM feature_flags
		 WHERE name = $1 AND (user_id = $2 OR user_id IS NULL)
		 ORDER BY user_id NULLS LAST LIMIT 1`, name, userID).Scan(&enabled)
	if none(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading feature flag %q: %w", name, err)
	}
	return enabled, nil
}

// InsertFeatureFlag inserts a flag row exactly as given and returns its id.
// Nothing is checked: a second row for the same (name, user_id) is refused
// by feature_name_user_id_unique, and a user id that does not exist by the
// foreign key.
func InsertFeatureFlag(ctx context.Context, q db.Querier, name string, userID *int64, enabled bool) (int64, error) {
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO feature_flags (name, user_id, enabled) VALUES ($1, $2, $3) RETURNING id`,
		name, userID, enabled).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting feature flag %q: %w", name, err)
	}
	return id, nil
}

// SetFeatureFlagEnabled turns one flag row on or off and returns the number
// of rows changed (zero for an unknown id).
func SetFeatureFlagEnabled(ctx context.Context, q db.Querier, id int64, enabled bool) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE feature_flags SET enabled = $1 WHERE id = $2`, enabled, id)
	if err != nil {
		return 0, fmt.Errorf("updating feature flag %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

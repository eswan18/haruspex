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

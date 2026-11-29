package store

import (
	"context"
	"fmt"
	"time"

	"github.com/eswan18/haruspex/api/internal/db"
)

// InsertSuggestedProp stores a reader's suggestion, undecided, as
// suggesterID.
//
// There is deliberately no RETURNING: a returned row must also pass the
// table's SELECT policies, which are admin-only, so for every reader it
// failed with "new row violates row-level security policy" (issue #227).
// Nothing needs the id.
func InsertSuggestedProp(ctx context.Context, q db.Querier, suggesterID int64, prop string, notes *string) error {
	_, err := q.Exec(ctx,
		`INSERT INTO suggested_props (prop, notes, suggester_user_id) VALUES ($1, $2, $3)`,
		prop, notes, suggesterID)
	if err != nil {
		return fmt.Errorf("inserting suggested prop: %w", err)
	}
	return nil
}

// SetSuggestedPropStatus writes a decision: status, decided_by and
// decided_at together (all three nil reopens it). It returns the number of
// rows changed; under row-level security a non-admin changes none.
func SetSuggestedPropStatus(ctx context.Context, q db.Querier, id int64, status *string, decidedBy *int64, decidedAt *time.Time) (int64, error) {
	tag, err := q.Exec(ctx,
		`UPDATE suggested_props SET status = $1, decided_by = $2, decided_at = $3 WHERE id = $4`,
		status, decidedBy, decidedAt, id)
	if err != nil {
		return 0, fmt.Errorf("updating suggested prop %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

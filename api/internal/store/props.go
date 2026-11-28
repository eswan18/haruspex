package store

import (
	"context"
	"fmt"

	"github.com/eswan18/haruspex/api/internal/db"
)

// CountPropsInCompetition counts the competition's props that the current
// actor can see.
func CountPropsInCompetition(ctx context.Context, q db.Querier, competitionID int64) (int64, error) {
	var n int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM props WHERE competition_id = $1`, competitionID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting props in competition %d: %w", competitionID, err)
	}
	return n, nil
}

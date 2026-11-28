package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// InsertPropOptions writes a new choice prop's options, each at the position
// of its index.
func InsertPropOptions(ctx context.Context, q db.Querier, propID int64, texts []string) error {
	positions := make([]int32, len(texts))
	for i := range texts {
		positions[i] = int32(i)
	}
	_, err := q.Exec(ctx,
		`INSERT INTO prop_options (prop_id, text, position)
		 SELECT $1, t.text, t.position FROM unnest($2::text[], $3::int4[]) AS t(text, position)`,
		propID, texts, positions)
	if err != nil {
		return fmt.Errorf("inserting options of prop %d: %w", propID, err)
	}
	return nil
}

// PropOptionIDs returns the ids of a prop's options that the current actor
// can see, in no particular order. Empty for a binary prop, an unknown prop
// and a hidden one.
func PropOptionIDs(ctx context.Context, q db.Querier, propID int64) ([]int64, error) {
	rows, err := q.Query(ctx, `SELECT id FROM prop_options WHERE prop_id = $1`, propID)
	if err != nil {
		return nil, fmt.Errorf("listing option ids of prop %d: %w", propID, err)
	}
	out, err := collect(rows, func(row pgx.Row) (int64, error) {
		var id int64
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing option ids of prop %d: %w", propID, err)
	}
	return out, nil
}

// UpdatePropOptionText renames one option and returns how many rows changed:
// zero when the actor may see the option but not write it. The (prop_id,
// text) uniqueness is deferred, so a duplicate is reported at commit, not
// here.
func UpdatePropOptionText(ctx context.Context, q db.Querier, propID, optionID int64, text string) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE prop_options SET text = $3 WHERE id = $2 AND prop_id = $1`, propID, optionID, text)
	if err != nil {
		return 0, fmt.Errorf("renaming option %d: %w", optionID, err)
	}
	return tag.RowsAffected(), nil
}

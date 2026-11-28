package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VPropOption is a v_prop_options row: an option with its outcome, which is
// nil while the prop is unresolved and when it is voided.
type VPropOption struct {
	OptionID int64
	PropID   int64
	Text     string
	Position int
	Outcome  *bool
}

// ListPropOptions returns the options of the given props, by prop and then
// position.
func ListPropOptions(ctx context.Context, q db.Querier, propIDs []int64) ([]VPropOption, error) {
	rows, err := q.Query(ctx,
		`SELECT option_id, prop_id, option_text, position, outcome FROM v_prop_options
		 WHERE prop_id = ANY($1::int4[]) ORDER BY prop_id, position`, propIDs)
	if err != nil {
		return nil, fmt.Errorf("listing prop options: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (VPropOption, error) {
		var o VPropOption
		err := row.Scan(&o.OptionID, &o.PropID, &o.Text, &o.Position, &o.Outcome)
		return o, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing prop options: %w", err)
	}
	return out, nil
}

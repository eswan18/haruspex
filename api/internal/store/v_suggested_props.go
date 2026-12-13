package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VSuggestedProp is a v_suggested_props row: a suggestion with its
// suggester's name and email and its decider's name. The view is
// security_invoker, so only site admins get rows (suggested_props' only
// SELECT policy is admin_all_access); everyone else, the suggester included,
// gets none.
type VSuggestedProp struct {
	ID        int64
	PropText  string
	Notes     *string
	CreatedAt time.Time
	UserID    int64
	UserName  string
	UserEmail string
	// Status is nil while the suggestion is pending.
	Status    *string
	DecidedAt *time.Time
	// DecidedByName may be nil on a decided suggestion: a decision with no
	// recorded actor is legal.
	DecidedByName *string
}

const vSuggestedPropColumns = `id, prop_text, notes, created_at, user_id, user_name, user_email, status, decided_at, decided_by_name`

func scanVSuggestedProp(row pgx.CollectableRow) (VSuggestedProp, error) {
	s, err := pgx.RowToStructByName[VSuggestedProp](row)
	if err != nil {
		return VSuggestedProp{}, err
	}
	s.CreatedAt, s.DecidedAt = utc(s.CreatedAt), utcPtr(s.DecidedAt)
	return s, nil
}

// ListSuggestedProps returns every suggestion the actor can see, pending and
// decided together, in no particular order (the old query had no ORDER BY).
func ListSuggestedProps(ctx context.Context, q db.Querier) ([]VSuggestedProp, error) {
	rows, err := q.Query(ctx, `SELECT `+vSuggestedPropColumns+` FROM v_suggested_props`)
	if err != nil {
		return nil, fmt.Errorf("listing suggested props: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanVSuggestedProp)
	if err != nil {
		return nil, fmt.Errorf("listing suggested props: %w", err)
	}
	return out, nil
}

// GetSuggestedProp returns one suggestion, or nil when there is none the
// actor can see.
func GetSuggestedProp(ctx context.Context, q db.Querier, id int64) (*VSuggestedProp, error) {
	s, err := getOne(ctx, q, scanVSuggestedProp, `SELECT `+vSuggestedPropColumns+` FROM v_suggested_props WHERE id = $1`, id)
	if err != nil {
		return nil, fmt.Errorf("getting suggested prop %d: %w", id, err)
	}
	return s, nil
}

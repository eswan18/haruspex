package store

import (
	"context"
	"fmt"
	"strings"
	"time"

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

// PropInsert is a new props row. Every column is written; nil is NULL.
type PropInsert struct {
	Text              string
	Kind              string
	CategoryID        *int64
	Notes             *string
	UserID            *int64
	CompetitionID     *int64
	ForecastsDueDate  *time.Time
	ResolutionDueDate *time.Time
	CreatedByUserID   *int64
}

// InsertProp inserts a prop and returns its id. Who may insert what is the
// insert policy's business; a refusal is an error.
func InsertProp(ctx context.Context, q db.Querier, in PropInsert) (int64, error) {
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO props (text, kind, category_id, notes, user_id, competition_id,
		                    forecasts_due_date, resolution_due_date, created_by_user_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		in.Text, in.Kind, in.CategoryID, in.Notes, in.UserID, in.CompetitionID,
		in.ForecastsDueDate, in.ResolutionDueDate, in.CreatedByUserID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting prop: %w", err)
	}
	return id, nil
}

// PropUpdate is a partial update of a prop. Kind is deliberately not a
// column here: it is fixed at creation.
type PropUpdate struct {
	Text              Column[string]
	Notes             Column[string]
	CategoryID        Column[int64]
	CompetitionID     Column[int64]
	ForecastsDueDate  Column[time.Time]
	ResolutionDueDate Column[time.Time]
}

// UpdateProp sets the columns that are Set and returns how many rows changed:
// zero for an unknown id and for a prop the actor may not edit. With nothing
// Set it returns ErrNoColumns without querying.
func UpdateProp(ctx context.Context, q db.Querier, id int64, in PropUpdate) (int64, error) {
	var sets []string
	args := []any{id}
	add := func(column string, set bool, value any) {
		if set {
			args = append(args, value)
			sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
		}
	}
	add("text", in.Text.Set, in.Text.Value)
	add("notes", in.Notes.Set, in.Notes.Value)
	add("category_id", in.CategoryID.Set, in.CategoryID.Value)
	add("competition_id", in.CompetitionID.Set, in.CompetitionID.Value)
	add("forecasts_due_date", in.ForecastsDueDate.Set, in.ForecastsDueDate.Value)
	add("resolution_due_date", in.ResolutionDueDate.Set, in.ResolutionDueDate.Value)
	if len(sets) == 0 {
		return 0, ErrNoColumns
	}
	tag, err := q.Exec(ctx, `UPDATE props SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	if err != nil {
		return 0, fmt.Errorf("updating prop %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// DeleteProp deletes a prop and returns how many rows went: zero for an
// unknown id and for a prop the actor may not delete.
func DeleteProp(ctx context.Context, q db.Querier, id int64) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM props WHERE id = $1`, id)
	if err != nil {
		return 0, fmt.Errorf("deleting prop %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

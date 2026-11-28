package store

import (
	"context"
	"fmt"

	"github.com/eswan18/haruspex/api/internal/db"
)

// ResolutionHeader is what resolving needs to know about a prop's existing
// resolutions row.
type ResolutionHeader struct {
	ID         int64
	Resolution *bool
	Voided     bool
}

// GetResolutionOfProp returns the prop's resolutions row (an answer or a
// void), or nil when there is none the current actor can see.
func GetResolutionOfProp(ctx context.Context, q db.Querier, propID int64) (*ResolutionHeader, error) {
	var r ResolutionHeader
	err := q.QueryRow(ctx, `SELECT id, resolution, voided FROM resolutions WHERE prop_id = $1`, propID).
		Scan(&r.ID, &r.Resolution, &r.Voided)
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting resolution of prop %d: %w", propID, err)
	}
	return &r, nil
}

// InsertResolution writes a prop's resolutions row and returns its id.
// resolution is nil for a choice prop and for a void.
func InsertResolution(ctx context.Context, q db.Querier, propID int64, resolution *bool, voided bool, userID int64, notes *string) (int64, error) {
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO resolutions (prop_id, resolution, voided, user_id, notes) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		propID, resolution, voided, userID, notes).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting resolution of prop %d: %w", propID, err)
	}
	return id, nil
}

// ResolutionOverwrite is an update of an existing resolutions row. Resolution
// and Voided are always written; Notes and UserID only when Set.
type ResolutionOverwrite struct {
	Resolution *bool
	Voided     bool
	Notes      Column[string]
	UserID     Column[int64]
}

// UpdateResolutionOfProp overwrites the prop's resolutions row and returns
// its id. No row to update (none, or one the actor may not write) is an
// error, as it was when the old query insisted on a returned row.
func UpdateResolutionOfProp(ctx context.Context, q db.Querier, propID int64, in ResolutionOverwrite) (int64, error) {
	sql := `UPDATE resolutions SET resolution = $2, voided = $3`
	args := []any{propID, in.Resolution, in.Voided}
	if in.Notes.Set {
		args = append(args, in.Notes.Value)
		sql += fmt.Sprintf(", notes = $%d", len(args))
	}
	if in.UserID.Set {
		args = append(args, in.UserID.Value)
		sql += fmt.Sprintf(", user_id = $%d", len(args))
	}
	var id int64
	if err := q.QueryRow(ctx, sql+` WHERE prop_id = $1 RETURNING id`, args...).Scan(&id); err != nil {
		return 0, fmt.Errorf("updating resolution of prop %d: %w", propID, err)
	}
	return id, nil
}

// DeleteResolutionOfProp deletes the prop's resolutions row (its option rows
// cascade) and returns how many rows went.
func DeleteResolutionOfProp(ctx context.Context, q db.Querier, propID int64) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM resolutions WHERE prop_id = $1`, propID)
	if err != nil {
		return 0, fmt.Errorf("deleting resolution of prop %d: %w", propID, err)
	}
	return tag.RowsAffected(), nil
}

// DeleteResolution deletes a resolutions row by its own id and returns how
// many rows went.
func DeleteResolution(ctx context.Context, q db.Querier, id int64) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM resolutions WHERE id = $1`, id)
	if err != nil {
		return 0, fmt.Errorf("deleting resolution %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// ResolvedProp names the prop a resolution belongs to, read from the base
// tables.
type ResolvedProp struct {
	PropID        int64
	PropUserID    *int64
	CompetitionID *int64
}

// GetPropOfResolution returns the prop a resolutions row settles, through
// resolutions JOIN props (not the view), or nil when either row is absent or
// hidden from the current actor.
func GetPropOfResolution(ctx context.Context, q db.Querier, resolutionID int64) (*ResolvedProp, error) {
	var p ResolvedProp
	err := q.QueryRow(ctx,
		`SELECT props.id, props.user_id, props.competition_id
		 FROM resolutions JOIN props ON props.id = resolutions.prop_id
		 WHERE resolutions.id = $1`, resolutionID).Scan(&p.PropID, &p.PropUserID, &p.CompetitionID)
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting prop of resolution %d: %w", resolutionID, err)
	}
	return &p, nil
}

// OptionOutcome is one option's outcome in a choice resolution.
type OptionOutcome struct {
	OptionID int64
	Outcome  bool
}

// DeleteResolutionOptions removes every outcome row of a resolution.
func DeleteResolutionOptions(ctx context.Context, q db.Querier, resolutionID int64) error {
	if _, err := q.Exec(ctx, `DELETE FROM resolution_options WHERE resolution_id = $1`, resolutionID); err != nil {
		return fmt.Errorf("deleting outcomes of resolution %d: %w", resolutionID, err)
	}
	return nil
}

// InsertResolutionOptions writes a choice resolution's outcomes, one row per
// option.
func InsertResolutionOptions(ctx context.Context, q db.Querier, resolutionID, propID int64, outcomes []OptionOutcome) error {
	ids := make([]int64, len(outcomes))
	values := make([]bool, len(outcomes))
	for i, o := range outcomes {
		ids[i], values[i] = o.OptionID, o.Outcome
	}
	_, err := q.Exec(ctx,
		`INSERT INTO resolution_options (resolution_id, prop_id, option_id, outcome)
		 SELECT $1, $2, t.option_id, t.outcome FROM unnest($3::int4[], $4::bool[]) AS t(option_id, outcome)`,
		resolutionID, propID, ids, values)
	if err != nil {
		return fmt.Errorf("inserting outcomes of resolution %d: %w", resolutionID, err)
	}
	return nil
}

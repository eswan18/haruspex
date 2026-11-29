package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// Competition is a competitions row.
type Competition struct {
	ID   int64
	Name string
	// All three dates are NULL for a private competition and set for a
	// public one (two CHECK constraints).
	ForecastsOpenDate  *time.Time
	ForecastsCloseDate *time.Time
	EndDate            *time.Time
	IsPrivate          bool
	CreatedByUserID    *int64
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

const competitionColumns = `id, name, forecasts_open_date, forecasts_close_date, end_date,
	is_private, created_by_user_id, created_at, updated_at`

func scanCompetition(row pgx.Row) (Competition, error) {
	var c Competition
	err := row.Scan(&c.ID, &c.Name, &c.ForecastsOpenDate, &c.ForecastsCloseDate, &c.EndDate,
		&c.IsPrivate, &c.CreatedByUserID, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Competition{}, err
	}
	c.ForecastsOpenDate, c.ForecastsCloseDate, c.EndDate = utcPtr(c.ForecastsOpenDate), utcPtr(c.ForecastsCloseDate), utcPtr(c.EndDate)
	c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
	return c, nil
}

// CompetitionOrder is the allow-list of orderings ListCompetitions offers.
type CompetitionOrder int

const (
	// CompetitionsUnordered adds no ORDER BY, as listWritableCompetitions
	// had none.
	CompetitionsUnordered CompetitionOrder = iota
	// CompetitionsByNameDesc is listCompetitions' "name DESC".
	CompetitionsByNameDesc
)

// ListCompetitions returns the competitions the current actor can see. With
// vis.MemberView it also drops private competitions vis.UserID has no
// membership row in (all private ones when UserID is nil), which only
// matters for a site admin: row-level security already hides them from
// everyone else.
func ListCompetitions(ctx context.Context, q db.Querier, vis Visibility, order CompetitionOrder) ([]Competition, error) {
	var args sqlArgs
	var conditions []string
	if vis.MemberView {
		conditions = append(conditions, args.competitionVisible("competitions.id", "competitions.is_private", vis))
	}
	sql := `SELECT ` + competitionColumns + ` FROM competitions` + where(conditions)
	if order == CompetitionsByNameDesc {
		sql += ` ORDER BY name DESC`
	}
	rows, err := q.Query(ctx, sql, args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing competitions: %w", err)
	}
	out, err := collect(rows, scanCompetition)
	if err != nil {
		return nil, fmt.Errorf("listing competitions: %w", err)
	}
	return out, nil
}

// GetCompetition returns one competition, or nil when there is none the
// current actor can see.
func GetCompetition(ctx context.Context, q db.Querier, id int64) (*Competition, error) {
	c, err := scanCompetition(q.QueryRow(ctx, `SELECT `+competitionColumns+` FROM competitions WHERE id = $1`, id))
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting competition %d: %w", id, err)
	}
	return &c, nil
}

// CompetitionInView reports whether a competition exists, the current actor
// can see it, and (with vis.MemberView) it is in the member view: public, or
// one vis.UserID is a member of. Without MemberView it is plain "row-level
// security shows it". False does not say which of the three failed, on
// purpose.
func CompetitionInView(ctx context.Context, q db.Querier, vis Visibility, id int64) (bool, error) {
	var args sqlArgs
	conditions := []string{"competitions.id = " + args.add(id)}
	if vis.MemberView {
		conditions = append(conditions, args.competitionVisible("competitions.id", "competitions.is_private", vis))
	}
	var found bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM competitions`+where(conditions)+`)`, args.values...).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("checking competition %d against the view: %w", id, err)
	}
	return found, nil
}

// CompetitionInsert is a new competition. A date column that is not Set is
// left out of the INSERT, so its default applies; forecasts_open_date
// defaults to the Unix epoch, NOT to NULL, which is why a private competition
// must write all three as explicit NULLs.
type CompetitionInsert struct {
	Name               string
	IsPrivate          bool
	CreatedByUserID    int64
	ForecastsOpenDate  Column[time.Time]
	ForecastsCloseDate Column[time.Time]
	EndDate            Column[time.Time]
}

// InsertCompetition inserts a competition and returns its id.
func InsertCompetition(ctx context.Context, q db.Querier, in CompetitionInsert) (int64, error) {
	cols := []string{"name", "is_private", "created_by_user_id"}
	args := []any{in.Name, in.IsPrivate, in.CreatedByUserID}
	// Column names come from this fixed list, never from input.
	for _, d := range []struct {
		name string
		col  Column[time.Time]
	}{
		{"forecasts_open_date", in.ForecastsOpenDate},
		{"forecasts_close_date", in.ForecastsCloseDate},
		{"end_date", in.EndDate},
	} {
		if d.col.Set {
			cols = append(cols, d.name)
			args = append(args, d.col.Value)
		}
	}
	params := make([]string, len(cols))
	for i := range cols {
		params[i] = fmt.Sprintf("$%d", i+1)
	}
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO competitions (`+strings.Join(cols, ", ")+`) VALUES (`+strings.Join(params, ", ")+`) RETURNING id`,
		args...).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting competition: %w", err)
	}
	return id, nil
}

// CompetitionUpdate is a partial update. Name with a nil Value writes NULL,
// which the column refuses: that is what the old code did with a null name.
type CompetitionUpdate struct {
	Name               Column[string]
	ForecastsOpenDate  Column[time.Time]
	ForecastsCloseDate Column[time.Time]
	EndDate            Column[time.Time]
}

// UpdateCompetition sets the columns that are Set and returns how many rows
// changed (zero when the id does not exist or row-level security hides it).
// It does not touch updated_at; the old code did not either. With nothing
// Set it returns ErrNoColumns without querying.
func UpdateCompetition(ctx context.Context, q db.Querier, id int64, in CompetitionUpdate) (int64, error) {
	var sets []string
	args := []any{id}
	add := func(column string, set bool, value any) {
		if set {
			args = append(args, value)
			sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
		}
	}
	add("name", in.Name.Set, in.Name.Value)
	add("forecasts_open_date", in.ForecastsOpenDate.Set, in.ForecastsOpenDate.Value)
	add("forecasts_close_date", in.ForecastsCloseDate.Set, in.ForecastsCloseDate.Value)
	add("end_date", in.EndDate.Set, in.EndDate.Value)
	if len(sets) == 0 {
		return 0, ErrNoColumns
	}
	tag, err := q.Exec(ctx, `UPDATE competitions SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	if err != nil {
		return 0, fmt.Errorf("updating competition %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// DeleteCompetition deletes a competition and returns how many rows went.
// Memberships cascade; props do not, so a competition that still has props
// is refused by the foreign key.
func DeleteCompetition(ctx context.Context, q db.Querier, id int64) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM competitions WHERE id = $1`, id)
	if err != nil {
		return 0, fmt.Errorf("deleting competition %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

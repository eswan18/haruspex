package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/eswan18/haruspex/api/internal/db"
)

// IDFilter is a filter on a nullable id column: the row's id is one of IDs,
// or (with Null) the column is NULL. The zero value filters nothing. It is
// the old "a number, null, or a list of them" filter of listProps.
type IDFilter struct {
	IDs  []int64
	Null bool
}

// Empty reports whether the filter would let every row through.
func (f IDFilter) Empty() bool { return len(f.IDs) == 0 && !f.Null }

// sqlArgs collects the parameters of a statement built from optional parts.
// add returns the placeholder for a value, so the text never contains input.
type sqlArgs struct {
	values []any
}

func (a *sqlArgs) add(v any) string {
	a.values = append(a.values, v)
	return fmt.Sprintf("$%d", len(a.values))
}

// idFilter renders f against column (a fixed name from this package, never
// input) as one parenthesised condition.
func (a *sqlArgs) idFilter(column string, f IDFilter) string {
	var ors []string
	if len(f.IDs) > 0 {
		ors = append(ors, column+" = ANY("+a.add(f.IDs)+"::int4[])")
	}
	if f.Null {
		ors = append(ors, column+" IS NULL")
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// partialUpdate builds an UPDATE that writes only the columns it is told to:
// the ones passed to set and, through setIf, the optional ones that are Set.
// Table and column names are constants of this package, never input. app_user
// may update only certain columns (per-column grants), so a column belongs in
// a statement only when there is something to write to it.
type partialUpdate struct {
	sqlArgs
	sets []string
}

func (u *partialUpdate) set(column string, value any) {
	u.sets = append(u.sets, column+" = "+u.add(value))
}

// setIf adds the column only when c is Set; a nil Value writes NULL.
func setIf[T any](u *partialUpdate, column string, c Column[T]) {
	if c.Set {
		u.set(column, c.Value)
	}
}

// sql is the statement for the rows whose key column is value. Run it with
// u.values.
func (u *partialUpdate) sql(table, key string, value any) string {
	return "UPDATE " + table + " SET " + strings.Join(u.sets, ", ") + " WHERE " + key + " = " + u.add(value)
}

// byID runs the update on the row with this id and returns how many rows
// changed. With nothing to set it returns ErrNoColumns without querying.
func (u *partialUpdate) byID(ctx context.Context, q db.Querier, table string, id int64) (int64, error) {
	if len(u.sets) == 0 {
		return 0, ErrNoColumns
	}
	tag, err := q.Exec(ctx, u.sql(table, "id", id), u.values...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// where joins conditions with AND, or returns "" when there are none.
func where(conditions []string) string {
	if len(conditions) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(conditions, " AND ")
}

// competitionVisible is the member view's filter on a competition: public,
// or one vis.UserID has a membership row in. id and private are the SQL
// expressions for the competition's id and its is_private, constants of this
// package (never input). A NULL user id matches no membership, which leaves
// the public competitions: the anonymous case.
//
// Every competition read with a view uses this one function. (The prop
// filter, memberVisible, spells the same rule out against the views' own
// columns.)
func (a *sqlArgs) competitionVisible(id, private string, vis Visibility) string {
	return `(` + private + ` = false OR EXISTS (
		SELECT 1 FROM competition_members cm
		WHERE cm.competition_id = ` + id + ` AND cm.user_id = ` + a.add(vis.UserID) + `::int4))`
}

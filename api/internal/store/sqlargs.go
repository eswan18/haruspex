package store

import (
	"fmt"
	"strings"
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

// Package store is the SQL: one file per table or view, plain pgx, written
// out and parameterised.
//
// Every function takes a db.Querier, so it runs inside whatever transaction
// the operation opened (db.Pool.WithRLS) and row-level security decides what
// it sees. Nothing here decides who may do what: a function returns what the
// database gives the current actor, and ops makes the rules. A function that
// narrows a read for the "member" view takes a Visibility; that is a filter
// the caller chose, not a permission check.
//
// Conventions:
//
//   - Ids are int64 in Go although the columns are int4.
//   - Every timestamp is returned in UTC (pgx hands back the session's zone),
//     so encoding one as JSON always ends in "Z".
//   - A lookup by key returns (nil, nil) when there is no row, or the row is
//     hidden by row-level security. The two cannot be told apart, on purpose.
//   - A write returns the number of rows it changed; under row-level security
//     a refused UPDATE or DELETE is "zero rows", not an error.
//   - Lists are never nil: an empty result is an empty slice.
package store

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Column is one column of a partial INSERT or UPDATE. Set false leaves the
// column out of the statement (its default applies on INSERT; it is left
// alone on UPDATE). Set true with a nil Value writes NULL.
type Column[T any] struct {
	Set   bool
	Value *T
}

// Visibility narrows a view read to the "member" view (lib/core/views.ts).
// The zero value narrows nothing: the read returns whatever row-level
// security allows.
type Visibility struct {
	// MemberView drops private competitions (and, for props, other people's
	// personal props) the user is not part of.
	MemberView bool
	// UserID is the caller, nil when anonymous. Only read when MemberView is
	// set.
	UserID *int64
}

// ErrNoColumns is returned by a partial UPDATE given nothing to set. The old
// query builder sent an empty SET, which Postgres refused; operations map
// this to the same DATABASE_ERROR.
var ErrNoColumns = errors.New("store: update with no columns to set")

// none reports whether err is pgx's "no rows".
func none(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func utc(t time.Time) time.Time { return t.UTC() }

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// collect reads every row with scan. The result is never nil.
func collect[T any](rows pgx.Rows, scan func(pgx.Row) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// The users table has no row-level security: these return the same rows to
// every actor.

// UserContact is how to address a user: enough to notify them.
type UserContact struct {
	ID    int64
	Name  string
	Email string
}

// GetActiveUserContact returns the user with this id if their account is
// not deactivated, or nil.
func GetActiveUserContact(ctx context.Context, q db.Querier, id int64) (*UserContact, error) {
	var u UserContact
	err := q.QueryRow(ctx,
		`SELECT id, name, email FROM users WHERE id = $1 AND deactivated_at IS NULL`, id,
	).Scan(&u.ID, &u.Name, &u.Email)
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting active user %d: %w", id, err)
	}
	return &u, nil
}

// UserName is a user as a picker shows one.
type UserName struct {
	ID       int64
	Name     string
	Username *string
}

// ListUsersNotInCompetition returns every active user who is not a member of
// the competition, by name. There is no limit: it is the whole active
// directory. The membership subquery is subject to row-level security, so
// for an actor who cannot see the roster it excludes nobody.
func ListUsersNotInCompetition(ctx context.Context, q db.Querier, competitionID int64) ([]UserName, error) {
	rows, err := q.Query(ctx,
		`SELECT id, name, username FROM users
		 WHERE deactivated_at IS NULL
		   AND id NOT IN (SELECT user_id FROM competition_members WHERE competition_id = $1)
		 ORDER BY name ASC`, competitionID)
	if err != nil {
		return nil, fmt.Errorf("listing eligible users: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (UserName, error) {
		var u UserName
		err := row.Scan(&u.ID, &u.Name, &u.Username)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing eligible users: %w", err)
	}
	return out, nil
}

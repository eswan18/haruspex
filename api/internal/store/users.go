package store

import (
	"context"
	"fmt"
	"time"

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

// SetUserDeactivatedAt sets or clears (nil) a user's deactivated_at and
// returns the number of rows changed: zero for an unknown id.
func SetUserDeactivatedAt(ctx context.Context, q db.Querier, id int64, at *time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE users SET deactivated_at = $1 WHERE id = $2`, at, id)
	if err != nil {
		return 0, fmt.Errorf("setting user %d deactivated_at: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// SetUserIsTest marks or unmarks a user as a test account and returns the
// number of rows changed: zero for an unknown id.
func SetUserIsTest(ctx context.Context, q db.Querier, id int64, isTest bool) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE users SET is_test = $1 WHERE id = $2`, isTest, id)
	if err != nil {
		return 0, fmt.Errorf("setting user %d is_test: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// UpdateUserProfile sets a user's name when it is Set (a nil Value writes
// NULL, which the NOT NULL column refuses) and returns the number of rows
// changed. With it unset it returns ErrNoColumns: the old query builder sent
// an empty SET, which Postgres refused. Email is not a profile column here:
// it is set only from the identity provider's claims at sign-in.
func UpdateUserProfile(ctx context.Context, q db.Querier, id int64, name Column[string]) (int64, error) {
	var u partialUpdate
	setIf(&u, "name", name)
	n, err := u.byID(ctx, q, "users", id)
	if err != nil {
		return 0, fmt.Errorf("updating user %d: %w", id, err)
	}
	return n, nil
}

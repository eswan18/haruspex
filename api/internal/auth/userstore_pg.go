package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// PGUserStore is the UserStore backed by Postgres.
//
// Everything about users runs on the pool directly, with NO current user,
// exactly as the old code used its bare connection: the users table and the
// v_users view have no row-level security, and these queries run before
// there is a caller to act as. Only RecordActiveDay runs under WithRLS, as
// the user it records, because user_active_days does have policies.
type PGUserStore struct {
	pool *db.Pool
}

var _ UserStore = (*PGUserStore)(nil)

// NewPGUserStore wraps the application pool (connected as app_user).
func NewPGUserStore(pool *db.Pool) *PGUserStore { return &PGUserStore{pool: pool} }

// userColumns reads a v_users row. idp_user_id is a uuid; it is read as
// text because that is how the rest of the code handles it.
const userColumns = `id, name, email, is_admin, deactivated_at, created_at, updated_at,
	idp_user_id::text, username, picture_url, is_test`

func scanUser(row pgx.Row) (*ops.User, error) {
	var u ops.User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.IsAdmin, &u.DeactivatedAt, &u.CreatedAt, &u.UpdatedAt,
		&u.IDPUserID, &u.Username, &u.PictureURL, &u.IsTest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// FindByIDPSubject looks the user up in v_users. A subject that is not a
// UUID is an error from Postgres (the column is a uuid), as it was; callers
// treat that as "no session".
func (s *PGUserStore) FindByIDPSubject(ctx context.Context, sub string) (*ops.User, error) {
	// The parameter is sent as text and cast by the server, so the driver's
	// own idea of how to encode a uuid never comes into it.
	u, err := scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM v_users WHERE idp_user_id = $1::text::uuid LIMIT 1`, sub))
	if err != nil {
		return nil, fmt.Errorf("finding user by identity subject: %w", err)
	}
	return u, nil
}

// FindByID looks the user up in v_users.
func (s *PGUserStore) FindByID(ctx context.Context, id int64) (*ops.User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM v_users WHERE id = $1 LIMIT 1`, id))
	if err != nil {
		return nil, fmt.Errorf("finding user by id: %w", err)
	}
	return u, nil
}

// CreateFromClaims inserts into users and reads the row back through
// v_users, as two statements with no transaction, like the original. It does
// not name is_admin: the column's default is false, and leaving it out is
// what lets app_user's INSERT privilege on that column be revoked.
func (s *PGUserStore) CreateFromClaims(ctx context.Context, n NewUser) (*ops.User, error) {
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO users (name, email, idp_user_id, username, picture_url)
		 VALUES ($1, $2, $3::text::uuid, $4, $5)
		 RETURNING id`,
		n.Name, n.Email, n.IDPUserID, n.Username, n.PictureURL).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("creating user from identity claims: %w", err)
	}
	u, err := s.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, fmt.Errorf("creating user from identity claims: user %d vanished after insert", id)
	}
	return u, nil
}

// SyncFromClaims updates users by id. The SET list is assembled from fixed
// column names only; every value is a parameter.
func (s *PGUserStore) SyncFromClaims(ctx context.Context, id int64, p ProfileSync) error {
	sets := []string{"username = $2", "picture_url = $3"}
	args := []any{id, p.Username, p.PictureURL}
	if p.Email != nil {
		args = append(args, *p.Email)
		sets = append(sets, fmt.Sprintf("email = $%d", len(args)))
	}
	if p.Name != nil {
		args = append(args, *p.Name)
		sets = append(sets, fmt.Sprintf("name = $%d", len(args)))
	}
	if _, err := s.pool.Exec(ctx, `UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...); err != nil {
		return fmt.Errorf("syncing user from identity claims: %w", err)
	}
	return nil
}

// RecordActiveDay inserts into user_active_days as the user, ignoring a row
// that is already there.
func (s *PGUserStore) RecordActiveDay(ctx context.Context, userID int64, day string) error {
	err := s.pool.WithRLS(ctx, db.User(userID), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO user_active_days (user_id, day) VALUES ($1, $2::text::date)
			 ON CONFLICT (user_id, day) DO NOTHING`, userID, day)
		return err
	})
	if err != nil {
		return fmt.Errorf("recording active day: %w", err)
	}
	return nil
}

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// v_users is a straight projection of users, which has no row-level
// security: every actor gets every row, email, is_admin and idp_user_id
// included. Who may see them is the operations' business.

// VUser is a v_users row.
type VUser struct {
	ID            int64
	Name          string
	Email         string
	IsAdmin       bool
	DeactivatedAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// IDPUserID is identity's subject (a uuid, as text), nil for rows that
	// predate identity sign-in.
	IDPUserID  *string
	Username   *string
	PictureURL *string
}

const vUserColumns = `id, name, email, is_admin, deactivated_at, created_at, updated_at, idp_user_id::text, username, picture_url`

func scanVUser(row pgx.Row) (VUser, error) {
	var u VUser
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.IsAdmin, &u.DeactivatedAt, &u.CreatedAt, &u.UpdatedAt,
		&u.IDPUserID, &u.Username, &u.PictureURL)
	u.DeactivatedAt, u.CreatedAt, u.UpdatedAt = utcPtr(u.DeactivatedAt), utc(u.CreatedAt), utc(u.UpdatedAt)
	return u, err
}

// userSortColumns is the allow-list of ORDER BY keys ListUsers offers
// (API.md section 1.6). Only a key found here ever reaches the statement.
var userSortColumns = map[string]string{
	"id":             "id",
	"name":           "name",
	"email":          "email",
	"username":       "username",
	"is_admin":       "is_admin",
	"created_at":     "created_at",
	"updated_at":     "updated_at",
	"deactivated_at": "deactivated_at",
}

// UserOrder is a caller-chosen ordering of ListUsers, made only by
// ParseUserOrder. The zero value adds no ORDER BY.
type UserOrder struct {
	column string
	desc   bool
}

// ParseUserOrder checks a sort key and direction against the allow-list.
// An empty key is "no order" (the direction is then ignored); an empty
// direction is ascending. It reports false for anything not on the list.
func ParseUserOrder(key, direction string) (UserOrder, bool) {
	if key == "" {
		return UserOrder{}, true
	}
	column, ok := userSortColumns[key]
	if !ok {
		return UserOrder{}, false
	}
	switch direction {
	case "", "asc":
		return UserOrder{column: column}, true
	case "desc":
		return UserOrder{column: column, desc: true}, true
	}
	return UserOrder{}, false
}

// ListUsers returns every user, deactivated ones included, with no limit.
// With the zero order there is no ORDER BY (the old query had none).
func ListUsers(ctx context.Context, q db.Querier, order UserOrder) ([]VUser, error) {
	sql := `SELECT ` + vUserColumns + ` FROM v_users`
	if order.column != "" {
		sql += ` ORDER BY ` + order.column
		if order.desc {
			sql += ` DESC`
		}
	}
	rows, err := q.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	out, err := collect(rows, scanVUser)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	return out, nil
}

// GetUser returns one user, deactivated or not, or nil when there is none.
func GetUser(ctx context.Context, q db.Querier, id int64) (*VUser, error) {
	u, err := scanVUser(q.QueryRow(ctx, `SELECT `+vUserColumns+` FROM v_users WHERE id = $1`, id))
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting user %d: %w", id, err)
	}
	return &u, nil
}

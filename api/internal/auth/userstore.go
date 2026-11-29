package auth

import (
	"context"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// UserStore is every database access this package makes. There are two
// implementations: PGUserStore (the real one) and MemoryUserStore (for
// tests, here and in packages that need a signed-in caller without a
// database).
//
// A lookup that finds nothing returns (nil, nil): "no such user" is an
// answer, not a failure.
type UserStore interface {
	// FindByIDPSubject returns the user whose idp_user_id is sub, the
	// subject of an identity token.
	FindByIDPSubject(ctx context.Context, sub string) (*ops.User, error)
	// FindByID returns the user with that id.
	FindByID(ctx context.Context, id int64) (*ops.User, error)
	// CreateFromClaims inserts the row for a first sign-in and returns it.
	// The new user is never an admin.
	CreateFromClaims(ctx context.Context, u NewUser) (*ops.User, error)
	// SyncFromClaims overwrites a returning user's profile columns from
	// identity.
	SyncFromClaims(ctx context.Context, id int64, p ProfileSync) error
	// RecordActiveDay notes that the user used the app on day
	// ("YYYY-MM-DD", UTC). Recording the same day twice is not an error.
	RecordActiveDay(ctx context.Context, userID int64, day string) error
}

// NewUser is the row written at a first sign-in
// (lib/db_actions/identity-login-flag.ts createUserFromIdp).
type NewUser struct {
	IDPUserID  string
	Email      string
	Name       string
	Username   *string
	PictureURL *string
}

// ProfileSync is what a returning user's sign-in overwrites
// (syncUserFromIdp). Username and PictureURL are ALWAYS written, so nil
// clears the column. Email and Name are written only when non-nil: the old
// code skipped an undefined email and an empty name.
type ProfileSync struct {
	Email      *string
	Name       *string
	Username   *string
	PictureURL *string
}

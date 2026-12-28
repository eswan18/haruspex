package notify

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// PGStore is the Postgres Store. It runs as app_user, so row-level security
// is in force.
//
// notification_preferences: SELECT is open to everyone (an author resolving
// an audience must see other members' opt-outs), and writes are allowed only
// for your own rows, so SetPreference runs as the reader whose token it is.
type PGStore struct {
	pool *db.Pool
}

var _ Store = (*PGStore)(nil)

// NewPGStore returns the Postgres store over the application pool.
func NewPGStore(pool *db.Pool) *PGStore { return &PGStore{pool: pool} }

// Chosen implements PreferenceStore. The anonymous pool is enough: the read
// policy is USING (true).
func (s *PGStore) Chosen(ctx context.Context, userIDs []int64, t Type) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT user_id, enabled FROM notification_preferences
		  WHERE notification_type = $1 AND user_id = ANY($2)`, string(t), userIDs)
	if err != nil {
		return nil, fmt.Errorf("querying notification preferences: %w", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var enabled bool
		if err := rows.Scan(&id, &enabled); err != nil {
			return nil, fmt.Errorf("scanning notification preference: %w", err)
		}
		out[id] = enabled
	}
	return out, rows.Err()
}

// UserChoices implements PreferenceStore.
func (s *PGStore) UserChoices(ctx context.Context, userID int64) (map[Type]bool, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT notification_type, enabled FROM notification_preferences WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("querying notification preferences: %w", err)
	}
	defer rows.Close()
	out := map[Type]bool{}
	for rows.Next() {
		var ty string
		var enabled bool
		if err := rows.Scan(&ty, &enabled); err != nil {
			return nil, fmt.Errorf("scanning notification preference: %w", err)
		}
		out[Type(ty)] = enabled
	}
	return out, rows.Err()
}

// SetPreference implements PreferenceStore: an upsert on (user_id,
// notification_type) that sets enabled and updated_at, run as that reader.
func (s *PGStore) SetPreference(ctx context.Context, userID int64, t Type, enabled bool) error {
	return s.pool.WithRLS(ctx, db.User(userID), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO notification_preferences (user_id, notification_type, enabled)
			 VALUES ($1, $2, $3)
			 ON CONFLICT (user_id, notification_type)
			 DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
			userID, string(t), enabled)
		return err
	})
}

// wantsSQL is the old notificationEnabled(): correlated, not joined, so a user
// with no row still appears and takes the registry default. $1 is the type and
// $2 the default.
const wantsSQL = `coalesce((
  SELECT np.enabled FROM notification_preferences np
  WHERE np.user_id = users.id AND np.notification_type = $%d
), $%d::boolean)`

func scanRecipients(rows pgx.Rows) ([]Recipient, error) {
	defer rows.Close()
	var out []Recipient
	for rows.Next() {
		var r Recipient
		if err := rows.Scan(&r.ID, &r.Email, &r.Name); err != nil {
			return nil, fmt.Errorf("scanning recipient: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PropAddedAudience implements AudienceStore.
func (s *PGStore) PropAddedAudience(ctx context.Context, authorID, competitionID int64) ([]Recipient, error) {
	var out []Recipient
	err := s.pool.WithRLS(ctx, db.User(authorID), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT users.id, users.email, users.name
FROM competition_members
JOIN users ON users.id = competition_members.user_id
WHERE competition_members.competition_id = $1
  AND users.deactivated_at IS NULL
  AND users.id != $2
  AND `+fmt.Sprintf(wantsSQL, 3, 4)+`
ORDER BY users.id`, competitionID, authorID, string(PropAdded), DefaultFor(PropAdded))
		if err != nil {
			return err
		}
		out, err = scanRecipients(rows)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("resolving new-prop audience: %w", err)
	}
	return out, nil
}

// AnnouncementAudience implements AudienceStore.
func (s *PGStore) AnnouncementAudience(ctx context.Context, adminID int64) ([]Recipient, error) {
	var out []Recipient
	err := s.pool.WithRLS(ctx, db.User(adminID), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT users.id, users.email, users.name
FROM users
WHERE users.deactivated_at IS NULL
  AND NOT users.is_test
  AND users.email != ''
  AND `+fmt.Sprintf(wantsSQL, 1, 2)+`
ORDER BY users.id`, string(Announcement), DefaultFor(Announcement))
		if err != nil {
			return err
		}
		out, err = scanRecipients(rows)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("resolving announcement audience: %w", err)
	}
	return out, nil
}

// AnnouncementAudienceSize implements AudienceStore. The old code counted
// the audience query's rows; this is the same query as a count.
func (s *PGStore) AnnouncementAudienceSize(ctx context.Context, adminID int64) (int, error) {
	var n int
	err := s.pool.WithRLS(ctx, db.User(adminID), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
SELECT count(*) FROM users
WHERE users.deactivated_at IS NULL
  AND NOT users.is_test
  AND users.email != ''
  AND `+fmt.Sprintf(wantsSQL, 1, 2), string(Announcement), DefaultFor(Announcement)).Scan(&n)
	})
	if err != nil {
		return 0, fmt.Errorf("counting announcement audience: %w", err)
	}
	return n, nil
}

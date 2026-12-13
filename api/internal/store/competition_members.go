package store

import (
	"context"
	"fmt"
	"time"

	"github.com/eswan18/haruspex/api/internal/db"
)

// CompetitionMember is a competition_members row.
type CompetitionMember struct {
	ID            int64
	CompetitionID int64
	UserID        int64
	// Role is "admin" or "forecaster" (a CHECK constraint).
	Role      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Membership is one of a user's memberships: which competition, which role.
type Membership struct {
	CompetitionID int64
	Role          string
}

// MemberRole returns userID's role in a competition, or nil when there is no
// membership row the current actor can see. Only members of a competition
// and site admins can see its rows at all.
func MemberRole(ctx context.Context, q db.Querier, competitionID, userID int64) (*string, error) {
	var role string
	err := q.QueryRow(ctx,
		`SELECT role FROM competition_members WHERE competition_id = $1 AND user_id = $2`,
		competitionID, userID).Scan(&role)
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting member role: %w", err)
	}
	return &role, nil
}

// MembershipsOfUser returns every membership of userID, in no particular
// order.
func MembershipsOfUser(ctx context.Context, q db.Querier, userID int64) ([]Membership, error) {
	rows, err := q.Query(ctx, `SELECT competition_id, role FROM competition_members WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing memberships: %w", err)
	}
	defer rows.Close()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.CompetitionID, &m.Role); err != nil {
			return nil, fmt.Errorf("listing memberships: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing memberships: %w", err)
	}
	return out, nil
}

// InsertCompetitionMember adds a member and returns the new row. The
// database refuses a public competition (trigger), an unknown competition
// or user (foreign keys), a duplicate (unique) and a role outside the two.
func InsertCompetitionMember(ctx context.Context, q db.Querier, competitionID, userID int64, role string) (CompetitionMember, error) {
	var m CompetitionMember
	err := q.QueryRow(ctx,
		`INSERT INTO competition_members (competition_id, user_id, role) VALUES ($1, $2, $3)
		 RETURNING id, competition_id, user_id, role, created_at, updated_at`,
		competitionID, userID, role,
	).Scan(&m.ID, &m.CompetitionID, &m.UserID, &m.Role, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return CompetitionMember{}, fmt.Errorf("inserting competition member: %w", err)
	}
	m.CreatedAt, m.UpdatedAt = utc(m.CreatedAt), utc(m.UpdatedAt)
	return m, nil
}

// membershipLockSpace is the first key of the advisory lock that
// LockCompetitionMembership takes; the competition's id is the second. It is
// "HRSP" in ASCII, so it can be recognised in pg_locks (classid). The
// two-key form of an advisory lock is a key space of its own, apart from the
// one-key form kysely's migration lock uses, and nothing else in the
// application takes an advisory lock.
const membershipLockSpace int32 = 0x48525350

// LockCompetitionMembership takes a transaction-scoped advisory lock on one
// competition's membership, waiting for any other transaction that holds it,
// and keeps it until this transaction ends. Every operation that can take
// an admin away from a competition (removing a member, changing a role)
// takes it before its first read of the competition's members, so two such
// operations on the same competition run one after the other and the second
// reads what the first wrote (DECISIONS.md, 84). It needs no table privilege and is not subject
// to row-level security; being transaction-scoped, it is safe behind a
// transaction-mode pooler.
func LockCompetitionMembership(ctx context.Context, q db.Querier, competitionID int64) error {
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int4, $2::int4)`, membershipLockSpace, competitionID); err != nil {
		return fmt.Errorf("locking competition membership: %w", err)
	}
	return nil
}

// CountCompetitionMembers counts the membership rows the current actor can
// see: zero for anyone who is not a member or a site admin.
func CountCompetitionMembers(ctx context.Context, q db.Querier, competitionID int64) (int64, error) {
	var n int64
	if err := q.QueryRow(ctx, `SELECT count(id) FROM competition_members WHERE competition_id = $1`, competitionID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting competition members: %w", err)
	}
	return n, nil
}

// HasOtherActiveAdmin reports whether a visible member other than userID has
// role "admin" and an account that is not deactivated: someone who could
// still run the competition if userID stopped being an admin.
func HasOtherActiveAdmin(ctx context.Context, q db.Querier, competitionID, userID int64) (bool, error) {
	var found bool
	err := q.QueryRow(ctx,
		`SELECT EXISTS (
			SELECT FROM competition_members m JOIN users u ON u.id = m.user_id
			WHERE m.competition_id = $1 AND m.user_id <> $2
			  AND m.role = 'admin' AND u.deactivated_at IS NULL)`,
		competitionID, userID).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("looking for another competition admin: %w", err)
	}
	return found, nil
}

// DeleteCompetitionMember removes a membership and returns how many rows
// went.
func DeleteCompetitionMember(ctx context.Context, q db.Querier, competitionID, userID int64) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM competition_members WHERE competition_id = $1 AND user_id = $2`, competitionID, userID)
	if err != nil {
		return 0, fmt.Errorf("deleting competition member: %w", err)
	}
	return tag.RowsAffected(), nil
}

// UpdateCompetitionMemberRole sets a member's role and updated_at and
// returns how many rows changed. updatedAt is the application's clock, as
// the old code used, not the database's.
func UpdateCompetitionMemberRole(ctx context.Context, q db.Querier, competitionID, userID int64, role string, updatedAt time.Time) (int64, error) {
	tag, err := q.Exec(ctx,
		`UPDATE competition_members SET role = $3, updated_at = $4 WHERE competition_id = $1 AND user_id = $2`,
		competitionID, userID, role, updatedAt)
	if err != nil {
		return 0, fmt.Errorf("updating member role: %w", err)
	}
	return tag.RowsAffected(), nil
}

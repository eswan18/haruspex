package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VCompetitionMember is a v_competition_members row: a membership with the
// competition's and the user's details. The view returns every member's
// email to anyone who can see the row; withholding it is the operation's job.
type VCompetitionMember struct {
	MembershipID         int64
	CompetitionID        int64
	UserID               int64
	Role                 string
	MembershipCreatedAt  time.Time
	MembershipUpdatedAt  time.Time
	CompetitionName      string
	CompetitionIsPrivate bool
	UserName             string
	UserEmail            *string
	UserUsername         *string
	UserPictureURL       *string
}

const vCompetitionMemberColumns = `membership_id, competition_id, user_id, role,
	membership_created_at, membership_updated_at, competition_name, competition_is_private,
	user_name, user_email, user_username, user_picture_url`

func scanVCompetitionMember(row pgx.Row) (VCompetitionMember, error) {
	var m VCompetitionMember
	err := row.Scan(&m.MembershipID, &m.CompetitionID, &m.UserID, &m.Role,
		&m.MembershipCreatedAt, &m.MembershipUpdatedAt, &m.CompetitionName, &m.CompetitionIsPrivate,
		&m.UserName, &m.UserEmail, &m.UserUsername, &m.UserPictureURL)
	if err != nil {
		return VCompetitionMember{}, err
	}
	m.MembershipCreatedAt, m.MembershipUpdatedAt = utc(m.MembershipCreatedAt), utc(m.MembershipUpdatedAt)
	return m, nil
}

// ListCompetitionMembers returns a competition's roster, admins first
// ("admin" sorts before "forecaster"), then by name. Empty for anyone who is
// neither a member nor a site admin, and for every public competition.
func ListCompetitionMembers(ctx context.Context, q db.Querier, competitionID int64) ([]VCompetitionMember, error) {
	rows, err := q.Query(ctx,
		`SELECT `+vCompetitionMemberColumns+` FROM v_competition_members
		 WHERE competition_id = $1 ORDER BY role ASC, user_name ASC`, competitionID)
	if err != nil {
		return nil, fmt.Errorf("listing competition members: %w", err)
	}
	out, err := collect(rows, scanVCompetitionMember)
	if err != nil {
		return nil, fmt.Errorf("listing competition members: %w", err)
	}
	return out, nil
}

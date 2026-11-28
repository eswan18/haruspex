package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.3 Competitions and members",
		Competition{}, CompetitionWithRole{}, CompetitionCreate{}, CompetitionUpdate{},
		CompetitionMember{}, VCompetitionMember{}, EligibleMember{}, MemberAdd{}, MemberRoleUpdate{})
}

// Competition is a competitions row.
type Competition struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// All three dates are null for a private competition, set for a public
	// one.
	ForecastsOpenDate  *time.Time `json:"forecasts_open_date"`
	ForecastsCloseDate *time.Time `json:"forecasts_close_date"`
	EndDate            *time.Time `json:"end_date"`
	IsPrivate          bool       `json:"is_private"`
	CreatedByUserID    *int64     `json:"created_by_user_id"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// CompetitionWithRole is a competition plus what the caller is in it.
type CompetitionWithRole struct {
	Competition
	// Role is the caller's membership role; null for non-members, for
	// anonymous, and for every public competition.
	Role *CompetitionRole `json:"role"`
	// CanAddProps is rules.CanCreateProps for the caller.
	CanAddProps bool `json:"can_add_props"`
}

// CompetitionCreate is the body of E4. Name is not validated on the server.
// The three dates tell absent from null: an absent date is left out of the
// INSERT so the column default applies, and forecasts_open_date defaults to
// the Unix epoch, so a private competition must send all three as null.
type CompetitionCreate struct {
	Name               string              `json:"name"`
	IsPrivate          bool                `json:"is_private,omitempty"`
	ForecastsOpenDate  Optional[time.Time] `json:"forecasts_open_date,omitempty"`
	ForecastsCloseDate Optional[time.Time] `json:"forecasts_close_date,omitempty"`
	EndDate            Optional[time.Time] `json:"end_date,omitempty"`
}

// CompetitionUpdate is the body of E5, with PATCH semantics: absent leaves
// the column alone, null sets it to NULL. is_private is deliberately not a
// member, so it is ignored when sent. A null name is not in the contract; it
// reaches the database as NULL and is refused there, as before.
type CompetitionUpdate struct {
	Name               Optional[string]    `json:"name,omitempty" ts:"nonnull"`
	ForecastsOpenDate  Optional[time.Time] `json:"forecasts_open_date,omitempty"`
	ForecastsCloseDate Optional[time.Time] `json:"forecasts_close_date,omitempty"`
	EndDate            Optional[time.Time] `json:"end_date,omitempty"`
}

// CompetitionMember is a competition_members row (E11's result).
type CompetitionMember struct {
	ID            int64           `json:"id"`
	CompetitionID int64           `json:"competition_id"`
	UserID        int64           `json:"user_id"`
	Role          CompetitionRole `json:"role"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// VCompetitionMember is a v_competition_members row (E7).
type VCompetitionMember struct {
	MembershipID         int64           `json:"membership_id"`
	CompetitionID        int64           `json:"competition_id"`
	UserID               int64           `json:"user_id"`
	Role                 CompetitionRole `json:"role"`
	MembershipCreatedAt  time.Time       `json:"membership_created_at"`
	MembershipUpdatedAt  time.Time       `json:"membership_updated_at"`
	CompetitionName      string          `json:"competition_name"`
	CompetitionIsPrivate bool            `json:"competition_is_private"`
	UserName             string          `json:"user_name"`
	// UserEmail is null on every row unless the caller is a site admin or an
	// admin of this competition.
	UserEmail      *string `json:"user_email"`
	UserUsername   *string `json:"user_username"`
	UserPictureURL *string `json:"user_picture_url"`
}

// EligibleMember is a user who could be added to a competition (E10).
type EligibleMember struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Username *string `json:"username"`
}

// MemberAdd is the body of E11. Role is not validated here: a value outside
// the enum is refused by the database.
type MemberAdd struct {
	UserID int64           `json:"user_id"`
	Role   CompetitionRole `json:"role"`
}

// MemberRoleUpdate is the body of E13. Role is not validated here either.
type MemberRoleUpdate struct {
	Role CompetitionRole `json:"role"`
}

func competitionFromRow(r store.Competition) Competition {
	return Competition{
		ID: r.ID, Name: r.Name,
		ForecastsOpenDate: r.ForecastsOpenDate, ForecastsCloseDate: r.ForecastsCloseDate, EndDate: r.EndDate,
		IsPrivate: r.IsPrivate, CreatedByUserID: r.CreatedByUserID, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func competitionMemberFromRow(r store.CompetitionMember) CompetitionMember {
	return CompetitionMember{
		ID: r.ID, CompetitionID: r.CompetitionID, UserID: r.UserID, Role: CompetitionRole(r.Role),
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func vCompetitionMemberFromRow(r store.VCompetitionMember) VCompetitionMember {
	return VCompetitionMember{
		MembershipID: r.MembershipID, CompetitionID: r.CompetitionID, UserID: r.UserID, Role: CompetitionRole(r.Role),
		MembershipCreatedAt: r.MembershipCreatedAt, MembershipUpdatedAt: r.MembershipUpdatedAt,
		CompetitionName: r.CompetitionName, CompetitionIsPrivate: r.CompetitionIsPrivate,
		UserName: r.UserName, UserEmail: r.UserEmail, UserUsername: r.UserUsername, UserPictureURL: r.UserPictureURL,
	}
}

// roleFromRow converts a stored role (nil for none) to the wire type.
func roleFromRow(role *string) *CompetitionRole {
	if role == nil {
		return nil
	}
	r := CompetitionRole(*role)
	return &r
}

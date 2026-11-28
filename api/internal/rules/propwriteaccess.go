package rules

// CompetitionRole is a member's role in a private competition.
type CompetitionRole string

const (
	// RoleNone is "no membership": a non-member, or anyone at all in a public
	// competition, which has no members. It is the zero value, standing in
	// for the old null role.
	RoleNone CompetitionRole = ""
	// RoleAdmin administers the competition.
	RoleAdmin CompetitionRole = "admin"
	// RoleForecaster may forecast and nothing more.
	RoleForecaster CompetitionRole = "forecaster"
)

// CanCreateProps says who may add a prop to a competition. Ported from
// lib/prop-write-access.ts.
//
// A private competition is its members' business: only its own admins, and
// being a site admin does not confer it. A public competition has no
// memberships (a trigger rejects them), so the role is ignored entirely and
// only a site admin may write.
//
// Personal props are outside this function: the owner only, with the
// personal-props flag on.
func CanCreateProps(isPrivate bool, role CompetitionRole, isSiteAdmin bool) bool {
	if isPrivate {
		return role == RoleAdmin
	}
	return isSiteAdmin
}

// CanResolveProp says who may resolve a prop, void it, overwrite or undo its
// resolution: the owner of a personal prop (ownerID is the prop's user_id,
// nil otherwise), an admin of its competition, or a site admin anywhere.
//
// The site-admin half differs from CanCreateProps on purpose: it matches the
// manage_resolutions policy, which admits a site admin everywhere.
func CanResolveProp(userID int64, ownerID *int64, role CompetitionRole, isSiteAdmin bool) bool {
	return isSiteAdmin || role == RoleAdmin || (ownerID != nil && *ownerID == userID)
}

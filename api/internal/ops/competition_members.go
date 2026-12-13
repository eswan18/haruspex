package ops

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/store"
)

// isCompetitionAdmin reports whether the caller's own membership role in the
// competition is admin. Site-admin status is not consulted.
func isCompetitionAdmin(ctx context.Context, tx pgx.Tx, competitionID, userID int64) (bool, error) {
	role, err := store.MemberRole(ctx, tx, competitionID, userID)
	if err != nil {
		return false, err
	}
	return role != nil && *role == string(RoleAdmin), nil
}

// ListCompetitionMembers returns a competition's roster, admins first then
// by name (E7, A/getCompetitionMembers). Anyone may call it, and row-level
// security decides: only members and site admins get rows. A non-member, an
// anonymous caller, an unknown id and a public competition all get an empty
// list, not an error. So does a private competition outside a bearer
// caller's member view, site admin or not.
//
// Every user_email is withheld unless the caller is a site admin or their
// own row in the result has role admin. That rule is applied here, after the
// query: the view itself returns the addresses to every member.
func (s *Service) ListCompetitionMembers(ctx context.Context, caller *Caller, competitionID int64) ([]VCompetitionMember, error) {
	const operation = "getCompetitionMembers"
	var rows []store.VCompetitionMember
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		rows, err = store.ListCompetitionMembers(ctx, tx, competitionID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve competition members", err)
	}
	canSeeEmails := caller.IsAdmin()
	if id, ok := caller.UserID(); ok && !canSeeEmails {
		for _, r := range rows {
			if r.UserID == id && r.Role == string(RoleAdmin) {
				canSeeEmails = true
				break
			}
		}
	}
	out := make([]VCompetitionMember, 0, len(rows))
	for _, r := range rows {
		m := vCompetitionMemberFromRow(r)
		if !canSeeEmails {
			m.UserEmail = nil
		}
		out = append(out, m)
	}
	return out, nil
}

// GetCurrentUserRole returns the caller's role in a competition, or nil
// (E8, A/getCurrentUserRole). nil for an anonymous caller (with no query),
// for a non-member including a site admin who is not one, and for everyone
// in a public competition. The member view is applied for uniformity; it
// cannot change the answer, because a competition it hides is one the caller
// has no membership in.
func (s *Service) GetCurrentUserRole(ctx context.Context, caller *Caller, competitionID int64) (*CompetitionRole, error) {
	const operation = "getCurrentUserRole"
	id, ok := caller.UserID()
	if !ok {
		return nil, nil
	}
	var role *string
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		role, err = store.MemberRole(ctx, tx, competitionID, id)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve user role", err)
	}
	return roleFromRow(role), nil
}

// GetMemberCount counts a competition's members as the caller can see them
// (E9, A/getMemberCount): zero for anyone who cannot see the roster, and for
// every public competition. Zero too for a private competition outside a
// bearer caller's member view, site admin or not.
func (s *Service) GetMemberCount(ctx context.Context, caller *Caller, competitionID int64) (int64, error) {
	const operation = "getMemberCount"
	var count int64
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		count, err = store.CountCompetitionMembers(ctx, tx, competitionID)
		return err
	})
	if err != nil {
		return 0, s.failure(ctx, operation, "Failed to get member count", err)
	}
	return count, nil
}

// ListEligibleMembers returns every active user who is not already a member
// of the competition, by name (E10, A/getEligibleMembers). The caller must
// be a site admin or a member-admin of this competition. There is no limit:
// it is the whole active directory.
//
// TRAP, reproduced: a site admin asking about a competition that does not
// exist gets every active user (nobody is a member of nothing). A private
// competition outside a bearer site admin's member view therefore answers
// with every active user too, its own members included: taking them out
// would reveal who they are.
func (s *Service) ListEligibleMembers(ctx context.Context, caller *Caller, competitionID int64) ([]EligibleMember, error) {
	const operation = "getEligibleMembers"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in")
	}
	var rows []store.UserName
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		if !caller.IsAdmin() {
			admin, err := isCompetitionAdmin(ctx, tx, competitionID, caller.User.ID)
			if err != nil {
				return err
			}
			if !admin {
				return Unauthorized("Only competition admins can view eligible members")
			}
		}
		rows, err = store.ListUsersNotInCompetition(ctx, tx, competitionID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch eligible users", err)
	}
	out := make([]EligibleMember, 0, len(rows))
	for _, r := range rows {
		out = append(out, EligibleMember{ID: r.ID, Name: r.Name, Username: r.Username})
	}
	return out, nil
}

// AddCompetitionMember adds a user to a competition and returns the new row
// (E11, A/addCompetitionMemberById). The caller must be a site admin or a
// member-admin of this competition. One transaction.
//
// The role is not validated; neither is the competition. A role outside the
// enum, a competition that does not exist (foreign key) and a public
// competition (trigger) are all refused by the database and come back as the
// generic DATABASE_ERROR.
//
// A private competition outside a bearer caller's member view is treated as
// one that does not exist (competitionInView): a site admin's token gets
// NOT_FOUND for an unknown user and otherwise that DATABASE_ERROR, never
// "already a member", and no row is written.
//
// It takes no membership lock (store.LockCompetitionMembership): an add
// cannot leave a competition without an admin, and an add racing a removal
// of its caller ends as if the add had come first.
//
// After the commit the added user is told, if the competition is private and
// they have not turned that mail off. The notification runs after this
// method returns (Wait waits for it) and cannot fail the add.
func (s *Service) AddCompetitionMember(ctx context.Context, caller *Caller, competitionID int64, in MemberAdd) (*CompetitionMember, error) {
	const operation = "addCompetitionMemberById"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in")
	}
	var (
		inserted    store.CompetitionMember
		added       *store.UserContact
		competition *store.Competition
	)
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		if !caller.IsAdmin() {
			admin, err := isCompetitionAdmin(ctx, tx, competitionID, caller.User.ID)
			if err != nil {
				return err
			}
			if !admin {
				return Unauthorized("Only competition admins can add members")
			}
		}
		if added, err = store.GetActiveUserContact(ctx, tx, in.UserID); err != nil {
			return err
		}
		if added == nil {
			return NotFound("No active user found with that ID")
		}
		existing, err := store.MemberRole(ctx, tx, competitionID, in.UserID)
		if err != nil {
			return err
		}
		if existing != nil {
			return Validation("User is already a member of this competition")
		}
		if inserted, err = store.InsertCompetitionMember(ctx, tx, competitionID, in.UserID, string(in.Role)); err != nil {
			return err
		}
		competition, err = store.GetCompetition(ctx, tx, competitionID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to add member", err)
	}

	if competition != nil && competition.IsPrivate && s.notifier != nil {
		notice := notify.MemberAddedNotice{Added: notify.Recipient{ID: added.ID, Email: added.Email, Name: added.Name}}
		notice.Competition.ID = competitionID
		notice.Competition.Name = competition.Name
		notice.Competition.Private = competition.IsPrivate
		s.after(ctx, "competition.member_added", func(ctx context.Context) {
			s.notifier.MemberAdded(ctx, notice)
		})
	}

	member := competitionMemberFromRow(inserted)
	return &member, nil
}

// RemoveCompetitionMember removes a member (E12, A/removeCompetitionMember).
// The caller's OWN membership role in this competition must be admin.
//
// TRAPS, both reproduced: being a site admin does not count (contrast
// AddCompetitionMember). And the last-admin guard covers only self-removal:
// an admin may remove any other admin, even the only other one. An admin whose
// account is deactivated does not count as one who is left, here and in
// UpdateMemberRole (DECISIONS.md, 86).
//
// The removed member's forecasts are untouched and nobody is notified.
//
// The competition's membership is locked (store.LockCompetitionMembership)
// before anything about it is read, so two admins acting at once are taken
// one after the other: of two admins who both leave, the second is refused
// as the last, and of two who remove each other, the second is no longer an
// admin (DECISIONS.md, 84).
//
// The member view is applied first; a competition it hides is one the caller
// has no membership in, so the answer was and is "Only competition admins can
// remove members", as for an unknown id.
func (s *Service) RemoveCompetitionMember(ctx context.Context, caller *Caller, competitionID, userID int64) error {
	const operation = "removeCompetitionMember"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		// Before the caller's own role is read: the last-admin guard and the
		// caller's authority both depend on who the admins are, which another
		// admin may be changing at this moment.
		if err := store.LockCompetitionMembership(ctx, tx, competitionID); err != nil {
			return err
		}
		admin, err := isCompetitionAdmin(ctx, tx, competitionID, caller.User.ID)
		if err != nil {
			return err
		}
		if !admin {
			return Unauthorized("Only competition admins can remove members")
		}
		if userID == caller.User.ID {
			another, err := store.HasOtherActiveAdmin(ctx, tx, competitionID, userID)
			if err != nil {
				return err
			}
			if !another {
				return Validation("Cannot remove the last admin from a competition")
			}
		}
		deleted, err := store.DeleteCompetitionMember(ctx, tx, competitionID, userID)
		if err != nil {
			return err
		}
		if deleted == 0 {
			return NotFound("Member not found in this competition")
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to remove member", err)
	}
	return nil
}

// UpdateMemberRole changes a member's role (E13, A/updateMemberRole). As
// with removal, the caller's own membership role must be admin and site-admin
// status is irrelevant. Demoting the last admin is refused. The new role is
// not validated: a value outside the enum is refused by the database.
// updated_at is set from the application's clock. The member view is applied
// first, as in RemoveCompetitionMember, with the same (unchanged) answer,
// and the membership is locked as there.
func (s *Service) UpdateMemberRole(ctx context.Context, caller *Caller, competitionID, userID int64, in MemberRoleUpdate) error {
	const operation = "updateMemberRole"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		competitionID, err := competitionInView(ctx, tx, caller, competitionID)
		if err != nil {
			return err
		}
		// Before the caller's own role is read: the last-admin guard and the
		// caller's authority both depend on who the admins are, which another
		// admin may be changing at this moment.
		if err := store.LockCompetitionMembership(ctx, tx, competitionID); err != nil {
			return err
		}
		admin, err := isCompetitionAdmin(ctx, tx, competitionID, caller.User.ID)
		if err != nil {
			return err
		}
		if !admin {
			return Unauthorized("Only competition admins can update roles")
		}
		target, err := store.MemberRole(ctx, tx, competitionID, userID)
		if err != nil {
			return err
		}
		if target == nil {
			return NotFound("Member not found in this competition")
		}
		if *target == string(RoleAdmin) && in.Role != RoleAdmin {
			another, err := store.HasOtherActiveAdmin(ctx, tx, competitionID, userID)
			if err != nil {
				return err
			}
			if !another {
				return Validation("Cannot demote the last admin")
			}
		}
		// The row count is not checked, as before: the target was just read
		// in this transaction.
		_, err = store.UpdateCompetitionMemberRole(ctx, tx, competitionID, userID, string(in.Role), s.now())
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to update role", err)
	}
	return nil
}

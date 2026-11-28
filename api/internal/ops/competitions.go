package ops

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// validateCompetitionDates is the old function of the same name. It runs
// only when all three dates are present: a missing one skips it entirely,
// and the CHECK constraints are then the only judge (operations.md 6.3
// item 25). Equal dates are refused.
func validateCompetitionDates(open, closeDate, end *time.Time) *Error {
	if open == nil || closeDate == nil || end == nil {
		return nil
	}
	if !open.Before(*closeDate) {
		return Validation("Open date must be before close date")
	}
	if !closeDate.Before(*end) {
		return Validation("Close date must be before end date")
	}
	return nil
}

// rolesByCompetition loads the caller's memberships as a lookup. Empty for
// an anonymous caller, with no query.
func rolesByCompetition(ctx context.Context, tx pgx.Tx, caller *Caller) (map[int64]string, error) {
	roles := map[int64]string{}
	id, ok := caller.UserID()
	if !ok {
		return roles, nil
	}
	memberships, err := store.MembershipsOfUser(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	for _, m := range memberships {
		roles[m.CompetitionID] = m.Role
	}
	return roles, nil
}

func roleIn(roles map[int64]string, competitionID int64) rules.CompetitionRole {
	return rules.CompetitionRole(roles[competitionID]) // "" is rules.RoleNone
}

// ListCompetitions returns the competitions the caller can see, each with
// their role and whether they may add props, by name descending (E1,
// C/listCompetitions).
//
// Anyone may call it; an anonymous caller gets the public competitions. It
// reads in the caller's view: a bearer caller (the member view) does not get
// private competitions they are not a member of, even as a site admin.
func (s *Service) ListCompetitions(ctx context.Context, caller *Caller) ([]CompetitionWithRole, error) {
	const operation = "listCompetitions"
	var competitions []store.Competition
	var roles map[int64]string
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if competitions, err = store.ListCompetitions(ctx, tx, visibility(caller), store.CompetitionsByNameDesc); err != nil {
			return err
		}
		roles, err = rolesByCompetition(ctx, tx, caller)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve competitions", err)
	}
	out := make([]CompetitionWithRole, 0, len(competitions))
	for _, c := range competitions {
		var role *CompetitionRole
		if r, ok := roles[c.ID]; ok {
			role = roleFromRow(&r)
		}
		out = append(out, CompetitionWithRole{
			Competition: competitionFromRow(c),
			Role:        role,
			CanAddProps: rules.CanCreateProps(c.IsPrivate, roleIn(roles, c.ID), caller.IsAdmin()),
		})
	}
	return out, nil
}

// ListWritableCompetitions returns the competitions the caller could add a
// prop to, in no particular order (E2, A/getWritableCompetitions): private
// ones they administer, plus every public one if they are a site admin. It
// reads in the caller's view like ListCompetitions. (The rule already kept a
// site admin's unjoined private competitions out: writing there takes a
// membership.)
func (s *Service) ListWritableCompetitions(ctx context.Context, caller *Caller) ([]Competition, error) {
	const operation = "listWritableCompetitions"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in")
	}
	var competitions []store.Competition
	var roles map[int64]string
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if competitions, err = store.ListCompetitions(ctx, tx, visibility(caller), store.CompetitionsUnordered); err != nil {
			return err
		}
		roles, err = rolesByCompetition(ctx, tx, caller)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve competitions", err)
	}
	out := []Competition{}
	for _, c := range competitions {
		if rules.CanCreateProps(c.IsPrivate, roleIn(roles, c.ID), caller.IsAdmin()) {
			out = append(out, competitionFromRow(c))
		}
	}
	return out, nil
}

// GetCompetition returns one competition (E3, A/getCompetitionById). Anyone
// may call it. A competition row-level security hides (private, and the
// caller is neither a member nor a site admin) is NOT_FOUND, exactly like
// one that does not exist. So is a private competition outside a bearer
// caller's member view, site admin or not.
func (s *Service) GetCompetition(ctx context.Context, caller *Caller, id int64) (*Competition, error) {
	const operation = "getCompetitionById"
	var row *store.Competition
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		id, err := competitionInView(ctx, tx, caller, id)
		if err != nil {
			return err
		}
		row, err = store.GetCompetition(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve competition", err)
	}
	if row == nil {
		return nil, NotFound("Competition not found")
	}
	c := competitionFromRow(*row)
	return &c, nil
}

// CreateCompetition creates a competition (E4, A/createCompetition). Site
// admins only. The new id is not returned; the old operation did not return
// it.
//
// The member view does not restrict it: creating is not scoped to an
// existing competition, so there is nothing for the view to hide. A site
// admin's bearer token may create a public or a private competition, as
// their session may; of a private one they become a member, so it is in
// their view from then on.
//
// created_by_user_id is always the caller. For a private competition the
// caller also becomes its admin member, in the same transaction.
//
// TRAP: only the order of three present dates is validated here. A public
// competition missing a date, a private one given dates, and a private one
// whose dates were left out instead of sent as null all pass validation and
// are refused by the CHECK constraints, as the generic DATABASE_ERROR.
func (s *Service) CreateCompetition(ctx context.Context, caller *Caller, in CompetitionCreate) error {
	const operation = "createCompetition"
	const failed = "Failed to create competition"
	if !caller.IsAdmin() {
		return Unauthorized("Only admins can create competitions")
	}
	if refusal := validateCompetitionDates(in.ForecastsOpenDate.Ptr(), in.ForecastsCloseDate.Ptr(), in.EndDate.Ptr()); refusal != nil {
		return refusal
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		id, err := store.InsertCompetition(ctx, tx, store.CompetitionInsert{
			Name:               in.Name,
			IsPrivate:          in.IsPrivate,
			CreatedByUserID:    caller.User.ID,
			ForecastsOpenDate:  in.ForecastsOpenDate.column(),
			ForecastsCloseDate: in.ForecastsCloseDate.column(),
			EndDate:            in.EndDate.column(),
		})
		if err != nil {
			return err
		}
		if in.IsPrivate {
			if _, err := store.InsertCompetitionMember(ctx, tx, id, caller.User.ID, string(RoleAdmin)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, failed, err)
	}
	return nil
}

// UpdateCompetition changes a competition's name or dates (E5,
// A/updateCompetition). A site admin may update any competition; anyone else
// only a private competition in which they are a member with role admin.
// Everything runs in one transaction that a refusal rolls back.
//
// TRAPS, all reproduced: a non-admin gets "Only admins can update
// competitions" for a public competition and for one that does not exist,
// where a site admin gets NOT_FOUND. Dates are validated only when the body
// has a date member, against the existing row with the new values laid over
// it, and only when all three results are non-null; so giving a private
// competition a date, or nulling a public one's, reaches the CHECK
// constraints and comes back as the generic DATABASE_ERROR. A body with no
// recognised member is that same DATABASE_ERROR (the old empty SET).
//
// A competition outside a bearer caller's member view answers as an unknown
// id does in every one of those branches, and is not changed: see
// competitionInView.
func (s *Service) UpdateCompetition(ctx context.Context, caller *Caller, id int64, in CompetitionUpdate) error {
	const operation = "updateCompetition"
	const failed = "Failed to update competition"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		id, err := competitionInView(ctx, tx, caller, id)
		if err != nil {
			return err
		}
		if !caller.IsAdmin() {
			role, err := store.MemberRole(ctx, tx, id, caller.User.ID)
			if err != nil {
				return err
			}
			competition, err := store.GetCompetition(ctx, tx, id)
			if err != nil {
				return err
			}
			if competition == nil || !competition.IsPrivate || role == nil || *role != string(RoleAdmin) {
				return Unauthorized("Only admins can update competitions")
			}
		}

		if in.ForecastsOpenDate.Set || in.ForecastsCloseDate.Set || in.EndDate.Set {
			existing, err := store.GetCompetition(ctx, tx, id)
			if err != nil {
				return err
			}
			if existing == nil {
				return NotFound("Competition not found")
			}
			overlay := func(o Optional[time.Time], current *time.Time) *time.Time {
				if o.Set {
					return o.Ptr() // an explicit null overlays as null
				}
				return current
			}
			if refusal := validateCompetitionDates(
				overlay(in.ForecastsOpenDate, existing.ForecastsOpenDate),
				overlay(in.ForecastsCloseDate, existing.ForecastsCloseDate),
				overlay(in.EndDate, existing.EndDate),
			); refusal != nil {
				return refusal
			}
		}

		updated, err := store.UpdateCompetition(ctx, tx, id, store.CompetitionUpdate{
			Name:               in.Name.column(),
			ForecastsOpenDate:  in.ForecastsOpenDate.column(),
			ForecastsCloseDate: in.ForecastsCloseDate.column(),
			EndDate:            in.EndDate.column(),
		})
		if err != nil {
			return err // includes store.ErrNoColumns: the old empty SET
		}
		if updated == 0 {
			return NotFound("Competition not found")
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, failed, err)
	}
	return nil
}

// DeleteCompetition deletes a competition that has no props (E6,
// A/deleteCompetition). Site admins only: a private competition's own admin
// is refused here although row-level security would let them. Memberships go
// with it.
//
// The count and the delete are two separate transactions, as before; a prop
// added between them is caught by the foreign key and reported as the
// generic DATABASE_ERROR.
//
// A site admin's bearer token deletes only what its member view shows: public
// competitions and private ones the admin belongs to. One outside the view is
// NOT_FOUND "Competition not found", as an unknown id is, whether or not it
// has props (the count is not revealed). The view is checked in each of the
// two transactions.
func (s *Service) DeleteCompetition(ctx context.Context, caller *Caller, id int64) error {
	const operation = "deleteCompetition"
	const failed = "Failed to delete competition"
	if !caller.IsAdmin() {
		return Unauthorized("Only admins can delete competitions")
	}
	var props int64
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		id, err := competitionInView(ctx, tx, caller, id)
		if err != nil {
			return err
		}
		props, err = store.CountPropsInCompetition(ctx, tx, id)
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, failed, err)
	}
	if props > 0 {
		noun := "props"
		if props == 1 {
			noun = "prop"
		}
		return Validation(fmt.Sprintf("This competition still has %d %s. Delete or move them first.", props, noun))
	}
	var deleted int64
	err = s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		id, err := competitionInView(ctx, tx, caller, id)
		if err != nil {
			return err
		}
		deleted, err = store.DeleteCompetition(ctx, tx, id)
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, failed, err)
	}
	if deleted == 0 {
		return NotFound("Competition not found")
	}
	return nil
}

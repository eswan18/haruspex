package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// resolveRefusal is the old function of the same name: why the caller may
// not resolve, unresolve or delete a resolution of the prop, or nil if they
// may (rules.CanResolveProp: the owner of a personal prop, an admin of its
// competition, a site admin). The write policy refuses regardless; asking
// first gives a reason where a refused insert would be a database error and
// a refused delete a silent success. verb is "resolve" or "unresolve".
func resolveRefusal(ctx context.Context, tx pgx.Tx, caller *Caller, ownerID, competitionID *int64, verb string) error {
	role := rules.RoleNone
	if competitionID != nil {
		stored, err := store.MemberRole(ctx, tx, *competitionID, caller.User.ID)
		if err != nil {
			return err
		}
		if stored != nil {
			role = rules.CompetitionRole(*stored)
		}
	}
	if rules.CanResolveProp(caller.User.ID, ownerID, role, caller.IsAdmin()) {
		return nil
	}
	return Unauthorized("Only the prop's owner, a competition admin or a site admin can " + verb + " it")
}

// ResolveProp records a prop's outcome, or voids it (E27, A/resolveProp,
// C/resolveProp). One transaction: a refused resolution leaves nothing
// behind.
//
// A yes/no prop takes in.Resolution and no outcomes; a choice prop takes
// in.Outcomes (one per option) and no resolution, and its header row holds
// NULL; a void (any kind) takes neither and is scored for nobody.
//
// The prop is read before anything is written, in the caller's view: for a
// bearer caller (the member view) a prop they are not part of is "Proposition
// not found" even if they are a site admin, as the old agent tool read
// before writing.
//
// Overwriting (in.Overwrite, required once any resolution or void exists)
// updates the row in place. If it does NOT switch between a void and an
// answer, the original resolver stays, and the notes are left alone when the
// member is absent, cleared when null, replaced when a string. If it DOES
// switch, it is a new settlement: the notes become the supplied ones or
// NULL, and the resolver becomes the caller. A choice prop's outcome rows are
// always deleted and, unless voiding, rewritten.
//
// TRAPS: deadlines are not checked, so a prop can be settled while still
// open. "already has a resolution" is a VALIDATION_ERROR and a void counts.
func (s *Service) ResolveProp(ctx context.Context, caller *Caller, propID int64, in ResolveRequest) error {
	const operation = "resolveProp"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to resolve propositions")
	}
	if in.Voided.Invalid {
		return Validation("voided must be true or false")
	}
	voided := in.Voided.Value
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		prop, err := store.GetProp(ctx, tx, visibility(caller), propID)
		if err != nil {
			return err
		}
		if prop == nil {
			return NotFound("Proposition not found")
		}
		if err := resolveRefusal(ctx, tx, caller, prop.PropUserID, prop.CompetitionID, "resolve"); err != nil {
			return err
		}

		kind := rules.PropKind(prop.PropKind)
		choice := rules.IsChoiceKind(kind)
		shape := rules.ResolutionShape{Voided: voided, HasResolution: in.Resolution != nil, HasOutcomes: in.Outcomes != nil}
		if err := rules.ValidateResolutionShape(kind, shape); err != nil {
			var invalid *rules.ValidationError
			if errors.As(err, &invalid) {
				return Validation(invalid.Message)
			}
			return err
		}
		if choice && !voided {
			optionIDs, err := store.PropOptionIDs(ctx, tx, propID)
			if err != nil {
				return err
			}
			outcomes := make([]rules.OptionOutcome, len(in.Outcomes))
			for i, o := range in.Outcomes {
				outcomes[i] = rules.OptionOutcome{OptionID: o.OptionID, Outcome: o.Outcome}
			}
			if problems := rules.ValidateChoiceOutcomes(kind, optionIDs, outcomes); len(problems) > 0 {
				return Validation(strings.Join(problems, "; "))
			}
		}

		existing, err := store.GetResolutionOfProp(ctx, tx, propID)
		if err != nil {
			return err
		}
		if existing != nil && !in.Overwrite {
			return Validation(fmt.Sprintf("Proposition %d already has a resolution", propID)).WithCause(ErrAlreadyResolved)
		}

		// A choice prop's outcome is in the option rows and a void has none.
		var header *bool
		if !choice && !voided {
			header = in.Resolution
		}
		var resolutionID int64
		if existing != nil {
			overwrite := store.ResolutionOverwrite{Resolution: header, Voided: voided, Notes: in.Notes.column()}
			if existing.Voided != voided {
				// Switching between a void and an answer is a new
				// settlement: the old notes explain the wrong thing.
				overwrite.Notes = store.Column[string]{Set: true, Value: in.Notes.Ptr()}
				overwrite.UserID = store.Column[int64]{Set: true, Value: &caller.User.ID}
			}
			if resolutionID, err = store.UpdateResolutionOfProp(ctx, tx, propID, overwrite); err != nil {
				return err
			}
		} else {
			if resolutionID, err = store.InsertResolution(ctx, tx, propID, header, voided, caller.User.ID, in.Notes.Ptr()); err != nil {
				return err
			}
		}

		if choice {
			// Overwriting replaces the whole set; a void keeps none (the
			// database checks that at commit).
			if err := store.DeleteResolutionOptions(ctx, tx, resolutionID); err != nil {
				return err
			}
			if !voided {
				outcomes := make([]store.OptionOutcome, len(in.Outcomes))
				for i, o := range in.Outcomes {
					outcomes[i] = store.OptionOutcome{OptionID: o.OptionID, Outcome: o.Outcome}
				}
				return store.InsertResolutionOptions(ctx, tx, resolutionID, propID, outcomes)
			}
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to resolve prop", err)
	}
	return nil
}

// UnresolveProp removes a prop's resolution, answer or void alike; its
// option rows go with it (E28, A/unresolveProp). The same people who may
// resolve may unresolve. Like ResolveProp it reads the prop in the caller's
// view first: for a bearer caller a prop outside the member view is
// "Proposition not found", as an unknown one is. A prop with nothing to
// remove is NOT_FOUND "Proposition N has no resolution".
func (s *Service) UnresolveProp(ctx context.Context, caller *Caller, propID int64) error {
	const operation = "unresolveProp"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to unresolve propositions")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		prop, err := store.GetProp(ctx, tx, visibility(caller), propID)
		if err != nil {
			return err
		}
		if prop == nil {
			return NotFound("Proposition not found")
		}
		if err := resolveRefusal(ctx, tx, caller, prop.PropUserID, prop.CompetitionID, "unresolve"); err != nil {
			return err
		}
		deleted, err := store.DeleteResolutionOfProp(ctx, tx, propID)
		if err != nil {
			return err
		}
		if deleted == 0 {
			return NotFound(fmt.Sprintf("Proposition %d has no resolution", propID))
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to unresolve prop", err)
	}
	return nil
}

// DeleteResolution removes a resolution by its own id (E29,
// A/deleteResolution). The prop is found through the base tables, not the
// view. For a bearer caller that prop must then be in the member view, or
// the answer is "Resolution not found", as for an unknown id.
//
// TRAP: the refusal says "unresolve", as E28's does.
func (s *Service) DeleteResolution(ctx context.Context, caller *Caller, resolutionID int64) error {
	const operation = "deleteResolution"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to delete resolutions")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		prop, err := store.GetPropOfResolution(ctx, tx, resolutionID)
		if err != nil {
			return err
		}
		if prop == nil {
			return NotFound("Resolution not found")
		}
		visible, err := propInView(ctx, tx, caller, prop.PropID)
		if err != nil {
			return err
		}
		if !visible {
			return NotFound("Resolution not found")
		}
		if err := resolveRefusal(ctx, tx, caller, prop.PropUserID, prop.CompetitionID, "unresolve"); err != nil {
			return err
		}
		deleted, err := store.DeleteResolution(ctx, tx, resolutionID)
		if err != nil {
			return err
		}
		if deleted == 0 {
			return NotFound("Resolution not found")
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to delete resolution", err)
	}
	return nil
}

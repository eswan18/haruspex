package ops

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// propOptionsTextUnique is the deferred unique constraint on (prop_id, text).
const propOptionsTextUnique = "prop_options_prop_text_unique"

// UpdatePropOptions renames a choice prop's options (E19,
// A/updatePropOptions). The option set is frozen once the prop exists, so
// the given ids must be exactly the prop's option ids: nothing added,
// removed or repeated. Only the labels change (stored trimmed); ids and
// positions stay. One transaction.
//
// The caller must be signed in; row-level security decides the rest. A prop
// the caller cannot see (for a bearer caller, any prop outside the member
// view), a binary prop and an unknown prop are all
// "Proposition not found or has no options"; options the caller can see but
// not write are "Proposition not found or you cannot edit it".
//
// The updates are issued one option at a time in the order given, and the
// (prop_id, text) uniqueness is checked only at commit, so swapping or
// rotating labels in one call works. A duplicate that survives to the commit
// is "Options must be unique", matched on the constraint's name.
func (s *Service) UpdatePropOptions(ctx context.Context, caller *Caller, propID int64, in PropOptionsUpdate) error {
	const operation = "updatePropOptions"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to edit propositions")
	}
	texts := make([]string, len(in.Options))
	givenIDs := make([]int64, len(in.Options))
	for i, o := range in.Options {
		texts[i], givenIDs[i] = o.Text, o.ID
	}
	if labelErrors := rules.ValidateOptionLabels(texts); len(labelErrors) > 0 {
		return ValidationFields("Please fix the validation errors", map[string][]string{"options": labelErrors})
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		visible, err := propInView(ctx, tx, caller, propID)
		if err != nil {
			return err
		}
		if !visible {
			return NotFound("Proposition not found or has no options")
		}
		existingIDs, err := store.PropOptionIDs(ctx, tx, propID)
		if err != nil {
			return err
		}
		if len(existingIDs) == 0 {
			return NotFound("Proposition not found or has no options")
		}
		slices.Sort(existingIDs)
		slices.Sort(givenIDs)
		if !slices.Equal(existingIDs, givenIDs) {
			return Validation("Options cannot be added or removed; only their labels can change")
		}
		for _, o := range in.Options {
			updated, err := store.UpdatePropOptionText(ctx, tx, propID, o.ID, rules.TrimText(o.Text))
			if err != nil {
				return err
			}
			// Seeing the options does not prove the caller may write them.
			if updated == 0 {
				return NotFound("Proposition not found or you cannot edit it")
			}
		}
		return nil
	})
	if err != nil {
		if v, ok := db.AsViolation(err); ok && v.Constraint == propOptionsTextUnique {
			return Validation("Options must be unique")
		}
		return s.failure(ctx, operation, "Failed to update options", err)
	}
	return nil
}

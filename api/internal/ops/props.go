package ops

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// personalPropsFlag is the feature flag that gates personal props.
const personalPropsFlag = "personal-props"

// msgSignedOut is what the old proxy answered a signed-out write with,
// before any operation ran. The three operations that had no check of their
// own (E18, E21, E22) refuse an anonymous caller with it.
const msgSignedOut = "You've been signed out. Sign in again to send this."

// errPropNotInView stops a write to a prop outside the caller's member view
// where the old code let the database refuse an unknown prop. It is not an
// *Error on purpose: failure turns it into the operation's generic
// DATABASE_ERROR, which is what an unknown prop answers.
var errPropNotInView = errors.New("ops: the prop is not in the caller's member view")

// noSuchPropID is an id no prop has (ids are generated from 1). See
// UpdateProp.
const noSuchPropID int64 = -1

// propInView reports whether a prop-scoped write may go ahead in the
// caller's view. In the rls view (browser sessions) it is always true and
// asks nothing: row-level security alone decides, as before. In the member
// view (bearer callers) the prop must be one store.GetProp returns in that
// view; a site admin's token is thereby held to what they are part of. Each
// write decides for itself what "not in view" answers: whatever it already
// answers for a prop that does not exist.
func propInView(ctx context.Context, tx pgx.Tx, caller *Caller, propID int64) (bool, error) {
	vis := visibility(caller)
	if !vis.MemberView {
		return true, nil
	}
	prop, err := store.GetProp(ctx, tx, vis, propID)
	if err != nil {
		return false, err
	}
	return prop != nil, nil
}

// idFilter turns a list of "an id or null" into the store's filter. An empty
// list filters nothing.
func idFilter(ids []NullableID) store.IDFilter {
	var f store.IDFilter
	for _, id := range ids {
		if id.Null {
			f.Null = true
		} else {
			f.IDs = append(f.IDs, id.ID)
		}
	}
	return f
}

// attachOptions is the old lib/attach-options.ts: for the choice props
// among refs it loads the options, the community averages (none for a
// prop whose forecasts are held back from the actor) and userID's own probabilities, and
// groups them by prop. Binary props get no entry. With no choice prop it
// runs no query.
func attachOptions(ctx context.Context, tx pgx.Tx, refs []rules.PropRef, userID *int64) (map[int64][]rules.PropOptionSummary, error) {
	propIDs := rules.ChoicePropIDs(refs)
	if len(propIDs) == 0 {
		return map[int64][]rules.PropOptionSummary{}, nil
	}
	optionRows, err := store.ListPropOptions(ctx, tx, propIDs)
	if err != nil {
		return nil, err
	}
	averageRows, err := store.OptionAverages(ctx, tx, propIDs)
	if err != nil {
		return nil, err
	}
	var mineRows []store.OptionValue
	if userID != nil {
		if mineRows, err = store.UserOptionProbabilities(ctx, tx, propIDs, *userID); err != nil {
			return nil, err
		}
	}
	options := make([]rules.PropOptionRow, 0, len(optionRows))
	for _, o := range optionRows {
		options = append(options, rules.PropOptionRow{OptionID: o.OptionID, PropID: o.PropID, Text: o.Text, Position: o.Position, Outcome: o.Outcome})
	}
	averages := make([]rules.OptionAverage, 0, len(averageRows))
	for _, a := range averageRows {
		averages = append(averages, rules.OptionAverage{OptionID: a.OptionID, CommunityAverage: a.Probability})
	}
	mine := make([]rules.OptionProbability, 0, len(mineRows))
	for _, m := range mineRows {
		mine = append(mine, rules.OptionProbability{OptionID: m.OptionID, Probability: m.Probability})
	}
	return rules.AttachOptions(options, averages, mine), nil
}

// ListProps returns the props the caller can see, by prop id (E14,
// A/getProps, C/listProps). Anyone may call it. competitionIDs filters on
// the prop's competition and userIDs on a personal prop's owner; each is a
// list of ids and nulls that are ORed, the two lists are ANDed, and an empty
// list filters nothing.
//
// It is one of the reads with a view: a bearer caller (the member view) does
// not get other users' personal props or the props of private competitions
// they are not a member of, even as a site admin.
//
// TRAP: no options are attached, not even for choice props; the old list
// never attached them.
func (s *Service) ListProps(ctx context.Context, caller *Caller, competitionIDs, userIDs []NullableID) ([]VProp, error) {
	const operation = "getProps"
	var rows []store.VProp
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		rows, err = store.ListProps(ctx, tx, visibility(caller), idFilter(competitionIDs), idFilter(userIDs))
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch props", err)
	}
	out := make([]VProp, 0, len(rows))
	for _, r := range rows {
		out = append(out, vPropFromRow(r))
	}
	return out, nil
}

// GetProp returns one prop with its options, or nil (E15, A/getPropById,
// C/getProp). Anyone may call it.
//
// TRAP: a prop that does not exist, or that the caller cannot see (in their
// view), is a nil result and no error: the old operation's "success with
// null". Each option's UserForecast is the CALLER's probability.
func (s *Service) GetProp(ctx context.Context, caller *Caller, propID int64) (*PropWithOptions, error) {
	const operation = "getPropById"
	var row *store.VProp
	var options map[int64][]rules.PropOptionSummary
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if row, err = store.GetProp(ctx, tx, visibility(caller), propID); err != nil || row == nil {
			return err
		}
		var userID *int64
		if id, ok := caller.UserID(); ok {
			userID = &id
		}
		options, err = attachOptions(ctx, tx, []rules.PropRef{{PropID: row.PropID, Kind: rules.PropKind(row.PropKind)}}, userID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch prop", err)
	}
	if row == nil {
		return nil, nil
	}
	return &PropWithOptions{VProp: vPropFromRow(*row), Options: optionSummaries(options[row.PropID])}, nil
}

// millisNotAfter reports a <= b as JavaScript compared two Dates: at
// millisecond precision.
func millisNotAfter(a, b time.Time) bool { return a.UnixMilli() <= b.UnixMilli() }

// CreateProp creates a prop and returns its id (E16, A/createProp,
// C/createProp). The author is always the caller, and a personal prop
// (in.Personal) is always the caller's own.
//
// Who may: a personal prop needs the personal-props feature flag; a prop in
// a private competition needs the caller's own membership role to be admin;
// a prop in a public competition needs a site admin. A prop that is neither
// has no check here and is left to row-level security.
//
// TRAPS, all reproduced. A site admin who is not a member-admin is refused
// in a private competition. The refusal for a public competition says "Only
// competition admins can create props" although the rule is "site admins".
// The dates are validated only when both are given, so a private
// competition's prop with one or neither passes. A competition the caller
// cannot see is NOT_FOUND, and so is a private one outside a bearer caller's
// member view (a site admin's token included; the old member-view code said
// "Only competition admins can create props" there, which told hidden from
// missing). The text is stored untrimmed; the options are
// stored trimmed. Anything the database refuses (personal together with a
// competition, a prop outside every competition by a non-admin) is the
// generic DATABASE_ERROR, except a unique violation, which is "A proposition
// with this text already exists".
//
// The flag is read from the bare pool before the transaction, as before; a
// failure to read it is the generic DATABASE_ERROR.
//
// After the commit, if in.NotifyMembers is set and the competition is one
// that announces its props (private, scheduled by prop), the notifier is
// told. That runs after this method returns (Wait waits for it) and cannot
// fail the create.
func (s *Service) CreateProp(ctx context.Context, caller *Caller, in PropCreate) (*PropCreated, error) {
	const operation = "createProp"
	const failed = "Failed to create proposition"
	const fixErrors = "Please fix the validation errors"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to create propositions")
	}

	fields := map[string][]string{}
	if rules.TextLength(rules.TrimText(in.Text)) < 8 {
		fields["text"] = []string{"Proposition text must be at least 8 characters long"}
	}
	if in.CategoryID == nil && !in.Personal && in.CompetitionID == nil {
		fields["category_id"] = []string{"Category is required"}
	}
	if in.ForecastsDueDate != nil && in.ResolutionDueDate != nil {
		now := s.now()
		if millisNotAfter(*in.ForecastsDueDate, now) {
			fields["forecasts_due_date"] = []string{"Forecast deadline must be in the future"}
		}
		if millisNotAfter(*in.ResolutionDueDate, now) {
			fields["resolution_due_date"] = []string{"Resolution deadline must be in the future"}
		}
		if millisNotAfter(*in.ResolutionDueDate, *in.ForecastsDueDate) {
			fields["resolution_due_date"] = append(fields["resolution_due_date"], "Resolution deadline must be after forecast deadline")
		}
	}
	kind := rules.KindBinary
	var options []string
	if in.Kind.Set && (in.Kind.Null || !rules.IsPropKind(string(in.Kind.Value))) {
		// An unknown kind: the option rules have no meaning for it.
		fields["kind"] = []string{"Unknown proposition type"}
	} else {
		if in.Kind.Set {
			kind = rules.PropKind(in.Kind.Value)
		}
		var optionErrors []string
		options, optionErrors = rules.ValidatePropOptions(kind, in.Options)
		if len(optionErrors) > 0 {
			fields["options"] = optionErrors
		}
	}
	if len(fields) > 0 {
		return nil, ValidationFields(fixErrors, fields)
	}

	var owner *int64
	if in.Personal {
		enabled, err := store.FeatureEnabled(ctx, s.pool, caller.User.ID, personalPropsFlag)
		if err != nil {
			return nil, s.failure(ctx, operation, failed, err)
		}
		if !enabled {
			return nil, Unauthorized("You cannot create personal propositions")
		}
		owner = &caller.User.ID
	}

	// The old test was "if (prop.competition_id)": an id of 0 skips the
	// competition checks and is refused by the foreign key.
	inCompetition := in.CompetitionID != nil && *in.CompetitionID != 0
	var propID int64
	var competition *store.Competition
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		if inCompetition {
			id, err := competitionInView(ctx, tx, caller, *in.CompetitionID)
			if err != nil {
				return err
			}
			if competition, err = store.GetCompetition(ctx, tx, id); err != nil {
				return err
			}
			if competition == nil {
				return NotFound("Competition not found")
			}
			if !competition.IsPrivate && in.CategoryID == nil {
				return ValidationFields(fixErrors, map[string][]string{
					"category_id": {"Category is required for public competition props"},
				})
			}
			role, err := store.MemberRole(ctx, tx, *in.CompetitionID, caller.User.ID)
			if err != nil {
				return err
			}
			memberRole := rules.RoleNone
			if role != nil {
				memberRole = rules.CompetitionRole(*role)
			}
			if !rules.CanCreateProps(competition.IsPrivate, memberRole, caller.IsAdmin()) {
				return Unauthorized("Only competition admins can create props")
			}
		}
		var err error
		propID, err = store.InsertProp(ctx, tx, store.PropInsert{
			Text: in.Text, Kind: string(kind), CategoryID: in.CategoryID, Notes: in.Notes,
			UserID: owner, CompetitionID: in.CompetitionID,
			ForecastsDueDate: in.ForecastsDueDate, ResolutionDueDate: in.ResolutionDueDate,
			CreatedByUserID: &caller.User.ID,
		})
		if err != nil {
			return err
		}
		if rules.IsChoiceKind(kind) {
			return store.InsertPropOptions(ctx, tx, propID, options)
		}
		return nil
	})
	if err != nil {
		// The old code matched "duplicate" in the driver's message.
		if db.IsUniqueViolation(err) {
			return nil, Validation("A proposition with this text already exists")
		}
		return nil, s.failure(ctx, operation, failed, err)
	}

	if inCompetition && in.NotifyMembers && competition != nil && s.notifier != nil {
		dates := rules.SeasonDates{
			ForecastsOpenDate: competition.ForecastsOpenDate, ForecastsCloseDate: competition.ForecastsCloseDate, EndDate: competition.EndDate,
		}
		if rules.NewPropAudienceFor(dates, competition.IsPrivate) == rules.AudienceMembers {
			notice := notify.PropAddedNotice{
				AuthorID: caller.User.ID,
				PropAddedInput: notify.PropAddedInput{
					CompetitionID: *in.CompetitionID, CompetitionName: competition.Name,
					PropID: propID, PropText: in.Text, ForecastsDueDate: in.ForecastsDueDate,
				},
			}
			s.after(ctx, "competition.prop_added", func(ctx context.Context) {
				s.notifier.PropAdded(ctx, notice)
			})
		}
	}
	return &PropCreated{PropID: propID}, nil
}

// UpdateProp edits a prop (E17, A/updateProp). members is the set of member
// names the request body carried: the old code refused any body with a
// "kind" key, whatever its value, and that cannot be seen in the typed
// input.
//
// The caller must be signed in; which rows can be touched is row-level
// security's business alone (the owner of a personal prop, an admin of its
// competition, a site admin).
//
// TRAPS, all reproduced. The row count is not checked: an unknown id, or a
// prop the caller may not edit, is a silent success. The text check applies
// only to a non-empty string, so "" is not caught. A body with no recognised
// member is the generic DATABASE_ERROR (the old empty SET), and so is a null
// text. There is no date validation on update.
//
// In the member view (a bearer caller) a prop outside the view must answer
// exactly as an unknown id does, and that is not always success: an empty SET
// or a value the database cannot take fails before any row is looked for. So
// the same statement is run against an id no prop has (noSuchPropID): it
// changes nothing and fails precisely when an unknown id would.
//
// The same goes for where the prop is moved TO. A non-null competition_id
// that names a competition outside the member view is replaced by an id no
// competition has (competitionInView), so the move answers as it does for a
// destination that does not exist: the foreign key refuses it (the generic
// DATABASE_ERROR) when the statement reaches a row, and it is the usual
// silent success when it reaches none. A session's destination is not looked
// at here, as before.
func (s *Service) UpdateProp(ctx context.Context, caller *Caller, propID int64, in PropUpdate, members []string) error {
	const operation = "updateProp"
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to update propositions")
	}
	for _, m := range members {
		if m == "kind" {
			return Validation("The kind of a proposition cannot be changed")
		}
	}
	if text := in.Text.Ptr(); text != nil && *text != "" && rules.TextLength(rules.TrimText(*text)) < 8 {
		return ValidationFields("Proposition text must be at least 8 characters long", map[string][]string{
			"text": {"Text is too short"},
		})
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		visible, err := propInView(ctx, tx, caller, propID)
		if err != nil {
			return err
		}
		target := propID
		if !visible {
			target = noSuchPropID
		}
		destination := in.CompetitionID.column()
		if destination.Set && destination.Value != nil {
			id, err := competitionInView(ctx, tx, caller, *destination.Value)
			if err != nil {
				return err
			}
			destination.Value = &id
		}
		_, err = store.UpdateProp(ctx, tx, target, store.PropUpdate{
			Text: in.Text.column(), Notes: in.Notes.column(), CategoryID: in.CategoryID.column(),
			CompetitionID:    destination,
			ForecastsDueDate: in.ForecastsDueDate.column(), ResolutionDueDate: in.ResolutionDueDate.column(),
		})
		return err // includes store.ErrNoColumns: the old empty SET
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to update proposition", err)
	}
	return nil
}

// DeleteProp deletes a prop (E18, A/deleteProp). After the session check it
// is row-level security alone.
//
// TRAP: the row count is not checked, so an unknown id, or a prop the caller
// may not delete, is a silent success. So is a prop outside a bearer
// caller's member view, which is not deleted.
//
// Deviation: the old function had no session check at all (an anonymous
// call "succeeded" and deleted nothing); here an anonymous caller gets the
// old proxy's 401 text.
func (s *Service) DeleteProp(ctx context.Context, caller *Caller, propID int64) error {
	const operation = "deleteProp"
	if caller.Anonymous() {
		return Unauthorized(msgSignedOut)
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		visible, err := propInView(ctx, tx, caller, propID)
		if err != nil || !visible {
			return err
		}
		_, err = store.DeleteProp(ctx, tx, propID)
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to delete prop", err)
	}
	return nil
}

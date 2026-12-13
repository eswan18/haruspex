package ops

import (
	"context"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// Every forecast write is refused once the prop's EFFECTIVE deadline
// (competition_forecasts_close_date on the views: the prop's own date, else
// the competition's) is reached, by rules.ForecastingClosed: "deadline <=
// now", so a write at exactly the deadline fails, for site admins too.
// TRAP: nothing checks the opening date.
//
// Two refusals the old code did not have (the browser form could not send
// either, any other client could):
//
//   - A settled prop takes no forecasts, whatever its deadline: once it has a
//     resolution, an answer or a void, the outcome is known. Checked after
//     the deadline, so a prop that is both closed and settled still answers
//     with the deadline. A resolution racing a forecast is not closed by
//     this: both transactions can read "unsettled" and commit.
//   - A yes/no forecast is a probability. The column is a bare numeric with
//     no CHECK, so anything else would be stored and then scored.
//
// Every prop and forecast lookup here is made in the caller's view
// (visibility): for a bearer caller a prop outside the member view is exactly
// a prop that does not exist, even for a site admin.

const (
	msgForecastsClosed    = "This prop has been resolved; forecasts are closed"
	msgForecastOutOfRange = "Forecast must be between 0 and 1"
)

// probabilityRefusal refuses a yes/no forecast that is not a finite number
// in [0, 1]. NaN and the infinities cannot arrive as JSON, but numeric would
// store them.
func probabilityRefusal(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return Validation(msgForecastOutOfRange)
	}
	return nil
}

// ListForecasts returns the forecasts the caller can see that match the
// filter (E20, A/getForecasts). Anyone may call it; row-level security
// decides. The caller's own forecasts are always readable; anyone else's on a
// prop the caller can see once forecasting on it has closed or it is settled,
// and before that by a site admin alone (DECISIONS.md, 87). In the member
// view (a bearer caller) only forecasts on props in that view are returned. Without a sort the order is unspecified.
//
// There is no limit, so a caller should narrow the read to a user, a
// competition or a prop, as every caller does; the E20 handler refuses a
// request that does none of these.
func (s *Service) ListForecasts(ctx context.Context, caller *Caller, filter ForecastFilter) ([]VForecast, error) {
	const operation = "getForecasts"
	f := store.ForecastFilter{UserID: filter.UserID, PropID: filter.PropID, Order: filter.Sort.order}
	if filter.Competition != nil {
		if filter.Competition.Null {
			f.CompetitionNull = true
		} else {
			f.CompetitionID = &filter.Competition.ID
		}
	}
	if filter.Resolution != nil {
		f.ResolutionSet = true
		for _, r := range filter.Resolution {
			if r == nil {
				f.ResolutionNull = true
			} else {
				f.Resolutions = append(f.Resolutions, *r)
			}
		}
	}
	var rows []store.VForecast
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		rows, err = store.ListForecasts(ctx, tx, visibility(caller), f)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve forecasts", err)
	}
	out := make([]VForecast, 0, len(rows))
	for _, r := range rows {
		out = append(out, vForecastFromRow(r))
	}
	return out, nil
}

// CreateForecast records the caller's yes/no forecast and returns its id
// (E21, A/createForecast). One transaction.
//
// After the session check there is no permission check here: the insert
// policy decides (the caller's own personal prop, an ownerless or
// public-competition prop, or a prop of a competition they belong to), and
// its refusal is the generic DATABASE_ERROR, like a second forecast on the
// same prop, a value out of range and an unknown prop.
//
// TRAP: when the prop is not found or not visible, the deadline, settled and
// kind checks are skipped and the insert goes ahead, to fail in the database.
// In the member view the insert is not attempted for a prop outside the view
// (row-level security would let a site admin's through); the answer is the
// same generic DATABASE_ERROR an unknown prop gets.
//
// The value must be a probability (VALIDATION_ERROR otherwise), checked after
// the prop's own refusals and before anything is written.
//
// Deviations: the forecast is always the caller's (the old code took the
// user id from the request, which let a site admin forecast in anyone's
// name), and an anonymous caller gets the old proxy's 401 text where the
// old function went on to a database error.
func (s *Service) CreateForecast(ctx context.Context, caller *Caller, in ForecastCreate) (int64, error) {
	const operation = "createForecast"
	if caller.Anonymous() {
		return 0, Unauthorized(msgSignedOut)
	}
	var id int64
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		vis := visibility(caller)
		prop, err := store.GetProp(ctx, tx, vis, in.PropID)
		if err != nil {
			return err
		}
		if prop != nil && rules.ForecastingClosed(prop.CompetitionForecastsCloseDate, s.now()) {
			return Validation("Cannot create forecasts past the due date")
		}
		if prop != nil && prop.ResolutionID != nil {
			return Validation(msgForecastsClosed)
		}
		if prop != nil && rules.IsChoiceKind(rules.PropKind(prop.PropKind)) {
			return Validation("Use the per-option form for this proposition")
		}
		if err := probabilityRefusal(in.Forecast); err != nil {
			return err
		}
		if prop == nil && vis.MemberView {
			return errPropNotInView
		}
		id, err = store.InsertForecast(ctx, tx, caller.User.ID, in.PropID, &in.Forecast)
		return err
	})
	if err != nil {
		return 0, s.failure(ctx, operation, "Failed to create forecast", err)
	}
	return id, nil
}

// UpdateForecast changes a yes/no forecast's value (E22, A/updateForecast).
// members is the set of member names the request body carried.
//
// TRAPS, all reproduced. The body must have exactly one member, "forecast";
// anything else, an empty object included, is UNAUTHORIZED "Unauthorized",
// before any database access. A forecast that is absent or not visible is a
// VALIDATION_ERROR, not NOT_FOUND, and someone else's on a prop still open is
// not visible, so the answer does not say it exists. A site admin really does
// change someone else's, because the admin policy on forecasts lets them. The
// row count is not checked, so any other forecast the caller could see but
// not change would be a success that changes nothing; by the time one is
// visible its prop is closed or settled, which refuses it first. A null value
// reaches the database and is refused there.
//
// A non-null value must be a probability (VALIDATION_ERROR otherwise),
// checked after the forecast's own refusals and before the write. In the
// member view a forecast on a prop outside the view is "Forecast not found",
// like one that does not exist.
//
// Deviation: an anonymous caller gets the old proxy's 401 text.
func (s *Service) UpdateForecast(ctx context.Context, caller *Caller, forecastID int64, in ForecastUpdate, members []string) error {
	const operation = "updateForecast"
	if caller.Anonymous() {
		return Unauthorized(msgSignedOut)
	}
	names := map[string]struct{}{}
	for _, m := range members {
		names[m] = struct{}{}
	}
	if _, has := names["forecast"]; !has || len(names) != 1 {
		return Unauthorized("Unauthorized")
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		forecast, err := store.GetForecast(ctx, tx, visibility(caller), forecastID)
		if err != nil {
			return err
		}
		if forecast == nil {
			return Validation("Forecast not found")
		}
		if rules.ForecastingClosed(forecast.CompetitionForecastsCloseDate, s.now()) {
			return Validation("Cannot update forecasts past the due date")
		}
		if forecast.ResolutionID != nil {
			return Validation(msgForecastsClosed)
		}
		if rules.IsChoiceKind(rules.PropKind(forecast.PropKind)) {
			return Validation("Use the per-option form for this proposition")
		}
		if value := in.Forecast.Ptr(); value != nil {
			if err := probabilityRefusal(*value); err != nil {
				return err
			}
		}
		_, err = store.UpdateForecastValue(ctx, tx, forecastID, in.Forecast.Ptr())
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to update forecast", err)
	}
	return nil
}

// SaveChoiceForecast saves the caller's forecast for a choice prop, one
// probability per option, and returns the header forecast's id (E23,
// A/saveChoiceForecast). It is an upsert with replace semantics: the header
// row is created or touched (which bumps its updated_at), its option rows
// are deleted and the new ones inserted, all in one transaction, so a failed
// save leaves the previous forecast intact.
//
// The probabilities are validated by rules.ValidateChoiceForecast against
// the prop's options (each must be a finite number in [0, 1]); the messages
// are joined with "; " into one. The prop is read in the caller's view, so in
// the member view a prop outside it is "Proposition not found".
func (s *Service) SaveChoiceForecast(ctx context.Context, caller *Caller, propID int64, in ChoiceForecastSave) (int64, error) {
	const operation = "saveChoiceForecast"
	if caller.Anonymous() {
		return 0, Unauthorized("You must be logged in to forecast")
	}
	probabilities := make([]rules.OptionProbability, len(in.Probabilities))
	values := make([]store.OptionValue, len(in.Probabilities))
	for i, p := range in.Probabilities {
		probabilities[i] = rules.OptionProbability{OptionID: p.OptionID, Probability: p.Probability}
		values[i] = store.OptionValue{OptionID: p.OptionID, Probability: p.Probability}
	}
	var id int64
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		prop, err := store.GetProp(ctx, tx, visibility(caller), propID)
		if err != nil {
			return err
		}
		if prop == nil {
			return NotFound("Proposition not found")
		}
		kind := rules.PropKind(prop.PropKind)
		if !rules.IsChoiceKind(kind) {
			return Validation("This is a yes/no proposition; submit a single probability instead")
		}
		if rules.ForecastingClosed(prop.CompetitionForecastsCloseDate, s.now()) {
			return Validation("Cannot save forecasts past the due date")
		}
		if prop.ResolutionID != nil {
			return Validation(msgForecastsClosed)
		}
		optionIDs, err := store.PropOptionIDs(ctx, tx, propID)
		if err != nil {
			return err
		}
		if problems := rules.ValidateChoiceForecast(kind, optionIDs, probabilities); len(problems) > 0 {
			return Validation(strings.Join(problems, "; "))
		}
		if id, err = store.UpsertChoiceForecastHeader(ctx, tx, caller.User.ID, propID); err != nil {
			return err
		}
		if err := store.DeleteForecastOptions(ctx, tx, id); err != nil {
			return err
		}
		return store.InsertForecastOptions(ctx, tx, id, propID, values)
	})
	if err != nil {
		return 0, s.failure(ctx, operation, "Failed to save forecast", err)
	}
	return id, nil
}

// ListUnforecastedProps returns the competition's props that are not voided
// and that userID has no forecast row on, in no particular order (E24,
// A/getUnforecastedProps). Anyone may call it, for any user; row-level
// security decides what is seen, narrowed to the member view for a bearer
// caller. A choice prop's header row counts as forecast. No options are
// attached. Whether userID has forecast is answered for a prop still open
// too; what they forecast is held back.
func (s *Service) ListUnforecastedProps(ctx context.Context, caller *Caller, competitionID, userID int64) ([]VProp, error) {
	const operation = "getUnforecastedProps"
	var rows []store.VProp
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		rows, err = store.ListUnforecastedProps(ctx, tx, visibility(caller), competitionID, userID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve unforecasted props", err)
	}
	out := make([]VProp, 0, len(rows))
	for _, r := range rows {
		out = append(out, vPropFromRow(r))
	}
	return out, nil
}

// ListPropsWithUserForecasts returns props with userID's forecast, the
// community average and the options, in no particular order (E25,
// A/getPropsWithUserForecasts). Anyone may call it, for any user. With a
// competition id it is that competition's props; with null it is userID's
// own personal props. For a bearer caller both are narrowed to the member
// view: nothing from a private competition they are not a member of, nor
// from another user's personal props.
//
// The community average is over every forecast on the prop, userID's own
// included; it is null for choice props, whose averages are per option. Until
// forecasting on a prop closes or it is settled, its averages are null and so
// is userID's forecast, id included, unless userID is the caller or the
// caller is a site admin (DECISIONS.md, 87). In the options, UserForecast is
// the REQUESTED user's probability, not the caller's.
func (s *Service) ListPropsWithUserForecasts(ctx context.Context, caller *Caller, userID int64, competition NullableID) ([]PropWithUserForecast, error) {
	const operation = "getPropsWithUserForecasts"
	var competitionID *int64
	if !competition.Null {
		competitionID = &competition.ID
	}
	var rows []store.VPropWithUserForecast
	var options map[int64][]rules.PropOptionSummary
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if rows, err = store.ListPropsWithUserForecast(ctx, tx, visibility(caller), userID, competitionID); err != nil {
			return err
		}
		refs := make([]rules.PropRef, len(rows))
		for i, r := range rows {
			refs[i] = rules.PropRef{PropID: r.PropID, Kind: rules.PropKind(r.PropKind)}
		}
		options, err = attachOptions(ctx, tx, refs, &userID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve props with user forecasts", err)
	}
	out := make([]PropWithUserForecast, 0, len(rows))
	for _, r := range rows {
		out = append(out, PropWithUserForecast{
			VProp:        vPropFromRow(r.VProp),
			UserForecast: r.UserForecast, UserForecastID: r.UserForecastID, CommunityAverage: r.CommunityAverage,
			Options: optionSummaries(options[r.PropID]),
		})
	}
	return out, nil
}

// DefaultRecentlyResolvedLimit is E26's limit when none is given.
const DefaultRecentlyResolvedLimit = 3

// MaxRecentlyResolvedLimit is the largest limit E26 accepts; the handler
// refuses a larger one as invalid parameters (DECISIONS.md, 75). The site
// asks for 4 (the dashboard) and the hook's default is 3, so 100 leaves room
// for any reasonable caller while keeping one request from asking for a
// user's whole history at once.
const MaxRecentlyResolvedLimit = 100

// ListRecentlyResolvedForecasts returns userID's forecasts on props settled
// with an answer, most recently resolved first, at most limit, each with its
// prop's options (E26, A/getRecentlyResolvedForecasts). Anyone may call it,
// for any user. Voided props are left out: there is no outcome to set a
// forecast against. A resolved choice prop is included (it is "resolved" by
// its resolution id, not its yes/no column). In the options, UserForecast is
// the requested user's. For a bearer caller the list is narrowed to the
// member view before it is ordered and cut to limit.
func (s *Service) ListRecentlyResolvedForecasts(ctx context.Context, caller *Caller, userID int64, limit int64) ([]ForecastWithOptions, error) {
	const operation = "getRecentlyResolvedForecasts"
	var rows []store.VForecast
	var options map[int64][]rules.PropOptionSummary
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if rows, err = store.ListRecentlyResolvedForecasts(ctx, tx, visibility(caller), userID, limit); err != nil {
			return err
		}
		refs := make([]rules.PropRef, len(rows))
		for i, r := range rows {
			refs[i] = rules.PropRef{PropID: r.PropID, Kind: rules.PropKind(r.PropKind)}
		}
		options, err = attachOptions(ctx, tx, refs, &userID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve recently resolved forecasts", err)
	}
	out := make([]ForecastWithOptions, 0, len(rows))
	for _, r := range rows {
		out = append(out, ForecastWithOptions{VForecast: vForecastFromRow(r), Options: optionSummaries(options[r.PropID])})
	}
	return out, nil
}

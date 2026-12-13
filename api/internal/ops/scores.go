package ops

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// GetCompetitionScores returns a competition's leaderboard feed (E46,
// A/getCompetitionScores): each forecaster's mean score overall and per
// category, and who is "incomplete" (has a score but has not forecast every
// non-voided prop, open ones included: that someone has forecast is not held
// back, only what). The caller must be signed in; row-level security decides
// what is averaged. One transaction, four queries.
//
// It reads in the caller's view: a bearer caller (the member view) gets a
// private competition's scores only as one of its members, even as a site
// admin, and otherwise the same three empty lists an unknown competition
// gives. A session is bounded by row-level security alone, as before.
//
// With excludeIncomplete both score lists keep complete forecasters only;
// IncompleteUserIDs is returned whole either way.
//
// TRAPS, all reproduced. An unknown competition, and a private one the
// caller is not in, are a success with three empty lists. The lists are in
// the order the database groups them, unsorted: the leaderboard gives equal
// scores consecutive ranks in exactly this order, so nothing here may sort.
// A forecaster with forecasts but no scored one appears nowhere. When the
// competition has no non-voided prop, everyone scored is complete.
func (s *Service) GetCompetitionScores(ctx context.Context, caller *Caller, competitionID int64, excludeIncomplete bool) (*CompetitionScore, error) {
	const operation = "getCompetitionScores"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to view competition scores")
	}
	var (
		overall    []store.UserScoreRow
		categories []store.UserCategoryScoreRow
		totalProps int64
		counts     map[int64]int64
	)
	vis := visibility(caller)
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if overall, err = store.OverallScores(ctx, tx, vis, competitionID, nil); err != nil {
			return err
		}
		if categories, err = store.CategoryScores(ctx, tx, vis, competitionID, nil); err != nil {
			return err
		}
		if totalProps, err = store.CountUnvoidedProps(ctx, tx, vis, competitionID); err != nil {
			return err
		}
		counts, err = store.UnvoidedForecastCounts(ctx, tx, vis, competitionID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve competition scores", err)
	}

	scored := make([]int64, len(overall))
	for i, r := range overall {
		scored[i] = r.UserID
	}
	incomplete := rules.IncompleteUserIDs(scored, counts, totalProps)
	// The old filter was "is in the complete set". Every row here belongs to
	// a scored forecaster, for whom that is the same as "not incomplete".
	include := func(userID int64) bool {
		return !excludeIncomplete || !slices.Contains(incomplete, userID)
	}

	out := &CompetitionScore{
		OverallScores:     make([]UserScore, 0, len(overall)),
		CategoryScores:    make([]UserCategoryScore, 0, len(categories)),
		IncompleteUserIDs: incomplete,
	}
	for _, r := range overall {
		if include(r.UserID) {
			out.OverallScores = append(out.OverallScores, UserScore{UserID: r.UserID, UserName: r.UserName, Score: r.Score})
		}
	}
	for _, r := range categories {
		if include(r.UserID) {
			out.CategoryScores = append(out.CategoryScores, userCategoryScoreFromRow(r))
		}
	}
	return out, nil
}

// GetUserScoreBreakdown returns one forecaster's scores in a competition
// (E47, A/getUserScoreBreakdown): the overall mean, the mean per category,
// and every scored forecast by category then prop, choice props with their
// options. The caller must be signed in and may ask about ANY user; what
// they get is what row-level security lets them see, narrowed for a bearer
// caller to the member view (a private competition they are not a member of
// is NOT_FOUND, as a missing one is). One transaction.
//
// NOT_FOUND covers every way of having no visible scored forecast: an
// unknown user or competition, a forecaster with nothing resolved yet, and a
// private competition the caller is not in.
//
// TRAP: in a choice prop's options a missing probability is 0 and a missing
// outcome false, not null.
func (s *Service) GetUserScoreBreakdown(ctx context.Context, caller *Caller, competitionID, userID int64) (*UserScoreBreakdown, error) {
	const operation = "getUserScoreBreakdown"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to view user scores")
	}
	var (
		overall    []store.UserScoreRow
		categories []store.UserCategoryScoreRow
		forecasts  []store.ScoredForecast
		options    map[int64][]rules.PropOptionSummary
	)
	vis := visibility(caller)
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		if overall, err = store.OverallScores(ctx, tx, vis, competitionID, &userID); err != nil {
			return err
		}
		if len(overall) == 0 {
			return NotFound("User not found or has no scores for this competition")
		}
		if categories, err = store.CategoryScores(ctx, tx, vis, competitionID, &userID); err != nil {
			return err
		}
		if forecasts, err = store.ListScoredForecasts(ctx, tx, vis, competitionID, userID); err != nil {
			return err
		}
		refs := make([]rules.PropRef, len(forecasts))
		for i, f := range forecasts {
			refs[i] = rules.PropRef{PropID: f.PropID, Kind: rules.PropKind(f.PropKind)}
		}
		options, err = attachOptions(ctx, tx, refs, &userID)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve user score breakdown", err)
	}

	out := &UserScoreBreakdown{
		UserID:         overall[0].UserID,
		UserName:       overall[0].UserName,
		OverallScore:   overall[0].Score,
		CategoryScores: make([]UserCategoryScore, 0, len(categories)),
		ForecastScores: make([]UserForecastScore, 0, len(forecasts)),
	}
	for _, r := range categories {
		out.CategoryScores = append(out.CategoryScores, userCategoryScoreFromRow(r))
	}
	for _, f := range forecasts {
		score := UserForecastScore{
			ForecastID: f.ForecastID, PropID: f.PropID, PropText: f.PropText,
			CategoryID: f.CategoryID, CategoryName: f.CategoryName, Kind: PropKind(f.PropKind),
			Forecast: f.Forecast, Resolution: f.Resolution, Score: f.Score,
			Options: make([]ScoredOption, 0, len(options[f.PropID])),
		}
		for _, o := range options[f.PropID] {
			scored := ScoredOption{Text: o.Text}
			if o.UserForecast != nil {
				scored.UserForecast = *o.UserForecast
			}
			if o.Outcome != nil {
				scored.Outcome = *o.Outcome
			}
			score.Options = append(score.Options, scored)
		}
		out.ForecastScores = append(out.ForecastScores, score)
	}
	return out, nil
}

func userCategoryScoreFromRow(r store.UserCategoryScoreRow) UserCategoryScore {
	return UserCategoryScore{UserID: r.UserID, UserName: r.UserName, CategoryID: r.CategoryID, Score: r.Score}
}

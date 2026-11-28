package ops_test

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Ports lib/db_actions/competition-scores.test.ts under the old names, and
// adds the cases the old suite did not have: the row order (which decides
// the leaderboard's tie order), private competitions, the two views, and the
// score rows of the caller matrix (operations.md section 4.3).

const (
	scLoggedInScores = "You must be logged in to view competition scores"
	scLoggedInUser   = "You must be logged in to view user scores"
	scNoScores       = "User not found or has no scores for this competition"
)

func scClose(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func scOverall(s *ops.CompetitionScore, userID int64) *ops.UserScore {
	for i := range s.OverallScores {
		if s.OverallScores[i].UserID == userID {
			return &s.OverallScores[i]
		}
	}
	return nil
}

func scCategory(s []ops.UserCategoryScore, userID, categoryID int64) *ops.UserCategoryScore {
	for i := range s {
		if s[i].UserID == userID && s[i].CategoryID == categoryID {
			return &s[i]
		}
	}
	return nil
}

func scEmpty(s *ops.CompetitionScore) bool {
	return s != nil && s.OverallScores != nil && len(s.OverallScores) == 0 &&
		s.CategoryScores != nil && len(s.CategoryScores) == 0 &&
		s.IncompleteUserIDs != nil && len(s.IncompleteUserIDs) == 0
}

// scVoidFixture is the old competitionWithAVoid: P1 (yes) and P2 (no) are
// resolved; P3 is voided.
func scVoidFixture(t *testing.T, d *testdb.DB) (testdb.Competition, testdb.Prop, testdb.Prop, testdb.Prop) {
	t.Helper()
	c := d.CreateCompetition(t, testdb.CompetitionOpts{})
	p1 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
	p2 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
	p3 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
	d.CreateResolution(t, p1.ID, true, testdb.ResolutionOpts{})
	d.CreateResolution(t, p2.ID, false, testdb.ResolutionOpts{})
	d.CreateVoidResolution(t, p3.ID, testdb.ResolutionOpts{})
	return c, p1, p2, p3
}

func TestGetCompetitionScores(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("should return error when user is not authenticated", func(t *testing.T) {
		_, err := svc.GetCompetitionScores(ctx, opstest.Anonymous, 1, false)
		opstest.WantError(t, err, ops.CodeUnauthorized, scLoggedInScores)
	})

	t.Run("should return empty scores for competition with no forecasts", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if !scEmpty(got) {
			t.Fatalf("scores = %+v, want three empty (non-nil) lists", got)
		}
	})

	t.Run("should aggregate scores correctly for multiple users and categories", func(t *testing.T) {
		user1 := d.CreateUser(t, testdb.UserOpts{Name: "User One"})
		user2 := d.CreateUser(t, testdb.UserOpts{Name: "User Two"})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		politics := d.CreateCategory(t, "Politics")
		economics := d.CreateCategory(t, "Economics")
		prop1 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &politics.ID, Text: "Biden will win 2024"})
		prop2 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &economics.ID, Text: "Inflation will drop 2%"})
		prop3 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &politics.ID, Text: "Democrats will keep the Senate"})
		d.CreateForecast(t, user1.ID, prop1.ID, 0.7)
		d.CreateForecast(t, user1.ID, prop2.ID, 0.4)
		d.CreateForecast(t, user1.ID, prop3.ID, 0.6)
		d.CreateForecast(t, user2.ID, prop1.ID, 0.8)
		d.CreateForecast(t, user2.ID, prop2.ID, 0.3)
		d.CreateForecast(t, user2.ID, prop3.ID, 0.5)
		d.CreateResolution(t, prop1.ID, true, testdb.ResolutionOpts{UserID: &user1.ID})
		d.CreateResolution(t, prop2.ID, false, testdb.ResolutionOpts{UserID: &user1.ID})
		d.CreateResolution(t, prop3.ID, true, testdb.ResolutionOpts{UserID: &user1.ID})

		got, err := svc.GetCompetitionScores(ctx, caller(user1), c.ID, false)
		wantOK(t, err)
		if len(got.IncompleteUserIDs) != 0 {
			t.Errorf("incomplete = %v, want none", got.IncompleteUserIDs)
		}
		if len(got.OverallScores) != 2 {
			t.Fatalf("overall = %+v, want 2 rows", got.OverallScores)
		}
		// (0.09 + 0.16 + 0.16) / 3 and (0.04 + 0.09 + 0.25) / 3.
		if s := scOverall(got, user1.ID); s == nil || s.UserName != "User One" || !scClose(s.Score, 0.41/3) {
			t.Errorf("user1 overall = %+v", s)
		}
		if s := scOverall(got, user2.ID); s == nil || s.UserName != "User Two" || !scClose(s.Score, 0.38/3) {
			t.Errorf("user2 overall = %+v", s)
		}
		if len(got.CategoryScores) != 4 {
			t.Fatalf("category scores = %+v, want 2 users x 2 categories", got.CategoryScores)
		}
		for _, want := range []struct {
			user, category int64
			name           string
			score          float64
		}{
			{user1.ID, politics.ID, "User One", 0.125},
			{user2.ID, politics.ID, "User Two", 0.145},
			{user1.ID, economics.ID, "User One", 0.16},
			{user2.ID, economics.ID, "User Two", 0.09},
		} {
			s := scCategory(got.CategoryScores, want.user, want.category)
			if s == nil || s.UserName != want.name || !scClose(s.Score, want.score) {
				t.Errorf("category score for user %d in %d = %+v, want %v", want.user, want.category, s, want.score)
			}
		}
	})

	t.Run("should calculate Brier scores correctly", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Will this happen?"})
		d.CreateForecast(t, user.ID, prop.ID, 0.8)
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{UserID: &user.ID})

		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if len(got.IncompleteUserIDs) != 0 || len(got.OverallScores) != 1 {
			t.Fatalf("scores = %+v", got)
		}
		if s := got.OverallScores[0]; s.UserID != user.ID || s.UserName != user.Name || !scClose(s.Score, 0.04) {
			t.Errorf("overall = %+v, want (1 - 0.8)^2 = 0.04", s)
		}
	})

	t.Run("should exclude users who haven't forecasted all props when excludeIncomplete is true", func(t *testing.T) {
		complete := d.CreateUser(t, testdb.UserOpts{Name: "Complete User"})
		incomplete := d.CreateUser(t, testdb.UserOpts{Name: "Incomplete User"})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop1 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Prop 1"})
		prop2 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Prop 2"})
		prop3 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Prop 3"})
		d.CreateForecast(t, complete.ID, prop1.ID, 0.7)
		d.CreateForecast(t, complete.ID, prop2.ID, 0.4)
		d.CreateForecast(t, complete.ID, prop3.ID, 0.6)
		d.CreateForecast(t, incomplete.ID, prop1.ID, 0.8)
		d.CreateForecast(t, incomplete.ID, prop2.ID, 0.3)
		d.CreateResolution(t, prop1.ID, true, testdb.ResolutionOpts{UserID: &complete.ID})
		d.CreateResolution(t, prop2.ID, false, testdb.ResolutionOpts{UserID: &complete.ID})
		d.CreateResolution(t, prop3.ID, true, testdb.ResolutionOpts{UserID: &complete.ID})

		all, err := svc.GetCompetitionScores(ctx, caller(complete), c.ID, false)
		wantOK(t, err)
		if len(all.OverallScores) != 2 || !slices.Equal(all.IncompleteUserIDs, []int64{incomplete.ID}) {
			t.Fatalf("unfiltered = %+v", all)
		}

		filtered, err := svc.GetCompetitionScores(ctx, caller(complete), c.ID, true)
		wantOK(t, err)
		if len(filtered.OverallScores) != 1 || filtered.OverallScores[0].UserID != complete.ID {
			t.Fatalf("filtered overall = %+v", filtered.OverallScores)
		}
		if len(filtered.CategoryScores) == 0 {
			t.Fatal("filtered category scores are empty")
		}
		for _, cs := range filtered.CategoryScores {
			if cs.UserID != complete.ID {
				t.Errorf("category score for user %d survived the filter", cs.UserID)
			}
		}
		// incomplete_user_ids is never filtered.
		if !slices.Equal(filtered.IncompleteUserIDs, []int64{incomplete.ID}) {
			t.Errorf("filtered incomplete = %v, want it unfiltered", filtered.IncompleteUserIDs)
		}
	})

	t.Run("should handle competition with no resolved forecasts", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Unresolved proposition"})
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if !scEmpty(got) {
			t.Fatalf("scores = %+v", got)
		}
		// A forecaster with forecasts but nothing scored appears nowhere,
		// not even as incomplete.
		d.CreateForecast(t, user.ID, prop.ID, 0.5)
		got, err = svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if !scEmpty(got) {
			t.Fatalf("scores with an unscored forecast = %+v", got)
		}
	})

	t.Run("scores a choice prop once per prop and reports its options in the breakdown", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{Name: "Choice User"})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		binary := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{Text: "Binary prop"})
		d.CreateForecast(t, user.ID, binary.ID, 0.6)
		d.CreateResolution(t, binary.ID, false, testdb.ResolutionOpts{UserID: &user.ID})
		choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"North", "South", "East", "West"},
			testdb.PropOpts{CompetitionID: &c.ID, Text: "Choice prop"})
		var probabilities []testdb.OptionProbability
		var outcomes []testdb.OptionOutcome
		for i, o := range options {
			probabilities = append(probabilities, testdb.OptionProbability{OptionID: o.ID, Probability: 0.25})
			outcomes = append(outcomes, testdb.OptionOutcome{OptionID: o.ID, Outcome: i == 0})
		}
		d.CreateChoiceForecast(t, user.ID, choice.ID, probabilities)
		d.CreateChoiceResolution(t, choice.ID, outcomes, testdb.ResolutionOpts{UserID: &user.ID})

		scores, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		// Each prop contributes exactly one number: (0.36 + 0.375) / 2.
		if len(scores.OverallScores) != 1 || scores.OverallScores[0].UserID != user.ID ||
			!scClose(scores.OverallScores[0].Score, 0.3675) || len(scores.IncompleteUserIDs) != 0 {
			t.Fatalf("scores = %+v", scores)
		}

		b, err := svc.GetUserScoreBreakdown(ctx, caller(user), c.ID, user.ID)
		wantOK(t, err)
		if b.UserID != user.ID || b.UserName != "Choice User" || !scClose(b.OverallScore, 0.3675) || len(b.ForecastScores) != 2 {
			t.Fatalf("breakdown = %+v", b)
		}
		var binaryScore, choiceScore *ops.UserForecastScore
		for i := range b.ForecastScores {
			switch b.ForecastScores[i].PropID {
			case binary.ID:
				binaryScore = &b.ForecastScores[i]
			case choice.ID:
				choiceScore = &b.ForecastScores[i]
			}
		}
		if binaryScore == nil || binaryScore.Kind != ops.KindBinary || binaryScore.Forecast == nil || !scClose(*binaryScore.Forecast, 0.6) ||
			binaryScore.Resolution == nil || *binaryScore.Resolution || binaryScore.Score == nil || !scClose(*binaryScore.Score, 0.36) ||
			binaryScore.Options == nil || len(binaryScore.Options) != 0 || binaryScore.PropText != "Binary prop" {
			t.Errorf("binary score = %+v", binaryScore)
		}
		if choiceScore == nil || choiceScore.Kind != ops.KindOneOf || choiceScore.Forecast != nil || choiceScore.Resolution != nil ||
			choiceScore.Score == nil || !scClose(*choiceScore.Score, 0.375) {
			t.Fatalf("choice score = %+v", choiceScore)
		}
		want := []ops.ScoredOption{{"North", 0.25, true}, {"South", 0.25, false}, {"East", 0.25, false}, {"West", 0.25, false}}
		if !slices.Equal(choiceScore.Options, want) {
			t.Errorf("options = %+v, want %+v", choiceScore.Options, want)
		}
	})

	// The old name says "error"; the assertion, kept, is success with empty
	// lists (operations.md section 6.4 item 34).
	t.Run("should return error for non-existent competition", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.GetCompetitionScores(ctx, caller(user), 999999, false)
		wantOK(t, err)
		if !scEmpty(got) {
			t.Fatalf("scores = %+v", got)
		}
	})

	t.Run("counts a forecaster who skipped only the voided prop as complete", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c, p1, p2, _ := scVoidFixture(t, d)
		d.CreateForecast(t, user.ID, p1.ID, 0.8)
		d.CreateForecast(t, user.ID, p2.ID, 0.4)
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if len(got.IncompleteUserIDs) != 0 {
			t.Errorf("incomplete = %v, want none", got.IncompleteUserIDs)
		}
	})

	t.Run("does not let a forecast on the voided prop cover a real gap", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c, p1, _, p3 := scVoidFixture(t, d)
		d.CreateForecast(t, user.ID, p1.ID, 0.8)
		d.CreateForecast(t, user.ID, p3.ID, 0.9)
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if !slices.Equal(got.IncompleteUserIDs, []int64{user.ID}) {
			t.Errorf("incomplete = %v, want [%d]", got.IncompleteUserIDs, user.ID)
		}
	})

	t.Run("leaves the voided prop out of the average", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c, p1, p2, p3 := scVoidFixture(t, d)
		d.CreateForecast(t, user.ID, p1.ID, 0.8)
		d.CreateForecast(t, user.ID, p2.ID, 0.4)
		d.CreateForecast(t, user.ID, p3.ID, 0.0)
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		// (1 - 0.8)^2 = 0.04 and (0 - 0.4)^2 = 0.16; the void counts for nothing.
		if len(got.OverallScores) != 1 || !scClose(got.OverallScores[0].Score, 0.1) {
			t.Errorf("overall = %+v, want 0.1", got.OverallScores)
		}
	})

	t.Run("a competition whose every prop is voided has nobody scored and nobody incomplete", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		p := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, p.ID, 0.5)
		d.CreateVoidResolution(t, p.ID, testdb.ResolutionOpts{})
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if !scEmpty(got) {
			t.Fatalf("scores = %+v", got)
		}
	})

	t.Run("props with no category count overall but have no category row", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		p := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{NoCategory: true})
		d.CreateForecast(t, user.ID, p.ID, 0.5)
		d.CreateResolution(t, p.ID, true, testdb.ResolutionOpts{})
		got, err := svc.GetCompetitionScores(ctx, caller(user), c.ID, false)
		wantOK(t, err)
		if len(got.OverallScores) != 1 || !scClose(got.OverallScores[0].Score, 0.25) || len(got.CategoryScores) != 0 {
			t.Fatalf("scores = %+v", got)
		}
	})
}

// The old SQL, word for word as Kysely sent it. The operation must return
// its rows in exactly the order these return them.
const (
	scOldOverallSQL = `select "user_id", "user_name", AVG(score) as "average_score" from "v_forecasts" ` +
		`where "competition_id" = $1 and "score" is not null group by "user_id", "user_name"`
	scOldCategorySQL = `select "user_id", "user_name", "category_id", AVG(score) as "average_score" from "v_forecasts" ` +
		`where "competition_id" = $1 and "score" is not null and "category_id" is not null ` +
		`group by "user_id", "user_name", "category_id"`
)

func TestCompetitionScoresKeepTheOldQuerysRowOrder(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	c := d.CreateCompetition(t, testdb.CompetitionOpts{})
	categories := []testdb.Category{d.CreateCategory(t, "Zeta"), d.CreateCategory(t, "Alpha"), d.CreateCategory(t, "Mu")}
	var props []testdb.Prop
	for i := range 6 {
		p := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &categories[i%3].ID})
		d.CreateResolution(t, p.ID, i%2 == 0, testdb.ResolutionOpts{})
		props = append(props, p)
	}
	// Twelve forecasters created in an order unrelated to their names, with
	// the same forecast everywhere in threes: four four-way... three-way ties.
	names := []string{"Mallory", "alice", "Zed", "Bob", "trent", "Eve", "Oscar", "carol", "Peggy", "dave", "Walter", "Ann"}
	values := []float64{0.9, 0.1, 0.5, 0.3}
	var users []testdb.User
	for i, name := range names {
		u := d.CreateUser(t, testdb.UserOpts{Name: name})
		users = append(users, u)
		// Insert forecasts in a scrambled prop order, and leave the last
		// three forecasters one prop short.
		for j := range props {
			p := props[(j*5+i)%len(props)]
			if i >= 9 && p.ID == props[0].ID {
				continue
			}
			d.CreateForecast(t, u.ID, p.ID, values[i%len(values)])
		}
	}
	viewer := users[3]

	// What the old statements return, as the same actor.
	var wantOverall []int64
	var wantCategory [][2]int64
	err := d.App.WithRLS(ctx, db.User(viewer.ID), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, scOldOverallSQL, c.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var name string
			var avg any
			if err := rows.Scan(&id, &name, &avg); err != nil {
				return err
			}
			wantOverall = append(wantOverall, id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, scOldCategorySQL, c.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, category int64
			var name string
			var avg any
			if err := rows.Scan(&id, &name, &category, &avg); err != nil {
				return err
			}
			wantCategory = append(wantCategory, [2]int64{id, category})
		}
		return rows.Err()
	})
	wantOK(t, err)
	if len(wantOverall) != 12 || len(wantCategory) != 36 {
		t.Fatalf("fixture: %d overall rows, %d category rows", len(wantOverall), len(wantCategory))
	}

	got, err := svc.GetCompetitionScores(ctx, caller(viewer), c.ID, false)
	wantOK(t, err)
	var gotOverall []int64
	for _, s := range got.OverallScores {
		gotOverall = append(gotOverall, s.UserID)
	}
	var gotCategory [][2]int64
	for _, s := range got.CategoryScores {
		gotCategory = append(gotCategory, [2]int64{s.UserID, s.CategoryID})
	}
	if !slices.Equal(gotOverall, wantOverall) {
		t.Errorf("overall order = %v\n      old query = %v", gotOverall, wantOverall)
	}
	if !slices.Equal(gotCategory, wantCategory) {
		t.Errorf("category order = %v\n       old query = %v", gotCategory, wantCategory)
	}

	// incomplete_user_ids follows the overall rows' order.
	var wantIncomplete []int64
	for _, id := range wantOverall {
		if id == users[9].ID || id == users[10].ID || id == users[11].ID {
			wantIncomplete = append(wantIncomplete, id)
		}
	}
	if !slices.Equal(got.IncompleteUserIDs, wantIncomplete) {
		t.Errorf("incomplete = %v, want %v (the overall rows' order)", got.IncompleteUserIDs, wantIncomplete)
	}

	// exclude_incomplete drops rows and moves none.
	filtered, err := svc.GetCompetitionScores(ctx, caller(viewer), c.ID, true)
	wantOK(t, err)
	var gotFiltered, wantFiltered []int64
	for _, s := range filtered.OverallScores {
		gotFiltered = append(gotFiltered, s.UserID)
	}
	for _, id := range wantOverall {
		if !slices.Contains(wantIncomplete, id) {
			wantFiltered = append(wantFiltered, id)
		}
	}
	if !slices.Equal(gotFiltered, wantFiltered) || len(gotFiltered) != 9 {
		t.Errorf("filtered order = %v, want %v", gotFiltered, wantFiltered)
	}
	if !slices.Equal(filtered.IncompleteUserIDs, wantIncomplete) {
		t.Errorf("filtered incomplete = %v, want %v", filtered.IncompleteUserIDs, wantIncomplete)
	}

	// So the leaderboard's tie order is the old one: tied forecasters keep
	// the order of the old query's rows among themselves.
	feed := make([]rules.ForecasterScore, len(got.OverallScores))
	position := map[int64]int{}
	for i, s := range got.OverallScores {
		feed[i] = rules.ForecasterScore{UserID: s.UserID, UserName: s.UserName, Score: s.Score}
		position[s.UserID] = i
	}
	ranked := rules.RankForecasters(feed, got.IncompleteUserIDs, nil, true)
	ties := 0
	for i := 1; i < len(ranked); i++ {
		if ranked[i].Score == ranked[i-1].Score {
			ties++
			if position[ranked[i].UserID] < position[ranked[i-1].UserID] {
				t.Errorf("tied forecasters %d and %d are ranked against the row order", ranked[i-1].UserID, ranked[i].UserID)
			}
		}
	}
	if ties == 0 {
		t.Error("the fixture has no ties")
	}
}

func TestGetUserScoreBreakdown(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	viewer := d.CreateUser(t, testdb.UserOpts{})
	subject := d.CreateUser(t, testdb.UserOpts{Name: "Subject"})
	c := d.CreateCompetition(t, testdb.CompetitionOpts{})
	late := d.CreateCategory(t, "Late")
	early := d.CreateCategory(t, "Early")
	// Created so that prop id order and category id order disagree.
	pEarly2 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &early.ID, Text: "early, first made"})
	pNone := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{NoCategory: true, Text: "no category"})
	pLate := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &late.ID, Text: "late"})
	pEarly1 := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &early.ID, Text: "early, second made"})
	pOpen := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &early.ID})
	pVoid := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{CategoryID: &early.ID})
	for _, p := range []testdb.Prop{pEarly2, pNone, pLate, pEarly1} {
		d.CreateForecast(t, subject.ID, p.ID, 0.5)
		d.CreateResolution(t, p.ID, true, testdb.ResolutionOpts{})
	}
	fLate := d.CreateForecast(t, viewer.ID, pLate.ID, 0.9)
	d.CreateForecast(t, subject.ID, pOpen.ID, 0.5)
	d.CreateForecast(t, subject.ID, pVoid.ID, 0.5)
	d.CreateVoidResolution(t, pVoid.ID, testdb.ResolutionOpts{})

	t.Run("anonymous callers are refused", func(t *testing.T) {
		_, err := svc.GetUserScoreBreakdown(ctx, opstest.Anonymous, c.ID, subject.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, scLoggedInUser)
	})

	t.Run("anyone signed in may ask for any user; scored forecasts only, by category then prop", func(t *testing.T) {
		b, err := svc.GetUserScoreBreakdown(ctx, caller(viewer), c.ID, subject.ID)
		wantOK(t, err)
		if b.UserID != subject.ID || b.UserName != "Subject" || !scClose(b.OverallScore, 0.25) {
			t.Fatalf("breakdown = %+v", b)
		}
		var order []int64
		for _, f := range b.ForecastScores {
			order = append(order, f.PropID)
			if f.Score == nil || !scClose(*f.Score, 0.25) || f.Options == nil || len(f.Options) != 0 {
				t.Errorf("forecast score = %+v", f)
			}
		}
		// late was created before early, so its category id is lower; NULL
		// sorts last; within a category, by prop id. The open and the voided
		// prop are not listed.
		if want := []int64{pLate.ID, pEarly2.ID, pEarly1.ID, pNone.ID}; !slices.Equal(order, want) {
			t.Errorf("order = %v, want %v", order, want)
		}
		last := b.ForecastScores[3]
		if last.CategoryID != nil || last.CategoryName != nil {
			t.Errorf("uncategorised forecast = %+v", last)
		}
		if first := b.ForecastScores[0]; first.CategoryID == nil || *first.CategoryID != late.ID || first.CategoryName == nil || *first.CategoryName != "Late" {
			t.Errorf("first = %+v", first)
		}
		if len(b.CategoryScores) != 2 || scCategory(b.CategoryScores, subject.ID, early.ID) == nil || scCategory(b.CategoryScores, subject.ID, late.ID) == nil {
			t.Errorf("category scores = %+v", b.CategoryScores)
		}
	})

	t.Run("one's own breakdown", func(t *testing.T) {
		b, err := svc.GetUserScoreBreakdown(ctx, caller(viewer), c.ID, viewer.ID)
		wantOK(t, err)
		if len(b.ForecastScores) != 1 || b.ForecastScores[0].ForecastID != fLate.ID || !scClose(b.OverallScore, 0.01) {
			t.Errorf("breakdown = %+v", b)
		}
	})

	t.Run("no scored forecast is NOT_FOUND", func(t *testing.T) {
		nobody := d.CreateUser(t, testdb.UserOpts{})
		d.CreateForecast(t, nobody.ID, pOpen.ID, 0.5)
		d.CreateForecast(t, nobody.ID, pVoid.ID, 0.5)
		for name, ids := range map[string][2]int64{
			"only unresolved and voided forecasts": {c.ID, nobody.ID},
			"unknown user":                         {c.ID, missingID},
			"unknown competition":                  {missingID, subject.ID},
		} {
			_, err := svc.GetUserScoreBreakdown(ctx, caller(viewer), ids[0], ids[1])
			if err == nil {
				t.Errorf("%s: no error", name)
				continue
			}
			opstest.WantError(t, err, ops.CodeNotFound, scNoScores)
		}
	})

	t.Run("a missing option forecast is 0 and a missing outcome false", func(t *testing.T) {
		// A choice forecast made before an option existed has no row for it;
		// the score is still non-null only when the view can compute one, so
		// seed the gap on the outcome side of a second forecaster's view.
		choice, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &c.ID})
		d.CreateChoiceForecast(t, subject.ID, choice.ID, []testdb.OptionProbability{{OptionID: options[0].ID, Probability: 0.2}, {OptionID: options[1].ID, Probability: 0.7}})
		d.CreateChoiceResolution(t, choice.ID, []testdb.OptionOutcome{{OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID, Outcome: false}}, testdb.ResolutionOpts{})
		// The breakdown asked for someone ELSE's id attaches that user's
		// probabilities, not the caller's.
		b, err := svc.GetUserScoreBreakdown(ctx, caller(viewer), c.ID, subject.ID)
		wantOK(t, err)
		var got []ops.ScoredOption
		for _, f := range b.ForecastScores {
			if f.PropID == choice.ID {
				got = f.Options
			}
		}
		if want := []ops.ScoredOption{{"A", 0.2, true}, {"B", 0.7, false}}; !slices.Equal(got, want) {
			t.Errorf("options = %+v, want %+v", got, want)
		}
	})
}

// Private competitions, and the two views. A session is bounded by
// row-level security alone; a bearer token reads in the member view, so a
// site admin's token gets nothing from a private competition they are not a
// member of, and gets it exactly as a missing competition is answered.
func TestScoresInPrivateCompetitionsAndBothViews(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	outsider := d.CreateUser(t, testdb.UserOpts{})
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	memberAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	d.AddMember(t, private.ID, member.ID, testdb.RoleForecaster)
	d.AddMember(t, private.ID, memberAdmin.ID, testdb.RoleForecaster)
	p := d.CreateCompetitionProp(t, private.ID, testdb.PropOpts{})
	d.CreateForecast(t, member.ID, p.ID, 0.8)
	d.CreateResolution(t, p.ID, true, testdb.ResolutionOpts{})

	sees := func(c *ops.Caller) string {
		scores, err := svc.GetCompetitionScores(ctx, c, private.ID, false)
		if err != nil {
			return outcome("", err)
		}
		_, err = svc.GetUserScoreBreakdown(ctx, c, private.ID, member.ID)
		return fmt.Sprintf("scores=%d breakdown=%s", len(scores.OverallScores), outcome("", err))
	}
	t.Run("a hidden competition answers as a missing one, with three empty lists", func(t *testing.T) {
		bearer := opstest.BearerCaller(siteAdmin, ops.ScopeRead)
		hidden, err := svc.GetCompetitionScores(ctx, bearer, private.ID, false)
		wantOK(t, err)
		missing, err := svc.GetCompetitionScores(ctx, bearer, missingID, false)
		wantOK(t, err)
		if !scEmpty(hidden) || !scEmpty(missing) {
			t.Errorf("hidden = %+v, missing = %+v", hidden, missing)
		}
		_, errHidden := svc.GetUserScoreBreakdown(ctx, bearer, private.ID, member.ID)
		_, errMissing := svc.GetUserScoreBreakdown(ctx, bearer, missingID, member.ID)
		if outcome("", errHidden) != outcome("", errMissing) {
			t.Errorf("hidden: %v, missing: %v", errHidden, errMissing)
		}
	})
	t.Run("the member view does not touch a public competition", func(t *testing.T) {
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		pp := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})
		d.CreateForecast(t, member.ID, pp.ID, 0.8)
		d.CreateResolution(t, pp.ID, true, testdb.ResolutionOpts{})
		for _, c := range []*ops.Caller{opstest.BearerCaller(siteAdmin, ops.ScopeRead), opstest.BearerCaller(outsider, ops.ScopeRead)} {
			s, err := svc.GetCompetitionScores(ctx, c, public.ID, false)
			wantOK(t, err)
			b, err := svc.GetUserScoreBreakdown(ctx, c, public.ID, member.ID)
			wantOK(t, err)
			if len(s.OverallScores) != 1 || len(b.ForecastScores) != 1 {
				t.Errorf("scores = %+v, breakdown = %+v", s, b)
			}
		}
	})

	for name, tc := range map[string]struct {
		caller *ops.Caller
		want   string
	}{
		"a member":                             {caller(member), "scores=1 breakdown=ok"},
		"a member's bearer token":              {opstest.BearerCaller(member, ops.ScopeRead), "scores=1 breakdown=ok"},
		"a non-member":                         {caller(outsider), "scores=0 breakdown=NOT_FOUND: " + scNoScores},
		"a non-member's bearer token":          {opstest.BearerCaller(outsider, ops.ScopeRead), "scores=0 breakdown=NOT_FOUND: " + scNoScores},
		"a site admin who is not a member":     {caller(siteAdmin), "scores=1 breakdown=ok"},
		"that site admin's bearer token":       {opstest.BearerCaller(siteAdmin, ops.ScopeRead), "scores=0 breakdown=NOT_FOUND: " + scNoScores},
		"a member site admin's bearer token":   {opstest.BearerCaller(memberAdmin, ops.ScopeRead), "scores=1 breakdown=ok"},
		"an admin impersonating the outsider":  {&ops.Caller{User: caller(outsider).User, Impersonator: &caller(siteAdmin).User}, "scores=0 breakdown=NOT_FOUND: " + scNoScores},
		"an admin impersonating the member":    {&ops.Caller{User: caller(member).User, Impersonator: &caller(siteAdmin).User}, "scores=1 breakdown=ok"},
		"a deactivated-looking zero-id caller": {&ops.Caller{}, "UNAUTHORIZED: " + scLoggedInScores},
	} {
		if got := sees(tc.caller); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

// The score rows of the caller matrix, operations.md section 4.3.
func TestCallerMatrixScores(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "S", "M", "CA", "SA"}
	u17a := "UNAUTHORIZED: " + scLoggedInScores
	u17b := "UNAUTHORIZED: " + scLoggedInUser
	nfScores := "NOT_FOUND: " + scNoScores

	scoresOf := func(competition func(f *fcFixture) int64) func(t *testing.T, f *fcFixture) string {
		return func(t *testing.T, f *fcFixture) string {
			s, err := f.svc.GetCompetitionScores(ctx, f.caller, competition(f), false)
			if err != nil {
				return outcome("", err)
			}
			return fmt.Sprintf("ok:rows=%d", len(s.OverallScores))
		}
	}
	breakdownOf := func(competition func(f *fcFixture) int64) func(t *testing.T, f *fcFixture) string {
		return func(t *testing.T, f *fcFixture) string {
			b, err := f.svc.GetUserScoreBreakdown(ctx, f.caller, competition(f), f.other.ID)
			if err != nil {
				return outcome("", err)
			}
			return fmt.Sprintf("ok:forecasts=%d", len(b.ForecastScores))
		}
	}
	public := func(f *fcFixture) int64 { return f.open.ID }
	private := func(f *fcFixture) int64 { return f.private.ID }

	rows := []struct {
		operation string
		run       func(t *testing.T, f *fcFixture) string
		want      [5]string
	}{
		{"getCompetitionScores (public)", scoresOf(public), [5]string{u17a, "ok:rows=1", "ok:rows=1", "ok:rows=1", "ok:rows=1"}},
		// ∅ for a non-member: success with nothing in it.
		{"getCompetitionScores (private)", scoresOf(private), [5]string{u17a, "ok:rows=0", "ok:rows=1", "ok:rows=1", "ok:rows=1"}},
		{"getUserScoreBreakdown (public, another user's id)", breakdownOf(public), [5]string{u17b, "ok:forecasts=1", "ok:forecasts=1", "ok:forecasts=1", "ok:forecasts=1"}},
		{"getUserScoreBreakdown (private, another user's id)", breakdownOf(private), [5]string{u17b, nfScores, "ok:forecasts=1", "ok:forecasts=1", "ok:forecasts=1"}},
	}
	for _, row := range rows {
		for i, kind := range kinds {
			t.Run(row.operation+"/"+kind, func(t *testing.T) {
				f := fcNewFixture(t, env, kind)
				if got := row.run(t, f); got != row.want[i] {
					t.Errorf("got  %s\nwant %s", got, row.want[i])
				}
			})
		}
	}
}

package ops_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Prop options (E19). Ported from lib/db_actions/prop-options.test.ts, every
// case, plus tests/integration/choice-props-rls "lets only a competition
// admin write prop_options" as far as the operation reaches (it can only
// rename; the insert half of that test is a schema test).

const (
	prOptionsNoneFound   = "Proposition not found or has no options"
	prOptionsNotYours    = "Proposition not found or you cannot edit it"
	prOptionsFrozen      = "Options cannot be added or removed; only their labels can change"
	prOptionsNotSignedIn = "You must be logged in to edit propositions"
)

// prLabels pairs option ids with new texts.
func prLabels(options []testdb.PropOption, texts ...string) ops.PropOptionsUpdate {
	var in ops.PropOptionsUpdate
	for i, text := range texts {
		in.Options = append(in.Options, ops.PropOptionLabel{ID: options[i].ID, Text: text})
	}
	return in
}

func TestUpdatePropOptions(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	owner := d.CreateUser(t, testdb.UserOpts{})
	me := caller(owner)
	// personal is a choice prop owned by owner.
	personal := func(t *testing.T, kind string, labels ...string) (testdb.Prop, []testdb.PropOption) {
		t.Helper()
		return d.CreateChoiceProp(t, kind, labels, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
	}
	texts := func(propID int64) []string { return prOptionTexts(prStoredOptions(t, d, propID)) }
	wantTexts := func(t *testing.T, propID int64, want ...string) {
		t.Helper()
		if got := texts(propID); !reflect.DeepEqual(got, want) {
			t.Errorf("options = %q, want %q", got, want)
		}
	}

	t.Run("renames the labels in place, trimmed, leaving ids and positions alone", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		wantOK(t, svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "  New York Knicks  ", "San Antonio Spurs")))
		want := []prOption{
			{ID: options[0].ID, Text: "New York Knicks", Position: 0},
			{ID: options[1].ID, Text: "San Antonio Spurs", Position: 1},
		}
		if got := prStoredOptions(t, d, prop.ID); !reflect.DeepEqual(got, want) {
			t.Errorf("options = %+v, want %+v", got, want)
		}
	})

	t.Run("swaps two labels in one call", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		// A permutation: each UPDATE lands on a label the other row still
		// holds, so this only commits because the (prop_id, text) uniqueness
		// is deferred to the end of the transaction.
		wantOK(t, svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Spurs", "Knicks")))
		want := []prOption{
			{ID: options[0].ID, Text: "Spurs", Position: 0},
			{ID: options[1].ID, Text: "Knicks", Position: 1},
		}
		if got := prStoredOptions(t, d, prop.ID); !reflect.DeepEqual(got, want) {
			t.Errorf("options = %+v, want %+v", got, want)
		}
	})

	t.Run("rotates three labels in one call", func(t *testing.T) {
		prop, options := personal(t, testdb.KindAnyOf, "Rain", "Snow", "Sleet")
		wantOK(t, svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Snow", "Sleet", "Rain")))
		wantTexts(t, prop.ID, "Snow", "Sleet", "Rain")
	})

	t.Run("accepts the options in any order of ids", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs", "Nets")
		in := ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{
			{ID: options[2].ID, Text: "Brooklyn"}, {ID: options[0].ID, Text: "New York"}, {ID: options[1].ID, Text: "San Antonio"},
		}}
		wantOK(t, svc.UpdatePropOptions(ctx, me, prop.ID, in))
		wantTexts(t, prop.ID, "New York", "San Antonio", "Brooklyn")
	})

	t.Run("refuses to remove an option and leaves the labels untouched", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs", "Nets")
		err := svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Renamed Knicks", "Renamed Spurs"))
		opstest.WantError(t, err, ops.CodeValidation, prOptionsFrozen)
		prNoFields(t, err)
		wantTexts(t, prop.ID, "Knicks", "Spurs", "Nets")
	})

	t.Run("refuses to add an option that does not belong to the prop", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		other, otherOptions := personal(t, testdb.KindOneOf, "Red", "Blue")
		in := prLabels(options, "Knicks", "Spurs")
		in.Options = append(in.Options, ops.PropOptionLabel{ID: otherOptions[0].ID, Text: "Nets"})
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, prop.ID, in), ops.CodeValidation, prOptionsFrozen)
		// Neither prop was touched.
		wantTexts(t, prop.ID, "Knicks", "Spurs")
		wantTexts(t, other.ID, "Red", "Blue")
	})

	t.Run("refuses an option swapped for another prop's, and a repeated id", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		_, otherOptions := personal(t, testdb.KindOneOf, "Red", "Blue")
		// The right number of options, one of them not this prop's.
		in := ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{{ID: options[0].ID, Text: "Renamed"}, {ID: otherOptions[0].ID, Text: "Stolen"}}}
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, prop.ID, in), ops.CodeValidation, prOptionsFrozen)
		// The same id twice in place of the two.
		in = ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{{ID: options[0].ID, Text: "Once"}, {ID: options[0].ID, Text: "Twice"}}}
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, prop.ID, in), ops.CodeValidation, prOptionsFrozen)
		wantTexts(t, prop.ID, "Knicks", "Spurs")
	})

	t.Run("rejects duplicate labels before touching the database", func(t *testing.T) {
		prop, options := personal(t, testdb.KindAnyOf, "Rain", "Snow")
		err := svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Sleet", " Sleet "))
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"Options must be unique"}})
		wantTexts(t, prop.ID, "Rain", "Snow")
	})

	t.Run("rejects a blank label", func(t *testing.T) {
		prop, options := personal(t, testdb.KindAnyOf, "Rain", "Snow")
		err := svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "   ", "Snow"))
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"Options cannot be blank"}})
		wantTexts(t, prop.ID, "Rain", "Snow")
	})

	t.Run("rejects too few, too many and too long labels, with every message that applies", func(t *testing.T) {
		prop, options := personal(t, testdb.KindAnyOf, "Rain", "Snow")
		// Validation runs before any query, so it does not matter that the
		// ids could never match.
		err := svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Only one"))
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"At least 2 options are required"}})

		err = svc.UpdatePropOptions(ctx, me, prop.ID, ops.PropOptionsUpdate{})
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"At least 2 options are required"}})

		err = svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "Rain", strings.Repeat("s", 201)))
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"Options must be at most 200 characters"}})

		var many ops.PropOptionsUpdate
		for i := 0; i < 21; i++ {
			many.Options = append(many.Options, ops.PropOptionLabel{ID: int64(i + 1), Text: ""})
		}
		err = svc.UpdatePropOptions(ctx, me, prop.ID, many)
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {
			"At most 20 options are allowed", "Options cannot be blank", "Options must be unique",
		}})
		// It applies to a prop that does not exist, too: no query has run.
		err = svc.UpdatePropOptions(ctx, me, missingID, prLabels(options, "Same", "Same"))
		prWantFields(t, err, prFixErrors, map[string][]string{"options": {"Options must be unique"}})
		wantTexts(t, prop.ID, "Rain", "Snow")
	})

	t.Run("is NOT_FOUND when the prop has no visible options", func(t *testing.T) {
		binary := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		in := ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{{ID: 1, Text: "A label"}, {ID: 2, Text: "Another label"}}}
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, binary.ID, in), ops.CodeNotFound, prOptionsNoneFound)
		if stored := prStoredOptions(t, d, binary.ID); len(stored) != 0 {
			t.Errorf("options = %+v", stored)
		}
		// The branch the old comment could not exercise: options hidden by
		// row-level security. Another user's personal choice prop.
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		stranger := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdatePropOptions(ctx, caller(stranger), prop.ID, prLabels(options, "Hidden", "From me"))
		opstest.WantError(t, err, ops.CodeNotFound, prOptionsNoneFound)
		wantTexts(t, prop.ID, "Knicks", "Spurs")
	})

	t.Run("is NOT_FOUND for a prop that does not exist", func(t *testing.T) {
		in := ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{{ID: 1, Text: "A label"}, {ID: 2, Text: "Another label"}}}
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, -1, in), ops.CodeNotFound, prOptionsNoneFound)
		opstest.WantError(t, svc.UpdatePropOptions(ctx, me, missingID, in), ops.CodeNotFound, prOptionsNoneFound)
	})

	t.Run("requires a logged-in user", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		err := svc.UpdatePropOptions(ctx, opstest.Anonymous, prop.ID, prLabels(options, "A label", "Another label"))
		opstest.WantError(t, err, ops.CodeUnauthorized, prOptionsNotSignedIn)
		// Before validation.
		err = svc.UpdatePropOptions(ctx, opstest.Anonymous, prop.ID, ops.PropOptionsUpdate{})
		opstest.WantError(t, err, ops.CodeUnauthorized, prOptionsNotSignedIn)
		wantTexts(t, prop.ID, "Knicks", "Spurs")
	})

	// Pins the schema property the two permutation tests above rely on: a
	// non-deferrable UNIQUE (prop_id, text) would reject the first UPDATE.
	t.Run("defers (prop_id, text) uniqueness to commit", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Red", "Blue")
		tx, err := d.Owner.Begin(ctx)
		wantOK(t, err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `UPDATE prop_options SET text = 'Blue' WHERE id = $1`, options[0].ID)
		wantOK(t, err)
		_, err = tx.Exec(ctx, `UPDATE prop_options SET text = 'Red' WHERE id = $1`, options[1].ID)
		wantOK(t, err)
		wantOK(t, tx.Commit(ctx))
		wantTexts(t, prop.ID, "Blue", "Red")
	})

	// "Options must be unique" at commit is matched on the constraint name
	// prop_options_prop_text_unique. The operation cannot reach it: it
	// renames every option of the prop in one call and has already refused
	// labels that are not unique after trimming, so no two rows can end up
	// equal. This pins what the mapping relies on: a duplicate left standing
	// is reported at COMMIT, not by the UPDATE, under exactly that name.
	t.Run("a duplicate left at commit is a violation of prop_options_prop_text_unique", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Red", "Blue")
		tx, err := d.Owner.Begin(ctx)
		wantOK(t, err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `UPDATE prop_options SET text = 'Blue' WHERE id = $1`, options[0].ID)
		wantOK(t, err) // not yet
		err = tx.Commit(ctx)
		violation, ok := db.AsViolation(err)
		if !ok || violation.Kind != db.UniqueViolation || violation.Constraint != "prop_options_prop_text_unique" {
			t.Fatalf("commit error = %v (%+v)", err, violation)
		}
		wantTexts(t, prop.ID, "Red", "Blue")
	})

	// choice-props-rls: the write policy on prop_options.
	t.Run("lets only a competition admin write prop_options", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		stranger := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, compAdmin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID, NoCategory: true})

		// A forecaster can read the options but not rename one: the policy
		// matches no rows, which the operation reports instead of a silent
		// success.
		err := svc.UpdatePropOptions(ctx, caller(member), prop.ID, prLabels(options, "hijacked", "B"))
		opstest.WantError(t, err, ops.CodeNotFound, prOptionsNotYours)
		// A non-member cannot even see them.
		err = svc.UpdatePropOptions(ctx, caller(stranger), prop.ID, prLabels(options, "hijacked", "B"))
		opstest.WantError(t, err, ops.CodeNotFound, prOptionsNoneFound)
		wantTexts(t, prop.ID, "A", "B")

		// The competition admin can, and so can a site admin who is not a
		// member.
		wantOK(t, svc.UpdatePropOptions(ctx, caller(compAdmin), prop.ID, prLabels(options, "A (revised)", "B")))
		wantTexts(t, prop.ID, "A (revised)", "B")
		wantOK(t, svc.UpdatePropOptions(ctx, caller(siteAdmin), prop.ID, prLabels(options, "A (revised)", "B (revised)")))
		wantTexts(t, prop.ID, "A (revised)", "B (revised)")
	})

	t.Run("a public season's options are a site admin's to rename; a reader sees them and is refused", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})

		err := svc.UpdatePropOptions(ctx, caller(reader), prop.ID, prLabels(options, "mine", "B"))
		opstest.WantError(t, err, ops.CodeNotFound, prOptionsNotYours)
		wantTexts(t, prop.ID, "A", "B")
		wantOK(t, svc.UpdatePropOptions(ctx, caller(siteAdmin), prop.ID, prLabels(options, "A!", "B!")))
		wantTexts(t, prop.ID, "A!", "B!")
	})

	// Forecasts and outcomes hang off option ids, which is why only the
	// labels may change: a rename keeps both.
	t.Run("renaming keeps the forecasts and outcomes attached to the options", func(t *testing.T) {
		prop, options := personal(t, testdb.KindOneOf, "Knicks", "Spurs")
		d.CreateChoiceForecast(t, owner.ID, prop.ID, []testdb.OptionProbability{
			{OptionID: options[0].ID, Probability: 0.75}, {OptionID: options[1].ID, Probability: 0.25}})
		d.CreateChoiceResolution(t, prop.ID, []testdb.OptionOutcome{
			{OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID, Outcome: false}}, testdb.ResolutionOpts{})

		wantOK(t, svc.UpdatePropOptions(ctx, me, prop.ID, prLabels(options, "New York", "San Antonio")))
		got, err := svc.GetProp(ctx, me, prop.ID)
		wantOK(t, err)
		if len(got.Options) != 2 {
			t.Fatalf("options = %+v", got.Options)
		}
		first := got.Options[0]
		if first.Text != "New York" || first.OptionID != options[0].ID || first.UserForecast == nil || *first.UserForecast != 0.75 ||
			first.Outcome == nil || !*first.Outcome {
			t.Errorf("first option = %+v", first)
		}
	})
}

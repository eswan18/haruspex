package ops_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Resolutions and voids (E27 to E29): ResolveProp, UnresolveProp and
// DeleteResolution. Ported from lib/db_actions/props.container.test.ts
// ("resolveProp against the database"), the resolveProp / unresolveProp /
// deleteResolution blocks of lib/db_actions/props.test.ts, "who may resolve a
// prop" of tests/integration/user-actions-rls, the two resolution cases of
// tests/integration/choice-props-rls, tests/integration/voided-props-schema
// and the resolve_prop cases of tests/integration/mcp-tools.

// rsRow is a resolutions row as the owner sees it.
type rsRow struct {
	ID         int64
	Resolution *bool
	Voided     bool
	Notes      *string
	UserID     *int64
}

// rsHeaders returns every resolutions row of a prop.
func rsHeaders(t *testing.T, d *testdb.DB, propID int64) []rsRow {
	t.Helper()
	rows, err := d.Owner.Query(ctx, `SELECT id, resolution, voided, notes, user_id FROM resolutions WHERE prop_id = $1 ORDER BY id`, propID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[rsRow])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// rsHeader returns the prop's resolutions row, or nil when it has none. More
// than one fails the test: a prop is settled once.
func rsHeader(t *testing.T, d *testdb.DB, propID int64) *rsRow {
	t.Helper()
	rows := rsHeaders(t, d, propID)
	switch len(rows) {
	case 0:
		return nil
	case 1:
		return &rows[0]
	}
	t.Fatalf("prop %d has %d resolutions rows", propID, len(rows))
	return nil
}

// rsOutcomes returns the prop's resolution_options rows, by option id.
func rsOutcomes(t *testing.T, d *testdb.DB, propID int64) map[int64]bool {
	t.Helper()
	rows, err := d.Owner.Query(ctx, `SELECT option_id, outcome FROM resolution_options WHERE prop_id = $1`, propID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var outcome bool
		if err := rows.Scan(&id, &outcome); err != nil {
			t.Fatal(err)
		}
		out[id] = outcome
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// rsWinner builds one outcome per option, true for the options at the given
// indexes.
func rsWinner(options []testdb.PropOption, winners ...int) []ops.OptionOutcome {
	out := make([]ops.OptionOutcome, len(options))
	for i, o := range options {
		out[i] = ops.OptionOutcome{OptionID: o.ID}
	}
	for _, w := range winners {
		out[w].Outcome = true
	}
	return out
}

// rsSeeded is rsWinner for the testdb factory.
func rsSeeded(options []testdb.PropOption, winners ...int) []testdb.OptionOutcome {
	out := make([]testdb.OptionOutcome, len(options))
	for i, o := range options {
		out[i] = testdb.OptionOutcome{OptionID: o.ID}
	}
	for _, w := range winners {
		out[w].Outcome = true
	}
	return out
}

func rsYes() ops.ResolveRequest { return ops.ResolveRequest{Resolution: testdb.Ptr(true)} }
func rsNo() ops.ResolveRequest  { return ops.ResolveRequest{Resolution: testdb.Ptr(false)} }

// rsBearer is the caller as an agent or API client sees things: the member
// view, with both scopes.
func rsBearer(u testdb.User) *ops.Caller {
	return opstest.BearerCaller(u, ops.ScopeRead, ops.ScopeWrite)
}

func rsBoolIs(got *bool, want bool) bool { return got != nil && *got == want }
func rsIDIs(got *int64, want int64) bool { return got != nil && *got == want }
func rsTextIs(got *string, want string) bool {
	return got != nil && *got == want
}

// rsPrivate is a private competition with an admin, a forecaster and one
// binary prop (the old privateSetup).
type rsPrivate struct {
	competition       testdb.Competition
	compAdmin, member testdb.User
	prop              testdb.Prop
}

func rsPrivateSetup(t *testing.T, d *testdb.DB) rsPrivate {
	t.Helper()
	p := rsPrivate{
		competition: d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}),
		compAdmin:   d.CreateUser(t, testdb.UserOpts{}),
		member:      d.CreateUser(t, testdb.UserOpts{}),
	}
	d.AddMember(t, p.competition.ID, p.compAdmin.ID, testdb.RoleAdmin)
	d.AddMember(t, p.competition.ID, p.member.ID, testdb.RoleForecaster)
	p.prop = d.CreateCompetitionProp(t, p.competition.ID, rsDeadlines())
	return p
}

// rsDeadlines are a private competition prop's own dates, both in the
// future: the prop is still open.
func rsDeadlines() testdb.PropOpts {
	return testdb.PropOpts{ForecastsDueDate: testdb.Ptr(at(7 * day)), ResolutionDueDate: testdb.Ptr(at(14 * day))}
}

const (
	rsCannotResolve   = "Only the prop's owner, a competition admin or a site admin can resolve it"
	rsCannotUnresolve = "Only the prop's owner, a competition admin or a site admin can unresolve it"
)

// The "resolveProp against the database" block of props.container.test.ts.
// Every case acts as a site admin on an ownerless prop outside any
// competition, as the old ones did.
func TestResolvePropAgainstTheDatabase(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	as := caller(admin)

	t.Run("writes a resolution header and no outcome rows for a binary prop", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Notes: ops.Some("per Reuters")}))
		h := rsHeader(t, d, prop.ID)
		if h == nil || !rsBoolIs(h.Resolution, true) || h.Voided || !rsTextIs(h.Notes, "per Reuters") || !rsIDIs(h.UserID, admin.ID) {
			t.Errorf("header = %+v", h)
		}
		if n := len(rsOutcomes(t, d, prop.ID)); n != 0 {
			t.Errorf("%d outcome rows, want none", n)
		}
	})

	t.Run("overwrites a binary resolution in place rather than adding a second one", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()))
		first := rsHeader(t, d, prop.ID)
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true}))
		rows := rsHeaders(t, d, prop.ID)
		if len(rows) != 1 || rows[0].ID != first.ID || !rsBoolIs(rows[0].Resolution, false) {
			t.Errorf("rows = %+v, want the one row %d now false", rows, first.ID)
		}
	})

	t.Run("writes a null header and one outcome row per option for a one_of prop", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Knicks", "Spurs", "Nets"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1)}))
		h := rsHeader(t, d, prop.ID)
		if h == nil || h.Resolution != nil || h.Voided || !rsIDIs(h.UserID, admin.ID) {
			t.Errorf("header = %+v, want a null resolution", h)
		}
		got := rsOutcomes(t, d, prop.ID)
		if len(got) != 3 || got[options[0].ID] || !got[options[1].ID] || got[options[2].ID] {
			t.Errorf("outcomes = %v", got)
		}
	})

	t.Run("replaces the outcome rows when overwriting with a different winner", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Knicks", "Spurs"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}))
		first := rsHeader(t, d, prop.ID)
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1), Overwrite: true}))
		rows := rsHeaders(t, d, prop.ID)
		if len(rows) != 1 || rows[0].ID != first.ID {
			t.Errorf("rows = %+v, want the one row %d", rows, first.ID)
		}
		got := rsOutcomes(t, d, prop.ID)
		if len(got) != 2 || got[options[0].ID] || !got[options[1].ID] {
			t.Errorf("outcomes = %v, want only the second true", got)
		}
	})

	t.Run("accepts an any_of prop resolved with every option false", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"Rain", "Snow"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options)}))
		got := rsOutcomes(t, d, prop.ID)
		if len(got) != 2 || got[options[0].ID] || got[options[1].ID] {
			t.Errorf("outcomes = %v, want two rows, both false", got)
		}
	})

	t.Run("rejects a one_of prop with two winners and writes nothing", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Knicks", "Spurs"}, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0, 1)})
		opstest.WantError(t, err, ops.CodeValidation, "A pick-one prop must resolve with exactly one option true")
		if rsHeader(t, d, prop.ID) != nil || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Error("something was written")
		}
	})

	t.Run("unresolveProp removes a choice resolution and its outcome rows", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"Rain", "Snow"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}))
		if len(rsOutcomes(t, d, prop.ID)) != 2 {
			t.Fatal("the resolution wrote no outcome rows")
		}
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		if rsHeader(t, d, prop.ID) != nil || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Error("the header or its outcome rows survived")
		}
	})

	t.Run("voids a resolved one_of prop and clears its outcomes", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Knicks", "Spurs"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}))
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		h := rsHeader(t, d, prop.ID)
		if h == nil || !h.Voided || h.Resolution != nil {
			t.Errorf("header = %+v, want a void", h)
		}
		if n := len(rsOutcomes(t, d, prop.ID)); n != 0 {
			t.Errorf("%d outcome rows left under a void", n)
		}
	})

	t.Run("un-voids a binary prop by overwriting with an answer", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void}))
		if h := rsHeader(t, d, prop.ID); h == nil || !h.Voided || h.Resolution != nil {
			t.Fatalf("header = %+v, want a void", h)
		}
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Overwrite: true}))
		if h := rsHeader(t, d, prop.ID); h == nil || h.Voided || !rsBoolIs(h.Resolution, true) {
			t.Errorf("header = %+v, want an answer of true", h)
		}
	})

	t.Run("un-voids an any_of prop by overwriting with outcomes", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"Rain", "Snow"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void}))
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0, 1), Overwrite: true}))
		h := rsHeader(t, d, prop.ID)
		if h == nil || h.Voided || h.Resolution != nil {
			t.Errorf("header = %+v, want an un-voided choice header", h)
		}
		got := rsOutcomes(t, d, prop.ID)
		if len(got) != 2 || !got[options[0].ID] || !got[options[1].ID] {
			t.Errorf("outcomes = %v, want both true", got)
		}
	})

	t.Run("refuses voided together with a resolution or outcomes", func(t *testing.T) {
		binary := d.CreateProp(t, testdb.PropOpts{})
		choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		withValue := svc.ResolveProp(ctx, as, binary.ID, ops.ResolveRequest{Voided: ops.Void, Resolution: testdb.Ptr(true)})
		withOutcomes := svc.ResolveProp(ctx, as, choice.ID, ops.ResolveRequest{Voided: ops.Void, Outcomes: rsWinner(options, 0)})
		for _, err := range []error{withValue, withOutcomes} {
			opstest.WantError(t, err, ops.CodeValidation, "A void carries no resolution or outcomes")
		}
		if rsHeader(t, d, binary.ID) != nil || rsHeader(t, d, choice.ID) != nil {
			t.Error("a header was written")
		}
	})

	t.Run("refuses to void an already-resolved prop without overwrite", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()))
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void})
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", prop.ID))
		if h := rsHeader(t, d, prop.ID); h == nil || !rsBoolIs(h.Resolution, true) || h.Voided {
			t.Errorf("header = %+v, want the answer untouched", h)
		}
	})

	t.Run("a void made over an answer drops the answer's notes and names who voided it", func(t *testing.T) {
		first := d.CreateAdminUser(t, testdb.UserOpts{})
		second := d.CreateAdminUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, caller(first), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Notes: ops.Some("per Reuters")}))
		wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		if h := rsHeader(t, d, prop.ID); h == nil || !h.Voided || h.Notes != nil || !rsIDIs(h.UserID, second.ID) {
			t.Errorf("header = %+v, want a void with no notes by the second admin", h)
		}
	})

	t.Run("an answer made over a void drops the void's reason", func(t *testing.T) {
		first := d.CreateAdminUser(t, testdb.UserOpts{})
		second := d.CreateAdminUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, caller(first), prop.ID, ops.ResolveRequest{Voided: ops.Void, Notes: ops.Some("condition failed")}))
		wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true}))
		h := rsHeader(t, d, prop.ID)
		if h == nil || h.Voided || !rsBoolIs(h.Resolution, false) || h.Notes != nil || !rsIDIs(h.UserID, second.ID) {
			t.Errorf("header = %+v, want an answer of false with no notes by the second admin", h)
		}
	})

	t.Run("refuses a voided flag that is not a boolean and leaves the outcomes", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}))
		// The body said "voided": "false". A truthy string must not pass as
		// a void, delete the outcomes and then be stored as false.
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.VoidedFlag{Set: true, Invalid: true}, Overwrite: true})
		opstest.WantError(t, err, ops.CodeValidation, "voided must be true or false")
		if n := len(rsOutcomes(t, d, prop.ID)); n != 2 {
			t.Errorf("%d outcome rows, want the two left alone", n)
		}
	})
}

// The resolveProp block of props.test.ts. Those ran against a mocked
// database; here the same names assert the real behaviour. Two of them
// ("should accept an any_of prop resolved with every option false", "should
// replace the option rows when overwriting a choice resolution") only
// asserted which mock was called and are covered, against the database, by
// the container cases above; they are repeated here in short for the name.
func TestResolveProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	as := caller(admin)

	t.Run("should resolve prop when no existing resolution", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()))
		// Who resolved it comes from the session; absent notes are NULL.
		if h := rsHeader(t, d, prop.ID); h == nil || !rsBoolIs(h.Resolution, true) || h.Notes != nil || !rsIDIs(h.UserID, admin.ID) {
			t.Errorf("header = %+v", h)
		}
	})

	t.Run("should reject resolution when already resolved without overwrite", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, prop.ID, false, testdb.ResolutionOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", prop.ID))
		if h := rsHeader(t, d, prop.ID); !rsBoolIs(h.Resolution, false) {
			t.Errorf("header = %+v, want it still false", h)
		}
	})

	t.Run("should update resolution when overwrite is true", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, prop.ID, false, testdb.ResolutionOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Overwrite: true}))
		if h := rsHeader(t, d, prop.ID); !rsBoolIs(h.Resolution, true) {
			t.Errorf("header = %+v, want it true", h)
		}
	})

	t.Run("should reject a prop that does not exist", func(t *testing.T) {
		err := svc.ResolveProp(ctx, as, missingID, rsYes())
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
	})

	t.Run("should reject outcomes on a yes/no prop", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{{OptionID: 1, Outcome: true}}})
		opstest.WantError(t, err, ops.CodeValidation, "Yes/no propositions resolve with a single true/false")
	})

	t.Run("should reject a yes/no prop with neither a resolution nor outcomes", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{})
		opstest.WantError(t, err, ops.CodeValidation, "Yes/no propositions resolve with a single true/false")
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("a header was written")
		}
	})

	t.Run("should reject a single resolution on a choice prop", func(t *testing.T) {
		prop, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeValidation, "Choice propositions resolve with an outcome per option")
	})

	t.Run("should reject a pick-one prop resolved with two true outcomes", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0, 1)})
		opstest.WantError(t, err, ops.CodeValidation, "A pick-one prop must resolve with exactly one option true")
	})

	t.Run("should reject outcomes that miss one of the prop's options", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options[:1], 0)})
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Missing outcome for option %d", options[1].ID))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("a header was written")
		}
	})

	t.Run("should accept an any_of prop resolved with every option false", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options)}))
	})

	t.Run("should replace the option rows when overwriting a choice resolution", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateChoiceResolution(t, prop.ID, rsSeeded(options, 0), testdb.ResolutionOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1), Overwrite: true}))
		got := rsOutcomes(t, d, prop.ID)
		if len(got) != 2 || got[options[0].ID] || !got[options[1].ID] {
			t.Errorf("outcomes = %v", got)
		}
	})
}

// What a resolution must carry for each kind, the outcome messages, and the
// order the refusals come in.
func TestResolvePropShapeAndCheckOrder(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	as := caller(admin)

	const (
		voidCarries = "A void carries no resolution or outcomes"
		yesNo       = "Yes/no propositions resolve with a single true/false"
		perOption   = "Choice propositions resolve with an outcome per option"
	)
	invalidVoided := ops.VoidedFlag{Set: true, Invalid: true}

	t.Run("the shape each kind needs", func(t *testing.T) {
		binary := d.CreateProp(t, testdb.PropOpts{})
		oneOf, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		anyOf, anyOptions := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		empty := []ops.OptionOutcome{}
		cases := []struct {
			name   string
			propID int64
			in     ops.ResolveRequest
			want   string
		}{
			{"a void with a resolution", binary.ID, ops.ResolveRequest{Voided: ops.Void, Resolution: testdb.Ptr(false)}, voidCarries},
			{"a void with outcomes", oneOf.ID, ops.ResolveRequest{Voided: ops.Void, Outcomes: rsWinner(options, 0)}, voidCarries},
			{"a void with an empty outcomes list: the list was still supplied", anyOf.ID, ops.ResolveRequest{Voided: ops.Void, Outcomes: empty}, voidCarries},
			{"a void of a binary prop with outcomes", binary.ID, ops.ResolveRequest{Voided: ops.Void, Outcomes: empty}, voidCarries},
			{"binary with nothing", binary.ID, ops.ResolveRequest{}, yesNo},
			{"binary with voided sent as false and nothing else", binary.ID, ops.ResolveRequest{Voided: ops.VoidedFlag{Set: true}}, yesNo},
			{"binary with outcomes only", binary.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}, yesNo},
			{"binary with a resolution and outcomes", binary.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Outcomes: empty}, yesNo},
			{"one_of with nothing", oneOf.ID, ops.ResolveRequest{}, perOption},
			{"one_of with a resolution only", oneOf.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true)}, perOption},
			{"one_of with outcomes and a resolution", oneOf.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Outcomes: rsWinner(options, 0)}, perOption},
			{"any_of with a resolution only", anyOf.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false)}, perOption},
			{"any_of with outcomes and a resolution", anyOf.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Outcomes: rsWinner(anyOptions)}, perOption},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				opstest.WantError(t, svc.ResolveProp(ctx, as, c.propID, c.in), ops.CodeValidation, c.want)
			})
		}
		for _, id := range []int64{binary.ID, oneOf.ID, anyOf.ID} {
			if rsHeader(t, d, id) != nil {
				t.Errorf("prop %d was settled by a refused request", id)
			}
		}
	})

	t.Run("an empty outcomes list is supplied, so a choice prop gets the per-option messages", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A"}, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{}})
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Missing outcome for option %d", options[0].ID))
	})

	t.Run("outcome messages are joined with \"; \" in order: unknown, repeated, then missing", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		a, b := options[0].ID, options[1].ID
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{
			{OptionID: missingID, Outcome: true}, {OptionID: a, Outcome: true}, {OptionID: a, Outcome: true},
		}})
		// The two winners are not mentioned: the pick-one rule is only
		// applied to outcomes that cover the options.
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf(
			"Unknown option %d; Option %d appears more than once; Missing outcome for option %d", missingID, a, b))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("a header was written")
		}
	})

	t.Run("a one_of prop needs exactly one option true: none is refused too", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		for _, winners := range [][]int{{}, {0, 2}, {0, 1, 2}} {
			err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, winners...)})
			opstest.WantError(t, err, ops.CodeValidation, "A pick-one prop must resolve with exactly one option true")
		}
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 2)}))
	})

	t.Run("an any_of prop takes any number true", func(t *testing.T) {
		for _, winners := range [][]int{{}, {1}, {0, 1, 2}} {
			prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B", "C"}, testdb.PropOpts{})
			wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, winners...)}))
			if got := rsOutcomes(t, d, prop.ID); len(got) != 3 {
				t.Errorf("outcomes = %v", got)
			}
		}
	})

	t.Run("the outcomes may come in any order", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{
			{OptionID: options[2].ID}, {OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID},
		}}))
		if got := rsOutcomes(t, d, prop.ID); !got[options[0].ID] || got[options[1].ID] || got[options[2].ID] {
			t.Errorf("outcomes = %v", got)
		}
	})

	t.Run("checks come in order", func(t *testing.T) {
		binary := d.CreateProp(t, testdb.PropOpts{})
		choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateResolution(t, binary.ID, true, testdb.ResolutionOpts{})
		d.CreateChoiceResolution(t, choice.ID, rsSeeded(options, 0), testdb.ResolutionOpts{})

		// 1. Signed in, before anything is looked at.
		err := svc.ResolveProp(ctx, opstest.Anonymous, missingID, ops.ResolveRequest{Voided: invalidVoided})
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to resolve propositions")
		// 2. The voided flag, before the prop is read.
		err = svc.ResolveProp(ctx, caller(reader), missingID, ops.ResolveRequest{Voided: invalidVoided})
		opstest.WantError(t, err, ops.CodeValidation, "voided must be true or false")
		// 3. The prop, before the permission.
		err = svc.ResolveProp(ctx, caller(reader), missingID, ops.ResolveRequest{})
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		// 4. The permission, before the shape.
		err = svc.ResolveProp(ctx, caller(reader), binary.ID, ops.ResolveRequest{})
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		// 5. The shape, before the outcomes and before "already resolved".
		err = svc.ResolveProp(ctx, as, binary.ID, ops.ResolveRequest{})
		opstest.WantError(t, err, ops.CodeValidation, yesNo)
		err = svc.ResolveProp(ctx, as, choice.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Outcomes: rsWinner(options, 0, 1)})
		opstest.WantError(t, err, ops.CodeValidation, perOption)
		// 6. The outcomes, before "already resolved".
		err = svc.ResolveProp(ctx, as, choice.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0, 1)})
		opstest.WantError(t, err, ops.CodeValidation, "A pick-one prop must resolve with exactly one option true")
		// 7. Already resolved, last.
		err = svc.ResolveProp(ctx, as, choice.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1)})
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", choice.ID))
		err = svc.ResolveProp(ctx, as, binary.ID, rsNo())
		opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", binary.ID))

		if h := rsHeader(t, d, binary.ID); !rsBoolIs(h.Resolution, true) {
			t.Errorf("binary header = %+v, want it untouched", h)
		}
		if got := rsOutcomes(t, d, choice.ID); !got[options[0].ID] || got[options[1].ID] {
			t.Errorf("choice outcomes = %v, want them untouched", got)
		}
	})

	t.Run("a void counts as a resolution: resolving over one needs overwrite", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateVoidResolution(t, prop.ID, testdb.ResolutionOpts{})
		for _, in := range []ops.ResolveRequest{rsYes(), {Voided: ops.Void}} {
			err := svc.ResolveProp(ctx, as, prop.ID, in)
			opstest.WantError(t, err, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", prop.ID))
		}
		if h := rsHeader(t, d, prop.ID); h == nil || !h.Voided {
			t.Errorf("header = %+v, want the void untouched", h)
		}
	})

	t.Run("a void writes a null header for every kind, by the caller, with the notes", func(t *testing.T) {
		binary := d.CreateProp(t, testdb.PropOpts{})
		oneOf, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		anyOf, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		for _, id := range []int64{binary.ID, oneOf.ID, anyOf.ID} {
			wantOK(t, svc.ResolveProp(ctx, as, id, ops.ResolveRequest{Voided: ops.Void, Notes: ops.Some("condition failed")}))
			h := rsHeader(t, d, id)
			if h == nil || !h.Voided || h.Resolution != nil || !rsTextIs(h.Notes, "condition failed") || !rsIDIs(h.UserID, admin.ID) {
				t.Errorf("prop %d header = %+v", id, h)
			}
			if n := len(rsOutcomes(t, d, id)); n != 0 {
				t.Errorf("prop %d has %d outcome rows under a void", id, n)
			}
		}
	})

	t.Run("notes on a first resolution: absent and null are both NULL", func(t *testing.T) {
		for _, notes := range []ops.Optional[string]{{}, ops.Null[string]()} {
			prop := d.CreateProp(t, testdb.PropOpts{})
			wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Notes: notes}))
			if h := rsHeader(t, d, prop.ID); h == nil || h.Notes != nil || !rsBoolIs(h.Resolution, false) {
				t.Errorf("header = %+v", h)
			}
		}
	})

	t.Run("overwrite on a prop with no resolution just resolves it", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Overwrite: true}))
		if h := rsHeader(t, d, prop.ID); h == nil || !rsBoolIs(h.Resolution, true) || !rsIDIs(h.UserID, admin.ID) {
			t.Errorf("header = %+v", h)
		}
	})
}

// What an overwrite keeps and what it replaces (operations.md 6.4 item 29).
func TestResolvePropOverwriteSemantics(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	first := d.CreateAdminUser(t, testdb.UserOpts{})
	second := d.CreateAdminUser(t, testdb.UserOpts{})
	original := testdb.ResolutionOpts{Notes: testdb.Ptr("original"), UserID: &first.ID}

	notes := []struct {
		name string
		in   ops.Optional[string]
		// kept is the stored notes after an overwrite that does not switch
		// between a void and an answer; switched is after one that does.
		kept, switched *string
	}{
		{"notes absent", ops.Optional[string]{}, testdb.Ptr("original"), nil},
		{"notes null", ops.Null[string](), nil, nil},
		{"notes given", ops.Some("revised"), testdb.Ptr("revised"), testdb.Ptr("revised")},
	}
	same := func(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

	for _, n := range notes {
		t.Run("answer over answer keeps the original resolver; "+n.name, func(t *testing.T) {
			prop := d.CreateProp(t, testdb.PropOpts{})
			seeded := d.CreateResolution(t, prop.ID, true, original)
			wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Notes: n.in, Overwrite: true}))
			h := rsHeader(t, d, prop.ID)
			if h.ID != seeded.ID || !rsBoolIs(h.Resolution, false) || h.Voided || !rsIDIs(h.UserID, first.ID) || !same(h.Notes, n.kept) {
				t.Errorf("header = %+v (notes %v), want resolver %d and notes %v", h, rsDeref(h.Notes), first.ID, rsDeref(n.kept))
			}
		})

		t.Run("void over void keeps the original resolver; "+n.name, func(t *testing.T) {
			prop := d.CreateProp(t, testdb.PropOpts{})
			seeded := d.CreateVoidResolution(t, prop.ID, original)
			wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Voided: ops.Void, Notes: n.in, Overwrite: true}))
			h := rsHeader(t, d, prop.ID)
			if h.ID != seeded.ID || h.Resolution != nil || !h.Voided || !rsIDIs(h.UserID, first.ID) || !same(h.Notes, n.kept) {
				t.Errorf("header = %+v (notes %v), want resolver %d and notes %v", h, rsDeref(h.Notes), first.ID, rsDeref(n.kept))
			}
		})

		t.Run("void over answer is a new settlement by the caller; "+n.name, func(t *testing.T) {
			prop := d.CreateProp(t, testdb.PropOpts{})
			seeded := d.CreateResolution(t, prop.ID, true, original)
			wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Voided: ops.Void, Notes: n.in, Overwrite: true}))
			h := rsHeader(t, d, prop.ID)
			if h.ID != seeded.ID || h.Resolution != nil || !h.Voided || !rsIDIs(h.UserID, second.ID) || !same(h.Notes, n.switched) {
				t.Errorf("header = %+v (notes %v), want resolver %d and notes %v", h, rsDeref(h.Notes), second.ID, rsDeref(n.switched))
			}
		})

		t.Run("answer over void is a new settlement by the caller; "+n.name, func(t *testing.T) {
			prop := d.CreateProp(t, testdb.PropOpts{})
			seeded := d.CreateVoidResolution(t, prop.ID, original)
			wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Notes: n.in, Overwrite: true}))
			h := rsHeader(t, d, prop.ID)
			if h.ID != seeded.ID || !rsBoolIs(h.Resolution, true) || h.Voided || !rsIDIs(h.UserID, second.ID) || !same(h.Notes, n.switched) {
				t.Errorf("header = %+v (notes %v), want resolver %d and notes %v", h, rsDeref(h.Notes), second.ID, rsDeref(n.switched))
			}
		})
	}

	t.Run("a resolution with no recorded resolver stays that way when not switched", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true}))
		if h := rsHeader(t, d, prop.ID); h.UserID != nil || !rsBoolIs(h.Resolution, false) {
			t.Errorf("header = %+v, want no resolver", h)
		}
	})

	t.Run("a choice prop: outcomes replaced, cleared by a void, written again when un-voided, one header throughout", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, caller(first), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0), Notes: ops.Some("first call")}))
		header := rsHeader(t, d, prop.ID)

		// Same kind of settlement: resolver and notes stay, outcomes change.
		wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 2), Overwrite: true}))
		h := rsHeader(t, d, prop.ID)
		got := rsOutcomes(t, d, prop.ID)
		if h.ID != header.ID || !rsIDIs(h.UserID, first.ID) || !rsTextIs(h.Notes, "first call") || h.Resolution != nil ||
			len(got) != 3 || got[options[0].ID] || got[options[1].ID] || !got[options[2].ID] {
			t.Fatalf("after the overwrite: header %+v, outcomes %v", h, got)
		}

		// Voiding: a switch. The outcome rows go, or the commit would fail.
		wantOK(t, svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		h = rsHeader(t, d, prop.ID)
		if h.ID != header.ID || !h.Voided || h.Notes != nil || !rsIDIs(h.UserID, second.ID) || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Fatalf("after the void: header %+v, outcomes %v", h, rsOutcomes(t, d, prop.ID))
		}

		// Un-voiding: a switch again, with new outcomes.
		wantOK(t, svc.ResolveProp(ctx, caller(first), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1), Notes: ops.Some("after all"), Overwrite: true}))
		h = rsHeader(t, d, prop.ID)
		got = rsOutcomes(t, d, prop.ID)
		if h.ID != header.ID || h.Voided || h.Resolution != nil || !rsTextIs(h.Notes, "after all") || !rsIDIs(h.UserID, first.ID) ||
			len(got) != 3 || got[options[0].ID] || !got[options[1].ID] || got[options[2].ID] {
			t.Fatalf("after un-voiding: header %+v, outcomes %v", h, got)
		}
	})

	t.Run("a refused overwrite leaves the old outcomes in place", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateChoiceResolution(t, prop.ID, rsSeeded(options, 0), original)
		err := svc.ResolveProp(ctx, caller(second), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options), Overwrite: true})
		opstest.WantError(t, err, ops.CodeValidation, "A pick-one prop must resolve with exactly one option true")
		if got := rsOutcomes(t, d, prop.ID); len(got) != 2 || !got[options[0].ID] {
			t.Errorf("outcomes = %v, want them untouched", got)
		}
	})
}

func rsDeref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// Deadlines are not checked, and what was written is what the reads show.
func TestResolvePropIgnoresDeadlinesAndShowsInReads(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	as := caller(admin)
	open := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(30 * day), EndDate: time.Now().Add(60 * day)})

	t.Run("a prop still open for forecasts can be resolved", func(t *testing.T) {
		prop := d.CreateCompetitionProp(t, open.ID, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(true), Notes: ops.Some("early")}))
		got, err := svc.GetProp(ctx, as, prop.ID)
		wantOK(t, err)
		h := rsHeader(t, d, prop.ID)
		if !rsIDIs(got.ResolutionID, h.ID) || !rsBoolIs(got.Resolution, true) || !rsBoolIs(got.ResolutionVoided, false) ||
			!rsIDIs(got.ResolutionUserID, admin.ID) || !rsTextIs(got.ResolutionNotes, "early") || len(got.Options) != 0 {
			t.Errorf("GetProp = %+v", got)
		}
		if got.CompetitionForecastsCloseDate == nil || !got.CompetitionForecastsCloseDate.After(time.Now()) {
			t.Errorf("the prop was meant to be open; close date %v", got.CompetitionForecastsCloseDate)
		}
	})

	t.Run("a prop still open for forecasts can be voided", func(t *testing.T) {
		prop := d.CreateCompetitionProp(t, open.ID, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void}))
		got, err := svc.GetProp(ctx, as, prop.ID)
		wantOK(t, err)
		if got.ResolutionID == nil || got.Resolution != nil || !rsBoolIs(got.ResolutionVoided, true) {
			t.Errorf("GetProp = %+v, want a void", got)
		}
	})

	t.Run("a resolved choice prop reads as settled with a null resolution and an outcome per option", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &open.ID})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1)}))
		got, err := svc.GetProp(ctx, as, prop.ID)
		wantOK(t, err)
		if got.ResolutionID == nil || got.Resolution != nil || !rsBoolIs(got.ResolutionVoided, false) || len(got.Options) != 2 ||
			!rsBoolIs(got.Options[0].Outcome, false) || !rsBoolIs(got.Options[1].Outcome, true) {
			t.Errorf("GetProp = %+v", got)
		}

		// Voided: still settled, and the options have no outcome again.
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		got, err = svc.GetProp(ctx, as, prop.ID)
		wantOK(t, err)
		if got.ResolutionID == nil || !rsBoolIs(got.ResolutionVoided, true) || len(got.Options) != 2 ||
			got.Options[0].Outcome != nil || got.Options[1].Outcome != nil {
			t.Errorf("GetProp after the void = %+v", got)
		}

		// Unresolved: nothing at all.
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		got, err = svc.GetProp(ctx, as, prop.ID)
		wantOK(t, err)
		if got.ResolutionID != nil || got.Resolution != nil || got.ResolutionVoided != nil || got.Options[0].Outcome != nil {
			t.Errorf("GetProp after unresolving = %+v", got)
		}
	})
}

// The unresolveProp block of props.test.ts ("should delete resolution") and
// the rest of what E28 does.
func TestUnresolvePropRemovesAResolution(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	as := caller(admin)

	t.Run("should delete resolution", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("the resolution is still there")
		}
	})

	t.Run("removes a void exactly as it removes an answer", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateVoidResolution(t, prop.ID, testdb.ResolutionOpts{Notes: testdb.Ptr("condition failed")})
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("the void is still there")
		}
		// And the prop can be settled afresh, without overwrite.
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()))
	})

	t.Run("a choice resolution's outcome rows go with it", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateChoiceResolution(t, prop.ID, rsSeeded(options, 0), testdb.ResolutionOpts{})
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		if rsHeader(t, d, prop.ID) != nil || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Error("the header or its outcome rows survived")
		}
	})

	t.Run("a prop with no resolution is NOT_FOUND, naming the prop", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		err := svc.UnresolveProp(ctx, as, prop.ID)
		opstest.WantError(t, err, ops.CodeNotFound, fmt.Sprintf("Proposition %d has no resolution", prop.ID))
		// Twice in a row: the second finds nothing left.
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		err = svc.UnresolveProp(ctx, as, prop.ID)
		opstest.WantError(t, err, ops.CodeNotFound, fmt.Sprintf("Proposition %d has no resolution", prop.ID))
	})

	t.Run("refusals, in order", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		err := svc.UnresolveProp(ctx, opstest.Anonymous, prop.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to unresolve propositions")
		err = svc.UnresolveProp(ctx, caller(reader), missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		err = svc.UnresolveProp(ctx, as, missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		// The permission comes before "has no resolution".
		unresolved := d.CreateProp(t, testdb.PropOpts{})
		for _, id := range []int64{prop.ID, unresolved.ID} {
			err = svc.UnresolveProp(ctx, caller(reader), id)
			opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotUnresolve)
		}
		if rsHeader(t, d, prop.ID) == nil {
			t.Error("a refused caller removed the resolution")
		}
	})

	// CHANGED ON PURPOSE (was "it has no view: a bearer site admin may
	// unresolve what they are not part of", which pinned the resolution
	// being removed): the prop is read in the caller's view first.
	t.Run("it reads in the caller's view: a bearer site admin cannot unresolve what they are not part of", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		d.CreateResolution(t, personal.ID, true, testdb.ResolutionOpts{})
		err := svc.UnresolveProp(ctx, rsBearer(admin), personal.ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		if rsHeader(t, d, personal.ID) == nil {
			t.Fatal("the resolution was removed")
		}
		// The same admin's session still may.
		wantOK(t, svc.UnresolveProp(ctx, caller(admin), personal.ID))
		if rsHeader(t, d, personal.ID) != nil {
			t.Error("the resolution is still there")
		}
	})
}

// The deleteResolution block of props.test.ts ("should delete resolution by
// id") and the rest of what E29 does.
func TestDeleteResolution(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	as := caller(admin)

	t.Run("should delete resolution by id", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		other := d.CreateProp(t, testdb.PropOpts{})
		resolution := d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		d.CreateResolution(t, other.ID, false, testdb.ResolutionOpts{})
		wantOK(t, svc.DeleteResolution(ctx, as, resolution.ID))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("the resolution is still there")
		}
		if rsHeader(t, d, other.ID) == nil {
			t.Error("another prop's resolution went too")
		}
	})

	t.Run("deletes a void, and a choice resolution with its outcome rows", func(t *testing.T) {
		voided := d.CreateProp(t, testdb.PropOpts{})
		void := d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
		wantOK(t, svc.DeleteResolution(ctx, as, void.ID))
		choice, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		resolution := d.CreateChoiceResolution(t, choice.ID, rsSeeded(options, 0, 1), testdb.ResolutionOpts{})
		wantOK(t, svc.DeleteResolution(ctx, as, resolution.ID))
		if rsHeader(t, d, voided.ID) != nil || rsHeader(t, d, choice.ID) != nil || len(rsOutcomes(t, d, choice.ID)) != 0 {
			t.Error("something survived")
		}
	})

	t.Run("refusals, in order", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		resolution := d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		err := svc.DeleteResolution(ctx, opstest.Anonymous, resolution.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to delete resolutions")
		err = svc.DeleteResolution(ctx, caller(reader), missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Resolution not found")
		err = svc.DeleteResolution(ctx, as, missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Resolution not found")
		// TRAP: the verb is "unresolve" here too.
		err = svc.DeleteResolution(ctx, caller(reader), resolution.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotUnresolve)
		if rsHeader(t, d, prop.ID) == nil {
			t.Error("a refused caller removed the resolution")
		}
		// Gone once deleted: the same id is then not found.
		wantOK(t, svc.DeleteResolution(ctx, as, resolution.ID))
		err = svc.DeleteResolution(ctx, as, resolution.ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Resolution not found")
	})
}

// "who may resolve a prop" of user-actions-rls.integration.test.ts: the real
// policies, through the operations.
func TestWhoMayResolveAProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("refuses a reader resolving a public season's prop", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(30 * day), EndDate: time.Now().Add(60 * day)})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		err := svc.ResolveProp(ctx, caller(reader), prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("a resolution was written")
		}
	})

	t.Run("refuses a forecaster resolving a private competition's prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		err := svc.ResolveProp(ctx, caller(p.member), p.prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		if rsHeader(t, d, p.prop.ID) != nil {
			t.Error("a resolution was written")
		}
	})

	t.Run("refuses a forecaster voiding a private competition's prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		err := svc.ResolveProp(ctx, caller(p.member), p.prop.ID, ops.ResolveRequest{Voided: ops.Void})
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		if rsHeader(t, d, p.prop.ID) != nil {
			t.Error("a resolution was written")
		}
	})

	t.Run("refuses a forecaster resolving a private competition's choice prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		opts := rsDeadlines()
		opts.CompetitionID = &p.competition.ID
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, opts)
		err := svc.ResolveProp(ctx, caller(p.member), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)})
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		if rsHeader(t, d, prop.ID) != nil || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Error("a resolution was written")
		}
	})

	t.Run("refuses a forecaster unresolving a private competition's prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		d.CreateResolution(t, p.prop.ID, true, testdb.ResolutionOpts{UserID: &p.compAdmin.ID})
		err := svc.UnresolveProp(ctx, caller(p.member), p.prop.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotUnresolve)
		if len(rsHeaders(t, d, p.prop.ID)) != 1 {
			t.Error("the resolution was removed")
		}
	})

	t.Run("refuses a reader deleting a public season's resolution", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		reader := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(30 * day), EndDate: time.Now().Add(60 * day)})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		resolution := d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{UserID: &admin.ID})
		err := svc.DeleteResolution(ctx, caller(reader), resolution.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotUnresolve)
		if len(rsHeaders(t, d, prop.ID)) != 1 {
			t.Error("the resolution was removed")
		}
	})

	t.Run("reports unresolving a prop with no resolution as not found", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		err := svc.UnresolveProp(ctx, caller(p.compAdmin), p.prop.ID)
		opstest.WantError(t, err, ops.CodeNotFound, fmt.Sprintf("Proposition %d has no resolution", p.prop.ID))
	})

	t.Run("lets a competition admin overwrite another admin's resolution", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		otherAdmin := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, p.competition.ID, otherAdmin.ID, testdb.RoleAdmin)
		d.CreateResolution(t, p.prop.ID, true, testdb.ResolutionOpts{UserID: &otherAdmin.ID})
		wantOK(t, svc.ResolveProp(ctx, caller(p.compAdmin), p.prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true}))
		h := rsHeader(t, d, p.prop.ID)
		// Not a switch between void and answer, so the first resolver stays.
		if !rsBoolIs(h.Resolution, false) || !rsIDIs(h.UserID, otherAdmin.ID) {
			t.Errorf("header = %+v", h)
		}
	})

	t.Run("lets a site admin resolve a public season's prop", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(30 * day), EndDate: time.Now().Add(60 * day)})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, caller(admin), prop.ID, rsYes()))
		if len(rsHeaders(t, d, prop.ID)) != 1 {
			t.Error("no resolution was written")
		}
	})
}

// The two resolution cases of choice-props-rls.integration.test.ts. The old
// ones wrote SQL as a member to show the policy; here the same is shown
// through the operations, which is the only way in now.
func TestChoicePropResolutionsUnderRowLevelSecurity(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("lets only a competition admin resolve a private competition's choice prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		sysAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		outsider := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"},
			testdb.PropOpts{CompetitionID: &p.competition.ID, NoCategory: true})
		in := ops.ResolveRequest{Outcomes: rsWinner(options, 0)}

		// A forecaster can see the prop and is told why not.
		opstest.WantError(t, svc.ResolveProp(ctx, caller(p.member), prop.ID, in), ops.CodeUnauthorized, rsCannotResolve)
		// A stranger cannot even see it.
		opstest.WantError(t, svc.ResolveProp(ctx, caller(outsider), prop.ID, in), ops.CodeNotFound, "Proposition not found")
		if rsHeader(t, d, prop.ID) != nil || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Fatal("a refused caller wrote a resolution")
		}

		// The competition's admin can, header and outcome rows both.
		wantOK(t, svc.ResolveProp(ctx, caller(p.compAdmin), prop.ID, in))
		h := rsHeader(t, d, prop.ID)
		if h == nil || h.Resolution != nil || !rsIDIs(h.UserID, p.compAdmin.ID) || len(rsOutcomes(t, d, prop.ID)) != 3 {
			t.Fatalf("header = %+v, outcomes = %v", h, rsOutcomes(t, d, prop.ID))
		}
		// The forecaster cannot change or remove it afterwards.
		opstest.WantError(t, svc.ResolveProp(ctx, caller(p.member), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1), Overwrite: true}),
			ops.CodeUnauthorized, rsCannotResolve)
		opstest.WantError(t, svc.UnresolveProp(ctx, caller(p.member), prop.ID), ops.CodeUnauthorized, rsCannotUnresolve)
		if got := rsOutcomes(t, d, prop.ID); !got[options[0].ID] || got[options[1].ID] {
			t.Errorf("outcomes = %v, want them untouched", got)
		}
		// A site admin who is not a member can overwrite it.
		wantOK(t, svc.ResolveProp(ctx, caller(sysAdmin), prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 2), Overwrite: true}))
		if got := rsOutcomes(t, d, prop.ID); len(got) != 3 || !got[options[2].ID] || got[options[0].ID] {
			t.Errorf("outcomes = %v, want the third true", got)
		}
	})

	t.Run("gives a forecaster no hold over a resolution stamped with their own id", func(t *testing.T) {
		// A forecaster's own id on the header of a prop they do not own,
		// seeded as the owner: such a row must confer nothing.
		p := rsPrivateSetup(t, d)
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
			testdb.PropOpts{CompetitionID: &p.competition.ID, NoCategory: true})
		header := d.CreateChoiceResolution(t, prop.ID, nil, testdb.ResolutionOpts{Notes: testdb.Ptr("original"), UserID: &p.member.ID})

		as := caller(p.member)
		err := svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0), Notes: ops.Some("tampered"), Overwrite: true})
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		opstest.WantError(t, svc.UnresolveProp(ctx, as, prop.ID), ops.CodeUnauthorized, rsCannotUnresolve)
		opstest.WantError(t, svc.DeleteResolution(ctx, as, header.ID), ops.CodeUnauthorized, rsCannotUnresolve)

		after := rsHeader(t, d, prop.ID)
		if after == nil || after.ID != header.ID || !rsTextIs(after.Notes, "original") || len(rsOutcomes(t, d, prop.ID)) != 0 {
			t.Errorf("header = %+v, outcomes = %v; want the seeded row untouched", after, rsOutcomes(t, d, prop.ID))
		}
	})
}

// tests/integration/voided-props-schema.integration.test.ts. The CHECK, the
// kind trigger and the deferred constraint are the database's; the cases
// that an operation can reach go through it, the rest are shown with the
// old SQL through the owner connection so the snapshot is known to carry
// them. Not ported: "pins the definer function's search_path with pg_temp
// last" (about the migration, not an operation) and "scores a voided prop as
// null for every kind" beyond the one check below (scoring has its own
// file).
func TestVoidedResolutionsSchema(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	as := caller(admin)

	t.Run("rejects a voided resolution that carries a value", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		_, err := d.Owner.Exec(ctx, `INSERT INTO resolutions (prop_id, resolution, voided) VALUES ($1, true, true)`, prop.ID)
		if err == nil || !strings.Contains(err.Error(), "resolutions_voided_has_no_value") {
			t.Fatalf("error = %v, want the CHECK resolutions_voided_has_no_value", err)
		}
		// The operation never gets that far: the shape is refused first.
		err = svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Resolution: testdb.Ptr(true)})
		opstest.WantError(t, err, ops.CodeValidation, "A void carries no resolution or outcomes")
	})

	t.Run("accepts a voided binary resolution with no value", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void}))
		if h := rsHeader(t, d, prop.ID); h == nil || !h.Voided || h.Resolution != nil {
			t.Errorf("header = %+v", h)
		}
		// Not voided, a binary prop still needs its value (the kind trigger).
		other := d.CreateProp(t, testdb.PropOpts{})
		_, err := d.Owner.Exec(ctx, `INSERT INTO resolutions (prop_id, resolution, voided) VALUES ($1, NULL, false)`, other.ID)
		if err == nil || !strings.Contains(err.Error(), "binary props") {
			t.Errorf("error = %v, want the kind trigger's refusal", err)
		}
	})

	t.Run("rejects outcome rows under a voided header at commit", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		tx, err := d.Owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var headerID int64
		if err := tx.QueryRow(ctx, `INSERT INTO resolutions (prop_id, resolution, voided) VALUES ($1, NULL, true) RETURNING id`, prop.ID).Scan(&headerID); err != nil {
			t.Fatal(err)
		}
		// Deferred: the statement itself is accepted.
		if _, err := tx.Exec(ctx, `INSERT INTO resolution_options (resolution_id, prop_id, option_id, outcome) VALUES ($1, $2, $3, true)`,
			headerID, prop.ID, options[0].ID); err != nil {
			t.Fatalf("the insert was refused before commit: %v", err)
		}
		err = tx.Commit(ctx)
		if err == nil || !strings.Contains(err.Error(), "voided resolution") {
			t.Fatalf("commit error = %v, want the deferred constraint's refusal", err)
		}
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("the header survived the failed commit")
		}
	})

	t.Run("rejects voiding a resolution whose outcomes are left in place", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		header := d.CreateChoiceResolution(t, prop.ID, rsSeeded(options, 0, 1), testdb.ResolutionOpts{})
		_, err := d.Owner.Exec(ctx, `UPDATE resolutions SET voided = true WHERE id = $1`, header.ID)
		if err == nil || !strings.Contains(err.Error(), "voided resolution") {
			t.Fatalf("error = %v, want the constraint's refusal", err)
		}
		if h := rsHeader(t, d, prop.ID); h.Voided {
			t.Error("the header was voided with its outcomes in place")
		}
	})

	t.Run("accepts voiding a resolved choice prop when its outcomes go in the same transaction", func(t *testing.T) {
		// ResolveProp's order: the header first, then the old outcomes. The
		// constraint is only checked at commit, by when they are gone.
		for _, kind := range []string{testdb.KindOneOf, testdb.KindAnyOf} {
			prop, options := d.CreateChoiceProp(t, kind, []string{"A", "B"}, testdb.PropOpts{})
			header := d.CreateChoiceResolution(t, prop.ID, rsSeeded(options, 0), testdb.ResolutionOpts{})
			wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
			h := rsHeader(t, d, prop.ID)
			if h == nil || h.ID != header.ID || !h.Voided || len(rsOutcomes(t, d, prop.ID)) != 0 {
				t.Errorf("%s: header = %+v, outcomes = %v", kind, h, rsOutcomes(t, d, prop.ID))
			}
		}
	})

	t.Run("exposes resolution_voided through v_props and v_forecasts", func(t *testing.T) {
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateForecast(t, forecaster.ID, prop.ID, 0.9)

		voidedOf := func() (*bool, *bool, *float64) {
			t.Helper()
			got, err := svc.GetProp(ctx, as, prop.ID)
			wantOK(t, err)
			forecasts, err := svc.ListForecasts(ctx, as, ops.ForecastFilter{PropID: &prop.ID})
			wantOK(t, err)
			if len(forecasts) != 1 {
				t.Fatalf("%d forecasts, want 1", len(forecasts))
			}
			return got.ResolutionVoided, forecasts[0].ResolutionVoided, forecasts[0].Score
		}

		// Unsettled: null on both, and no score.
		if p, f, score := voidedOf(); p != nil || f != nil || score != nil {
			t.Errorf("unsettled: %v, %v, score %v; want all null", p, f, score)
		}
		// Answered: false on both, and a score.
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()))
		if p, f, score := voidedOf(); !rsBoolIs(p, false) || !rsBoolIs(f, false) || score == nil {
			t.Errorf("answered: %v, %v, score %v", p, f, score)
		}
		// Voided: true on both, scored for nobody.
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		if p, f, score := voidedOf(); !rsBoolIs(p, true) || !rsBoolIs(f, true) || score != nil {
			t.Errorf("voided: %v, %v, score %v; want true, true and no score", p, f, score)
		}
	})
}

// The resolvePropTool cases of tests/integration/mcp-tools: what an agent
// (a bearer caller, the member view) may settle. The tool's own wording
// ("No prop N (or not one you can see)", the overwrite hint) belongs to the
// MCP layer; what is pinned here is the operation underneath it.
func TestResolvePropInTheMemberView(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("lets the owner void a personal prop", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
		wantOK(t, svc.ResolveProp(ctx, rsBearer(owner), prop.ID, ops.ResolveRequest{Voided: ops.Void, Notes: ops.Some("condition failed")}))
		got, err := svc.GetProp(ctx, rsBearer(owner), prop.ID)
		wantOK(t, err)
		if got == nil || !rsBoolIs(got.ResolutionVoided, true) || got.Resolution != nil || !rsTextIs(got.ResolutionNotes, "condition failed") {
			t.Errorf("GetProp = %+v", got)
		}
	})

	t.Run("lets the owner resolve a personal binary prop", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
		wantOK(t, svc.ResolveProp(ctx, rsBearer(owner), prop.ID, rsYes()))
		if h := rsHeader(t, d, prop.ID); !rsBoolIs(h.Resolution, true) || !rsIDIs(h.UserID, owner.ID) {
			t.Errorf("header = %+v", h)
		}
		// Again without overwrite: the refusal the tool adds its hint to,
		// which it recognises by its cause.
		again := svc.ResolveProp(ctx, rsBearer(owner), prop.ID, rsNo())
		opstest.WantError(t, again, ops.CodeValidation, fmt.Sprintf("Proposition %d already has a resolution", prop.ID))
		if !errors.Is(again, ops.ErrAlreadyResolved) {
			t.Errorf("err = %v, want it to be ErrAlreadyResolved", again)
		}
	})

	t.Run("refuses a forecaster", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		err := svc.ResolveProp(ctx, rsBearer(p.member), p.prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeUnauthorized, rsCannotResolve)
		if rsHeader(t, d, p.prop.ID) != nil {
			t.Error("a resolution was written")
		}
	})

	t.Run("a site admin's agent cannot settle another user's personal prop; the admin in the browser can", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		owner := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
		for _, in := range []ops.ResolveRequest{rsYes(), {Voided: ops.Void}} {
			err := svc.ResolveProp(ctx, rsBearer(admin), prop.ID, in)
			opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		}
		if rsHeader(t, d, prop.ID) != nil {
			t.Fatal("the bearer caller wrote a resolution")
		}
		wantOK(t, svc.ResolveProp(ctx, caller(admin), prop.ID, rsYes()))
		if h := rsHeader(t, d, prop.ID); !rsIDIs(h.UserID, admin.ID) {
			t.Errorf("header = %+v", h)
		}
		// Overwriting is the same read: still not found for the agent.
		err := svc.ResolveProp(ctx, rsBearer(admin), prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true})
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		if h := rsHeader(t, d, prop.ID); !rsBoolIs(h.Resolution, true) {
			t.Errorf("header = %+v, want it untouched", h)
		}
	})

	t.Run("a site admin's agent cannot settle a private competition's prop they are not a member of; the admin in the browser can", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		p := rsPrivateSetup(t, d)
		err := svc.ResolveProp(ctx, rsBearer(admin), p.prop.ID, rsYes())
		opstest.WantError(t, err, ops.CodeNotFound, "Proposition not found")
		if rsHeader(t, d, p.prop.ID) != nil {
			t.Fatal("the bearer caller wrote a resolution")
		}
		wantOK(t, svc.ResolveProp(ctx, caller(admin), p.prop.ID, rsYes()))

		// Once a member, even as a forecaster, the agent can see the prop,
		// and being a site admin is then enough to settle it.
		d.AddMember(t, p.competition.ID, admin.ID, testdb.RoleForecaster)
		wantOK(t, svc.ResolveProp(ctx, rsBearer(admin), p.prop.ID, ops.ResolveRequest{Resolution: testdb.Ptr(false), Overwrite: true}))
		if h := rsHeader(t, d, p.prop.ID); !rsBoolIs(h.Resolution, false) {
			t.Errorf("header = %+v", h)
		}
	})

	t.Run("a site admin's agent can settle public and ownerless props, which everyone is part of", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		for _, prop := range []testdb.Prop{d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{}), d.CreateProp(t, testdb.PropOpts{})} {
			wantOK(t, svc.ResolveProp(ctx, rsBearer(admin), prop.ID, rsYes()))
		}
	})

	t.Run("a competition admin's agent can settle their competition's prop", func(t *testing.T) {
		p := rsPrivateSetup(t, d)
		wantOK(t, svc.ResolveProp(ctx, rsBearer(p.compAdmin), p.prop.ID, rsYes()))
		if h := rsHeader(t, d, p.prop.ID); !rsIDIs(h.UserID, p.compAdmin.ID) {
			t.Errorf("header = %+v", h)
		}
	})
}

// A private competition through row-level security: a non-member cannot
// resolve, unresolve or delete (the prop and its resolution do not exist for
// them), a forecaster is told why not, and neither writes anything.
func TestResolutionsInAPrivateCompetition(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	p := rsPrivateSetup(t, d)
	outsider := d.CreateUser(t, testdb.UserOpts{})
	resolved := d.CreateCompetitionProp(t, p.competition.ID, rsDeadlines())
	resolution := d.CreateResolution(t, resolved.ID, true, testdb.ResolutionOpts{Notes: testdb.Ptr("original"), UserID: &p.compAdmin.ID})

	untouched := func(t *testing.T) {
		t.Helper()
		if rsHeader(t, d, p.prop.ID) != nil {
			t.Error("the unresolved prop was settled")
		}
		h := rsHeader(t, d, resolved.ID)
		if h == nil || h.ID != resolution.ID || !rsBoolIs(h.Resolution, true) || h.Voided || !rsTextIs(h.Notes, "original") || !rsIDIs(h.UserID, p.compAdmin.ID) {
			t.Errorf("the resolved prop's header = %+v, want it untouched", h)
		}
	}

	t.Run("a non-member sees nothing to resolve", func(t *testing.T) {
		as := caller(outsider)
		for _, in := range []ops.ResolveRequest{rsYes(), {Voided: ops.Void}, {Resolution: testdb.Ptr(false), Overwrite: true}} {
			opstest.WantError(t, svc.ResolveProp(ctx, as, p.prop.ID, in), ops.CodeNotFound, "Proposition not found")
			opstest.WantError(t, svc.ResolveProp(ctx, as, resolved.ID, in), ops.CodeNotFound, "Proposition not found")
		}
		opstest.WantError(t, svc.UnresolveProp(ctx, as, resolved.ID), ops.CodeNotFound, "Proposition not found")
		opstest.WantError(t, svc.DeleteResolution(ctx, as, resolution.ID), ops.CodeNotFound, "Resolution not found")
		untouched(t)
	})

	t.Run("an anonymous caller is asked to sign in", func(t *testing.T) {
		opstest.WantError(t, svc.ResolveProp(ctx, opstest.Anonymous, p.prop.ID, rsYes()), ops.CodeUnauthorized, "You must be logged in to resolve propositions")
		opstest.WantError(t, svc.UnresolveProp(ctx, opstest.Anonymous, resolved.ID), ops.CodeUnauthorized, "You must be logged in to unresolve propositions")
		opstest.WantError(t, svc.DeleteResolution(ctx, opstest.Anonymous, resolution.ID), ops.CodeUnauthorized, "You must be logged in to delete resolutions")
		untouched(t)
	})

	t.Run("a forecaster is refused with the reason", func(t *testing.T) {
		as := caller(p.member)
		opstest.WantError(t, svc.ResolveProp(ctx, as, p.prop.ID, rsYes()), ops.CodeUnauthorized, rsCannotResolve)
		opstest.WantError(t, svc.ResolveProp(ctx, as, resolved.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}), ops.CodeUnauthorized, rsCannotResolve)
		opstest.WantError(t, svc.UnresolveProp(ctx, as, resolved.ID), ops.CodeUnauthorized, rsCannotUnresolve)
		opstest.WantError(t, svc.DeleteResolution(ctx, as, resolution.ID), ops.CodeUnauthorized, rsCannotUnresolve)
		untouched(t)
	})

	t.Run("a removed admin loses the right with the membership", func(t *testing.T) {
		former := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, p.competition.ID, former.ID, testdb.RoleAdmin)
		if _, err := d.Owner.Exec(ctx, `DELETE FROM competition_members WHERE competition_id = $1 AND user_id = $2`, p.competition.ID, former.ID); err != nil {
			t.Fatal(err)
		}
		opstest.WantError(t, svc.ResolveProp(ctx, caller(former), p.prop.ID, rsYes()), ops.CodeNotFound, "Proposition not found")
		opstest.WantError(t, svc.DeleteResolution(ctx, caller(former), resolution.ID), ops.CodeNotFound, "Resolution not found")
		untouched(t)
	})

	t.Run("the competition's admin can do all three", func(t *testing.T) {
		as := caller(p.compAdmin)
		wantOK(t, svc.ResolveProp(ctx, as, p.prop.ID, rsYes()))
		wantOK(t, svc.UnresolveProp(ctx, as, p.prop.ID))
		wantOK(t, svc.DeleteResolution(ctx, as, resolution.ID))
		if rsHeader(t, d, p.prop.ID) != nil || rsHeader(t, d, resolved.ID) != nil {
			t.Error("a resolution is still there")
		}
	})
}

// A personal prop belongs to its owner alone: the owner settles it with no
// competition and no admin involved, and nobody else but a site admin (in
// the browser) can.
func TestResolutionsOfAPersonalProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	owner := d.CreateUser(t, testdb.UserOpts{})
	other := d.CreateUser(t, testdb.UserOpts{})

	t.Run("the owner resolves, overwrites, voids, unresolves and deletes", func(t *testing.T) {
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
		as := caller(owner)
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 0)}))
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options, 1), Overwrite: true}))
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
		wantOK(t, svc.UnresolveProp(ctx, as, prop.ID))
		wantOK(t, svc.ResolveProp(ctx, as, prop.ID, ops.ResolveRequest{Outcomes: rsWinner(options)}))
		wantOK(t, svc.DeleteResolution(ctx, as, rsHeader(t, d, prop.ID).ID))
		if rsHeader(t, d, prop.ID) != nil {
			t.Error("a resolution is still there")
		}
	})

	t.Run("another user cannot see it, resolved or not", func(t *testing.T) {
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
		resolved := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
		resolution := d.CreateResolution(t, resolved.ID, true, testdb.ResolutionOpts{UserID: &owner.ID})
		as := caller(other)
		opstest.WantError(t, svc.ResolveProp(ctx, as, prop.ID, rsYes()), ops.CodeNotFound, "Proposition not found")
		opstest.WantError(t, svc.UnresolveProp(ctx, as, resolved.ID), ops.CodeNotFound, "Proposition not found")
		opstest.WantError(t, svc.DeleteResolution(ctx, as, resolution.ID), ops.CodeNotFound, "Resolution not found")
		if rsHeader(t, d, prop.ID) != nil || rsHeader(t, d, resolved.ID) == nil {
			t.Error("another user changed the owner's resolutions")
		}
	})
}

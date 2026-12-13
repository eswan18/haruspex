package ops_test

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Props (E14 to E18). Ported from lib/db_actions/props.test.ts (the
// getPropById, createProp, updateProp and deleteProp blocks),
// props.container.test.ts ("createProp against the database"),
// tests/integration/core-reads ("props"), user-actions-rls (the prop cases),
// mcp-tools (the cases that are about the member view of the two reads) and
// lib/notifications/prop-added*.test.ts (who is told about a new prop).
//
// Not ported, because they assert only that a mocked query builder threw or
// was called: props.test.ts "should handle database errors" (getPropById)
// and "does not touch prop_options for a yes/no prop" (covered here by
// reading the table). core-reads "getProp withUserForecast" is about an
// option the API does not expose (API.md E15); its choice-prop half, the
// caller's probability per option, is ported under GetProp.

const (
	prFixErrors    = "Please fix the validation errors"
	prTextTooShort = "Proposition text must be at least 8 characters long"
	prCreateFailed = "Failed to create proposition"
	prUpdateFailed = "Failed to update proposition"
	prNotLoggedIn  = "You must be logged in to create propositions"
	prAdminsOnly   = "Only competition admins can create props"
	prNoPersonal   = "You cannot create personal propositions"
	prSignedOut    = "You've been signed out. Sign in again to send this."
	prPersonalFlag = "personal-props"
)

// prRow is a props row as stored, read past row-level security.
type prRow struct {
	ID                int64
	Text              string
	Kind              string
	CategoryID        *int64
	Notes             *string
	UserID            *int64
	CompetitionID     *int64
	CreatedByUserID   *int64
	ForecastsDueDate  *time.Time
	ResolutionDueDate *time.Time
}

const prRowSQL = `SELECT id, text, kind, category_id, notes, user_id, competition_id, created_by_user_id,
	forecasts_due_date, resolution_due_date FROM props`

// prPropByID reads a prop through the owner connection; nil when it is gone.
func prPropByID(t *testing.T, d *testdb.DB, id int64) *prRow {
	t.Helper()
	rows, err := d.Owner.Query(ctx, prRowSQL+` WHERE id = $1`, id)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[prRow])
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		return nil
	}
	return &list[0]
}

// prPropsWithText is every prop carrying this text, oldest first.
func prPropsWithText(t *testing.T, d *testdb.DB, text string) []prRow {
	t.Helper()
	rows, err := d.Owner.Query(ctx, prRowSQL+` WHERE text = $1 ORDER BY id`, text)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[prRow])
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// prOption is a prop_options row as stored.
type prOption struct {
	ID       int64
	Text     string
	Position int
}

// prStoredOptions is the prop's options as stored, by position.
func prStoredOptions(t *testing.T, d *testdb.DB, propID int64) []prOption {
	t.Helper()
	rows, err := d.Owner.Query(ctx, `SELECT id, text, position FROM prop_options WHERE prop_id = $1 ORDER BY position`, propID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[prOption])
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func prOptionTexts(options []prOption) []string {
	out := make([]string, len(options))
	for i, o := range options {
		out[i] = o.Text
	}
	return out
}

// prWantFields fails unless err is a VALIDATION_ERROR with this message and
// exactly these field errors.
func prWantFields(t *testing.T, err error, message string, want map[string][]string) {
	t.Helper()
	opstest.WantError(t, err, ops.CodeValidation, message)
	var opErr *ops.Error
	errors.As(err, &opErr)
	if !reflect.DeepEqual(opErr.Fields, want) {
		t.Fatalf("fields = %v\n  want = %v", opErr.Fields, want)
	}
}

// prNoFields fails if a refusal carries field errors it should not.
func prNoFields(t *testing.T, err error) {
	t.Helper()
	var opErr *ops.Error
	if errors.As(err, &opErr) && opErr.Fields != nil {
		t.Fatalf("unexpected field errors: %v", opErr.Fields)
	}
}

func prHas(list []ops.VProp, propID int64) bool {
	for _, p := range list {
		if p.PropID == propID {
			return true
		}
	}
	return false
}

func prIDs(list []ops.VProp) []int64 {
	out := make([]int64, len(list))
	for i, p := range list {
		out[i] = p.PropID
	}
	return out
}

// prDeadlines is a forecast deadline and a later resolution date, both in
// the future, as a private competition's prop carries them.
func prDeadlines() (forecasts, resolution *time.Time) {
	return testdb.Ptr(at(7 * day)), testdb.Ptr(at(14 * day))
}

func prCategory() *int64 { return testdb.Ptr(testdb.DefaultCategoryID) }

// prGrantFlag turns personal props on for one user.
func prGrantFlag(t *testing.T, d *testdb.DB, userID int64) {
	t.Helper()
	d.SetFeatureFlag(t, prPersonalFlag, &userID, true)
}

func prBearer(u testdb.User) *ops.Caller {
	return opstest.BearerCaller(u, ops.ScopeRead, ops.ScopeWrite)
}

// prText is a unique, long enough prop text.
func prText(label string) string { return uniqueName(label + " will happen?") }

func TestGetPropById(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("should return prop when found", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		due := at(3 * day)
		seeded := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{
			Text: "Will the found prop be found?", Notes: testdb.Ptr("some notes"), ForecastsDueDate: &due, CreatedByUserID: &reader.ID,
		})

		for name, who := range map[string]*ops.Caller{"signed in": caller(reader), "anonymous": opstest.Anonymous} {
			got, err := svc.GetProp(ctx, who, seeded.ID)
			wantOK(t, err)
			if got == nil {
				t.Fatalf("%s: got nil", name)
			}
			if got.PropID != seeded.ID || got.PropText != "Will the found prop be found?" || got.PropKind != ops.KindBinary ||
				got.PropNotes == nil || *got.PropNotes != "some notes" || got.PropUserID != nil ||
				got.PropCreatedByUserID == nil || *got.PropCreatedByUserID != reader.ID ||
				got.CategoryID == nil || *got.CategoryID != testdb.DefaultCategoryID || got.CategoryName == nil ||
				got.CompetitionID == nil || *got.CompetitionID != competition.ID ||
				got.CompetitionName == nil || *got.CompetitionName != competition.Name ||
				got.CompetitionIsPrivate == nil || *got.CompetitionIsPrivate {
				t.Errorf("%s: prop = %+v", name, got.VProp)
			}
			// The view's "competition close date" is the prop's own deadline
			// when it has one.
			if !sameTime(got.PropForecastsDueDate, due) || !sameTime(got.CompetitionForecastsCloseDate, due) ||
				got.CompetitionForecastsCloseDate.Location() != time.UTC {
				t.Errorf("%s: deadlines = %v, %v", name, got.PropForecastsDueDate, got.CompetitionForecastsCloseDate)
			}
			if got.ResolutionID != nil || got.Resolution != nil || got.ResolutionVoided != nil || got.ResolutionNotes != nil || got.ResolutionUserID != nil {
				t.Errorf("%s: an unresolved prop has resolution columns: %+v", name, got.VProp)
			}
			// A yes/no prop has an empty list of options, never nil.
			if got.Options == nil || len(got.Options) != 0 {
				t.Errorf("%s: options = %#v, want []", name, got.Options)
			}
		}
	})

	t.Run("should return null when prop not found", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.GetProp(ctx, caller(reader), missingID)
		// Success with nothing, not NOT_FOUND.
		wantOK(t, err)
		if got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})

	t.Run("carries the resolution of a settled prop", func(t *testing.T) {
		resolver := d.CreateAdminUser(t, testdb.UserOpts{})
		answered := d.CreateProp(t, testdb.PropOpts{})
		d.CreateResolution(t, answered.ID, true, testdb.ResolutionOpts{Notes: testdb.Ptr("it did"), UserID: &resolver.ID})
		voided := d.CreateProp(t, testdb.PropOpts{})
		d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})

		got, err := svc.GetProp(ctx, opstest.Anonymous, answered.ID)
		wantOK(t, err)
		if got.ResolutionID == nil || got.Resolution == nil || !*got.Resolution || got.ResolutionVoided == nil || *got.ResolutionVoided ||
			got.ResolutionNotes == nil || *got.ResolutionNotes != "it did" || got.ResolutionUserID == nil || *got.ResolutionUserID != resolver.ID {
			t.Errorf("answered = %+v", got.VProp)
		}
		got, err = svc.GetProp(ctx, opstest.Anonymous, voided.ID)
		wantOK(t, err)
		// A void is settled (it has a resolution id) with no answer.
		if got.ResolutionID == nil || got.Resolution != nil || got.ResolutionVoided == nil || !*got.ResolutionVoided {
			t.Errorf("voided = %+v", got.VProp)
		}
	})

	// core-reads "props".
	t.Run("getProp hides another user's personal prop in the member view only", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		personal := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})

		member, err := svc.GetProp(ctx, prBearer(admin), personal.ID)
		wantOK(t, err)
		if member != nil {
			t.Errorf("member view = %+v, want nil", member)
		}
		rls, err := svc.GetProp(ctx, caller(admin), personal.ID)
		wantOK(t, err)
		if rls == nil || rls.PropID != personal.ID || rls.PropUserID == nil || *rls.PropUserID != other.ID {
			t.Errorf("rls view = %+v, want the prop", rls)
		}
	})

	t.Run("getProp returns an owner's personal choice prop with its options", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"a", "b"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})

		got, err := svc.GetProp(ctx, prBearer(owner), prop.ID)
		wantOK(t, err)
		if got == nil || len(got.Options) != 2 {
			t.Fatalf("got %+v", got)
		}
		for i, o := range got.Options {
			if o.OptionID != options[i].ID || o.Text != options[i].Text || o.Position != i ||
				o.Outcome != nil || o.UserForecast != nil || o.CommunityAverage != nil {
				t.Errorf("option %d = %+v", i, o)
			}
		}
	})

	// core-reads "getProp withUserForecast" / "is null for a choice prop",
	// as far as the API exposes it: the caller's probability per option.
	t.Run("gives each option the caller's own probability, the community average and the outcome", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"a", "b"}, testdb.PropOpts{})
		d.CreateChoiceForecast(t, user.ID, prop.ID, []testdb.OptionProbability{
			{OptionID: options[0].ID, Probability: 0.6}, {OptionID: options[1].ID, Probability: 0.4}})
		d.CreateChoiceForecast(t, other.ID, prop.ID, []testdb.OptionProbability{
			{OptionID: options[0].ID, Probability: 0.2}, {OptionID: options[1].ID, Probability: 0.8}})

		// No average while the prop is open, then everyone's.
		settled := false
		check := func(who *ops.Caller, mine []*float64) {
			t.Helper()
			got, err := svc.GetProp(ctx, who, prop.ID)
			wantOK(t, err)
			wantAverage := []float64{0.4, 0.6}
			for i, o := range got.Options {
				switch {
				case mine[i] == nil && o.UserForecast != nil:
					t.Errorf("option %d user_forecast = %v, want nil", i, *o.UserForecast)
				case mine[i] != nil && (o.UserForecast == nil || *o.UserForecast != *mine[i]):
					t.Errorf("option %d user_forecast = %v, want %v", i, o.UserForecast, *mine[i])
				}
				switch {
				case !settled && o.CommunityAverage != nil:
					t.Errorf("option %d community_average while open = %v, want nil", i, *o.CommunityAverage)
				case settled && (o.CommunityAverage == nil || !prClose(*o.CommunityAverage, wantAverage[i])):
					t.Errorf("option %d community_average = %v, want %v", i, o.CommunityAverage, wantAverage[i])
				}
			}
		}
		checkAll := func() {
			t.Helper()
			check(caller(user), []*float64{testdb.Ptr(0.6), testdb.Ptr(0.4)})
			check(caller(other), []*float64{testdb.Ptr(0.2), testdb.Ptr(0.8)})
			// Someone who has not forecast, and nobody at all, get no user_forecast.
			check(caller(d.CreateUser(t, testdb.UserOpts{})), []*float64{nil, nil})
			check(opstest.Anonymous, []*float64{nil, nil})
		}
		checkAll()

		d.CreateChoiceResolution(t, prop.ID, []testdb.OptionOutcome{
			{OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID, Outcome: false}}, testdb.ResolutionOpts{})
		settled = true
		checkAll()
		got, err := svc.GetProp(ctx, caller(user), prop.ID)
		wantOK(t, err)
		if got.Options[0].Outcome == nil || !*got.Options[0].Outcome || got.Options[1].Outcome == nil || *got.Options[1].Outcome {
			t.Errorf("outcomes = %+v", got.Options)
		}
		// A resolved choice prop is settled with a null yes/no answer.
		if got.ResolutionID == nil || got.Resolution != nil {
			t.Errorf("resolution columns = %+v", got.VProp)
		}
	})

	// mcp-tools "getPropTool".
	t.Run("says so when a prop is not visible", func(t *testing.T) {
		stranger := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		hidden := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true})
		got, err := svc.GetProp(ctx, prBearer(stranger), hidden.ID)
		wantOK(t, err)
		if got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})
}

func prClose(a, b float64) bool {
	d := a - b
	return d < 1e-9 && d > -1e-9
}

func TestGetProps(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	// core-reads "props".
	t.Run("member view drops others' personal props and private seasons the caller is not in; rls view keeps them", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		personal := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		privateProp := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})

		member, err := svc.ListProps(ctx, prBearer(admin), nil, nil)
		wantOK(t, err)
		rls, err := svc.ListProps(ctx, caller(admin), nil, nil)
		wantOK(t, err)
		if prHas(member, personal.ID) || prHas(member, privateProp.ID) {
			t.Errorf("member view = %v, want neither %d nor %d", prIDs(member), personal.ID, privateProp.ID)
		}
		if !prHas(rls, personal.ID) || !prHas(rls, privateProp.ID) {
			t.Errorf("rls view = %v, want both %d and %d", prIDs(rls), personal.ID, privateProp.ID)
		}
	})

	// mcp-tools "listPropsTool", the cases that are about the member view.
	t.Run("omits another user's personal prop even for a site admin", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		theirs := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})
		mine := d.CreatePersonalProp(t, admin.ID, testdb.PropOpts{})

		list, err := svc.ListProps(ctx, prBearer(admin), []ops.NullableID{ops.NullID}, nil)
		wantOK(t, err)
		if prHas(list, theirs.ID) || !prHas(list, mine.ID) {
			t.Errorf("list = %v, want %d without %d", prIDs(list), mine.ID, theirs.ID)
		}
		// Asking for the other user's props by id changes nothing.
		list, err = svc.ListProps(ctx, prBearer(admin), nil, []ops.NullableID{ops.ID(other.ID)})
		wantOK(t, err)
		if len(list) != 0 {
			t.Errorf("list = %v, want none", prIDs(list))
		}
	})

	t.Run("shows a private competition's props to a member (positive membership branch)", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true})

		list, err := svc.ListProps(ctx, prBearer(member), []ops.NullableID{ops.ID(competition.ID)}, nil)
		wantOK(t, err)
		if len(list) != 1 || list[0].PropID != prop.ID {
			t.Errorf("list = %v, want [%d]", prIDs(list), prop.ID)
		}
	})

	t.Run("shows a user their own personal prop", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		list, err := svc.ListProps(ctx, prBearer(owner), nil, []ops.NullableID{ops.ID(owner.ID)})
		wantOK(t, err)
		if len(list) != 1 || list[0].PropID != prop.ID {
			t.Errorf("list = %v, want [%d]", prIDs(list), prop.ID)
		}
	})

	t.Run("shows anyone a public season's prop", func(t *testing.T) {
		stranger := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		for name, who := range map[string]*ops.Caller{"bearer": prBearer(stranger), "session": caller(stranger), "anonymous": opstest.Anonymous} {
			list, err := svc.ListProps(ctx, who, []ops.NullableID{ops.ID(competition.ID)}, nil)
			wantOK(t, err)
			if len(list) != 1 || list[0].PropID != prop.ID {
				t.Errorf("%s: list = %v, want [%d]", name, prIDs(list), prop.ID)
			}
		}
	})

	t.Run("filters by competition and by owner, each a list of ids and nulls, and orders by prop id", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		owner := d.CreateUser(t, testdb.UserOpts{})
		first := d.CreateCompetition(t, testdb.CompetitionOpts{})
		second := d.CreateCompetition(t, testdb.CompetitionOpts{})
		// Seeded out of id order with respect to the filters on purpose.
		inSecond := d.CreateCompetitionProp(t, second.ID, testdb.PropOpts{})
		inFirstA := d.CreateCompetitionProp(t, first.ID, testdb.PropOpts{})
		personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		standalone := d.CreateProp(t, testdb.PropOpts{})
		inFirstB := d.CreateCompetitionProp(t, first.ID, testdb.PropOpts{})
		mine := []int64{inSecond.ID, inFirstA.ID, personal.ID, standalone.ID, inFirstB.ID}

		// only keeps the props of this subtest: the database is shared.
		only := func(list []ops.VProp) []int64 {
			var out []int64
			for _, p := range list {
				for _, id := range mine {
					if p.PropID == id {
						out = append(out, id)
					}
				}
			}
			return out
		}
		cases := []struct {
			name                   string
			competitionIDs, owners []ops.NullableID
			want                   []int64
		}{
			{"no filter", nil, nil, mine},
			{"one competition", []ops.NullableID{ops.ID(first.ID)}, nil, []int64{inFirstA.ID, inFirstB.ID}},
			{"two competitions are ORed", []ops.NullableID{ops.ID(first.ID), ops.ID(second.ID)}, nil, []int64{inSecond.ID, inFirstA.ID, inFirstB.ID}},
			{"null competition", []ops.NullableID{ops.NullID}, nil, []int64{personal.ID, standalone.ID}},
			{"a competition or none", []ops.NullableID{ops.ID(second.ID), ops.NullID}, nil, []int64{inSecond.ID, personal.ID, standalone.ID}},
			{"one owner", nil, []ops.NullableID{ops.ID(owner.ID)}, []int64{personal.ID}},
			{"null owner: everything that is not personal", nil, []ops.NullableID{ops.NullID}, []int64{inSecond.ID, inFirstA.ID, standalone.ID, inFirstB.ID}},
			{"the two filters are ANDed", []ops.NullableID{ops.NullID}, []ops.NullableID{ops.NullID}, []int64{standalone.ID}},
			{"ANDed to nothing", []ops.NullableID{ops.ID(first.ID)}, []ops.NullableID{ops.ID(owner.ID)}, nil},
			{"an unknown competition", []ops.NullableID{ops.ID(missingID)}, nil, nil},
		}
		for _, c := range cases {
			list, err := svc.ListProps(ctx, caller(admin), c.competitionIDs, c.owners)
			wantOK(t, err)
			if list == nil {
				t.Errorf("%s: nil list, want an empty one", c.name)
			}
			got := only(list)
			want := append([]int64(nil), c.want...)
			sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %v, want %v", c.name, got, want)
			}
			if ids := prIDs(list); !sort.SliceIsSorted(ids, func(i, j int) bool { return ids[i] < ids[j] }) {
				t.Errorf("%s: not ordered by prop id: %v", c.name, ids)
			}
		}
	})

	// operations.md: the core LIST never attaches options. The Go type has
	// no member for them; this pins that a choice prop is listed as a plain
	// row like any other.
	t.Run("lists a choice prop as a plain row, with no options", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"a", "b"}, testdb.PropOpts{CompetitionID: &competition.ID})
		list, err := svc.ListProps(ctx, opstest.Anonymous, []ops.NullableID{ops.ID(competition.ID)}, nil)
		wantOK(t, err)
		if len(list) != 1 || list[0].PropID != prop.ID || list[0].PropKind != ops.KindAnyOf {
			t.Errorf("list = %+v", list)
		}
		if _, has := reflect.TypeOf(list[0]).FieldByName("Options"); has {
			t.Error("VProp grew an Options member: the list must not attach options")
		}
	})
}

// Private competitions and personal props through row-level security, for
// every prop operation of this file.
func TestPropVisibilityUnderRowLevelSecurity(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	admin := d.CreateUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	stranger := d.CreateUser(t, testdb.UserOpts{})
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	competition := privateRunBy(t, d, admin)
	d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
	binary := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true, Text: "A private yes/no prop"})
	choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"},
		testdb.PropOpts{CompetitionID: &competition.ID, NoCategory: true, Text: "A private choice prop"})
	owner := d.CreateUser(t, testdb.UserOpts{})
	personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{Text: "A personal prop"})
	inCompetition := []ops.NullableID{ops.ID(competition.ID)}

	t.Run("a private competition's props are listed for its members and site admins only", func(t *testing.T) {
		for name, c := range map[string]struct {
			who  *ops.Caller
			want int
		}{
			"anonymous":                {opstest.Anonymous, 0},
			"non-member":               {caller(stranger), 0},
			"forecaster":               {caller(member), 2},
			"competition admin":        {caller(admin), 2},
			"site admin, rls view":     {caller(siteAdmin), 2},
			"site admin, member view":  {prBearer(siteAdmin), 0},
			"forecaster, member view":  {prBearer(member), 2},
			"non-member, member view":  {prBearer(stranger), 0},
			"another prop's owner":     {caller(owner), 0},
			"comp admin, member view":  {prBearer(admin), 2},
			"non-member with no scope": {opstest.BearerCaller(stranger), 0},
		} {
			list, err := svc.ListProps(ctx, c.who, inCompetition, nil)
			wantOK(t, err)
			if len(list) != c.want {
				t.Errorf("%s: %d props, want %d", name, len(list), c.want)
			}
			// The unfiltered list agrees.
			all, err := svc.ListProps(ctx, c.who, nil, nil)
			wantOK(t, err)
			if prHas(all, binary.ID) != (c.want > 0) || prHas(all, choice.ID) != (c.want > 0) {
				t.Errorf("%s: unfiltered list = %v", name, prIDs(all))
			}
		}
	})

	t.Run("a non-member and an anonymous caller get nil for a private competition's prop, options and all", func(t *testing.T) {
		for name, who := range map[string]*ops.Caller{"anonymous": opstest.Anonymous, "non-member": caller(stranger), "site admin, member view": prBearer(siteAdmin)} {
			for _, id := range []int64{binary.ID, choice.ID} {
				got, err := svc.GetProp(ctx, who, id)
				wantOK(t, err)
				if got != nil {
					t.Errorf("%s: prop %d = %+v, want nil", name, id, got)
				}
			}
		}
		for name, who := range map[string]*ops.Caller{"forecaster": caller(member), "competition admin": caller(admin), "site admin": caller(siteAdmin)} {
			got, err := svc.GetProp(ctx, who, choice.ID)
			wantOK(t, err)
			if got == nil || len(got.Options) != 2 {
				t.Errorf("%s: got %+v, want the prop with two options", name, got)
			}
		}
	})

	t.Run("a non-member cannot update, delete or rename the options of a private competition's prop", func(t *testing.T) {
		for name, who := range map[string]*ops.Caller{"non-member": caller(stranger), "forecaster": caller(member)} {
			// Update and delete "succeed" and change nothing.
			wantOK(t, svc.UpdateProp(ctx, who, binary.ID, ops.PropUpdate{Text: ops.Some("Hijacked proposition text")}, []string{"text"}))
			wantOK(t, svc.DeleteProp(ctx, who, binary.ID))
			if row := prPropByID(t, d, binary.ID); row == nil || row.Text != "A private yes/no prop" {
				t.Errorf("%s: prop = %+v, want it untouched", name, row)
			}
			err := svc.UpdatePropOptions(ctx, who, choice.ID, ops.PropOptionsUpdate{Options: []ops.PropOptionLabel{
				{ID: options[0].ID, Text: "hijacked"}, {ID: options[1].ID, Text: "also hijacked"}}})
			want := "Proposition not found or has no options"
			if name == "forecaster" {
				want = "Proposition not found or you cannot edit it" // sees them, may not write them
			}
			opstest.WantError(t, err, ops.CodeNotFound, want)
			if got := prOptionTexts(prStoredOptions(t, d, choice.ID)); !reflect.DeepEqual(got, []string{"Red", "Blue"}) {
				t.Errorf("%s: options = %v", name, got)
			}
		}
	})

	t.Run("a personal prop is visible only to its owner, and to a site admin in the rls view", func(t *testing.T) {
		for name, c := range map[string]struct {
			who  *ops.Caller
			sees bool
		}{
			"owner":                   {caller(owner), true},
			"owner, member view":      {prBearer(owner), true},
			"another user":            {caller(stranger), false},
			"anonymous":               {opstest.Anonymous, false},
			"site admin, rls view":    {caller(siteAdmin), true},
			"site admin, member view": {prBearer(siteAdmin), false},
		} {
			got, err := svc.GetProp(ctx, c.who, personal.ID)
			wantOK(t, err)
			if (got != nil) != c.sees {
				t.Errorf("%s: GetProp = %+v, want visible=%v", name, got, c.sees)
			}
			list, err := svc.ListProps(ctx, c.who, nil, []ops.NullableID{ops.ID(owner.ID)})
			wantOK(t, err)
			if prHas(list, personal.ID) != c.sees {
				t.Errorf("%s: ListProps = %v, want visible=%v", name, prIDs(list), c.sees)
			}
		}
	})

	t.Run("another user cannot update or delete a personal prop; its owner and a site admin can", func(t *testing.T) {
		rename := func(who *ops.Caller, text string) {
			t.Helper()
			wantOK(t, svc.UpdateProp(ctx, who, personal.ID, ops.PropUpdate{Text: ops.Some(text)}, []string{"text"}))
		}
		rename(caller(stranger), "Hijacked personal prop")
		wantOK(t, svc.DeleteProp(ctx, caller(stranger), personal.ID))
		if row := prPropByID(t, d, personal.ID); row == nil || row.Text != "A personal prop" {
			t.Fatalf("prop = %+v, want it untouched", row)
		}
		rename(caller(owner), "Renamed by its owner")
		if row := prPropByID(t, d, personal.ID); row.Text != "Renamed by its owner" {
			t.Errorf("text = %q", row.Text)
		}
		rename(caller(siteAdmin), "Renamed by a site admin")
		if row := prPropByID(t, d, personal.ID); row.Text != "Renamed by a site admin" {
			t.Errorf("text = %q", row.Text)
		}
	})
}

func TestCreateProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})

	t.Run("should require authentication", func(t *testing.T) {
		text := prText("Anonymous")
		created, err := svc.CreateProp(ctx, opstest.Anonymous, ops.PropCreate{Text: text, CategoryID: prCategory()})
		opstest.WantError(t, err, ops.CodeUnauthorized, prNotLoggedIn)
		if created != nil || len(prPropsWithText(t, d, text)) != 0 {
			t.Error("something was created")
		}
		// The check comes before validation: a hopeless body is still 401.
		_, err = svc.CreateProp(ctx, opstest.Anonymous, ops.PropCreate{})
		opstest.WantError(t, err, ops.CodeUnauthorized, prNotLoggedIn)
	})

	t.Run("should validate text length", func(t *testing.T) {
		for _, text := range []string{"Short", "", "       ", "  seven7  ", "1234567"} {
			_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory()})
			prWantFields(t, err, prFixErrors, map[string][]string{"text": {prTextTooShort}})
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Errorf("%q was stored", text)
			}
		}
		// Eight characters after trimming is enough, and there is no maximum.
		for _, text := range []string{"12345678", "  12345678  ", strings.Repeat("long ", 2000)} {
			_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory()})
			wantOK(t, err)
		}
	})

	t.Run("should require category for public props", func(t *testing.T) {
		text := prText("No category")
		_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text})
		prWantFields(t, err, prFixErrors, map[string][]string{"category_id": {"Category is required"}})
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
	})

	t.Run("should create prop when valid", func(t *testing.T) {
		text := prText("Valid")
		created, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory(), Notes: testdb.Ptr("why")})
		wantOK(t, err)
		rows := prPropsWithText(t, d, text)
		if len(rows) != 1 || created == nil || created.PropID != rows[0].ID {
			t.Fatalf("created %+v, rows %+v", created, rows)
		}
		row := rows[0]
		if row.Kind != "binary" || row.CategoryID == nil || *row.CategoryID != testdb.DefaultCategoryID ||
			row.Notes == nil || *row.Notes != "why" || row.UserID != nil || row.CompetitionID != nil ||
			row.ForecastsDueDate != nil || row.ResolutionDueDate != nil {
			t.Errorf("row = %+v", row)
		}
		// The author is the caller, always.
		if row.CreatedByUserID == nil || *row.CreatedByUserID != admin.ID {
			t.Errorf("created_by_user_id = %v, want %d", row.CreatedByUserID, admin.ID)
		}
	})

	t.Run("stores the text untrimmed", func(t *testing.T) {
		text := "  " + prText("Padded") + " \n"
		created, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory()})
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row.Text != text {
			t.Errorf("text = %q, want %q", row.Text, text)
		}
	})

	t.Run("should allow personal props without category", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prGrantFlag(t, d, user.ID)
		created, err := svc.CreateProp(ctx, caller(user), ops.PropCreate{Text: prText("Personal"), Personal: true})
		wantOK(t, err)
		row := prPropByID(t, d, created.PropID)
		if row.UserID == nil || *row.UserID != user.ID || row.CategoryID != nil || row.CompetitionID != nil ||
			row.CreatedByUserID == nil || *row.CreatedByUserID != user.ID {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("should allow private competition props without category", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, compAdmin)
		due, resolves := prDeadlines()
		created, err := svc.CreateProp(ctx, caller(compAdmin), ops.PropCreate{
			Text: prText("Private"), CompetitionID: &competition.ID, ForecastsDueDate: due, ResolutionDueDate: resolves,
		})
		wantOK(t, err)
		row := prPropByID(t, d, created.PropID)
		if row.CompetitionID == nil || *row.CompetitionID != competition.ID || row.CategoryID != nil || row.UserID != nil ||
			!sameTime(row.ForecastsDueDate, *due) || !sameTime(row.ResolutionDueDate, *resolves) {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("should require category for public competition props", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		text := prText("Public, no category")
		_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CompetitionID: &competition.ID})
		prWantFields(t, err, prFixErrors, map[string][]string{"category_id": {"Category is required for public competition props"}})
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
		// With a category a site admin may add it.
		created, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CompetitionID: &competition.ID, CategoryID: prCategory()})
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row.CompetitionID == nil || *row.CompetitionID != competition.ID {
			t.Errorf("row = %+v", row)
		}
		// The category check comes before the permission check: a plain
		// reader with no category is told about the category.
		reader := d.CreateUser(t, testdb.UserOpts{})
		_, err = svc.CreateProp(ctx, caller(reader), ops.PropCreate{Text: prText("Reader"), CompetitionID: &competition.ID})
		prWantFields(t, err, prFixErrors, map[string][]string{"category_id": {"Category is required for public competition props"}})
	})

	t.Run("date validation", func(t *testing.T) {
		const (
			forecastPast     = "Forecast deadline must be in the future"
			resolutionPast   = "Resolution deadline must be in the future"
			resolutionBefore = "Resolution deadline must be after forecast deadline"
		)
		try := func(due, resolves *time.Time) error {
			_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{
				Text: prText("Dated"), CategoryID: prCategory(), ForecastsDueDate: due, ResolutionDueDate: resolves,
			})
			return err
		}
		t.Run("should reject forecast deadline in the past", func(t *testing.T) {
			err := try(testdb.Ptr(at(-day)), testdb.Ptr(at(7*day)))
			prWantFields(t, err, prFixErrors, map[string][]string{"forecasts_due_date": {forecastPast}})
		})
		t.Run("should reject resolution deadline in the past", func(t *testing.T) {
			// Both in the past, in the right order: one message each.
			err := try(testdb.Ptr(at(-2*day)), testdb.Ptr(at(-day)))
			prWantFields(t, err, prFixErrors, map[string][]string{
				"forecasts_due_date": {forecastPast}, "resolution_due_date": {resolutionPast},
			})
		})
		t.Run("should reject resolution deadline before forecast deadline", func(t *testing.T) {
			err := try(testdb.Ptr(at(7*day)), testdb.Ptr(at(3*day)))
			prWantFields(t, err, prFixErrors, map[string][]string{"resolution_due_date": {resolutionBefore}})
		})
		t.Run("should accept valid future dates with correct ordering", func(t *testing.T) {
			wantOK(t, try(prDeadlines()))
		})
		t.Run("a resolution date in the past and before the forecast deadline carries both messages", func(t *testing.T) {
			err := try(testdb.Ptr(at(7*day)), testdb.Ptr(at(-day)))
			prWantFields(t, err, prFixErrors, map[string][]string{"resolution_due_date": {resolutionPast, resolutionBefore}})
		})
		// TRAP: with only one date, or none, nothing is validated at all.
		t.Run("validates nothing when only one date is given", func(t *testing.T) {
			wantOK(t, try(testdb.Ptr(at(-day)), nil))
			wantOK(t, try(nil, testdb.Ptr(at(-day))))
			wantOK(t, try(nil, nil))
		})
		t.Run("compares with <= against the service's clock, at millisecond precision", func(t *testing.T) {
			now := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)
			env.Clock.Set(now)
			defer env.Clock.Set(time.Now()) // other subtests seed "future" dates from the wall clock
			far := testdb.Ptr(now.Add(day))

			// Exactly now is not in the future.
			prWantFields(t, try(&now, far), prFixErrors, map[string][]string{"forecasts_due_date": {forecastPast}})
			// Half a millisecond later is the same instant to a millisecond clock.
			prWantFields(t, try(testdb.Ptr(now.Add(500*time.Microsecond)), far), prFixErrors,
				map[string][]string{"forecasts_due_date": {forecastPast}})
			// One millisecond later is the future.
			soon := testdb.Ptr(now.Add(time.Millisecond))
			wantOK(t, try(soon, far))

			// The resolution date against now: the same rule.
			prWantFields(t, try(testdb.Ptr(now.Add(-time.Hour)), &now), prFixErrors, map[string][]string{
				"forecasts_due_date": {forecastPast}, "resolution_due_date": {resolutionPast},
			})
			// And against the forecast deadline: equal is refused, a
			// sub-millisecond gap is equal, one millisecond is enough.
			prWantFields(t, try(far, far), prFixErrors, map[string][]string{"resolution_due_date": {resolutionBefore}})
			prWantFields(t, try(far, testdb.Ptr(far.Add(999*time.Microsecond))), prFixErrors,
				map[string][]string{"resolution_due_date": {resolutionBefore}})
			wantOK(t, try(far, testdb.Ptr(far.Add(time.Millisecond))))
		})
	})

	t.Run("collects every field error into one refusal", func(t *testing.T) {
		_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{
			Text: "short", Kind: ops.Some(ops.PropKind("ranked")), Options: []string{"ignored"},
			ForecastsDueDate: testdb.Ptr(at(-day)), ResolutionDueDate: testdb.Ptr(at(-2 * day)),
		})
		prWantFields(t, err, prFixErrors, map[string][]string{
			"text":                {prTextTooShort},
			"category_id":         {"Category is required"},
			"forecasts_due_date":  {"Forecast deadline must be in the future"},
			"resolution_due_date": {"Resolution deadline must be in the future", "Resolution deadline must be after forecast deadline"},
			"kind":                {"Unknown proposition type"},
		})
		// With a known kind the options are examined instead.
		_, err = svc.CreateProp(ctx, caller(admin), ops.PropCreate{
			Text: "", Kind: ops.Some(ops.KindOneOf), Options: []string{" ", " ", strings.Repeat("x", 201)},
		})
		prWantFields(t, err, prFixErrors, map[string][]string{
			"text":        {prTextTooShort},
			"category_id": {"Category is required"},
			"options":     {"Options cannot be blank", "Options must be at most 200 characters", "Options must be unique"},
		})
	})

	t.Run("competition admin verification", func(t *testing.T) {
		due, resolves := prDeadlines()
		input := func(competitionID int64, text string) ops.PropCreate {
			return ops.PropCreate{Text: text, CompetitionID: &competitionID, ForecastsDueDate: due, ResolutionDueDate: resolves}
		}
		t.Run("should reject non-admin creating prop for private competition", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			forecaster := d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, owner)
			d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
			text := prText("Forecaster's")
			_, err := svc.CreateProp(ctx, caller(forecaster), input(competition.ID, text))
			opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
			prNoFields(t, err)
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		t.Run("should reject user who is not a member of private competition", func(t *testing.T) {
			// Row-level security hides the competition from a non-member, so
			// the answer is NOT_FOUND, not the permission refusal the mocked
			// old test saw (operations.md section 4.2).
			owner := d.CreateUser(t, testdb.UserOpts{})
			stranger := d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, owner)
			text := prText("Stranger's")
			_, err := svc.CreateProp(ctx, caller(stranger), input(competition.ID, text))
			opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		t.Run("should allow admin to create prop for private competition", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, owner)
			created, err := svc.CreateProp(ctx, caller(owner), input(competition.ID, prText("Admin's")))
			wantOK(t, err)
			if row := prPropByID(t, d, created.PropID); row == nil || *row.CompetitionID != competition.ID || *row.CreatedByUserID != owner.ID {
				t.Errorf("row = %+v", row)
			}
		})
		t.Run("should return not found for non-existent competition", func(t *testing.T) {
			text := prText("Nowhere")
			_, err := svc.CreateProp(ctx, caller(admin), input(missingID, text))
			opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		// TRAP: props in a private competition are its own admins' business.
		t.Run("refuses a site admin who is not a member-admin of the private competition", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, owner)
			text := prText("Site admin's")
			_, err := svc.CreateProp(ctx, caller(admin), input(competition.ID, text))
			opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
			// Not even as a forecaster member.
			d.AddMember(t, competition.ID, admin.ID, testdb.RoleForecaster)
			_, err = svc.CreateProp(ctx, caller(admin), input(competition.ID, text))
			opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		// TRAP: nothing requires a private competition's prop to have its
		// two dates.
		t.Run("does not require a private competition's prop to have deadlines", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, owner)
			created, err := svc.CreateProp(ctx, caller(owner), ops.PropCreate{Text: prText("Undated"), CompetitionID: &competition.ID})
			wantOK(t, err)
			if row := prPropByID(t, d, created.PropID); row.ForecastsDueDate != nil || row.ResolutionDueDate != nil {
				t.Errorf("row = %+v", row)
			}
		})
	})

	t.Run("refusals that are left to the database", func(t *testing.T) {
		t.Run("a prop outside every competition by someone who is not a site admin", func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			text := prText("Reader's standalone")
			_, err := svc.CreateProp(ctx, caller(reader), ops.PropCreate{Text: text, CategoryID: prCategory()})
			opstest.WantError(t, err, ops.CodeDatabase, prCreateFailed)
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		t.Run("a personal prop that also names a competition", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prGrantFlag(t, d, owner.ID)
			competition := privateRunBy(t, d, owner)
			text := prText("Personal and competition")
			_, err := svc.CreateProp(ctx, caller(owner), ops.PropCreate{Text: text, Personal: true, CompetitionID: &competition.ID})
			opstest.WantError(t, err, ops.CodeDatabase, prCreateFailed)
			if len(prPropsWithText(t, d, text)) != 0 {
				t.Error("the prop was stored")
			}
		})
		t.Run("a category that does not exist", func(t *testing.T) {
			_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: prText("Bad category"), CategoryID: testdb.Ptr(missingID)})
			opstest.WantError(t, err, ops.CodeDatabase, prCreateFailed)
		})
		t.Run("competition id 0 skips the competition checks and is refused by the foreign key", func(t *testing.T) {
			_, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: prText("Zero"), CompetitionID: testdb.Ptr(int64(0)), CategoryID: prCategory()})
			opstest.WantError(t, err, ops.CodeDatabase, prCreateFailed)
		})
	})

	// The old code answered "A proposition with this text already exists"
	// when the driver's message contained "duplicate". No unique constraint
	// on props.text exists in the schema, so two props may share a text and
	// that answer is unreachable from this operation.
	t.Run("allows two props with the same text: the schema has no unique constraint on it", func(t *testing.T) {
		text := prText("Twice")
		first, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory()})
		wantOK(t, err)
		second, err := svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, CategoryID: prCategory()})
		wantOK(t, err)
		if rows := prPropsWithText(t, d, text); len(rows) != 2 || first.PropID == second.PropID {
			t.Errorf("rows = %+v", rows)
		}
	})
}

// props.test.ts "createProp with options" and props.container.test.ts
// "createProp against the database".
func TestCreatePropWithOptions(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	create := func(text string, kind ops.Optional[ops.PropKind], options []string) (*ops.PropCreated, error) {
		return svc.CreateProp(ctx, caller(admin), ops.PropCreate{Text: text, Kind: kind, CategoryID: prCategory(), Options: options})
	}
	refused := func(t *testing.T, text string, err error, want map[string][]string) {
		t.Helper()
		prWantFields(t, err, prFixErrors, want)
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
	}

	t.Run("inserts the options after the prop, in position order", func(t *testing.T) {
		created, err := create(prText("Ordered"), ops.Some(ops.KindAnyOf), []string{"Rain", "Snow", "Sleet"})
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row.Kind != "any_of" {
			t.Errorf("kind = %q", row.Kind)
		}
		options := prStoredOptions(t, d, created.PropID)
		if !reflect.DeepEqual(prOptionTexts(options), []string{"Rain", "Snow", "Sleet"}) {
			t.Fatalf("options = %+v", options)
		}
		for i, o := range options {
			if o.Position != i {
				t.Errorf("option %q at position %d, want %d", o.Text, o.Position, i)
			}
		}
	})

	t.Run("trims option labels before inserting them", func(t *testing.T) {
		created, err := create(prText("Trimmed"), ops.Some(ops.KindOneOf), []string{"  Knicks  ", "Spurs", "\tNets\n"})
		wantOK(t, err)
		if got := prOptionTexts(prStoredOptions(t, d, created.PropID)); !reflect.DeepEqual(got, []string{"Knicks", "Spurs", "Nets"}) {
			t.Errorf("options = %q", got)
		}
	})

	t.Run("stores a choice prop with its trimmed options in position order", func(t *testing.T) {
		text := prText("Which team wins the championship?")
		_, err := create(text, ops.Some(ops.KindOneOf), []string{"  Knicks  ", "Spurs", "\tNets\n"})
		wantOK(t, err)
		rows := prPropsWithText(t, d, text)
		if len(rows) != 1 || rows[0].Kind != "one_of" {
			t.Fatalf("rows = %+v", rows)
		}
		got := prStoredOptions(t, d, rows[0].ID)
		want := []prOption{{Text: "Knicks", Position: 0}, {Text: "Spurs", Position: 1}, {Text: "Nets", Position: 2}}
		for i := range got {
			got[i].ID = 0
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("options = %+v, want %+v", got, want)
		}
	})

	t.Run("rejects a choice prop with only one option", func(t *testing.T) {
		text := prText("One option")
		_, err := create(text, ops.Some(ops.KindOneOf), []string{"Only"})
		refused(t, text, err, map[string][]string{"options": {"At least 2 options are required"}})
	})

	t.Run("rejects a choice prop with no options at all", func(t *testing.T) {
		text := prText("No options")
		_, err := create(text, ops.Some(ops.KindAnyOf), nil)
		refused(t, text, err, map[string][]string{"options": {"At least 2 options are required"}})
	})

	t.Run("rejects a choice prop with no options and inserts nothing", func(t *testing.T) {
		text := prText("Which candidate wins the primary?")
		_, err := create(text, ops.Some(ops.KindOneOf), []string{})
		refused(t, text, err, map[string][]string{"options": {"At least 2 options are required"}})
	})

	t.Run("rejects duplicate option labels", func(t *testing.T) {
		text := prText("Duplicates")
		// Compared after trimming, exactly and case-sensitively.
		_, err := create(text, ops.Some(ops.KindOneOf), []string{"Knicks", " Knicks ", "Spurs"})
		refused(t, text, err, map[string][]string{"options": {"Options must be unique"}})
		_, err = create(text, ops.Some(ops.KindOneOf), []string{"Knicks", "knicks"})
		wantOK(t, err)
	})

	t.Run("rejects more than twenty options, a blank one and one over 200 characters", func(t *testing.T) {
		text := prText("Too many")
		many := make([]string, 21)
		for i := range many {
			many[i] = "Option " + itoa(int64(i))
		}
		_, err := create(text, ops.Some(ops.KindAnyOf), many)
		refused(t, text, err, map[string][]string{"options": {"At most 20 options are allowed"}})
		_, err = create(text, ops.Some(ops.KindAnyOf), []string{"A", "   "})
		refused(t, text, err, map[string][]string{"options": {"Options cannot be blank"}})
		_, err = create(text, ops.Some(ops.KindAnyOf), []string{"A", strings.Repeat("b", 201)})
		refused(t, text, err, map[string][]string{"options": {"Options must be at most 200 characters"}})
		// Twenty options of exactly 200 characters are fine.
		for i := range many[:20] {
			many[i] = strings.Repeat("x", 198) + itoa(int64(10+i))
		}
		_, err = create(text, ops.Some(ops.KindAnyOf), many[:20])
		wantOK(t, err)
	})

	t.Run("rejects options on a yes/no prop", func(t *testing.T) {
		text := prText("Binary with options")
		// An explicit binary kind and the default one behave the same.
		_, err := create(text, ops.Some(ops.KindBinary), []string{"A", "B"})
		refused(t, text, err, map[string][]string{"options": {"Yes/no propositions do not have options"}})
	})

	t.Run("rejects options on a yes/no prop and inserts nothing", func(t *testing.T) {
		text := prText("Will it rain in Chicago tomorrow?")
		_, err := create(text, ops.Optional[ops.PropKind]{}, []string{"A", "B"})
		refused(t, text, err, map[string][]string{"options": {"Yes/no propositions do not have options"}})
	})

	t.Run("rejects a kind the app does not know about", func(t *testing.T) {
		text := prText("Unknown kind")
		// The options are not examined for a kind with no rules.
		for _, kind := range []ops.Optional[ops.PropKind]{
			ops.Some(ops.PropKind("ranked")), ops.Some(ops.PropKind("")), ops.Some(ops.PropKind("Binary")), ops.Null[ops.PropKind](),
		} {
			_, err := create(text, kind, []string{"A"})
			refused(t, text, err, map[string][]string{"kind": {"Unknown proposition type"}})
		}
	})

	t.Run("does not touch prop_options for a yes/no prop", func(t *testing.T) {
		created, err := create(prText("Plain binary"), ops.Optional[ops.PropKind]{}, nil)
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row.Kind != "binary" {
			t.Errorf("kind = %q, want the default", row.Kind)
		}
		if options := prStoredOptions(t, d, created.PropID); len(options) != 0 {
			t.Errorf("options = %+v, want none", options)
		}
	})
}

// user-actions-rls "who may create a prop".
func TestWhoMayCreateAProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	personal := func(text string) ops.PropCreate { return ops.PropCreate{Text: text, Personal: true} }

	t.Run("refuses a personal prop to a user without the personal-props flag", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		text := prText("Unflagged personal")
		_, err := svc.CreateProp(ctx, caller(user), personal(text))
		opstest.WantError(t, err, ops.CodeUnauthorized, prNoPersonal)
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
	})

	t.Run("allows a personal prop once the flag is set for the user", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prGrantFlag(t, d, user.ID)
		text := prText("Flagged personal")
		_, err := svc.CreateProp(ctx, caller(user), personal(text))
		wantOK(t, err)
		if rows := prPropsWithText(t, d, text); len(rows) != 1 || rows[0].UserID == nil || *rows[0].UserID != user.ID {
			t.Errorf("rows = %+v", rows)
		}
	})

	// "refuses a personal prop written in someone else's name" cannot be
	// expressed any more: the request has no owner member, a personal prop
	// is the caller's (API.md section 8). What is left of it is that the
	// stored owner and author are the caller, which the case above and
	// TestCreateProp check.

	t.Run("the flag: a user's own row beats the blanket row, and a site admin needs it too", func(t *testing.T) {
		// This test owns the blanket row; its sibling subtests use per-user
		// rows only and are not affected once it is removed again.
		defer func() {
			if _, err := d.Owner.Exec(ctx, `DELETE FROM feature_flags WHERE name = $1 AND user_id IS NULL`, prPersonalFlag); err != nil {
				t.Fatal(err)
			}
		}()
		user := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		try := func(u testdb.User) error {
			_, err := svc.CreateProp(ctx, caller(u), personal(prText("Flag")))
			return err
		}
		// No row at all: off, for a site admin as for anyone.
		opstest.WantError(t, try(user), ops.CodeUnauthorized, prNoPersonal)
		opstest.WantError(t, try(siteAdmin), ops.CodeUnauthorized, prNoPersonal)
		// A blanket row turns it on for everyone...
		d.SetFeatureFlag(t, prPersonalFlag, nil, true)
		wantOK(t, try(user))
		wantOK(t, try(siteAdmin))
		// ...except a user whose own row says off.
		d.SetFeatureFlag(t, prPersonalFlag, &user.ID, false)
		opstest.WantError(t, try(user), ops.CodeUnauthorized, prNoPersonal)
		wantOK(t, try(siteAdmin))
		// A blanket "off" is beaten by a user's own "on".
		d.SetFeatureFlag(t, prPersonalFlag, nil, false)
		d.SetFeatureFlag(t, prPersonalFlag, &user.ID, true)
		wantOK(t, try(user))
		opstest.WantError(t, try(siteAdmin), ops.CodeUnauthorized, prNoPersonal)
		// Field validation comes before the flag.
		d.SetFeatureFlag(t, prPersonalFlag, &user.ID, false)
		_, err := svc.CreateProp(ctx, caller(user), ops.PropCreate{Text: "short", Personal: true})
		prWantFields(t, err, prFixErrors, map[string][]string{"text": {prTextTooShort}})
	})

	t.Run("refuses a plain reader adding a prop to a public season", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		category := d.CreateCategory(t, uniqueName("category"))
		text := prText("Reader's season prop")
		_, err := svc.CreateProp(ctx, caller(reader), ops.PropCreate{Text: text, CategoryID: &category.ID, CompetitionID: &competition.ID})
		// TRAP: the wording says "competition admins" where the rule is
		// "site admins".
		opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
	})

	t.Run("refuses a forecaster adding a prop to their private competition", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		due, resolves := prDeadlines()
		text := prText("Forecaster's private prop")
		_, err := svc.CreateProp(ctx, caller(member), ops.PropCreate{
			Text: text, CompetitionID: &competition.ID, ForecastsDueDate: due, ResolutionDueDate: resolves,
		})
		opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
		if len(prPropsWithText(t, d, text)) != 0 {
			t.Error("the prop was stored")
		}
	})

	// mcp-tools "createPropTool".
	t.Run("creates a personal prop with the flag", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prGrantFlag(t, d, user.ID)
		created, err := svc.CreateProp(ctx, prBearer(user), personal(prText("Agent's personal")))
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row.UserID == nil || *row.UserID != user.ID || *row.CreatedByUserID != user.ID {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("refuses a reader adding to a public season", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		_, err := svc.CreateProp(ctx, prBearer(reader), ops.PropCreate{Text: prText("Agent's season prop"), CategoryID: prCategory(), CompetitionID: &competition.ID})
		opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
	})
}

// props.test.ts "createProp announcements", through the fake notifier: when
// the notifier is told, and what.
func TestCreatePropAnnouncements(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	type fixture struct {
		admin       testdb.User
		competition testdb.Competition
		input       ops.PropCreate
	}
	private := func(t *testing.T, notify bool) fixture {
		t.Helper()
		admin := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		due, resolves := prDeadlines()
		return fixture{admin, competition, ops.PropCreate{
			Text: prText("Announced"), CompetitionID: &competition.ID, ForecastsDueDate: due, ResolutionDueDate: resolves, NotifyMembers: notify,
		}}
	}
	// noticesFor are the notices about one competition; the fake is shared
	// by every subtest.
	noticesFor := func(competitionID int64) []notify.PropAddedNotice {
		svc.Wait()
		var out []notify.PropAddedNotice
		for _, n := range env.Notifier.PropAddedCalls() {
			if n.CompetitionID == competitionID {
				out = append(out, n)
			}
		}
		return out
	}

	t.Run("announces a private competition's new prop to its members when asked", func(t *testing.T) {
		f := private(t, true)
		created, err := svc.CreateProp(ctx, caller(f.admin), f.input)
		wantOK(t, err)
		notices := noticesFor(f.competition.ID)
		if len(notices) != 1 {
			t.Fatalf("%d notices, want 1", len(notices))
		}
		n := notices[0]
		if n.AuthorID != f.admin.ID || n.CompetitionID != f.competition.ID || n.CompetitionName != f.competition.Name ||
			n.PropID != created.PropID || n.PropText != f.input.Text || !sameTime(n.ForecastsDueDate, *f.input.ForecastsDueDate) {
			t.Errorf("notice = %+v", n)
		}
		// It is sent after the commit: the prop it names is there.
		if prPropByID(t, d, n.PropID) == nil {
			t.Error("the notice names a prop that was not stored")
		}
	})

	t.Run("sends a null deadline through as null", func(t *testing.T) {
		f := private(t, true)
		f.input.ForecastsDueDate, f.input.ResolutionDueDate = nil, nil
		_, err := svc.CreateProp(ctx, caller(f.admin), f.input)
		wantOK(t, err)
		notices := noticesFor(f.competition.ID)
		if len(notices) != 1 || notices[0].ForecastsDueDate != nil {
			t.Errorf("notices = %+v", notices)
		}
	})

	t.Run("announces nothing unless asked", func(t *testing.T) {
		f := private(t, false)
		_, err := svc.CreateProp(ctx, caller(f.admin), f.input)
		wantOK(t, err)
		if notices := noticesFor(f.competition.ID); len(notices) != 0 {
			t.Errorf("notices = %+v, want none", notices)
		}
	})

	t.Run("announces nothing for a competition with no audience, even when asked", func(t *testing.T) {
		// A public season: it has dates, and no members to tell.
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		_, err := svc.CreateProp(ctx, caller(siteAdmin), ops.PropCreate{
			Text: prText("Public"), CompetitionID: &competition.ID, CategoryID: prCategory(), NotifyMembers: true,
		})
		wantOK(t, err)
		if notices := noticesFor(competition.ID); len(notices) != 0 {
			t.Errorf("notices = %+v, want none", notices)
		}
	})

	t.Run("announces nothing for a personal prop, even when asked", func(t *testing.T) {
		before := len(env.Notifier.PropAddedCalls())
		user := d.CreateUser(t, testdb.UserOpts{})
		prGrantFlag(t, d, user.ID)
		_, err := svc.CreateProp(ctx, caller(user), ops.PropCreate{Text: prText("Personal"), Personal: true, NotifyMembers: true})
		wantOK(t, err)
		// And nothing for a prop outside every competition.
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err = svc.CreateProp(ctx, caller(siteAdmin), ops.PropCreate{Text: prText("Standalone"), CategoryID: prCategory(), NotifyMembers: true})
		wantOK(t, err)
		svc.Wait()
		if after := len(env.Notifier.PropAddedCalls()); after != before {
			t.Errorf("%d new notices, want none", after-before)
		}
	})

	t.Run("announces nothing when the prop is refused", func(t *testing.T) {
		f := private(t, true)
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, f.competition.ID, forecaster.ID, testdb.RoleForecaster)
		_, err := svc.CreateProp(ctx, caller(forecaster), f.input)
		opstest.WantError(t, err, ops.CodeUnauthorized, prAdminsOnly)
		// Refused by validation, too.
		f.input.Text = "short"
		_, err = svc.CreateProp(ctx, caller(f.admin), f.input)
		opstest.WantError(t, err, ops.CodeValidation, prFixErrors)
		if notices := noticesFor(f.competition.ID); len(notices) != 0 {
			t.Errorf("notices = %+v, want none", notices)
		}
	})

	// mcp-tools "notifies members only when notify_members is true".
	t.Run("notifies members only when notify_members is true", func(t *testing.T) {
		f := private(t, false)
		_, err := svc.CreateProp(ctx, prBearer(f.admin), f.input)
		wantOK(t, err)
		if notices := noticesFor(f.competition.ID); len(notices) != 0 {
			t.Fatalf("notices = %+v, want none", notices)
		}
		f.input.NotifyMembers = true
		f.input.Text = prText("Announced by an agent")
		_, err = svc.CreateProp(ctx, prBearer(f.admin), f.input)
		wantOK(t, err)
		if notices := noticesFor(f.competition.ID); len(notices) != 1 || notices[0].PropText != f.input.Text {
			t.Errorf("notices = %+v, want one", notices)
		}
	})

	t.Run("a notifier that panics does not fail the create", func(t *testing.T) {
		env.Notifier.Panic = true
		defer func() { env.Notifier.Panic = false }()
		f := private(t, true)
		created, err := svc.CreateProp(ctx, caller(f.admin), f.input)
		wantOK(t, err)
		if len(noticesFor(f.competition.ID)) != 1 {
			t.Error("the notifier was not called")
		}
		if prPropByID(t, d, created.PropID) == nil {
			t.Error("the prop was not stored")
		}
	})
}

// lib/notifications/prop-added.container.test.ts and prop-added.test.ts,
// through CreateProp with the real notifier, the real membership and
// preference tables and a recording publisher: who actually gets an event.
func TestCreatePropAnnouncesToTheCompetition(t *testing.T) {
	d := testdb.New(t)
	notifier, published := opstest.RealNotifier(d)
	svc := opstest.NewWithNotifier(t, d, notifier).Svc

	announce := func(t *testing.T, author testdb.User, competition testdb.Competition) (*ops.PropCreated, ops.PropCreate) {
		t.Helper()
		published.Reset()
		due, resolves := prDeadlines()
		in := ops.PropCreate{Text: prText("Told"), CompetitionID: &competition.ID, ForecastsDueDate: due, ResolutionDueDate: resolves, NotifyMembers: true}
		created, err := svc.CreateProp(ctx, caller(author), in)
		wantOK(t, err)
		svc.Wait()
		return created, in
	}
	recipients := func() []string {
		var out []string
		for _, ev := range published.Events() {
			for _, target := range ev.Notify {
				out = append(out, target.Email)
			}
		}
		return out
	}

	t.Run("is every active member of the competition except the author", func(t *testing.T) {
		author := d.CreateUser(t, testdb.UserOpts{})
		otherAdmin := d.CreateUser(t, testdb.UserOpts{})
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		outsider := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, author)
		d.AddMember(t, competition.ID, otherAdmin.ID, testdb.RoleAdmin)
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, gone.ID, testdb.RoleForecaster)
		// A member of another competition hears nothing.
		d.AddMember(t, d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}).ID, outsider.ID, testdb.RoleForecaster)

		created, in := announce(t, author, competition)

		// Admins included, by user id; not the author, not the deactivated.
		if got, want := recipients(), []string{otherAdmin.Email, forecaster.Email}; !reflect.DeepEqual(got, want) {
			t.Fatalf("recipients = %v, want %v", got, want)
		}
		events := published.Events()
		// "publishes one competition.prop_added event per recipient" and
		// "gives every event from one prop the same correlation id".
		for _, ev := range events {
			if ev.EventType != notify.PropAdded || ev.Source != "haruspex" || len(ev.Notify) != 1 ||
				ev.CorrelationID == "" || ev.CorrelationID != events[0].CorrelationID {
				t.Errorf("event = %+v", ev)
			}
			if want := opstest.BaseURL + "/competitions/" + itoa(competition.ID) + "/props/" + itoa(created.PropID); ev.NotifyLink != want {
				t.Errorf("notify_link = %q, want %q", ev.NotifyLink, want)
			}
			if ev.ManageLink != opstest.BaseURL+"/account" {
				t.Errorf("manage_link = %q", ev.ManageLink)
			}
		}
		ownToken := "t=" + itoa(otherAdmin.ID) + "%3Acompetition.prop_added%3A"
		if target := events[0].Notify[0]; !strings.Contains(target.UnsubscribeURL, ownToken) || !strings.Contains(target.UnsubscribePostURL, "/api/unsubscribe?t=") {
			t.Errorf("unsubscribe links = %q, %q", target.UnsubscribeURL, target.UnsubscribePostURL)
		}
		_ = in
	})

	t.Run("leaves out a member who turned new-prop mail off", func(t *testing.T) {
		author := d.CreateUser(t, testdb.UserOpts{})
		quiet := d.CreateUser(t, testdb.UserOpts{})
		keen := d.CreateUser(t, testdb.UserOpts{})
		explicit := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, author)
		for _, u := range []testdb.User{quiet, keen, explicit} {
			d.AddMember(t, competition.ID, u.ID, testdb.RoleForecaster)
		}
		d.SetNotificationPreference(t, quiet.ID, "competition.prop_added", false)
		d.SetNotificationPreference(t, explicit.ID, "competition.prop_added", true)
		// Turning a different mail off does not silence this one.
		d.SetNotificationPreference(t, keen.ID, "competition.member_added", false)

		announce(t, author, competition)
		if got, want := recipients(), []string{keen.Email, explicit.Email}; !reflect.DeepEqual(got, want) {
			t.Errorf("recipients = %v, want %v", got, want)
		}
	})

	t.Run("is empty when the author is the only member", func(t *testing.T) {
		author := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, author)
		created, _ := announce(t, author, competition)
		// "publishes nothing when there is nobody to tell"; the prop stands.
		if events := published.Events(); len(events) != 0 {
			t.Errorf("published %d events, want none", len(events))
		}
		if prPropByID(t, d, created.PropID) == nil {
			t.Error("the prop was not stored")
		}
	})

	t.Run("still tells the others when one publish fails, and does not throw", func(t *testing.T) {
		author := d.CreateUser(t, testdb.UserOpts{})
		unlucky := d.CreateUser(t, testdb.UserOpts{})
		lucky := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, author)
		d.AddMember(t, competition.ID, unlucky.ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, lucky.ID, testdb.RoleForecaster)
		attempts := 0
		published.FailFor = func(ev notify.Event) error {
			attempts++
			if ev.Notify[0].Email == unlucky.Email {
				return errors.New("pubsub refused this one")
			}
			return nil
		}
		defer func() { published.FailFor = nil }()

		created, _ := announce(t, author, competition)
		if attempts != 2 {
			t.Errorf("%d publishes attempted, want 2", attempts)
		}
		if prPropByID(t, d, created.PropID) == nil {
			t.Error("the prop was not stored")
		}
	})

	t.Run("a publisher that fails does not fail the create", func(t *testing.T) {
		author := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, author)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		published.Err = errors.New("pubsub is down")
		defer func() { published.Err = nil }()
		created, _ := announce(t, author, competition)
		if prPropByID(t, d, created.PropID) == nil {
			t.Error("the prop was not stored")
		}
	})
}

func TestUpdateProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	owner := d.CreateUser(t, testdb.UserOpts{})
	// own is a fresh personal prop of owner.
	own := func(t *testing.T, o testdb.PropOpts) testdb.Prop {
		t.Helper()
		if o.Text == "" {
			o.Text = "The original proposition text"
		}
		return d.CreatePersonalProp(t, owner.ID, o)
	}
	textOnly := func(text string) (ops.PropUpdate, []string) {
		return ops.PropUpdate{Text: ops.Some(text)}, []string{"text"}
	}

	t.Run("should require authentication", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		in, members := textOnly("An anonymous edit of the text")
		err := svc.UpdateProp(ctx, opstest.Anonymous, prop.ID, in, members)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to update propositions")
		// Before anything else, a "kind" member included.
		err = svc.UpdateProp(ctx, opstest.Anonymous, prop.ID, ops.PropUpdate{}, []string{"kind"})
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to update propositions")
		if row := prPropByID(t, d, prop.ID); row.Text != "The original proposition text" {
			t.Errorf("text = %q", row.Text)
		}
	})

	t.Run("should validate text length on update", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		for _, text := range []string{"Short", "   x   ", "1234567", "       "} {
			in, members := textOnly(text)
			err := svc.UpdateProp(ctx, caller(owner), prop.ID, in, members)
			// The message and the field error are both this operation's own.
			prWantFields(t, err, prTextTooShort, map[string][]string{"text": {"Text is too short"}})
		}
		if row := prPropByID(t, d, prop.ID); row.Text != "The original proposition text" {
			t.Errorf("text = %q", row.Text)
		}
	})

	t.Run("should update prop when valid", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{Notes: testdb.Ptr("old notes")})
		in, members := textOnly("  An edited proposition text  ")
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, in, members))
		row := prPropByID(t, d, prop.ID)
		// Stored as given, untrimmed; nothing else moved.
		if row.Text != "  An edited proposition text  " || row.Notes == nil || *row.Notes != "old notes" ||
			row.UserID == nil || *row.UserID != owner.ID || row.Kind != "binary" {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("refuses to change a prop's kind and never reaches the database", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		// Whatever the value was, and whatever else the body carries: the
		// operation is told only that a member named "kind" was there.
		for _, members := range [][]string{{"kind"}, {"text", "kind"}, {"kind", "notes"}} {
			err := svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Text: ops.Some("A new text that would be valid")}, members)
			opstest.WantError(t, err, ops.CodeValidation, "The kind of a proposition cannot be changed")
			prNoFields(t, err)
		}
		// It comes before the text check.
		err := svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Text: ops.Some("short")}, []string{"text", "kind"})
		opstest.WantError(t, err, ops.CodeValidation, "The kind of a proposition cannot be changed")
		if row := prPropByID(t, d, prop.ID); row.Text != "The original proposition text" || row.Kind != "binary" {
			t.Errorf("row = %+v", row)
		}
	})

	// The old test passed {kind: undefined}, which JSON cannot carry: a body
	// either has a "kind" member or it does not. What is left is that an
	// update without one goes through.
	t.Run("allows an update that merely carries an undefined kind", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Notes: ops.Some("kindless")}, []string{"notes"}))
		if row := prPropByID(t, d, prop.ID); row.Notes == nil || *row.Notes != "kindless" {
			t.Errorf("row = %+v", row)
		}
	})

	// TRAP (operations.md 6.3 item 20): the length check is skipped for "".
	t.Run("does not catch an empty text", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		in, members := textOnly("")
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, in, members))
		if row := prPropByID(t, d, prop.ID); row.Text != "" {
			t.Errorf("text = %q, want it emptied", row.Text)
		}
	})

	t.Run("absent leaves a column alone, null clears it", func(t *testing.T) {
		due, resolves := at(5*day), at(9*day)
		prop := own(t, testdb.PropOpts{Notes: testdb.Ptr("keep me"), CategoryID: prCategory(), ForecastsDueDate: &due, ResolutionDueDate: &resolves})
		check := func(want prRow) {
			t.Helper()
			row := prPropByID(t, d, prop.ID)
			same := func(a, b *time.Time) bool { return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b)) }
			if !reflect.DeepEqual(row.Notes, want.Notes) || !reflect.DeepEqual(row.CategoryID, want.CategoryID) ||
				!same(row.ForecastsDueDate, want.ForecastsDueDate) || !same(row.ResolutionDueDate, want.ResolutionDueDate) ||
				row.Text != "The original proposition text" {
				t.Fatalf("row = %+v\n want notes=%v category=%v dates=%v,%v", row, want.Notes, want.CategoryID, want.ForecastsDueDate, want.ResolutionDueDate)
			}
		}
		// One column at a time; the others stay.
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Notes: ops.Some("new notes")}, []string{"notes"}))
		check(prRow{Notes: testdb.Ptr("new notes"), CategoryID: prCategory(), ForecastsDueDate: &due, ResolutionDueDate: &resolves})

		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Notes: ops.Null[string]()}, []string{"notes"}))
		check(prRow{CategoryID: prCategory(), ForecastsDueDate: &due, ResolutionDueDate: &resolves})

		// A personal prop needs no category, so it can be nulled.
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{CategoryID: ops.Null[int64]()}, []string{"category_id"}))
		check(prRow{ForecastsDueDate: &due, ResolutionDueDate: &resolves})

		later := at(20 * day)
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID,
			ops.PropUpdate{ForecastsDueDate: ops.Null[time.Time](), ResolutionDueDate: ops.Some(later)}, []string{"forecasts_due_date", "resolution_due_date"}))
		check(prRow{ResolutionDueDate: &later})

		category := d.CreateCategory(t, uniqueName("category"))
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID,
			ops.PropUpdate{CategoryID: ops.Some(category.ID), ForecastsDueDate: ops.Some(due)}, []string{"category_id", "forecasts_due_date"}))
		check(prRow{CategoryID: &category.ID, ForecastsDueDate: &due, ResolutionDueDate: &later})
	})

	// TRAP: no date validation on update.
	t.Run("does not validate dates on update", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		past, earlier := at(-day), at(-2*day)
		wantOK(t, svc.UpdateProp(ctx, caller(owner), prop.ID,
			ops.PropUpdate{ForecastsDueDate: ops.Some(past), ResolutionDueDate: ops.Some(earlier)}, []string{"forecasts_due_date", "resolution_due_date"}))
		if row := prPropByID(t, d, prop.ID); !sameTime(row.ForecastsDueDate, past) || !sameTime(row.ResolutionDueDate, earlier) {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("an update with nothing to set is a database error", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		err := svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{}, nil)
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
		// Also when the body had only members the operation does not know,
		// such as the owner fields that can no longer be rewritten.
		err = svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{}, []string{"user_id", "created_by_user_id"})
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
		// Even for a prop that does not exist: the statement itself is bad.
		err = svc.UpdateProp(ctx, caller(owner), missingID, ops.PropUpdate{}, nil)
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
	})

	t.Run("what the database refuses is the generic database error", func(t *testing.T) {
		prop := own(t, testdb.PropOpts{})
		// A null text.
		err := svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{Text: ops.Null[string]()}, []string{"text"})
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
		// A category that does not exist.
		err = svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{CategoryID: ops.Some(missingID)}, []string{"category_id"})
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
		// A personal prop cannot also be in a competition (CHECK).
		competition := privateRunBy(t, d, owner)
		err = svc.UpdateProp(ctx, caller(owner), prop.ID, ops.PropUpdate{CompetitionID: ops.Some(competition.ID)}, []string{"competition_id"})
		opstest.WantError(t, err, ops.CodeDatabase, prUpdateFailed)
		if row := prPropByID(t, d, prop.ID); row.Text != "The original proposition text" || row.CompetitionID != nil {
			t.Errorf("row = %+v", row)
		}
	})

	// TRAP (operations.md section 1 item 13): the row count is not checked.
	t.Run("is a silent success when nothing was updated", func(t *testing.T) {
		in, members := textOnly("A text nobody will ever see")
		// A prop that does not exist.
		wantOK(t, svc.UpdateProp(ctx, caller(owner), missingID, in, members))
		// A prop the caller may not edit.
		stranger := d.CreateUser(t, testdb.UserOpts{})
		prop := own(t, testdb.PropOpts{})
		wantOK(t, svc.UpdateProp(ctx, caller(stranger), prop.ID, in, members))
		// A public season's prop, for a plain reader who can see it.
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		public := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{Text: "A public season's proposition"})
		wantOK(t, svc.UpdateProp(ctx, caller(stranger), public.ID, in, members))
		if row := prPropByID(t, d, prop.ID); row.Text != "The original proposition text" {
			t.Errorf("personal prop text = %q", row.Text)
		}
		if row := prPropByID(t, d, public.ID); row.Text != "A public season's proposition" {
			t.Errorf("public prop text = %q", row.Text)
		}
	})

	t.Run("a competition admin and a site admin edit a competition's prop; a forecaster does not", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{})
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true, Text: "The competition's proposition"})

		in, members := textOnly("Edited by a forecaster, or not")
		wantOK(t, svc.UpdateProp(ctx, caller(forecaster), prop.ID, in, members))
		if row := prPropByID(t, d, prop.ID); row.Text != "The competition's proposition" {
			t.Fatalf("text = %q, want it untouched", row.Text)
		}
		in, members = textOnly("Edited by the competition admin")
		wantOK(t, svc.UpdateProp(ctx, caller(admin), prop.ID, in, members))
		if row := prPropByID(t, d, prop.ID); row.Text != "Edited by the competition admin" {
			t.Errorf("text = %q", row.Text)
		}
		in, members = textOnly("Edited by a site admin")
		wantOK(t, svc.UpdateProp(ctx, caller(siteAdmin), prop.ID, in, members))
		if row := prPropByID(t, d, prop.ID); row.Text != "Edited by a site admin" {
			t.Errorf("text = %q", row.Text)
		}
	})

	// Nothing in the old code restricts what may change once forecasts (or
	// a resolution) exist: only the kind is fixed, and that from creation.
	t.Run("everything but the kind may still change after forecasts exist", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{})
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		due := at(5 * day)
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true, ForecastsDueDate: &due})
		d.CreateForecast(t, forecaster.ID, prop.ID, 0.7)
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})

		earlier := at(-day) // even closing it retroactively
		in := ops.PropUpdate{
			Text: ops.Some("A different question altogether"), Notes: ops.Some("changed after the fact"),
			ForecastsDueDate: ops.Some(earlier), ResolutionDueDate: ops.Some(at(day)), CategoryID: ops.Some(testdb.DefaultCategoryID),
		}
		wantOK(t, svc.UpdateProp(ctx, caller(admin), prop.ID, in, []string{"text", "notes", "forecasts_due_date", "resolution_due_date", "category_id"}))
		row := prPropByID(t, d, prop.ID)
		if row.Text != "A different question altogether" || row.Notes == nil || *row.Notes != "changed after the fact" ||
			!sameTime(row.ForecastsDueDate, earlier) || row.CategoryID == nil {
			t.Errorf("row = %+v", row)
		}
		// The forecast is untouched.
		var forecasts int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, prop.ID).Scan(&forecasts); err != nil || forecasts != 1 {
			t.Errorf("forecasts = %d, %v", forecasts, err)
		}
		// The kind still cannot.
		err := svc.UpdateProp(ctx, caller(admin), prop.ID, ops.PropUpdate{}, []string{"kind"})
		opstest.WantError(t, err, ops.CodeValidation, "The kind of a proposition cannot be changed")
	})
}

func TestDeleteProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	owner := d.CreateUser(t, testdb.UserOpts{})

	t.Run("should delete prop", func(t *testing.T) {
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		wantOK(t, svc.DeleteProp(ctx, caller(owner), prop.ID))
		if prPropByID(t, d, prop.ID) != nil {
			t.Error("the prop is still there")
		}
	})

	t.Run("takes a choice prop's options with it", func(t *testing.T) {
		prop, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"a", "b"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
		wantOK(t, svc.DeleteProp(ctx, caller(owner), prop.ID))
		if prPropByID(t, d, prop.ID) != nil || len(prStoredOptions(t, d, prop.ID)) != 0 {
			t.Error("the prop or its options are still there")
		}
	})

	// The old test mocked a failing query. The failure that really happens:
	// forecasts and resolutions do not cascade, so a prop that has either
	// cannot be deleted.
	t.Run("should handle database errors", func(t *testing.T) {
		forecast := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		d.CreateForecast(t, owner.ID, forecast.ID, 0.5)
		opstest.WantError(t, svc.DeleteProp(ctx, caller(owner), forecast.ID), ops.CodeDatabase, "Failed to delete prop")

		resolved := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		d.CreateResolution(t, resolved.ID, false, testdb.ResolutionOpts{})
		opstest.WantError(t, svc.DeleteProp(ctx, caller(owner), resolved.ID), ops.CodeDatabase, "Failed to delete prop")

		if prPropByID(t, d, forecast.ID) == nil || prPropByID(t, d, resolved.ID) == nil {
			t.Error("a prop was deleted")
		}
	})

	// Deviation (API.md E18 and section 8): the old function had no session
	// check; an anonymous call "succeeded" and deleted nothing.
	t.Run("refuses an anonymous caller with the signed-out message", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		opstest.WantError(t, svc.DeleteProp(ctx, opstest.Anonymous, prop.ID), ops.CodeUnauthorized, prSignedOut)
		if prPropByID(t, d, prop.ID) == nil {
			t.Error("the prop was deleted")
		}
	})

	// TRAP: the row count is not checked.
	t.Run("is a silent success when nothing was deleted", func(t *testing.T) {
		stranger := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.DeleteProp(ctx, caller(stranger), missingID))
		personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		public := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		wantOK(t, svc.DeleteProp(ctx, caller(stranger), personal.ID))
		wantOK(t, svc.DeleteProp(ctx, caller(stranger), public.ID))
		if prPropByID(t, d, personal.ID) == nil || prPropByID(t, d, public.ID) == nil {
			t.Error("a prop the caller may not delete was deleted")
		}
	})

	t.Run("a competition admin and a site admin delete a competition's prop; a forecaster does not", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{})
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		first := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true})
		second := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{NoCategory: true})

		wantOK(t, svc.DeleteProp(ctx, caller(forecaster), first.ID))
		if prPropByID(t, d, first.ID) == nil {
			t.Fatal("a forecaster deleted the prop")
		}
		wantOK(t, svc.DeleteProp(ctx, caller(admin), first.ID))
		wantOK(t, svc.DeleteProp(ctx, caller(siteAdmin), second.ID))
		if prPropByID(t, d, first.ID) != nil || prPropByID(t, d, second.ID) != nil {
			t.Error("a prop is still there")
		}
	})
}

// The prop flows of tests/integration/user-actions-rls: a whole life of a
// prop through the operations, as the non-owner role.
func TestPropLifecyclesUnderRowLevelSecurity(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	storedOptions := func(t *testing.T, propID int64) []ops.PropOptionLabel {
		t.Helper()
		var out []ops.PropOptionLabel
		for _, o := range prStoredOptions(t, d, propID) {
			out = append(out, ops.PropOptionLabel{ID: o.ID, Text: o.Text + "!"})
		}
		return out
	}

	t.Run("a reader with personal props", func(t *testing.T) {
		t.Run("creates, forecasts, edits, resolves, unresolves and deletes a yes/no prop", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prGrantFlag(t, d, owner.ID)
			me := caller(owner)
			text := prText("Personal binary")

			created, err := svc.CreateProp(ctx, me, ops.PropCreate{Text: text, Personal: true})
			wantOK(t, err)
			propID := created.PropID
			_, err = svc.CreateForecast(ctx, me, ops.ForecastCreate{PropID: propID, Forecast: 0.5})
			wantOK(t, err)
			wantOK(t, svc.UpdateProp(ctx, me, propID, ops.PropUpdate{Text: ops.Some(text + " (edited)")}, []string{"text"}))
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Resolution: testdb.Ptr(true)}))
			wantOK(t, svc.UnresolveProp(ctx, me, propID))
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Resolution: testdb.Ptr(false)}))
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))

			var resolutionID int64
			wantOK(t, d.Owner.QueryRow(ctx, `SELECT id FROM resolutions WHERE prop_id = $1`, propID).Scan(&resolutionID))
			wantOK(t, svc.DeleteResolution(ctx, me, resolutionID))

			if _, err := d.Owner.Exec(ctx, `DELETE FROM forecasts WHERE prop_id = $1`, propID); err != nil {
				t.Fatal(err)
			}
			wantOK(t, svc.DeleteProp(ctx, me, propID))
			if prPropByID(t, d, propID) != nil {
				t.Error("the prop is still there")
			}
		})

		t.Run("creates a choice prop, renames its options and resolves it", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prGrantFlag(t, d, owner.ID)
			me := caller(owner)

			created, err := svc.CreateProp(ctx, me, ops.PropCreate{
				Text: prText("Personal choice"), Personal: true, Kind: ops.Some(ops.KindOneOf), Options: []string{"Knicks", "Spurs"},
			})
			wantOK(t, err)
			propID := created.PropID
			labels := storedOptions(t, propID)
			wantOK(t, svc.UpdatePropOptions(ctx, me, propID, ops.PropOptionsUpdate{Options: labels}))
			if got := prOptionTexts(prStoredOptions(t, d, propID)); !reflect.DeepEqual(got, []string{"Knicks!", "Spurs!"}) {
				t.Errorf("options = %v", got)
			}
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{
				{OptionID: labels[0].ID, Outcome: true}, {OptionID: labels[1].ID, Outcome: false}}}))
			// Voiding it clears the outcomes; the database's check that a
			// void keeps none reads them past row-level security.
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
			var outcomes int
			wantOK(t, d.Owner.QueryRow(ctx, `SELECT count(*) FROM resolution_options WHERE prop_id = $1`, propID).Scan(&outcomes))
			if outcomes != 0 {
				t.Errorf("%d outcome rows left on a void", outcomes)
			}
		})
	})

	t.Run("an admin of a private competition who is not a site admin", func(t *testing.T) {
		setup := func(t *testing.T) (*ops.Caller, testdb.Competition) {
			t.Helper()
			compAdmin := d.CreateUser(t, testdb.UserOpts{})
			return caller(compAdmin), privateRunBy(t, d, compAdmin)
		}
		due, resolves := prDeadlines()

		t.Run("creates, edits, resolves, unresolves and deletes a prop", func(t *testing.T) {
			me, competition := setup(t)
			text := prText("Competition binary")
			created, err := svc.CreateProp(ctx, me, ops.PropCreate{Text: text, CompetitionID: &competition.ID, ForecastsDueDate: due, ResolutionDueDate: resolves})
			wantOK(t, err)
			propID := created.PropID
			wantOK(t, svc.UpdateProp(ctx, me, propID, ops.PropUpdate{Text: ops.Some(text + " (edited)")}, []string{"text"}))
			if row := prPropByID(t, d, propID); row.Text != text+" (edited)" {
				t.Errorf("text = %q", row.Text)
			}
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Resolution: testdb.Ptr(true)}))
			wantOK(t, svc.UnresolveProp(ctx, me, propID))
			wantOK(t, svc.DeleteProp(ctx, me, propID))
			if prPropByID(t, d, propID) != nil {
				t.Error("the prop is still there")
			}
		})

		t.Run("creates a choice prop, renames its options and resolves it", func(t *testing.T) {
			me, competition := setup(t)
			created, err := svc.CreateProp(ctx, me, ops.PropCreate{
				Text: prText("Competition choice"), CompetitionID: &competition.ID, Kind: ops.Some(ops.KindAnyOf),
				Options: []string{"Red", "Blue"}, ForecastsDueDate: due, ResolutionDueDate: resolves,
			})
			wantOK(t, err)
			propID := created.PropID
			labels := storedOptions(t, propID)
			wantOK(t, svc.UpdatePropOptions(ctx, me, propID, ops.PropOptionsUpdate{Options: labels}))
			if got := prOptionTexts(prStoredOptions(t, d, propID)); !reflect.DeepEqual(got, []string{"Red!", "Blue!"}) {
				t.Errorf("options = %v", got)
			}
			wantOK(t, svc.ResolveProp(ctx, me, propID, ops.ResolveRequest{Outcomes: []ops.OptionOutcome{
				{OptionID: labels[0].ID, Outcome: true}, {OptionID: labels[1].ID, Outcome: true}}}))
		})
	})
}

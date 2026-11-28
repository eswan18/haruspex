package testdb_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// privateFixture is a private competition with one member, one outsider and
// one prop: the smallest thing row-level security has an opinion about.
type privateFixture struct {
	member, outsider testdb.User
	prop             testdb.Prop
}

func seedPrivate(t *testing.T, d *testdb.DB) privateFixture {
	t.Helper()
	f := privateFixture{member: d.CreateUser(t, testdb.UserOpts{}), outsider: d.CreateUser(t, testdb.UserOpts{})}
	comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, comp.ID, f.member.ID, testdb.RoleForecaster)
	f.prop = d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	return f
}

func countProp(ctx context.Context, t *testing.T, q db.Querier, propID int64) int {
	t.Helper()
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM props WHERE id = $1`, propID).Scan(&n); err != nil {
		t.Fatalf("counting prop: %v", err)
	}
	return n
}

func TestAppPoolEnforcesRLS(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	f := seedPrivate(t, d)

	seen := func(actor db.Actor) int {
		var n int
		if err := d.App.WithRLS(ctx, actor, func(tx pgx.Tx) error {
			n = countProp(ctx, t, tx, f.prop.ID)
			return nil
		}); err != nil {
			t.Fatalf("WithRLS: %v", err)
		}
		return n
	}

	if got := seen(db.User(f.member.ID)); got != 1 {
		t.Errorf("member sees %d of the private competition's props, want 1", got)
	}
	if got := seen(db.User(f.outsider.ID)); got != 0 {
		t.Errorf("non-member sees %d of the private competition's props, want 0", got)
	}
	if got := seen(db.Nobody); got != 0 {
		t.Errorf("anonymous sees %d of the private competition's props, want 0", got)
	}
	// A query outside any transaction is anonymous, not an error.
	if got := countProp(ctx, t, d.App, f.prop.ID); got != 0 {
		t.Errorf("bare pool query sees %d, want 0 (anonymous)", got)
	}
}

// This is why code under test must never be given the Owner pool: the owner
// is exempt from every policy (nothing is FORCE ROW LEVEL SECURITY), so the
// same statements that hide the prop from an outsider through App show it
// here, and any authorization test run this way would pass vacuously.
func TestOwnerPoolDoesNotEnforceRLS(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	f := seedPrivate(t, d)

	tx, err := d.Owner.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true)`, "999999"); err != nil {
		t.Fatalf("set_config: %v", err)
	}
	if got := countProp(ctx, t, tx, f.prop.ID); got != 1 {
		t.Errorf("owner acting as a non-member sees %d, want 1 (RLS bypassed)", got)
	}
}

func TestAppRoleIsNotPrivileged(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	var name string
	var super, bypass bool
	if err := d.App.QueryRow(context.Background(),
		`SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&name, &super, &bypass); err != nil {
		t.Fatalf("reading role: %v", err)
	}
	if name != "app_user" || super || bypass {
		t.Errorf("app pool is %q (superuser=%v, bypassrls=%v); want app_user with neither", name, super, bypass)
	}
	// DML only: no DDL.
	if _, err := d.App.Exec(context.Background(), `CREATE TABLE nope (id int)`); !db.IsRLSRefusal(err) {
		t.Errorf("app_user created a table, or failed oddly: %v", err)
	}
}

func TestDatabasesAreIsolatedAndSeeded(t *testing.T) {
	t.Parallel()
	a, b := testdb.New(t), testdb.New(t)
	ctx := context.Background()
	u := a.CreateUser(t, testdb.UserOpts{})

	var n int
	if err := b.Owner.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = $1 AND email = $2`, u.ID, u.Email).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("a user created in one test database is visible in another")
	}

	// What the migrations leave behind, which the old tests rely on.
	var categories, competitions, migrations int
	var adminName string
	if err := b.Owner.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM categories), (SELECT count(*) FROM competitions),
		(SELECT count(*) FROM kysely_migration), (SELECT name FROM users WHERE id = 1)`,
	).Scan(&categories, &competitions, &migrations, &adminName); err != nil {
		t.Fatal(err)
	}
	if categories != 5 || competitions != 3 || adminName != "System Admin" {
		t.Errorf("seed rows: %d categories, %d competitions, user 1 %q", categories, competitions, adminName)
	}
	if migrations == 0 {
		t.Error("kysely_migration is empty")
	}
	var bootstrap int
	if err := b.Owner.QueryRow(ctx, `SELECT count(*) FROM kysely_migration WHERE name = '00000000_bootstrap'`).Scan(&bootstrap); err != nil {
		t.Fatal(err)
	}
	if bootstrap != 0 {
		t.Error("the test-only bootstrap migration must not be in the snapshot")
	}
}

func TestFactories(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()

	user := d.CreateUser(t, testdb.UserOpts{})
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
	if !admin.IsAdmin || user.IsAdmin || gone.DeactivatedAt == nil || user.DeactivatedAt != nil {
		t.Fatalf("user flags wrong: %+v %+v %+v", user, admin, gone)
	}

	public := d.CreateCompetition(t, testdb.CompetitionOpts{})
	if public.IsPrivate || public.ForecastsOpenDate == nil || public.ForecastsCloseDate == nil || public.EndDate == nil {
		t.Fatalf("public competition needs all three dates: %+v", public)
	}
	if !public.ForecastsOpenDate.Before(*public.ForecastsCloseDate) {
		t.Fatalf("open date should precede close date: %+v", public)
	}
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{CreatedByUserID: &admin.ID})
	if !private.IsPrivate || private.ForecastsOpenDate != nil || private.ForecastsCloseDate != nil || private.EndDate != nil {
		t.Fatalf("private competition must have no dates: %+v", private)
	}
	d.AddMember(t, private.ID, admin.ID, testdb.RoleAdmin)
	d.AddMember(t, private.ID, user.ID, testdb.RoleForecaster)

	category := d.CreateCategory(t, "")
	binary := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{CategoryID: &category.ID})
	personal := d.CreatePersonalProp(t, user.ID, testdb.PropOpts{NoCategory: true})
	standalone := d.CreateProp(t, testdb.PropOpts{})
	if binary.Kind != testdb.KindBinary || personal.CategoryID != nil || *standalone.CategoryID != testdb.DefaultCategoryID {
		t.Fatalf("prop defaults wrong: %+v %+v %+v", binary, personal, standalone)
	}
	oneOf, oneOfOpts := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{CompetitionID: &public.ID})
	anyOf, anyOfOpts := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"X", "Y"}, testdb.PropOpts{CompetitionID: &private.ID})
	if len(oneOfOpts) != 3 || oneOfOpts[2].Position != 2 || len(anyOfOpts) != 2 {
		t.Fatalf("options wrong: %+v %+v", oneOfOpts, anyOfOpts)
	}

	d.CreateForecast(t, user.ID, binary.ID, 0.8)
	d.CreateChoiceForecast(t, user.ID, oneOf.ID, []testdb.OptionProbability{
		{OptionID: oneOfOpts[0].ID, Probability: 0.7}, {OptionID: oneOfOpts[1].ID, Probability: 0.2}, {OptionID: oneOfOpts[2].ID, Probability: 0.1},
	})
	d.CreateResolution(t, binary.ID, true, testdb.ResolutionOpts{UserID: &admin.ID})
	d.CreateChoiceResolution(t, oneOf.ID, []testdb.OptionOutcome{
		{OptionID: oneOfOpts[0].ID, Outcome: true}, {OptionID: oneOfOpts[1].ID, Outcome: false}, {OptionID: oneOfOpts[2].ID, Outcome: false},
	}, testdb.ResolutionOpts{})
	void := d.CreateVoidResolution(t, anyOf.ID, testdb.ResolutionOpts{Notes: testdb.Ptr("called off")})
	if !void.Voided || void.Resolution != nil {
		t.Fatalf("void wrong: %+v", void)
	}

	// The view computes the score: (0.8 - 1)^2 = 0.04 for the binary prop.
	var score float64
	if err := d.Owner.QueryRow(ctx,
		`SELECT score::float8 FROM v_forecasts WHERE prop_id = $1 AND user_id = $2`, binary.ID, user.ID).Scan(&score); err != nil {
		t.Fatalf("reading score: %v", err)
	}
	if score < 0.0399 || score > 0.0401 {
		t.Errorf("binary score = %v, want 0.04", score)
	}

	d.SetFeatureFlag(t, "personal-props", &user.ID, true)
	d.SetFeatureFlag(t, "personal-props", &user.ID, false) // replaces, does not duplicate
	d.SetFeatureFlag(t, "some-flag", nil, true)
	d.SetNotificationPreference(t, user.ID, "competition.prop_added", false)
	d.SetNotificationPreference(t, user.ID, "competition.prop_added", true)
	undecided := d.CreateSuggestedProp(t, user.ID, testdb.SuggestedPropOpts{})
	accepted := d.CreateSuggestedProp(t, user.ID, testdb.SuggestedPropOpts{Status: "accepted", DecidedBy: &admin.ID})
	if undecided.Status != nil || undecided.DecidedAt != nil || accepted.Status == nil || accepted.DecidedAt == nil {
		t.Fatalf("suggested props wrong: %+v %+v", undecided, accepted)
	}

	var flags, prefs int
	if err := d.Owner.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM feature_flags WHERE name = 'personal-props' AND user_id = $1 AND NOT enabled),
		(SELECT count(*) FROM notification_preferences WHERE user_id = $1 AND enabled)`, user.ID).Scan(&flags, &prefs); err != nil {
		t.Fatal(err)
	}
	if flags != 1 || prefs != 1 {
		t.Errorf("flag rows = %d, preference rows = %d; want 1 and 1", flags, prefs)
	}
}

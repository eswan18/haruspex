package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

// The factories mirror db/testing/testFactories.ts: same defaults, same
// shapes, written through the Owner pool so seeding is never subject to
// row-level security. Each fails the test on error. Zero-valued option
// fields mean "use the default".
//
// One default differs from the TypeScript: a binary forecast's value is a
// required argument instead of a random number.

// Competition member roles (competition_members.role).
const (
	RoleAdmin      = "admin"
	RoleForecaster = "forecaster"
)

// Prop kinds (props.kind).
const (
	KindBinary = "binary"
	KindOneOf  = "one_of"
	KindAnyOf  = "any_of"
)

// DefaultCategoryID is the seeded "politics" category, the TypeScript
// factory's default for every prop.
const DefaultCategoryID int64 = 1

// Ptr returns a pointer to v, for optional fields.
func Ptr[T any](v T) *T { return &v }

func seedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func randSuffix(t testing.TB) string {
	t.Helper()
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("testdb: reading random bytes: %v", err)
	}
	return hex.EncodeToString(b)
}

func randUUID(t testing.TB) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("testdb: reading random bytes: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// User is a seeded users row.
type User struct {
	ID            int64
	Name          string
	Email         string
	IsAdmin       bool
	DeactivatedAt *time.Time
	IDPUserID     string
	Username      *string
	PictureURL    *string
	IsTest        bool
}

// UserOpts overrides CreateUser's defaults.
type UserOpts struct {
	Name        string // default testuser_<random>
	Email       string // default test_<random>@example.com
	IsAdmin     bool
	Deactivated bool   // sets deactivated_at to now
	IDPUserID   string // default a random UUID
	Username    *string
	PictureURL  *string
	IsTest      bool // a test account (users.is_test)
}

// CreateUser inserts a user. By default an active, ordinary user.
func (d *DB) CreateUser(t testing.TB, o UserOpts) User {
	t.Helper()
	if o.Name == "" {
		o.Name = "testuser_" + randSuffix(t)
	}
	if o.Email == "" {
		o.Email = "test_" + randSuffix(t) + "@example.com"
	}
	if o.IDPUserID == "" {
		o.IDPUserID = randUUID(t)
	}
	var deactivatedAt *time.Time
	if o.Deactivated {
		deactivatedAt = Ptr(time.Now())
	}
	ctx, cancel := seedCtx()
	defer cancel()
	u := User{Name: o.Name, Email: o.Email, IsAdmin: o.IsAdmin, IDPUserID: o.IDPUserID, Username: o.Username, PictureURL: o.PictureURL, IsTest: o.IsTest}
	err := d.Owner.QueryRow(ctx,
		`INSERT INTO users (name, email, is_admin, idp_user_id, deactivated_at, username, picture_url, is_test)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, deactivated_at`,
		o.Name, o.Email, o.IsAdmin, o.IDPUserID, deactivatedAt, o.Username, o.PictureURL, o.IsTest,
	).Scan(&u.ID, &u.DeactivatedAt)
	if err != nil {
		t.Fatalf("testdb: creating user: %v", err)
	}
	return u
}

// CreateAdminUser inserts a site admin (users.is_admin).
func (d *DB) CreateAdminUser(t testing.TB, o UserOpts) User {
	t.Helper()
	o.IsAdmin = true
	if o.Name == "" {
		o.Name = "admin_" + randSuffix(t)
	}
	return d.CreateUser(t, o)
}

// CreateDeactivatedUser inserts a user whose account is switched off.
// Nothing in the database acts on that; application code must.
func (d *DB) CreateDeactivatedUser(t testing.TB, o UserOpts) User {
	t.Helper()
	o.Deactivated = true
	return d.CreateUser(t, o)
}

// Competition is a seeded competitions row.
type Competition struct {
	ID                 int64
	Name               string
	IsPrivate          bool
	ForecastsOpenDate  *time.Time
	ForecastsCloseDate *time.Time
	EndDate            *time.Time
	CreatedByUserID    *int64
}

// CompetitionOpts overrides the competition factories' defaults. The dates
// apply to public competitions only.
type CompetitionOpts struct {
	Name               string    // default "Test Competition <random>"
	ForecastsCloseDate time.Time // default now
	ForecastsOpenDate  time.Time // default 7 days before the close date
	EndDate            time.Time // default 30 days from now
	CreatedByUserID    *int64
}

// CreateCompetition inserts a PUBLIC competition, which must have all three
// dates (CHECK public_competitions_require_dates). By default forecasting
// closed just now, so pass a future ForecastsCloseDate for an open one.
func (d *DB) CreateCompetition(t testing.TB, o CompetitionOpts) Competition {
	t.Helper()
	if o.ForecastsCloseDate.IsZero() {
		o.ForecastsCloseDate = time.Now()
	}
	if o.ForecastsOpenDate.IsZero() {
		o.ForecastsOpenDate = o.ForecastsCloseDate.Add(-7 * 24 * time.Hour)
	}
	if o.EndDate.IsZero() {
		o.EndDate = time.Now().Add(30 * 24 * time.Hour)
	}
	return d.insertCompetition(t, o.Name, false, &o.ForecastsOpenDate, &o.ForecastsCloseDate, &o.EndDate, o.CreatedByUserID)
}

// CreatePrivateCompetition inserts a PRIVATE competition, which must have no
// dates (CHECK private_competitions_no_dates); deadlines live on its props.
// The open date is written as an explicit NULL because the column's default
// is the epoch, which would violate that CHECK.
func (d *DB) CreatePrivateCompetition(t testing.TB, o CompetitionOpts) Competition {
	t.Helper()
	return d.insertCompetition(t, o.Name, true, nil, nil, nil, o.CreatedByUserID)
}

func (d *DB) insertCompetition(t testing.TB, name string, private bool, open, closeDate, end *time.Time, createdBy *int64) Competition {
	t.Helper()
	if name == "" {
		name = "Test Competition " + randSuffix(t)
	}
	ctx, cancel := seedCtx()
	defer cancel()
	c := Competition{Name: name, IsPrivate: private, CreatedByUserID: createdBy}
	err := d.Owner.QueryRow(ctx,
		`INSERT INTO competitions (name, is_private, forecasts_open_date, forecasts_close_date, end_date, created_by_user_id)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 RETURNING id, forecasts_open_date, forecasts_close_date, end_date`,
		name, private, open, closeDate, end, createdBy,
	).Scan(&c.ID, &c.ForecastsOpenDate, &c.ForecastsCloseDate, &c.EndDate)
	if err != nil {
		t.Fatalf("testdb: creating competition: %v", err)
	}
	return c
}

// AddMember makes a user a member of a PRIVATE competition with RoleAdmin or
// RoleForecaster. A trigger refuses members on public competitions.
func (d *DB) AddMember(t testing.TB, competitionID, userID int64, role string) {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	if _, err := d.Owner.Exec(ctx,
		`INSERT INTO competition_members (competition_id, user_id, role) VALUES ($1, $2, $3)`,
		competitionID, userID, role); err != nil {
		t.Fatalf("testdb: adding competition member: %v", err)
	}
}

// Category is a seeded categories row.
type Category struct {
	ID   int64
	Name string
}

// CreateCategory inserts a category; an empty name gets "Test Category
// <random>". Five categories (ids 1-5) already exist in every database.
func (d *DB) CreateCategory(t testing.TB, name string) Category {
	t.Helper()
	if name == "" {
		name = "Test Category " + randSuffix(t)
	}
	ctx, cancel := seedCtx()
	defer cancel()
	c := Category{Name: name}
	if err := d.Owner.QueryRow(ctx, `INSERT INTO categories (name) VALUES ($1) RETURNING id`, name).Scan(&c.ID); err != nil {
		t.Fatalf("testdb: creating category: %v", err)
	}
	return c
}

// Prop is a seeded props row.
type Prop struct {
	ID                int64
	Text              string
	Kind              string
	CategoryID        *int64
	CompetitionID     *int64
	UserID            *int64
	CreatedByUserID   *int64
	Notes             *string
	ForecastsDueDate  *time.Time
	ResolutionDueDate *time.Time
}

// PropOpts overrides the prop factories' defaults.
type PropOpts struct {
	Text string // default "Test proposition text <random>"
	Kind string // default KindBinary
	// CategoryID defaults to DefaultCategoryID, as in the TypeScript
	// factory. Set NoCategory for a NULL category.
	CategoryID        *int64
	NoCategory        bool
	CompetitionID     *int64 // set for a competition prop
	UserID            *int64 // set for a personal prop; never with CompetitionID
	CreatedByUserID   *int64
	Notes             *string
	ForecastsDueDate  *time.Time
	ResolutionDueDate *time.Time
}

// CreateProp inserts a prop. With neither CompetitionID nor UserID it is a
// public standalone prop. For a choice kind use CreateChoiceProp, which also
// writes the options.
func (d *DB) CreateProp(t testing.TB, o PropOpts) Prop {
	t.Helper()
	if o.Text == "" {
		o.Text = "Test proposition text " + randSuffix(t)
	}
	if o.Kind == "" {
		o.Kind = KindBinary
	}
	if o.CategoryID == nil && !o.NoCategory {
		o.CategoryID = Ptr(DefaultCategoryID)
	}
	if o.NoCategory {
		o.CategoryID = nil
	}
	ctx, cancel := seedCtx()
	defer cancel()
	p := Prop{
		Text: o.Text, Kind: o.Kind, CategoryID: o.CategoryID, CompetitionID: o.CompetitionID, UserID: o.UserID,
		CreatedByUserID: o.CreatedByUserID, Notes: o.Notes,
	}
	err := d.Owner.QueryRow(ctx,
		`INSERT INTO props (text, kind, category_id, competition_id, user_id, created_by_user_id, notes,
		                    forecasts_due_date, resolution_due_date)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 RETURNING id, forecasts_due_date, resolution_due_date`,
		o.Text, o.Kind, o.CategoryID, o.CompetitionID, o.UserID, o.CreatedByUserID, o.Notes,
		o.ForecastsDueDate, o.ResolutionDueDate,
	).Scan(&p.ID, &p.ForecastsDueDate, &p.ResolutionDueDate)
	if err != nil {
		t.Fatalf("testdb: creating prop: %v", err)
	}
	return p
}

// CreateCompetitionProp inserts a prop in a competition.
func (d *DB) CreateCompetitionProp(t testing.TB, competitionID int64, o PropOpts) Prop {
	t.Helper()
	o.CompetitionID, o.UserID = &competitionID, nil
	return d.CreateProp(t, o)
}

// CreatePersonalProp inserts a prop that belongs to one user and to no
// competition.
func (d *DB) CreatePersonalProp(t testing.TB, userID int64, o PropOpts) Prop {
	t.Helper()
	o.UserID, o.CompetitionID = &userID, nil
	return d.CreateProp(t, o)
}

// PropOption is a seeded prop_options row.
type PropOption struct {
	ID       int64
	PropID   int64
	Text     string
	Position int
}

// CreateChoiceProp inserts a KindOneOf or KindAnyOf prop and one option per
// label, positioned in order. Options are returned in that order.
func (d *DB) CreateChoiceProp(t testing.TB, kind string, labels []string, o PropOpts) (Prop, []PropOption) {
	t.Helper()
	o.Kind = kind
	p := d.CreateProp(t, o)
	ctx, cancel := seedCtx()
	defer cancel()
	options := make([]PropOption, 0, len(labels))
	for position, label := range labels {
		opt := PropOption{PropID: p.ID, Text: label, Position: position}
		if err := d.Owner.QueryRow(ctx,
			`INSERT INTO prop_options (prop_id, text, position) VALUES ($1, $2, $3) RETURNING id`,
			p.ID, label, position).Scan(&opt.ID); err != nil {
			t.Fatalf("testdb: creating prop option: %v", err)
		}
		options = append(options, opt)
	}
	return p, options
}

// Forecast is a seeded forecasts header row.
type Forecast struct {
	ID     int64
	UserID int64
	PropID int64
	// Forecast is the probability for a binary prop, nil for a choice prop.
	Forecast *float64
}

// CreateForecast inserts a binary forecast: one probability in [0, 1].
// (Nothing in the database range-checks it.)
func (d *DB) CreateForecast(t testing.TB, userID, propID int64, probability float64) Forecast {
	t.Helper()
	return d.insertForecast(t, userID, propID, &probability)
}

func (d *DB) insertForecast(t testing.TB, userID, propID int64, probability *float64) Forecast {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	f := Forecast{UserID: userID, PropID: propID, Forecast: probability}
	if err := d.Owner.QueryRow(ctx,
		`INSERT INTO forecasts (user_id, prop_id, forecast) VALUES ($1, $2, $3) RETURNING id`,
		userID, propID, probability).Scan(&f.ID); err != nil {
		t.Fatalf("testdb: creating forecast: %v", err)
	}
	return f
}

// OptionProbability is one option's probability in a choice forecast.
type OptionProbability struct {
	OptionID    int64
	Probability float64
}

// CreateChoiceForecast inserts a choice forecast: a header row with a NULL
// forecast plus one forecast_options row per entry.
func (d *DB) CreateChoiceForecast(t testing.TB, userID, propID int64, probabilities []OptionProbability) Forecast {
	t.Helper()
	f := d.insertForecast(t, userID, propID, nil)
	ctx, cancel := seedCtx()
	defer cancel()
	for _, p := range probabilities {
		if _, err := d.Owner.Exec(ctx,
			`INSERT INTO forecast_options (forecast_id, prop_id, option_id, probability) VALUES ($1, $2, $3, $4)`,
			f.ID, propID, p.OptionID, p.Probability); err != nil {
			t.Fatalf("testdb: creating forecast option: %v", err)
		}
	}
	return f
}

// Resolution is a seeded resolutions row. Its existence is what "settled"
// means; Resolution is the yes/no value for binary props only.
type Resolution struct {
	ID         int64
	PropID     int64
	Resolution *bool
	Voided     bool
	Notes      *string
	UserID     *int64
}

// ResolutionOpts overrides the resolution factories' defaults.
type ResolutionOpts struct {
	Notes  *string
	UserID *int64 // who resolved it; default NULL
}

// CreateResolution settles a BINARY prop as true or false.
func (d *DB) CreateResolution(t testing.TB, propID int64, outcome bool, o ResolutionOpts) Resolution {
	t.Helper()
	return d.insertResolution(t, propID, &outcome, false, o)
}

// CreateVoidResolution settles a prop of any kind as void: no value, no
// option outcomes, scored for nobody.
func (d *DB) CreateVoidResolution(t testing.TB, propID int64, o ResolutionOpts) Resolution {
	t.Helper()
	return d.insertResolution(t, propID, nil, true, o)
}

// OptionOutcome is one option's outcome in a choice resolution.
type OptionOutcome struct {
	OptionID int64
	Outcome  bool
}

// CreateChoiceResolution settles a choice prop: a header row with a NULL
// resolution plus one resolution_options row per entry.
func (d *DB) CreateChoiceResolution(t testing.TB, propID int64, outcomes []OptionOutcome, o ResolutionOpts) Resolution {
	t.Helper()
	r := d.insertResolution(t, propID, nil, false, o)
	ctx, cancel := seedCtx()
	defer cancel()
	for _, oc := range outcomes {
		if _, err := d.Owner.Exec(ctx,
			`INSERT INTO resolution_options (resolution_id, prop_id, option_id, outcome) VALUES ($1, $2, $3, $4)`,
			r.ID, propID, oc.OptionID, oc.Outcome); err != nil {
			t.Fatalf("testdb: creating resolution option: %v", err)
		}
	}
	return r
}

func (d *DB) insertResolution(t testing.TB, propID int64, value *bool, voided bool, o ResolutionOpts) Resolution {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	r := Resolution{PropID: propID, Resolution: value, Voided: voided, Notes: o.Notes, UserID: o.UserID}
	if err := d.Owner.QueryRow(ctx,
		`INSERT INTO resolutions (prop_id, resolution, voided, notes, user_id) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		propID, value, voided, o.Notes, o.UserID).Scan(&r.ID); err != nil {
		t.Fatalf("testdb: creating resolution: %v", err)
	}
	return r
}

// SetFeatureFlag writes a feature flag row, replacing any existing row for
// the same name and user. A nil userID is the "everyone" row; a user's own
// row beats it; no row at all means off.
func (d *DB) SetFeatureFlag(t testing.TB, name string, userID *int64, enabled bool) {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	if _, err := d.Owner.Exec(ctx,
		`DELETE FROM feature_flags WHERE name = $1 AND user_id IS NOT DISTINCT FROM $2`, name, userID); err != nil {
		t.Fatalf("testdb: clearing feature flag: %v", err)
	}
	if _, err := d.Owner.Exec(ctx,
		`INSERT INTO feature_flags (name, user_id, enabled) VALUES ($1, $2, $3)`, name, userID, enabled); err != nil {
		t.Fatalf("testdb: setting feature flag: %v", err)
	}
}

// SuggestedProp is a seeded suggested_props row.
type SuggestedProp struct {
	ID              int64
	SuggesterUserID int64
	Prop            string
	Notes           *string
	Status          *string
	DecidedBy       *int64
	DecidedAt       *time.Time
}

// SuggestedPropOpts overrides CreateSuggestedProp's defaults.
type SuggestedPropOpts struct {
	Text  string // default "Suggested proposition <random>"
	Notes *string
	// Status is "", "accepted" or "rejected". A decided suggestion gets
	// decided_at = now, which the schema requires alongside a status.
	Status    string
	DecidedBy *int64
}

// CreateSuggestedProp inserts a suggestion, undecided by default.
func (d *DB) CreateSuggestedProp(t testing.TB, suggesterUserID int64, o SuggestedPropOpts) SuggestedProp {
	t.Helper()
	if o.Text == "" {
		o.Text = "Suggested proposition " + randSuffix(t)
	}
	s := SuggestedProp{SuggesterUserID: suggesterUserID, Prop: o.Text, Notes: o.Notes, DecidedBy: o.DecidedBy}
	if o.Status != "" {
		s.Status = &o.Status
		s.DecidedAt = Ptr(time.Now())
	}
	ctx, cancel := seedCtx()
	defer cancel()
	if err := d.Owner.QueryRow(ctx,
		`INSERT INTO suggested_props (suggester_user_id, prop, notes, status, decided_by, decided_at)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, decided_at`,
		suggesterUserID, o.Text, o.Notes, s.Status, o.DecidedBy, s.DecidedAt).Scan(&s.ID, &s.DecidedAt); err != nil {
		t.Fatalf("testdb: creating suggested prop: %v", err)
	}
	return s
}

// SetNotificationPreference records a user's explicit choice for one
// notification type, replacing an earlier one. No row means "follow the
// default in code".
func (d *DB) SetNotificationPreference(t testing.TB, userID int64, notificationType string, enabled bool) {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	if _, err := d.Owner.Exec(ctx,
		`DELETE FROM notification_preferences WHERE user_id = $1 AND notification_type = $2`, userID, notificationType); err != nil {
		t.Fatalf("testdb: clearing notification preference: %v", err)
	}
	if _, err := d.Owner.Exec(ctx,
		`INSERT INTO notification_preferences (user_id, notification_type, enabled) VALUES ($1, $2, $3)`,
		userID, notificationType, enabled); err != nil {
		t.Fatalf("testdb: setting notification preference: %v", err)
	}
}

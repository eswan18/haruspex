package ops_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Suggested props (E36 to E39). Ports lib/db_actions/suggested-props.test.ts
// under its old names (there the database was mocked; here it is real, with
// row-level security in force), the listSuggestedProps cases of
// tests/integration/core-reads.integration.test.ts and "suggests a prop"
// from tests/integration/user-actions-rls.integration.test.ts. A database
// error is induced with a cancelled context.

const (
	spViewAdmins   = "Only admins can view suggested props"
	spReviewAdmins = "Only admins can review suggested props"
	spLoggedIn     = "You must be logged in"
	spTooShort     = "Say a little more — at least 8 characters"
	spTooLong      = "Keep the claim under 500 characters"
	spNotesTooLong = "Keep the notes under 500 characters"
)

type spRow struct {
	SuggesterID int64
	Prop        string
	Notes       *string
	Status      *string
	DecidedBy   *int64
	DecidedAt   *time.Time
}

func spRead(t *testing.T, d *testdb.DB, id int64) spRow {
	t.Helper()
	var r spRow
	if err := d.Owner.QueryRow(ctx,
		`SELECT suggester_user_id, prop, notes, status, decided_by, decided_at FROM suggested_props WHERE id = $1`, id,
	).Scan(&r.SuggesterID, &r.Prop, &r.Notes, &r.Status, &r.DecidedBy, &r.DecidedAt); err != nil {
		t.Fatal(err)
	}
	return r
}

// spBySuggester returns the rows a user has suggested, oldest first.
func spBySuggester(t *testing.T, d *testdb.DB, userID int64) []spRow {
	t.Helper()
	rows, err := d.Owner.Query(ctx,
		`SELECT suggester_user_id, prop, notes, status, decided_by, decided_at FROM suggested_props WHERE suggester_user_id = $1 ORDER BY id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []spRow
	for rows.Next() {
		var r spRow
		if err := rows.Scan(&r.SuggesterID, &r.Prop, &r.Notes, &r.Status, &r.DecidedBy, &r.DecidedAt); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func cancelled() context.Context {
	c, cancel := context.WithCancel(context.Background())
	cancel()
	return c
}

func TestGetSuggestedProps(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{Name: "Suggesting Reader"})

	t.Run("should require admin access", func(t *testing.T) {
		_, err := svc.ListSuggestedProps(ctx, caller(reader))
		opstest.WantError(t, err, ops.CodeUnauthorized, spViewAdmins)
		_, err = svc.ListSuggestedProps(ctx, opstest.Anonymous)
		opstest.WantError(t, err, ops.CodeUnauthorized, spViewAdmins)
	})

	t.Run("should return suggested props for admin", func(t *testing.T) {
		pending := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{Text: "Will it snow in May?", Notes: testdb.Ptr("Some notes")})
		decided := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{Status: "accepted", DecidedBy: &admin.ID})
		got, err := svc.ListSuggestedProps(ctx, caller(admin))
		wantOK(t, err)
		byID := map[int64]ops.VSuggestedProp{}
		for _, s := range got {
			byID[s.ID] = s
		}
		p, ok := byID[pending.ID]
		if !ok || p.PropText != "Will it snow in May?" || p.Notes == nil || *p.Notes != "Some notes" || p.UserID != reader.ID ||
			p.UserName != "Suggesting Reader" || p.UserEmail != reader.Email || p.Status != nil || p.DecidedAt != nil || p.DecidedByName != nil {
			t.Errorf("pending = %+v", p)
		}
		if p.CreatedAt.Location() != time.UTC {
			t.Errorf("created_at is not UTC: %v", p.CreatedAt)
		}
		q, ok := byID[decided.ID]
		if !ok || q.Status == nil || *q.Status != ops.SuggestionAccepted || q.DecidedAt == nil || q.DecidedByName == nil || *q.DecidedByName != admin.Name {
			t.Errorf("decided = %+v", q)
		}
	})

	t.Run("should handle database errors", func(t *testing.T) {
		_, err := svc.ListSuggestedProps(cancelled(), caller(admin))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to retrieve suggested props")
	})

	t.Run("returns the suggestions to a site admin", func(t *testing.T) {
		suggester := d.CreateUser(t, testdb.UserOpts{})
		s := d.CreateSuggestedProp(t, suggester.ID, testdb.SuggestedPropOpts{Text: "Will it snow in May?"})
		got, err := svc.ListSuggestedProps(ctx, caller(d.CreateAdminUser(t, testdb.UserOpts{})))
		wantOK(t, err)
		found := false
		for _, g := range got {
			found = found || g.ID == s.ID
		}
		if !found {
			t.Error("the suggestion is missing")
		}
	})

	t.Run("refuses anyone else", func(t *testing.T) {
		r := d.CreateUser(t, testdb.UserOpts{})
		d.CreateSuggestedProp(t, r.ID, testdb.SuggestedPropOpts{})
		_, err := svc.ListSuggestedProps(ctx, caller(r))
		opstest.WantError(t, err, ops.CodeUnauthorized, spViewAdmins)
	})

	t.Run("an impersonating admin is not an admin", func(t *testing.T) {
		_, err := svc.ListSuggestedProps(ctx, &ops.Caller{User: caller(reader).User, Impersonator: &caller(admin).User})
		opstest.WantError(t, err, ops.CodeUnauthorized, spViewAdmins)
	})

	t.Run("a site admin's bearer token sees them all: an admin-only read has no view", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		got, err := svc.ListSuggestedProps(ctx, opstest.BearerCaller(admin, ops.ScopeRead))
		wantOK(t, err)
		found := false
		for _, g := range got {
			found = found || g.ID == s.ID
		}
		if !found {
			t.Error("bearer admin did not see the suggestion")
		}
	})
}

func TestGetSuggestedPropById(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	author := d.CreateUser(t, testdb.UserOpts{})
	s := d.CreateSuggestedProp(t, author.ID, testdb.SuggestedPropOpts{Text: "A claim to seed the form"})

	t.Run("returns the suggestion to a site admin", func(t *testing.T) {
		got, err := svc.GetSuggestedProp(ctx, caller(admin), s.ID)
		wantOK(t, err)
		if got == nil || got.ID != s.ID || got.PropText != "A claim to seed the form" || got.UserID != author.ID {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("nil (the contract's null) when there is none", func(t *testing.T) {
		got, err := svc.GetSuggestedProp(ctx, caller(admin), missingID)
		wantOK(t, err)
		if got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})
	t.Run("refuses everyone else, the author included, with the list's message", func(t *testing.T) {
		for name, c := range map[string]*ops.Caller{"anonymous": opstest.Anonymous, "author": caller(author)} {
			if _, err := svc.GetSuggestedProp(ctx, c, s.ID); err == nil {
				t.Errorf("%s was not refused", name)
				continue
			} else {
				opstest.WantError(t, err, ops.CodeUnauthorized, spViewAdmins)
			}
		}
	})
	t.Run("a database error", func(t *testing.T) {
		_, err := svc.GetSuggestedProp(cancelled(), caller(admin), s.ID)
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to retrieve the suggestion")
	})
}

func TestCreateSuggestedProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("should require authentication", func(t *testing.T) {
		err := svc.CreateSuggestedProp(ctx, opstest.Anonymous, ops.SuggestedPropCreate{Prop: "My suggestion"})
		opstest.WantError(t, err, ops.CodeUnauthorized, spLoggedIn)
	})

	t.Run("should refuse a claim that fails the server-side check", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		err := svc.CreateSuggestedProp(ctx, caller(reader), ops.SuggestedPropCreate{Prop: "        "})
		opstest.WantError(t, err, ops.CodeValidation, spTooShort)
		if fields := err.(*ops.Error).Fields; len(fields) != 1 || len(fields["prop"]) != 1 || fields["prop"][0] != spTooShort {
			t.Errorf("fields = %v", fields)
		}
		if len(spBySuggester(t, d, reader.ID)) != 0 {
			t.Error("a refused suggestion was stored")
		}
	})

	t.Run("should insert as the session's user, trimmed and undecided", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.CreateSuggestedProp(ctx, caller(reader), ops.SuggestedPropCreate{Prop: "  My suggestion  ", Notes: testdb.Ptr("   ")}))
		rows := spBySuggester(t, d, reader.ID)
		if len(rows) != 1 {
			t.Fatalf("rows = %+v", rows)
		}
		r := rows[0]
		if r.Prop != "My suggestion" || r.Notes != nil || r.Status != nil || r.DecidedBy != nil || r.DecidedAt != nil {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("should handle database errors", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		err := svc.CreateSuggestedProp(cancelled(), caller(reader), ops.SuggestedPropCreate{Prop: "My suggestion"})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create suggested prop")
	})

	t.Run("suggests a prop", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.CreateSuggestedProp(ctx, caller(reader), ops.SuggestedPropCreate{Prop: "A claim worth making."}))
		if rows := spBySuggester(t, d, reader.ID); len(rows) != 1 || rows[0].Prop != "A claim worth making." {
			t.Errorf("rows = %+v", rows)
		}
	})

	t.Run("notes are trimmed and kept", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.CreateSuggestedProp(ctx, caller(reader), ops.SuggestedPropCreate{Prop: "A claim with notes", Notes: testdb.Ptr("\n  line one\nline two  \t")}))
		if rows := spBySuggester(t, d, reader.ID); len(rows) != 1 || rows[0].Notes == nil || *rows[0].Notes != "line one\nline two" {
			t.Errorf("rows = %+v", rows)
		}
	})

	// The limits of lib/suggested-prop.ts, first failure only, lengths in
	// UTF-16 code units after trimming.
	emoji := "😀" // two code units
	for _, tc := range []struct {
		name  string
		prop  string
		notes *string
		field string
		want  string // "" = accepted
	}{
		{"seven characters", "1234567", nil, "prop", spTooShort},
		{"eight characters", "12345678", nil, "", ""},
		{"eight once trimmed", "  12345678  ", nil, "", ""},
		{"four emoji are eight units", strings.Repeat(emoji, 4), nil, "", ""},
		{"three emoji and a letter are seven units", strings.Repeat(emoji, 3) + "a", nil, "prop", spTooShort},
		{"exactly 500", strings.Repeat("a", 500), nil, "", ""},
		{"501", strings.Repeat("a", 501), nil, "prop", spTooLong},
		{"250 emoji are 500 units", strings.Repeat(emoji, 250), nil, "", ""},
		{"notes exactly 500", "A fine claim", testdb.Ptr(strings.Repeat("n", 500)), "", ""},
		{"notes 501", "A fine claim", testdb.Ptr(strings.Repeat("n", 501)), "notes", spNotesTooLong},
		{"a short claim and long notes: only the claim is reported", "short", testdb.Ptr(strings.Repeat("n", 501)), "prop", spTooShort},
		{"blank notes are no notes", "A fine claim", testdb.Ptr(" \t\n"), "", ""},
	} {
		t.Run("limits: "+tc.name, func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			err := svc.CreateSuggestedProp(ctx, caller(reader), ops.SuggestedPropCreate{Prop: tc.prop, Notes: tc.notes})
			stored := len(spBySuggester(t, d, reader.ID))
			if tc.want == "" {
				wantOK(t, err)
				if stored != 1 {
					t.Errorf("stored %d rows", stored)
				}
				return
			}
			opstest.WantError(t, err, ops.CodeValidation, tc.want)
			if fields := err.(*ops.Error).Fields; len(fields) != 1 || len(fields[tc.field]) != 1 || fields[tc.field][0] != tc.want {
				t.Errorf("fields = %v", fields)
			}
			if stored != 0 {
				t.Errorf("a refused suggestion was stored")
			}
		})
	}

	t.Run("a site admin suggests like anyone, undecided", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		wantOK(t, svc.CreateSuggestedProp(ctx, caller(admin), ops.SuggestedPropCreate{Prop: "An admin's own idea"}))
		if rows := spBySuggester(t, d, admin.ID); len(rows) != 1 || rows[0].Status != nil {
			t.Errorf("rows = %+v", rows)
		}
	})
}

func TestSetSuggestedPropStatus(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	other := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	accepted, rejected := ops.SuggestionAccepted, ops.SuggestionRejected

	t.Run("should require admin access", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		for _, c := range []*ops.Caller{caller(reader), opstest.Anonymous, {User: caller(reader).User, Impersonator: &caller(admin).User}} {
			err := svc.SetSuggestedPropStatus(ctx, c, s.ID, ops.SuggestedPropStatusUpdate{Status: &accepted})
			opstest.WantError(t, err, ops.CodeUnauthorized, spReviewAdmins)
		}
		if r := spRead(t, d, s.ID); r.Status != nil {
			t.Errorf("a refused decision was written: %+v", r)
		}
	})

	t.Run("should record the decision for an admin", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		when := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)
		env.Clock.Set(when)
		defer env.Clock.Set(time.Now())
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &accepted}))
		r := spRead(t, d, s.ID)
		if r.Status == nil || *r.Status != "accepted" || r.DecidedAt == nil || !r.DecidedAt.Equal(when) {
			t.Errorf("row = %+v (decided_at from the application clock)", r)
		}
	})

	t.Run("should take the decider from the session, not the request", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &rejected}))
		if r := spRead(t, d, s.ID); r.DecidedBy == nil || *r.DecidedBy != admin.ID {
			t.Errorf("decided_by = %v, want %d", r.DecidedBy, admin.ID)
		}
	})

	t.Run("should clear the whole decision when reopening", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{Status: "accepted", DecidedBy: &admin.ID})
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: nil}))
		if r := spRead(t, d, s.ID); r.Status != nil || r.DecidedBy != nil || r.DecidedAt != nil {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("should handle database errors", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		err := svc.SetSuggestedPropStatus(cancelled(), caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &accepted})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update the suggestion")
	})

	t.Run("any transition is allowed, each stamping the latest decider", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		steps := []struct {
			by     testdb.User
			status *ops.SuggestedPropStatus
		}{{admin, &accepted}, {other, &rejected}, {admin, &rejected}, {other, nil}, {other, &accepted}, {admin, &accepted}}
		for i, step := range steps {
			wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(step.by), s.ID, ops.SuggestedPropStatusUpdate{Status: step.status}))
			r := spRead(t, d, s.ID)
			if step.status == nil {
				if r.Status != nil || r.DecidedBy != nil || r.DecidedAt != nil {
					t.Errorf("step %d: %+v", i, r)
				}
				continue
			}
			if r.Status == nil || *r.Status != string(*step.status) || r.DecidedBy == nil || *r.DecidedBy != step.by.ID {
				t.Errorf("step %d: %+v", i, r)
			}
		}
	})

	t.Run("accepting does not create a prop", func(t *testing.T) {
		var before, after int
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM props`).Scan(&before)
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &accepted}))
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM props`).Scan(&after)
		if after != before {
			t.Errorf("props went from %d to %d", before, after)
		}
	})

	t.Run("an unknown id is a silent success", func(t *testing.T) {
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), missingID, ops.SuggestedPropStatusUpdate{Status: &accepted}))
	})

	t.Run("a status outside the enum is refused by the CHECK: the generic database error", func(t *testing.T) {
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
		bad := ops.SuggestedPropStatus("maybe")
		err := svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &bad})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update the suggestion")
		if r := spRead(t, d, s.ID); r.Status != nil {
			t.Errorf("row = %+v", r)
		}
	})
}

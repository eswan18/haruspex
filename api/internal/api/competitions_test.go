package api_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (h *harness) competitionRow(t *testing.T, where string, arg any) (rowID int64, name string, private bool, createdBy *int64, end *time.Time, found bool) {
	t.Helper()
	err := h.DB.Owner.QueryRow(ctx, `SELECT id, name, is_private, created_by_user_id, end_date FROM competitions WHERE `+where, arg).
		Scan(&rowID, &name, &private, &createdBy, &end)
	if err != nil {
		return 0, "", false, nil, nil, false
	}
	return rowID, name, private, createdBy, end, true
}

func TestE1ListCompetitions(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	user := d.CreateUser(t, testdb.UserOpts{})
	public := d.CreateCompetition(t, testdb.CompetitionOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, private.ID, user.ID, testdb.RoleAdmin)

	t.Run("200 CompetitionWithRole[] for a member", func(t *testing.T) {
		list := array(t, h.do(session(user), "GET", "/competitions", ""))
		pub, priv := find(list, "id", public.ID), find(list, "id", private.ID)
		if pub == nil || priv == nil {
			t.Fatalf("list = %v", list)
		}
		wantMembers(t, pub, append([]string{"role", "can_add_props"}, competitionMembers...)...)
		if pub["role"] != nil || pub["can_add_props"] != false || pub["is_private"] != false || pub["name"] != public.Name {
			t.Errorf("public = %v", pub)
		}
		wantUTC(t, pub, "forecasts_open_date")
		wantUTC(t, pub, "created_at")
		if priv["role"] != "admin" || priv["can_add_props"] != true || priv["forecasts_open_date"] != nil || priv["end_date"] != nil {
			t.Errorf("private = %v", priv)
		}
	})

	t.Run("anonymous gets the public competitions only, with role null", func(t *testing.T) {
		list := array(t, h.do(nil, "GET", "/competitions", ""))
		if find(list, "id", private.ID) != nil {
			t.Error("a private competition was listed to an anonymous caller")
		}
		pub := find(list, "id", public.ID)
		if pub == nil || pub["role"] != nil || pub["can_add_props"] != false {
			t.Errorf("public = %v", pub)
		}
	})
}

func TestE2WritableCompetitions(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	user := d.CreateUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, private.ID, user.ID, testdb.RoleAdmin)

	t.Run("200 Competition[] with no role members", func(t *testing.T) {
		list := array(t, h.do(session(user), "GET", "/competitions/writable", ""))
		if len(list) != 1 {
			t.Fatalf("list = %v", list)
		}
		wantMembers(t, list[0], competitionMembers...)
	})
	t.Run("[] and not null when there are none", func(t *testing.T) {
		rec := h.do(session(d.CreateUser(t, testdb.UserOpts{})), "GET", "/competitions/writable", "")
		if list := array(t, rec); len(list) != 0 {
			t.Errorf("list = %v", list)
		}
	})
	t.Run("401 when anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", "/competitions/writable", ""), 401, "UNAUTHORIZED", "You must be logged in")
	})
}

func TestE3GetCompetition(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	user := d.CreateUser(t, testdb.UserOpts{})
	public := d.CreateCompetition(t, testdb.CompetitionOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})

	t.Run("200 Competition", func(t *testing.T) {
		got := object(t, h.do(nil, "GET", "/competitions/"+id(public.ID), ""))
		wantMembers(t, got, competitionMembers...)
		if int64(got["id"].(float64)) != public.ID || got["created_by_user_id"] != nil {
			t.Errorf("got %v", got)
		}
		if got["end_date"] != rfc(*public.EndDate) {
			t.Errorf("end_date = %v, want %s", got["end_date"], rfc(*public.EndDate))
		}
	})
	t.Run("404 for a private competition the caller cannot see, signed in or not", func(t *testing.T) {
		wantError(t, h.do(session(user), "GET", "/competitions/"+id(private.ID), ""), 404, "NOT_FOUND", "Competition not found")
		wantError(t, h.do(nil, "GET", "/competitions/"+id(private.ID), ""), 404, "NOT_FOUND", "Competition not found")
	})
	t.Run("404 for an id that does not exist", func(t *testing.T) {
		wantError(t, h.do(session(user), "GET", "/competitions/2147483000", ""), 404, "NOT_FOUND", "Competition not found")
	})
	t.Run("400 for a path id that is not a base-10 integer", func(t *testing.T) {
		for _, bad := range []string{"abc", "1.5", "1e3", "+7", "0x10", "7abc", "99999999999", "%20"} {
			wantError(t, h.do(session(user), "GET", "/competitions/"+bad, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
}

func TestE4CreateCompetition(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	user := d.CreateUser(t, testdb.UserOpts{})

	t.Run("204 for a site admin; dates may carry any offset", func(t *testing.T) {
		body := `{"name":"HTTP public","forecasts_open_date":"2031-01-01T00:00:00Z",
			"forecasts_close_date":"2031-01-31T23:59:00-05:00","end_date":"2031-03-01T12:00:00.5+01:00"}`
		wantNoContent(t, h.do(session(admin), "POST", "/competitions", body))
		_, _, private, createdBy, end, found := h.competitionRow(t, "name = $1", "HTTP public")
		if !found || private || createdBy == nil || *createdBy != admin.ID || !end.Equal(time.Date(2031, 3, 1, 11, 0, 0, 500_000_000, time.UTC)) {
			t.Errorf("row: found %v private %v created_by %v end %v", found, private, createdBy, end)
		}
	})

	t.Run("SURPRISE: created_by_user_id in the input is overwritten with the caller's id", func(t *testing.T) {
		body := fmt.Sprintf(`{"name":"Forged creator","is_private":true,"forecasts_open_date":null,
			"forecasts_close_date":null,"end_date":null,"created_by_user_id":%d}`, user.ID)
		wantNoContent(t, h.do(session(admin), "POST", "/competitions", body))
		_, _, private, createdBy, _, found := h.competitionRow(t, "name = $1", "Forged creator")
		if !found || !private || createdBy == nil || *createdBy != admin.ID {
			t.Errorf("row: found %v private %v created_by %v, want the caller %d", found, private, createdBy, admin.ID)
		}
	})

	t.Run("401 anonymous, 403 signed in: the same code and message", func(t *testing.T) {
		body := `{"name":"Refused","is_private":true,"forecasts_open_date":null,"forecasts_close_date":null,"end_date":null}`
		wantError(t, h.do(nil, "POST", "/competitions", body), 401, "UNAUTHORIZED", "Only admins can create competitions")
		wantError(t, h.do(session(user), "POST", "/competitions", body), 403, "UNAUTHORIZED", "Only admins can create competitions")
	})

	t.Run("400 for dates out of order", func(t *testing.T) {
		body := `{"name":"Bad order","forecasts_open_date":"2031-02-01T00:00:00Z","forecasts_close_date":"2031-01-01T00:00:00Z","end_date":"2031-03-01T00:00:00Z"}`
		wantError(t, h.do(session(admin), "POST", "/competitions", body), 400, "VALIDATION_ERROR", "Open date must be before close date")
	})

	t.Run("500 DATABASE_ERROR: absent dates are not null dates (TRAP S3)", func(t *testing.T) {
		wantError(t, h.do(session(admin), "POST", "/competitions", `{"name":"Private omitted","is_private":true}`),
			500, "DATABASE_ERROR", "Failed to create competition")
		wantError(t, h.do(session(admin), "POST", "/competitions", `{"name":"Public no dates"}`),
			500, "DATABASE_ERROR", "Failed to create competition")
	})

	t.Run("400 Invalid request body", func(t *testing.T) {
		for name, body := range map[string]string{
			"not JSON":                 `{"name":`,
			"not an object":            `["name"]`,
			"null":                     `null`,
			"empty":                    ``,
			"name of the wrong type":   `{"name":7}`,
			"a date with no offset":    `{"name":"x","end_date":"2031-03-01T00:00:00"}`,
			"a bare date":              `{"name":"x","end_date":"2031-03-01"}`,
			"required member left out": `{"is_private":true}`,
			"name null":                `{"name":null,"is_private":true,"forecasts_open_date":null,"forecasts_close_date":null,"end_date":null}`,
			"is_private null":          `{"name":"x","is_private":null}`,
		} {
			t.Run(name, func(t *testing.T) {
				wantError(t, h.do(session(admin), "POST", "/competitions", body), 400, "VALIDATION_ERROR", "Invalid request body")
			})
		}
	})
}

func TestE5UpdateCompetition(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	user := d.CreateUser(t, testdb.UserOpts{})

	t.Run("204, and an absent member is left alone", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantNoContent(t, h.do(session(admin), "PATCH", "/competitions/"+id(c.ID), `{"name":"Renamed over HTTP"}`))
		_, name, _, _, end, _ := h.competitionRow(t, "id = $1", c.ID)
		if name != "Renamed over HTTP" || !end.Equal(*c.EndDate) {
			t.Errorf("row: %q %v", name, end)
		}
	})

	t.Run("SURPRISE: silently ignores is_private in the input: the rest is applied and the flag stays", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantNoContent(t, h.do(session(admin), "PATCH", "/competitions/"+id(c.ID), `{"name":"Privacy ignored","is_private":true}`))
		_, name, private, _, _, _ := h.competitionRow(t, "id = $1", c.ID)
		if name != "Privacy ignored" || private {
			t.Errorf("row: name %q is_private %v", name, private)
		}
	})

	t.Run("null is not absent: nulling a public competition's date reaches the database", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantError(t, h.do(session(admin), "PATCH", "/competitions/"+id(c.ID), `{"end_date":null}`),
			500, "DATABASE_ERROR", "Failed to update competition")
	})

	t.Run("500 DATABASE_ERROR for a body with no recognised member", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		for _, body := range []string{`{}`, `{"is_private":true}`} {
			wantError(t, h.do(session(admin), "PATCH", "/competitions/"+id(c.ID), body), 500, "DATABASE_ERROR", "Failed to update competition")
		}
	})

	t.Run("401, 403, 404 and 400 in that order of checks", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		path := "/competitions/" + id(c.ID)
		wantError(t, h.do(nil, "PATCH", path, `{"name":"x"}`), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(user), "PATCH", path, `{"name":"x"}`), 403, "UNAUTHORIZED", "Only admins can update competitions")
		wantError(t, h.do(session(user), "PATCH", "/competitions/2147483000", `{"name":"x"}`), 403, "UNAUTHORIZED", "Only admins can update competitions")
		wantError(t, h.do(session(admin), "PATCH", "/competitions/2147483000", `{"name":"x"}`), 404, "NOT_FOUND", "Competition not found")
		body, _ := json.Marshal(map[string]any{"end_date": rfc(*c.ForecastsCloseDate)})
		wantError(t, h.do(session(admin), "PATCH", path, string(body)), 400, "VALIDATION_ERROR", "Close date must be before end date")
		wantError(t, h.do(session(admin), "PATCH", "/competitions/x", `{"name":"x"}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
		wantError(t, h.do(session(admin), "PATCH", path, `{"name":`), 400, "VALIDATION_ERROR", "Invalid request body")
		// name's type does not include null, the dates' types do.
		wantError(t, h.do(session(admin), "PATCH", path, `{"name":null}`), 400, "VALIDATION_ERROR", "Invalid request body")
	})
}

func TestE6DeleteCompetition(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})

	t.Run("204", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantNoContent(t, h.do(session(admin), "DELETE", "/competitions/"+id(c.ID), ""))
		if _, _, _, _, _, found := h.competitionRow(t, "id = $1", c.ID); found {
			t.Error("the row is still there")
		}
	})
	t.Run("401/403, 400 while it has props, 404", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		path := "/competitions/" + id(c.ID)
		wantError(t, h.do(nil, "DELETE", path, ""), 401, "UNAUTHORIZED", "Only admins can delete competitions")
		wantError(t, h.do(session(d.CreateUser(t, testdb.UserOpts{})), "DELETE", path, ""), 403, "UNAUTHORIZED", "Only admins can delete competitions")
		d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
		wantError(t, h.do(session(admin), "DELETE", path, ""), 400, "VALIDATION_ERROR", "This competition still has 1 prop. Delete or move them first.")
		wantError(t, h.do(session(admin), "DELETE", "/competitions/2147483000", ""), 404, "NOT_FOUND", "Competition not found")
	})
}

func TestE30Categories(t *testing.T) {
	h := newHarness(t)
	user := h.DB.CreateUser(t, testdb.UserOpts{})

	t.Run("200 Category[]", func(t *testing.T) {
		list := array(t, h.do(session(user), "GET", "/categories", ""))
		if len(list) == 0 {
			t.Fatal("no categories")
		}
		wantMembers(t, list[0], "id", "name", "created_at", "updated_at")
		wantUTC(t, list[0], "created_at")
	})
	t.Run("401 when anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", "/categories", ""), 401, "UNAUTHORIZED", "You must be logged in to view categories")
	})
}

package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

var vUserMembers = []string{"id", "name", "email", "is_admin", "deactivated_at", "idp_user_id", "username", "picture_url", "is_test", "created_at", "updated_at"}

func TestE31ListUsers(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{Name: "zzz reader"})

	t.Run("200 with every member; nulls where there is no value", func(t *testing.T) {
		list := array(t, h.do(session(admin), "GET", "/users", ""))
		r := find(list, "id", reader.ID)
		if r == nil {
			t.Fatalf("list = %v", list)
		}
		wantMembers(t, r, vUserMembers...)
		wantUTC(t, r, "created_at")
		if r["deactivated_at"] != nil || r["username"] != nil || r["picture_url"] != nil || r["idp_user_id"] != reader.IDPUserID {
			t.Errorf("reader = %v", r)
		}
	})
	t.Run("sort and order", func(t *testing.T) {
		list := array(t, h.do(session(admin), "GET", "/users?sort=name&order=desc", ""))
		if len(list) == 0 || int64(list[0]["id"].(float64)) != reader.ID {
			t.Errorf("first by name desc = %v", list[0])
		}
		list = array(t, h.do(session(admin), "GET", "/users?sort=id", ""))
		if int64(list[0]["id"].(float64)) != 1 {
			t.Errorf("first by id = %v", list[0])
		}
		array(t, h.do(session(admin), "GET", "/users?order=desc", "")) // order without sort is ignored
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(session(admin), "GET", "/users?sort=idp_user_id", ""), 400, "VALIDATION_ERROR", "Unknown sort key")
		wantError(t, h.do(session(admin), "GET", "/users?sort=name&order=up", ""), 400, "VALIDATION_ERROR", "Unknown sort key")
		wantError(t, h.do(session(admin), "GET", "/users?sort=name&sort=id", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		wantError(t, h.do(session(reader), "GET", "/users", ""), 403, "UNAUTHORIZED", "Only admins can view users")
		wantError(t, h.do(nil, "GET", "/users", ""), 401, "UNAUTHORIZED", "Only admins can view users")
	})
	t.Run("bearer: read scope, no narrowing", func(t *testing.T) {
		list := array(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "GET", "/users", ""))
		if find(list, "id", reader.ID) == nil {
			t.Error("bearer admin did not see the directory")
		}
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "GET", "/users", ""), 403, "UNAUTHORIZED", "Insufficient scope")
	})
}

func TestE32GetUser(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})

	out := object(t, h.do(session(admin), "GET", "/users/"+id(reader.ID), ""))
	wantMembers(t, out, vUserMembers...)
	wantNullBody(t, h.do(session(admin), "GET", "/users/2147483000", ""))
	wantError(t, h.do(session(reader), "GET", "/users/"+id(reader.ID), ""), 403, "UNAUTHORIZED", "Only admins can view user details")
	wantError(t, h.do(nil, "GET", "/users/"+id(reader.ID), ""), 401, "UNAUTHORIZED", "Only admins can view user details")
	wantError(t, h.do(session(admin), "GET", "/users/1.5", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
}

func TestE33SetUserActive(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	path := "/users/" + id(reader.ID) + "/active"

	t.Run("200 with the user; deactivated_at set, then null", func(t *testing.T) {
		out := object(t, h.do(session(admin), "PUT", path, `{"active":false}`))
		wantMembers(t, out, vUserMembers...)
		wantUTC(t, out, "deactivated_at")
		out = object(t, h.do(session(admin), "PUT", path, `{"active":true}`))
		if out["deactivated_at"] != nil {
			t.Errorf("reactivated = %v", out)
		}
	})
	t.Run("SURPRISE S8 over HTTP: an unknown id is 200 null", func(t *testing.T) {
		wantNullBody(t, h.do(session(admin), "PUT", "/users/2147483000/active", `{"active":false}`))
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "PUT", path, `{"active":false}`), 401, "UNAUTHORIZED", "You must be logged in to modify user status")
		wantError(t, h.do(session(reader), "PUT", path, `{"active":false}`), 403, "UNAUTHORIZED", "Only admins can modify user status")
		wantError(t, h.do(session(admin), "PUT", path, `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "PUT", path, `{"active":"no"}`), 400, "VALIDATION_ERROR", "Invalid request body")
	})
}

func TestE57SetUserIsTest(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	path := "/users/" + id(reader.ID) + "/test"

	for _, want := range []bool{true, false} {
		out := object(t, h.do(session(admin), "PUT", path, fmt.Sprintf(`{"is_test":%v}`, want)))
		wantMembers(t, out, vUserMembers...)
		if out["is_test"] != want {
			t.Errorf("is_test = %v, want %v", out["is_test"], want)
		}
	}
	wantError(t, h.do(session(admin), "PUT", "/users/2147483000/test", `{"is_test":true}`), 404, "NOT_FOUND", "User not found")
	wantError(t, h.do(nil, "PUT", path, `{"is_test":true}`), 401, "UNAUTHORIZED", "You must be logged in to modify user status")
	wantError(t, h.do(session(reader), "PUT", path, `{"is_test":true}`), 403, "UNAUTHORIZED", "Only admins can modify user status")
	wantError(t, h.do(session(admin), "PUT", path, `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
}

func TestE34UpdateUser(t *testing.T) {
	h := newHarness(t)
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	other := h.DB.CreateUser(t, testdb.UserOpts{})
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	path := "/users/" + id(reader.ID)
	name := func() string {
		var n string
		_ = h.DB.Owner.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, reader.ID).Scan(&n)
		return n
	}

	t.Run("204", func(t *testing.T) {
		wantNoContent(t, h.do(session(reader), "PATCH", path, `{"name":"Renamed"}`))
		if n := name(); n != "Renamed" {
			t.Errorf("name = %q", n)
		}
	})
	t.Run("the refused members are named in the order the body gives them", func(t *testing.T) {
		wantError(t, h.do(session(reader), "PATCH", path, `{"name":"Half","idp_user_id":"x","is_admin":true}`), 400, "VALIDATION_ERROR",
			"You cannot update the following fields: idp_user_id, is_admin")
		wantError(t, h.do(session(reader), "PATCH", path, `{"is_admin":true,"idp_user_id":"x"}`), 400, "VALIDATION_ERROR",
			"You cannot update the following fields: is_admin, idp_user_id")
		// A null value is still a member.
		wantError(t, h.do(session(reader), "PATCH", path, `{"picture_url":null,"name":"x"}`), 400, "VALIDATION_ERROR",
			"You cannot update the following fields: picture_url")
		// CHANGED ON PURPOSE: a member given twice was named once (Object.keys
		// over JSON.parse). Every body with two member names equal ignoring
		// case is now refused at the door (httpx.DecodeJSONBody), so it is the
		// generic 400, as is a member that is name only ignoring case (it
		// would otherwise be decoded into name while the check saw another
		// member).
		for _, body := range []string{
			`{"picture_url":null,"name":"x","picture_url":"y"}`,
			`{"name":"x","name":null}`,
			`{"name":"x","NAME":null}`,
			`{"Name":"x"}`,
		} {
			wantError(t, h.do(session(reader), "PATCH", path, body), 400, "VALIDATION_ERROR", "Invalid request body")
		}
		if n := name(); n != "Renamed" {
			t.Errorf("a refused update changed the name to %q", n)
		}
	})
	t.Run("email cannot be changed, in any spelling, alone or with the name", func(t *testing.T) {
		email := func() string {
			var e string
			if err := h.DB.Owner.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, reader.ID).Scan(&e); err != nil {
				t.Fatal(err)
			}
			return e
		}
		before, nameBefore := email(), name()
		for body, refused := range map[string]string{
			`{"email":"new@example.com"}`:                     "email",
			`{"name":"With email","email":"new@example.com"}`: "email",
			`{"Email":"new@example.com"}`:                     "Email",
			`{"name":"With email","EMAIL":"new@example.com"}`: "EMAIL",
			`{"email":null}`:                                  "email",
			// UserUpdate has no email member, so a value of any JSON type
			// is not decoded at all: the member check still refuses it, and
			// it is not the generic "unknown members are ignored".
			`{"email":5}`: "email",
			`{"email":{"address":"new@example.com"}}`: "email",
			`{"name":"With email","email":["a@b.c"]}`: "email",
		} {
			wantError(t, h.do(session(reader), "PATCH", path, body), 400, "VALIDATION_ERROR", "You cannot update the following fields: "+refused)
		}
		wantError(t, h.do(opstest.BearerCaller(reader, ops.ScopeWrite), "PATCH", path, `{"email":"new@example.com"}`), 400, "VALIDATION_ERROR",
			"You cannot update the following fields: email")
		if e, n := email(), name(); e != before || n != nameBefore {
			t.Errorf("email %q, name %q after refused updates (were %q, %q)", e, n, before, nameBefore)
		}
	})
	t.Run("refusals, in the old order", func(t *testing.T) {
		const own = "You can only update your own profile"
		wantError(t, h.do(nil, "PATCH", path, `{"name":"x"}`), 401, "UNAUTHORIZED", own)
		wantError(t, h.do(session(other), "PATCH", path, `{"name":"x"}`), 403, "UNAUTHORIZED", own)
		// SURPRISE S9: no exception for a site admin; and the profile check
		// comes before the member check.
		wantError(t, h.do(session(admin), "PATCH", path, `{"is_admin":true}`), 403, "UNAUTHORIZED", own)
		// CHANGED ON PURPOSE: this was "A user with this email already
		// exists". Email is a member a user may not set now (see the email
		// subtest), refused before any write.
		wantError(t, h.do(session(reader), "PATCH", path, `{"email":"`+other.Email+`"}`), 400, "VALIDATION_ERROR", "You cannot update the following fields: email")
		// SURPRISE S10: an empty body is the generic database error.
		wantError(t, h.do(session(reader), "PATCH", path, `{}`), 500, "DATABASE_ERROR", "Failed to update user")
		// null reaches the NOT NULL column.
		wantError(t, h.do(session(reader), "PATCH", path, `{"name":null}`), 500, "DATABASE_ERROR", "Failed to update user")
		wantError(t, h.do(session(reader), "PATCH", path, `{"name":5}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(reader), "PATCH", path, `[]`), 400, "VALIDATION_ERROR", "Invalid request body")
	})
	t.Run("bearer: write scope; the profile is still the token holder's own", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(reader, ops.ScopeRead), "PATCH", path, `{"name":"x"}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantNoContent(t, h.do(opstest.BearerCaller(reader, ops.ScopeWrite), "PATCH", path, `{"name":"By token"}`))
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "PATCH", path, `{"name":"x"}`), 403, "UNAUTHORIZED", "You can only update your own profile")
	})
}

func TestE35AdminStats(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	h.Clock.Set(time.Date(2099, 6, 17, 12, 0, 0, 0, time.UTC))
	h.DB.AddActiveDay(t, reader.ID, "2099-06-17")
	priv := h.DB.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	h.DB.AddMember(t, priv.ID, reader.ID, testdb.RoleForecaster)

	t.Run("200 with every member, snake_case, numbers as numbers, UTC periods", func(t *testing.T) {
		out := object(t, h.do(session(admin), "GET", "/stats", ""))
		wantMembers(t, out, "as_of", "users", "forecasts", "props", "competitions", "suggestions", "notifications",
			"active_users", "signups_by_month", "forecasters_by_week")
		if out["as_of"] != "2099-06-17T12:00:00Z" {
			t.Errorf("as_of = %v", out["as_of"])
		}
		wantMembers(t, out["users"].(map[string]any), "active", "deactivated", "new_this_month", "new_last_month")
		wantMembers(t, out["forecasts"].(map[string]any), "total", "last_7_days")
		wantMembers(t, out["props"].(map[string]any), "in_competitions", "personal")
		wantMembers(t, out["suggestions"].(map[string]any), "pending", "accepted", "rejected")
		comps := out["competitions"].(map[string]any)
		wantMembers(t, comps, "total", "taking_forecasts", "rows")
		rows := comps["rows"].([]any)
		first := rows[0].(map[string]any) // the private one, newest
		wantMembers(t, first, "id", "name", "state", "members", "forecasters", "props", "forecasts", "complete")
		if first["state"] != "open" || first["members"] != 1.0 || first["complete"] != nil {
			t.Errorf("private row = %v", first)
		}
		last := rows[len(rows)-1].(map[string]any)
		if last["members"] != nil || last["state"] != "final" {
			t.Errorf("seeded public row = %v", last)
		}
		notifications := out["notifications"].([]any)
		if len(notifications) != 3 {
			t.Fatalf("notifications = %v", notifications)
		}
		n := notifications[0].(map[string]any)
		wantMembers(t, n, "type", "label", "description", "off")
		if n["type"] != "competition.member_added" {
			t.Errorf("first notification = %v", n)
		}
		active := out["active_users"].(map[string]any)
		wantMembers(t, active, "today", "last_7_days", "last_30_days", "last_30_days_still_active", "daily", "weekly", "monthly")
		if active["today"] != 1.0 {
			t.Errorf("today = %v", active["today"])
		}
		for name, length := range map[string]int{"daily": 30, "weekly": 26, "monthly": 12} {
			if got := len(active[name].([]any)); got != length {
				t.Errorf("%s has %d entries", name, got)
			}
		}
		months := out["signups_by_month"].([]any)
		weeks := out["forecasters_by_week"].([]any)
		if len(months) != 12 || len(weeks) != 12 {
			t.Fatalf("%d months, %d weeks", len(months), len(weeks))
		}
		period := months[11].(map[string]any)
		wantMembers(t, period, "start", "count")
		if period["start"] != "2099-06-01T00:00:00Z" {
			t.Errorf("current month starts %v", period["start"])
		}
		if weeks[11].(map[string]any)["start"] != "2099-06-15T00:00:00Z" {
			t.Errorf("current week starts %v", weeks[11])
		}
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", "/stats", ""), 401, "UNAUTHORIZED", "You must be logged in to see stats")
		wantError(t, h.do(session(reader), "GET", "/stats", ""), 403, "UNAUTHORIZED", "Only admins can see stats")
	})
}

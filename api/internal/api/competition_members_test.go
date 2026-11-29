package api_test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

type roster struct {
	competition              testdb.Competition
	admin, forecaster, other testdb.User
	siteAdmin                testdb.User
}

// newRoster is a private competition with an admin and a forecaster, plus an
// active user in nothing and a site admin who is not a member.
func newRoster(t *testing.T, h *harness) roster {
	t.Helper()
	d := h.DB
	r := roster{
		competition: d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}),
		admin:       d.CreateUser(t, testdb.UserOpts{Name: "Ada Admin"}),
		forecaster:  d.CreateUser(t, testdb.UserOpts{Name: "Fay Forecaster"}),
		other:       d.CreateUser(t, testdb.UserOpts{}),
		siteAdmin:   d.CreateAdminUser(t, testdb.UserOpts{}),
	}
	d.AddMember(t, r.competition.ID, r.admin.ID, testdb.RoleAdmin)
	d.AddMember(t, r.competition.ID, r.forecaster.ID, testdb.RoleForecaster)
	return r
}

func (r roster) path(suffix string) string { return "/competitions/" + id(r.competition.ID) + suffix }

func (h *harness) role(t *testing.T, competitionID, userID int64) string {
	t.Helper()
	var role string
	if err := h.DB.Owner.QueryRow(ctx, `SELECT role FROM competition_members WHERE competition_id = $1 AND user_id = $2`,
		competitionID, userID).Scan(&role); err != nil {
		return ""
	}
	return role
}

func TestE7Members(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)

	t.Run("200 VCompetitionMember[], admins first, emails for a competition admin", func(t *testing.T) {
		list := array(t, h.do(session(r.admin), "GET", r.path("/members"), ""))
		if len(list) != 2 {
			t.Fatalf("list = %v", list)
		}
		wantMembers(t, list[0], "membership_id", "competition_id", "user_id", "role", "membership_created_at",
			"membership_updated_at", "competition_name", "competition_is_private", "user_name", "user_email",
			"user_username", "user_picture_url")
		wantUTC(t, list[0], "membership_created_at")
		if list[0]["role"] != "admin" || list[0]["user_email"] != r.admin.Email || list[1]["user_email"] != r.forecaster.Email ||
			list[0]["user_username"] != nil || list[0]["competition_is_private"] != true {
			t.Errorf("list = %v", list)
		}
	})
	t.Run("user_email is null on every row for a forecaster", func(t *testing.T) {
		for _, m := range array(t, h.do(session(r.forecaster), "GET", r.path("/members"), "")) {
			if email, present := m["user_email"]; !present || email != nil {
				t.Errorf("user_email = %v (present %v), want null", email, present)
			}
		}
	})
	t.Run("[] for a non-member, an anonymous caller and an unknown id: not an error", func(t *testing.T) {
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"non-member": h.do(session(r.other), "GET", r.path("/members"), ""),
			"anonymous":  h.do(nil, "GET", r.path("/members"), ""),
			"unknown id": h.do(session(r.siteAdmin), "GET", "/competitions/2147483000/members", ""),
		} {
			if list := array(t, rec); len(list) != 0 {
				t.Errorf("%s: list = %v", name, list)
			}
		}
	})
}

func TestE8Role(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)

	for name, c := range map[string]struct {
		caller *ops.Caller
		want   any
	}{
		"admin":                          {session(r.admin), "admin"},
		"forecaster":                     {session(r.forecaster), "forecaster"},
		"non-member":                     {session(r.other), nil},
		"site admin who is not a member": {session(r.siteAdmin), nil},
		"anonymous":                      {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := object(t, h.do(c.caller, "GET", r.path("/role"), ""))
			wantMembers(t, got, "role")
			if got["role"] != c.want {
				t.Errorf("role = %v, want %v", got["role"], c.want)
			}
		})
	}
}

func TestE9MemberCount(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)

	t.Run("200 CountResponse with a JSON integer", func(t *testing.T) {
		rec := h.do(session(r.forecaster), "GET", r.path("/member-count"), "")
		if strings.TrimSpace(rec.Body.String()) != `{"count":2}` {
			t.Errorf("body = %s", rec.Body.String())
		}
		wantMembers(t, object(t, rec), "count")
	})
	t.Run("0 for anyone who cannot see the roster", func(t *testing.T) {
		for _, c := range []*ops.Caller{nil, session(r.other)} {
			if got := object(t, h.do(c, "GET", r.path("/member-count"), "")); got["count"] != float64(0) {
				t.Errorf("count = %v", got["count"])
			}
		}
	})
}

func TestE10EligibleMembers(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)

	t.Run("200 EligibleMember[] for a competition admin and for a site admin", func(t *testing.T) {
		for _, c := range []*ops.Caller{session(r.admin), session(r.siteAdmin)} {
			list := array(t, h.do(c, "GET", r.path("/eligible-members"), ""))
			row := find(list, "id", r.other.ID)
			if row == nil || find(list, "id", r.forecaster.ID) != nil {
				t.Fatalf("list = %v", list)
			}
			wantMembers(t, row, "id", "name", "username")
			if row["name"] != r.other.Name || row["username"] != nil {
				t.Errorf("row = %v", row)
			}
		}
	})
	t.Run("401 anonymous, 403 for a forecaster", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", r.path("/eligible-members"), ""), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(r.forecaster), "GET", r.path("/eligible-members"), ""), 403, "UNAUTHORIZED",
			"Only competition admins can view eligible members")
	})
}

func TestE11AddMember(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)
	body := func(userID int64, role string) string { return fmt.Sprintf(`{"user_id":%d,"role":%q}`, userID, role) }

	t.Run("401, 403, 404, 400 and 500 in the order the checks run", func(t *testing.T) {
		wantError(t, h.do(nil, "POST", r.path("/members"), body(r.other.ID, "forecaster")), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(r.forecaster), "POST", r.path("/members"), body(r.other.ID, "forecaster")), 403, "UNAUTHORIZED",
			"Only competition admins can add members")
		wantError(t, h.do(session(r.admin), "POST", r.path("/members"), body(2147483000, "forecaster")), 404, "NOT_FOUND",
			"No active user found with that ID")
		wantError(t, h.do(session(r.admin), "POST", r.path("/members"), body(r.forecaster.ID, "admin")), 400, "VALIDATION_ERROR",
			"User is already a member of this competition")
		// The role is not validated by the handler: the database refuses it.
		wantError(t, h.do(session(r.admin), "POST", r.path("/members"), body(r.other.ID, "owner")), 500, "DATABASE_ERROR", "Failed to add member")
		public := h.DB.CreateCompetition(t, testdb.CompetitionOpts{})
		wantError(t, h.do(session(r.siteAdmin), "POST", "/competitions/"+id(public.ID)+"/members", body(r.other.ID, "forecaster")),
			500, "DATABASE_ERROR", "Failed to add member")
		h.Svc.Wait()
		if n := len(h.Notifier.MemberAddedCalls()); n != 0 {
			t.Errorf("a refused add notified %d times", n)
		}
	})

	t.Run("400 Invalid request body", func(t *testing.T) {
		for name, b := range map[string]string{
			"user_id as a string": `{"user_id":"7","role":"forecaster"}`,
			"user_id a fraction":  `{"user_id":7.5,"role":"forecaster"}`,
			"role null":           fmt.Sprintf(`{"user_id":%d,"role":null}`, r.other.ID),
			"user_id null":        `{"user_id":null,"role":"forecaster"}`,
			"role missing":        fmt.Sprintf(`{"user_id":%d}`, r.other.ID),
			"user_id missing":     `{"role":"forecaster"}`,
			"old camelCase names": fmt.Sprintf(`{"userId":%d,"role":"forecaster"}`, r.other.ID),
		} {
			t.Run(name, func(t *testing.T) {
				wantError(t, h.do(session(r.admin), "POST", r.path("/members"), b), 400, "VALIDATION_ERROR", "Invalid request body")
			})
		}
	})

	t.Run("200 CompetitionMember, and the added user is told", func(t *testing.T) {
		got := object(t, h.do(session(r.admin), "POST", r.path("/members"), body(r.other.ID, "forecaster")))
		wantMembers(t, got, "id", "competition_id", "user_id", "role", "created_at", "updated_at")
		wantUTC(t, got, "created_at")
		if int64(got["user_id"].(float64)) != r.other.ID || int64(got["competition_id"].(float64)) != r.competition.ID || got["role"] != "forecaster" {
			t.Errorf("got %v", got)
		}
		h.Svc.Wait()
		calls := h.Notifier.MemberAddedCalls()
		if len(calls) != 1 || calls[0].Added.ID != r.other.ID || calls[0].Added.Email != r.other.Email || calls[0].Competition.ID != r.competition.ID {
			t.Errorf("notifier calls = %+v", calls)
		}
	})

	t.Run("200 even when the notifier blows up", func(t *testing.T) {
		h.Notifier.Panic = true
		defer func() { h.Notifier.Panic = false }()
		newcomer := h.DB.CreateUser(t, testdb.UserOpts{})
		object(t, h.do(session(r.siteAdmin), "POST", r.path("/members"), body(newcomer.ID, "forecaster")))
		h.Svc.Wait()
		if h.role(t, r.competition.ID, newcomer.ID) != "forecaster" {
			t.Error("the member was not added")
		}
	})
}

func TestE12RemoveMember(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)
	target := r.path("/members/" + id(r.forecaster.ID))

	t.Run("401, 403 (a site admin too), 400, 404", func(t *testing.T) {
		wantError(t, h.do(nil, "DELETE", target, ""), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(r.forecaster), "DELETE", target, ""), 403, "UNAUTHORIZED", "Only competition admins can remove members")
		wantError(t, h.do(session(r.siteAdmin), "DELETE", target, ""), 403, "UNAUTHORIZED", "Only competition admins can remove members")
		wantError(t, h.do(session(r.admin), "DELETE", r.path("/members/"+id(r.admin.ID)), ""), 400, "VALIDATION_ERROR",
			"Cannot remove the last admin from a competition")
		wantError(t, h.do(session(r.admin), "DELETE", r.path("/members/"+id(r.other.ID)), ""), 404, "NOT_FOUND",
			"Member not found in this competition")
		wantError(t, h.do(session(r.admin), "DELETE", r.path("/members/me"), ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		if h.role(t, r.competition.ID, r.forecaster.ID) != "forecaster" {
			t.Error("a refused removal removed the member")
		}
	})
	t.Run("204", func(t *testing.T) {
		wantNoContent(t, h.do(session(r.admin), "DELETE", target, ""))
		if h.role(t, r.competition.ID, r.forecaster.ID) != "" {
			t.Error("the member is still there")
		}
	})
}

func TestE13UpdateMemberRole(t *testing.T) {
	h := newHarness(t)
	r := newRoster(t, h)
	target := r.path("/members/" + id(r.forecaster.ID))

	t.Run("401, 403 (a site admin too), 404, 400, 500", func(t *testing.T) {
		wantError(t, h.do(nil, "PATCH", target, `{"role":"admin"}`), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(r.forecaster), "PATCH", target, `{"role":"admin"}`), 403, "UNAUTHORIZED", "Only competition admins can update roles")
		wantError(t, h.do(session(r.siteAdmin), "PATCH", target, `{"role":"admin"}`), 403, "UNAUTHORIZED", "Only competition admins can update roles")
		wantError(t, h.do(session(r.admin), "PATCH", r.path("/members/"+id(r.other.ID)), `{"role":"admin"}`), 404, "NOT_FOUND",
			"Member not found in this competition")
		wantError(t, h.do(session(r.admin), "PATCH", r.path("/members/"+id(r.admin.ID)), `{"role":"forecaster"}`), 400, "VALIDATION_ERROR",
			"Cannot demote the last admin")
		wantError(t, h.do(session(r.admin), "PATCH", target, `{"role":"owner"}`), 500, "DATABASE_ERROR", "Failed to update role")
		// The old name of the member is not accepted in its place.
		wantError(t, h.do(session(r.admin), "PATCH", target, `{"newRole":"admin"}`), 400, "VALIDATION_ERROR", "Invalid request body")
		if h.role(t, r.competition.ID, r.forecaster.ID) != "forecaster" {
			t.Error("a refused change changed the role")
		}
	})
	t.Run("204", func(t *testing.T) {
		wantNoContent(t, h.do(session(r.admin), "PATCH", target, `{"role":"admin"}`))
		if h.role(t, r.competition.ID, r.forecaster.ID) != "admin" {
			t.Error("the role did not change")
		}
	})
}

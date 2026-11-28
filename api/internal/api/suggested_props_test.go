package api_test

import (
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

var vSuggestedPropMembers = []string{"id", "prop_text", "notes", "created_at", "user_id", "user_name", "user_email",
	"status", "decided_at", "decided_by_name"}

func TestE36E37SuggestedPropReads(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	pending := h.DB.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
	decided := h.DB.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{Status: "rejected", DecidedBy: &admin.ID, Notes: testdb.Ptr("n")})

	t.Run("E36 200 with every member; null status, decision and notes on a pending one", func(t *testing.T) {
		list := array(t, h.do(session(admin), "GET", "/suggested-props", ""))
		p, q := find(list, "id", pending.ID), find(list, "id", decided.ID)
		if p == nil || q == nil {
			t.Fatalf("list = %v", list)
		}
		wantMembers(t, p, vSuggestedPropMembers...)
		wantUTC(t, p, "created_at")
		if p["status"] != nil || p["decided_at"] != nil || p["decided_by_name"] != nil || p["notes"] != nil {
			t.Errorf("pending = %v", p)
		}
		if q["status"] != "rejected" || q["decided_by_name"] != admin.Name || q["notes"] != "n" {
			t.Errorf("decided = %v", q)
		}
		wantUTC(t, q, "decided_at")
	})
	t.Run("E37 200 with the row, or 200 null", func(t *testing.T) {
		out := object(t, h.do(session(admin), "GET", "/suggested-props/"+id(pending.ID), ""))
		wantMembers(t, out, vSuggestedPropMembers...)
		wantNullBody(t, h.do(session(admin), "GET", "/suggested-props/2147483000", ""))
	})
	t.Run("refusals", func(t *testing.T) {
		const msg = "Only admins can view suggested props"
		wantError(t, h.do(session(reader), "GET", "/suggested-props", ""), 403, "UNAUTHORIZED", msg)
		wantError(t, h.do(nil, "GET", "/suggested-props", ""), 401, "UNAUTHORIZED", msg)
		wantError(t, h.do(session(reader), "GET", "/suggested-props/"+id(pending.ID), ""), 403, "UNAUTHORIZED", msg)
		wantError(t, h.do(nil, "GET", "/suggested-props/"+id(pending.ID), ""), 401, "UNAUTHORIZED", msg)
		wantError(t, h.do(session(admin), "GET", "/suggested-props/abc", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

func TestE38CreateSuggestedProp(t *testing.T) {
	h := newHarness(t)
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	count := func() int {
		var n int
		_ = h.DB.Owner.QueryRow(ctx, `SELECT count(*) FROM suggested_props WHERE suggester_user_id = $1`, reader.ID).Scan(&n)
		return n
	}

	t.Run("204; notes may be absent or null", func(t *testing.T) {
		wantNoContent(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"A claim worth making."}`))
		wantNoContent(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"Another claim here","notes":null}`))
		wantNoContent(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"A third claim here","notes":"why"}`))
		if n := count(); n != 3 {
			t.Errorf("%d rows", n)
		}
	})
	t.Run("the first failing rule, with its one field error", func(t *testing.T) {
		wantFieldsError(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"  short  "}`), 400,
			"Say a little more — at least 8 characters", map[string][]string{"prop": {"Say a little more — at least 8 characters"}})
		long := `"` + strings.Repeat("n", 501) + `"`
		wantFieldsError(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"A fine claim","notes":`+long+`}`), 400,
			"Keep the notes under 500 characters", map[string][]string{"notes": {"Keep the notes under 500 characters"}})
		wantFieldsError(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"`+strings.Repeat("p", 501)+`"}`), 400,
			"Keep the claim under 500 characters", map[string][]string{"prop": {"Keep the claim under 500 characters"}})
	})
	t.Run("refusals", func(t *testing.T) {
		before := count()
		wantError(t, h.do(nil, "POST", "/suggested-props", `{"prop":"A claim worth making."}`), 401, "UNAUTHORIZED", "You must be logged in")
		wantError(t, h.do(session(reader), "POST", "/suggested-props", `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":7}`), 400, "VALIDATION_ERROR", "Invalid request body")
		// A status in the body is an unknown member: ignored, still undecided.
		wantNoContent(t, h.do(session(reader), "POST", "/suggested-props", `{"prop":"Smuggled decision","status":"accepted","suggester_user_id":1}`))
		var status *string
		var by int64
		if err := h.DB.Owner.QueryRow(ctx, `SELECT status, suggester_user_id FROM suggested_props WHERE prop = 'Smuggled decision'`).Scan(&status, &by); err != nil || status != nil || by != reader.ID {
			t.Errorf("status = %v, suggester = %d (%v)", status, by, err)
		}
		if count() != before+1 {
			t.Error("a refused suggestion was stored")
		}
	})
	t.Run("bearer: write scope", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(reader, ops.ScopeRead), "POST", "/suggested-props", `{"prop":"A claim worth making."}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantNoContent(t, h.do(opstest.BearerCaller(reader, ops.ScopeWrite), "POST", "/suggested-props", `{"prop":"A claim worth making."}`))
	})
}

func TestE39SetSuggestedPropStatus(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	s := h.DB.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{})
	path := "/suggested-props/" + id(s.ID) + "/status"
	status := func() *string {
		var st *string
		_ = h.DB.Owner.QueryRow(ctx, `SELECT status FROM suggested_props WHERE id = $1`, s.ID).Scan(&st)
		return st
	}

	t.Run("204: decide, then reopen with null", func(t *testing.T) {
		wantNoContent(t, h.do(session(admin), "PUT", path, `{"status":"accepted"}`))
		if st := status(); st == nil || *st != "accepted" {
			t.Errorf("status = %v", st)
		}
		wantNoContent(t, h.do(session(admin), "PUT", path, `{"status":null}`))
		if st := status(); st != nil {
			t.Errorf("status = %v after reopening", *st)
		}
		wantNoContent(t, h.do(session(admin), "PUT", "/suggested-props/2147483000/status", `{"status":"rejected"}`))
	})
	t.Run("refusals", func(t *testing.T) {
		const msg = "Only admins can review suggested props"
		wantError(t, h.do(session(reader), "PUT", path, `{"status":"accepted"}`), 403, "UNAUTHORIZED", msg)
		wantError(t, h.do(nil, "PUT", path, `{"status":"accepted"}`), 401, "UNAUTHORIZED", msg)
		// status must be present (null reopens; absent is not null).
		wantError(t, h.do(session(admin), "PUT", path, `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "PUT", path, `{"status":"maybe"}`), 500, "DATABASE_ERROR", "Failed to update the suggestion")
		wantError(t, h.do(session(admin), "PUT", "/suggested-props/x/status", `{"status":"accepted"}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

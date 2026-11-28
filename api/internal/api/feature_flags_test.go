package api_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

var vFeatureFlagMembers = []string{"id", "name", "user_id", "enabled", "user_name", "user_email", "user_is_admin"}

func TestE40MyFeatureFlag(t *testing.T) {
	h := newHarness(t)
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	h.DB.SetFeatureFlag(t, "personal-props", nil, false)
	h.DB.SetFeatureFlag(t, "personal-props", &reader.ID, true)

	t.Run("200 {enabled} for the caller; an unknown flag is false", func(t *testing.T) {
		out := object(t, h.do(session(reader), "GET", "/me/feature-flags/personal-props", ""))
		wantMembers(t, out, "enabled")
		if out["enabled"] != true {
			t.Errorf("enabled = %v", out["enabled"])
		}
		if out := object(t, h.do(session(reader), "GET", "/me/feature-flags/no.such-flag", "")); out["enabled"] != false {
			t.Errorf("unknown flag = %v", out)
		}
	})
	t.Run("an anonymous caller is 401 Unauthorized", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", "/me/feature-flags/personal-props", ""), 401, "UNAUTHORIZED", "Unauthorized")
	})
	t.Run("bearer: read scope", func(t *testing.T) {
		if out := object(t, h.do(opstest.BearerCaller(reader, ops.ScopeRead), "GET", "/me/feature-flags/personal-props", "")); out["enabled"] != true {
			t.Errorf("bearer = %v", out)
		}
		wantError(t, h.do(opstest.BearerCaller(reader, ops.ScopeWrite), "GET", "/me/feature-flags/personal-props", ""), 403, "UNAUTHORIZED", "Insufficient scope")
	})
}

func TestE41ToE43FeatureFlagAdministration(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})

	t.Run("E41 200 with every member, null for the default row's user", func(t *testing.T) {
		h.DB.SetFeatureFlag(t, "listed", nil, true)
		list := array(t, h.do(session(admin), "GET", "/feature-flags", ""))
		var blanket map[string]any
		for _, f := range list {
			wantMembers(t, f, vFeatureFlagMembers...)
			if f["name"] == "listed" {
				blanket = f
			}
		}
		if blanket == nil || blanket["user_id"] != nil || blanket["user_name"] != nil || blanket["user_email"] != nil || blanket["user_is_admin"] != nil {
			t.Errorf("blanket row = %v", blanket)
		}
		wantError(t, h.do(session(reader), "GET", "/feature-flags", ""), 403, "UNAUTHORIZED", "Only admins can get all feature flags")
		wantError(t, h.do(nil, "GET", "/feature-flags", ""), 401, "UNAUTHORIZED", "Only admins can get all feature flags")
	})

	var created int64
	t.Run("E42 200 {id}; user_id may be absent or null", func(t *testing.T) {
		out := object(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"made","user_id":`+id(reader.ID)+`,"enabled":true}`))
		wantMembers(t, out, "id")
		wantNumber(t, out, "id")
		created = int64(out["id"].(float64))
		object(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"made","enabled":false}`))
		object(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"made-null","user_id":null,"enabled":false}`))
	})
	t.Run("E42 refusals", func(t *testing.T) {
		wantError(t, h.do(session(admin), "POST", "/feature-flags", `{"enabled":true}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"x"}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"x","enabled":"yes"}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "POST", "/feature-flags", `{"name":null,"enabled":true}`), 400, "VALIDATION_ERROR", "Invalid request body")
		// A second default row for the same name.
		wantError(t, h.do(session(admin), "POST", "/feature-flags", `{"name":"made","enabled":true}`), 500, "DATABASE_ERROR", "Failed to create feature flag")
		wantError(t, h.do(session(reader), "POST", "/feature-flags", `{"name":"x","enabled":true}`), 403, "UNAUTHORIZED", "Only admins can create feature flags")
		wantError(t, h.do(nil, "POST", "/feature-flags", `{"name":"x","enabled":true}`), 401, "UNAUTHORIZED", "Only admins can create feature flags")
	})
	t.Run("E43 204, also for an id that does not exist", func(t *testing.T) {
		wantNoContent(t, h.do(session(admin), "PATCH", "/feature-flags/"+id(created), `{"enabled":false}`))
		var enabled bool
		if err := h.DB.Owner.QueryRow(ctx, `SELECT enabled FROM feature_flags WHERE id = $1`, created).Scan(&enabled); err != nil || enabled {
			t.Errorf("enabled = %v (%v)", enabled, err)
		}
		wantNoContent(t, h.do(session(admin), "PATCH", "/feature-flags/2147483000", `{"enabled":true}`))
	})
	t.Run("E43 refusals", func(t *testing.T) {
		wantError(t, h.do(session(admin), "PATCH", "/feature-flags/x", `{"enabled":true}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
		wantError(t, h.do(session(admin), "PATCH", "/feature-flags/"+id(created), `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(reader), "PATCH", "/feature-flags/"+id(created), `{"enabled":true}`), 403, "UNAUTHORIZED", "Only admins can update feature flags")
		wantError(t, h.do(nil, "PATCH", "/feature-flags/"+id(created), `{"enabled":true}`), 401, "UNAUTHORIZED", "Only admins can update feature flags")
	})
	t.Run("bearer: the admin endpoints are not narrowed, only scoped", func(t *testing.T) {
		array(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "GET", "/feature-flags", ""))
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "PATCH", "/feature-flags/"+id(created), `{"enabled":true}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantNoContent(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "PATCH", "/feature-flags/"+id(created), `{"enabled":true}`))
	})
}

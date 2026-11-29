package api_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func TestE44NotificationPreferences(t *testing.T) {
	h := newHarness(t)
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	h.DB.SetNotificationPreference(t, reader.ID, "admin.announcement", false)

	t.Run("200 with exactly the three type keys", func(t *testing.T) {
		out := object(t, h.do(session(reader), "GET", "/me/notification-preferences", ""))
		wantMembers(t, out, "competition.member_added", "competition.prop_added", "admin.announcement")
		if out["competition.member_added"] != true || out["competition.prop_added"] != true || out["admin.announcement"] != false {
			t.Errorf("preferences = %v", out)
		}
	})
	t.Run("anonymous is 401", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", "/me/notification-preferences", ""), 401, "UNAUTHORIZED", "You must be signed in to read your notification settings")
	})
}

func TestE45SetNotificationPreference(t *testing.T) {
	h := newHarness(t)
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	stored := func(typ string) (bool, bool) {
		var enabled bool
		err := h.DB.Owner.QueryRow(ctx, `SELECT enabled FROM notification_preferences WHERE user_id = $1 AND notification_type = $2`, reader.ID, typ).Scan(&enabled)
		return enabled, err == nil
	}

	t.Run("204; the type is the path segment, dots included", func(t *testing.T) {
		wantNoContent(t, h.do(session(reader), "PUT", "/me/notification-preferences/competition.prop_added", `{"enabled":false}`))
		if enabled, ok := stored("competition.prop_added"); !ok || enabled {
			t.Errorf("stored = %v %v", enabled, ok)
		}
		out := object(t, h.do(session(reader), "GET", "/me/notification-preferences", ""))
		if out["competition.prop_added"] != false {
			t.Errorf("E44 after E45 = %v", out)
		}
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "PUT", "/me/notification-preferences/competition.prop_added", `{"enabled":false}`), 401, "UNAUTHORIZED", "You must be signed in to change your notification settings")
		wantError(t, h.do(session(reader), "PUT", "/me/notification-preferences/admin.manual_email", `{"enabled":false}`), 400, "VALIDATION_ERROR", "That notification cannot be turned off")
		wantError(t, h.do(session(reader), "PUT", "/me/notification-preferences/competition.prop_removed", `{"enabled":false}`), 400, "VALIDATION_ERROR", "That notification cannot be turned off")
		wantError(t, h.do(session(reader), "PUT", "/me/notification-preferences/competition.prop_added", `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(reader), "PUT", "/me/notification-preferences/competition.prop_added", `{"enabled":null}`), 400, "VALIDATION_ERROR", "Invalid request body")
		if _, ok := stored("admin.manual_email"); ok {
			t.Error("a refused type was written")
		}
	})
	t.Run("bearer: write scope", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(reader, ops.ScopeRead), "PUT", "/me/notification-preferences/admin.announcement", `{"enabled":false}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantNoContent(t, h.do(opstest.BearerCaller(reader, ops.ScopeWrite), "PUT", "/me/notification-preferences/admin.announcement", `{"enabled":false}`))
		object(t, h.do(opstest.BearerCaller(reader, ops.ScopeRead), "GET", "/me/notification-preferences", ""))
	})
}

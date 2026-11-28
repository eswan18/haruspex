package ops_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Notification preferences (E44, E45). Ports
// lib/db_actions/notification-preferences.test.ts under its old names (there
// the store was mocked; here it is the real notify.Preferences over the real
// table), the operation-level cases of
// lib/notifications/preferences.container.test.ts, and "turns a
// notification off and on again" from
// tests/integration/user-actions-rls.integration.test.ts.

const (
	npReadSignedIn  = "You must be signed in to read your notification settings"
	npWriteSignedIn = "You must be signed in to change your notification settings"
	npNotOptional   = "That notification cannot be turned off"
)

// npStored reads a reader's stored choice through the owner: ok false when
// there is no row.
func npStored(t *testing.T, d *testdb.DB, userID int64, typ string) (enabled, ok bool) {
	t.Helper()
	err := d.Owner.QueryRow(ctx,
		`SELECT enabled FROM notification_preferences WHERE user_id = $1 AND notification_type = $2`, userID, typ).Scan(&enabled)
	if err != nil {
		return false, false
	}
	return enabled, true
}

func npRows(t *testing.T, d *testdb.DB, userID int64) int {
	t.Helper()
	var n int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM notification_preferences WHERE user_id = $1`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestGetNotificationPreferences(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("returns the reader's effective preferences", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		d.SetNotificationPreference(t, reader.ID, "competition.prop_added", false)
		got, err := svc.GetNotificationPreferences(ctx, caller(reader))
		wantOK(t, err)
		want := ops.NotificationPreferences{MemberAdded: true, PropAdded: false, Announcement: true}
		if *got != want {
			t.Errorf("preferences = %+v, want %+v", *got, want)
		}
	})

	t.Run("refuses a reader who is not signed in", func(t *testing.T) {
		_, err := svc.GetNotificationPreferences(ctx, opstest.Anonymous)
		opstest.WantError(t, err, ops.CodeUnauthorized, npReadSignedIn)
	})

	t.Run("reports defaults for a reader with no rows, and choices for one with them", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.GetNotificationPreferences(ctx, caller(reader))
		wantOK(t, err)
		if want := (ops.NotificationPreferences{MemberAdded: true, PropAdded: true, Announcement: true}); *got != want {
			t.Errorf("defaults = %+v", *got)
		}
		d.SetNotificationPreference(t, reader.ID, "competition.prop_added", false)
		got, err = svc.GetNotificationPreferences(ctx, caller(reader))
		wantOK(t, err)
		if want := (ops.NotificationPreferences{MemberAdded: true, PropAdded: false, Announcement: true}); *got != want {
			t.Errorf("after a choice = %+v", *got)
		}
	})

	t.Run("reads only the caller's own choices, and an impersonating admin reads the target's", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		d.SetNotificationPreference(t, other.ID, "admin.announcement", false)
		d.SetNotificationPreference(t, admin.ID, "competition.member_added", false)
		got, err := svc.GetNotificationPreferences(ctx, caller(reader))
		wantOK(t, err)
		if !got.Announcement || !got.MemberAdded {
			t.Errorf("someone else's choice leaked in: %+v", *got)
		}
		got, err = svc.GetNotificationPreferences(ctx, &ops.Caller{User: caller(other).User, Impersonator: &caller(admin).User})
		wantOK(t, err)
		if got.Announcement || !got.MemberAdded {
			t.Errorf("impersonating: %+v, want the target's", *got)
		}
	})
}

func TestSetNotificationPreference(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	prefs := notify.NewPreferences(notify.NewPGStore(d.App))

	t.Run("records the reader's choice", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "competition.prop_added", ops.NotificationPreferenceUpdate{Enabled: false}))
		if enabled, ok := npStored(t, d, reader.ID, "competition.prop_added"); !ok || enabled {
			t.Errorf("stored = %v %v, want an explicit off", enabled, ok)
		}
		// Through the same rules the mail uses.
		on, err := prefs.Enabled(ctx, reader.ID, notify.PropAdded)
		wantOK(t, err)
		if on {
			t.Error("notify still thinks the reader wants it")
		}
	})

	t.Run("refuses a reader who is not signed in", func(t *testing.T) {
		err := svc.SetNotificationPreference(ctx, opstest.Anonymous, "competition.prop_added", ops.NotificationPreferenceUpdate{Enabled: false})
		opstest.WantError(t, err, ops.CodeUnauthorized, npWriteSignedIn)
	})

	t.Run("refuses mail that is always sent", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		err := svc.SetNotificationPreference(ctx, caller(reader), "admin.manual_email", ops.NotificationPreferenceUpdate{Enabled: false})
		opstest.WantError(t, err, ops.CodeValidation, npNotOptional)
		if npRows(t, d, reader.ID) != 0 {
			t.Error("a refused type was written")
		}
	})

	t.Run("refuses a type it does not know", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		for _, typ := range []string{"competition.prop_removed", "", "COMPETITION.PROP_ADDED", "competition.prop_added "} {
			err := svc.SetNotificationPreference(ctx, caller(reader), typ, ops.NotificationPreferenceUpdate{Enabled: false})
			opstest.WantError(t, err, ops.CodeValidation, npNotOptional)
		}
		if npRows(t, d, reader.ID) != 0 {
			t.Error("a refused type was written")
		}
	})

	t.Run("the sign-in check comes before the type check", func(t *testing.T) {
		err := svc.SetNotificationPreference(ctx, opstest.Anonymous, "admin.manual_email", ops.NotificationPreferenceUpdate{Enabled: false})
		opstest.WantError(t, err, ops.CodeUnauthorized, npWriteSignedIn)
	})

	t.Run("records a choice, then changes it", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "competition.prop_added", ops.NotificationPreferenceUpdate{Enabled: false}))
		if on, _ := prefs.Enabled(ctx, reader.ID, notify.PropAdded); on {
			t.Error("still on after turning it off")
		}
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "competition.prop_added", ops.NotificationPreferenceUpdate{Enabled: true}))
		if on, _ := prefs.Enabled(ctx, reader.ID, notify.PropAdded); !on {
			t.Error("still off after turning it on")
		}
		if npRows(t, d, reader.ID) != 1 {
			t.Error("the upsert made a second row")
		}
	})

	t.Run("turns a notification off and on again", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "admin.announcement", ops.NotificationPreferenceUpdate{Enabled: false}))
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "admin.announcement", ops.NotificationPreferenceUpdate{Enabled: true}))
	})

	t.Run("stores a choice that equals the default, so a later default change leaves the reader where they are", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, caller(reader), "competition.member_added", ops.NotificationPreferenceUpdate{Enabled: true}))
		if enabled, ok := npStored(t, d, reader.ID, "competition.member_added"); !ok || !enabled {
			t.Errorf("stored = %v %v, want an explicit on", enabled, ok)
		}
	})

	t.Run("writes the caller's own row only; an impersonating admin writes the target's", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, &ops.Caller{User: caller(target).User, Impersonator: &caller(admin).User},
			"admin.announcement", ops.NotificationPreferenceUpdate{Enabled: false}))
		if _, ok := npStored(t, d, target.ID, "admin.announcement"); !ok {
			t.Error("the target's row was not written")
		}
		if npRows(t, d, admin.ID) != 0 {
			t.Error("the admin's own row was written")
		}
	})

	t.Run("a bearer caller with the write scope records a choice", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.SetNotificationPreference(ctx, opstest.BearerCaller(reader, ops.ScopeWrite), "competition.prop_added", ops.NotificationPreferenceUpdate{Enabled: false}))
		if _, ok := npStored(t, d, reader.ID, "competition.prop_added"); !ok {
			t.Error("not written")
		}
	})
}

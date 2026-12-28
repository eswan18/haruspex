package ops_test

import (
	"fmt"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The caller matrix of operations.md section 4.4: the operations with no
// competition dimension, against
//
//	A   anonymous
//	U   an ordinary signed-in user (S = M = CA there)
//	SA  a site admin
//	I   a site admin impersonating an ordinary user, who is that user and
//	    not an admin (API.md section 1.3), so every cell equals U's
//
// A cell is "ok", "ok:<detail>" or the exact "CODE: message". Every cell gets
// fresh rows (one database for the whole table, as in matrix_test.go).

const (
	m18  = "UNAUTHORIZED: You must be logged in to view categories"
	m19a = "UNAUTHORIZED: Only admins can view users"
	m19b = "UNAUTHORIZED: Only admins can view user details"
	m20a = "UNAUTHORIZED: You must be logged in to modify user status"
	m20b = "UNAUTHORIZED: Only admins can modify user status"
	m21  = "UNAUTHORIZED: You can only update your own profile"
	m22  = "UNAUTHORIZED: Only admins can view suggested props"
	m23  = "UNAUTHORIZED: Only admins can review suggested props"
	m24  = "UNAUTHORIZED: Unauthorized"
	m25a = "UNAUTHORIZED: Only admins can get all feature flags"
	m25b = "UNAUTHORIZED: Only admins can create feature flags"
	m25c = "UNAUTHORIZED: Only admins can update feature flags"
	m26a = "UNAUTHORIZED: You must be signed in to read your notification settings"
	m26b = "UNAUTHORIZED: You must be signed in to change your notification settings"
	m27a = "UNAUTHORIZED: You must be logged in to send announcements"
	m27b = "UNAUTHORIZED: Only admins can send announcements"
	m28a = "UNAUTHORIZED: You must be logged in to send email"
	m28b = "UNAUTHORIZED: Only admins can send email"
	m29a = "UNAUTHORIZED: You must be logged in to see stats"
	m29b = "UNAUTHORIZED: Only admins can see stats"
)

type otherFixture struct {
	d      *testdb.DB
	svc    *ops.Service
	caller *ops.Caller
	// self is the effective user (zero when anonymous); other is someone
	// else; suggestion and flag are rows to act on.
	self, other testdb.User
	suggestion  testdb.SuggestedProp
	flagID      int64
}

func newOtherFixture(t *testing.T, env *opstest.Env, kind string) *otherFixture {
	t.Helper()
	d := env.DB
	f := &otherFixture{d: d, svc: env.Svc}
	f.other = d.CreateUser(t, testdb.UserOpts{})
	f.suggestion = d.CreateSuggestedProp(t, f.other.ID, testdb.SuggestedPropOpts{})
	if err := d.Owner.QueryRow(ctx, `INSERT INTO feature_flags (name, user_id, enabled) VALUES ($1, NULL, false) RETURNING id`,
		"matrix-"+f.other.Name).Scan(&f.flagID); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "A":
		return f
	case "U":
		f.self = d.CreateUser(t, testdb.UserOpts{})
		f.caller = caller(f.self)
	case "SA":
		f.self = d.CreateAdminUser(t, testdb.UserOpts{})
		f.caller = caller(f.self)
	case "I":
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		f.self = d.CreateUser(t, testdb.UserOpts{})
		f.caller = &ops.Caller{User: caller(f.self).User, Impersonator: &caller(admin).User}
	default:
		t.Fatalf("unknown caller kind %q", kind)
	}
	return f
}

func TestCallerMatrixEverythingElse(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "U", "SA", "I"}
	accepted := ops.SuggestionAccepted

	rows := []struct {
		operation string
		run       func(t *testing.T, f *otherFixture) string
		want      [4]string
	}{
		{"getCategories", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.ListCategories(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m18, "ok", "ok", "ok"}},
		{"getUsers", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.ListUsers(ctx, f.caller, ops.UserSort{})
			return outcome("", err)
		}, [4]string{m19a, m19a, "ok", m19a}},
		{"getUserById (own id: no exception)", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.GetUser(ctx, f.caller, f.self.ID)
			return outcome("", err)
		}, [4]string{m19b, m19b, "ok", m19b}},
		{"setUserActive (own id)", func(t *testing.T, f *otherFixture) string {
			u, err := f.svc.SetUserActive(ctx, f.caller, f.self.ID, ops.UserActiveUpdate{Active: false})
			return outcome(fmt.Sprintf("deactivated=%v", u != nil && u.DeactivatedAt != nil), err)
		}, [4]string{m20a, m20b, "ok:deactivated=true", m20b}},
		{"setUserActive (someone else)", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.SetUserActive(ctx, f.caller, f.other.ID, ops.UserActiveUpdate{Active: false})
			return outcome("", err)
		}, [4]string{m20a, m20b, "ok", m20b}},
		{"setUserIsTest", func(t *testing.T, f *otherFixture) string {
			u, err := f.svc.SetUserIsTest(ctx, f.caller, f.other.ID, ops.UserTestUpdate{IsTest: true})
			return outcome(fmt.Sprintf("is_test=%v", u != nil && u.IsTest), err)
		}, [4]string{m20a, m20b, "ok:is_test=true", m20b}},
		{"updateUser (own row)", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.UpdateUser(ctx, f.caller, f.self.ID, ops.UserUpdate{Name: ops.Some("Mine")}, []string{"name"}))
		}, [4]string{m21, "ok", "ok", "ok"}},
		{"updateUser (someone else's row)", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.UpdateUser(ctx, f.caller, f.other.ID, ops.UserUpdate{Name: ops.Some("Theirs")}, []string{"name"}))
		}, [4]string{m21, m21, m21, m21}},
		{"getSuggestedProps", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.ListSuggestedProps(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m22, m22, "ok", m22}},
		{"getSuggestedPropById", func(t *testing.T, f *otherFixture) string {
			s, err := f.svc.GetSuggestedProp(ctx, f.caller, f.suggestion.ID)
			return outcome(fmt.Sprintf("found=%v", s != nil), err)
		}, [4]string{m22, m22, "ok:found=true", m22}},
		{"createSuggestedProp", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.CreateSuggestedProp(ctx, f.caller, ops.SuggestedPropCreate{Prop: "A matrix claim"}))
		}, [4]string{u1, "ok", "ok", "ok"}},
		{"setSuggestedPropStatus", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.SetSuggestedPropStatus(ctx, f.caller, f.suggestion.ID, ops.SuggestedPropStatusUpdate{Status: &accepted}))
		}, [4]string{m23, m23, "ok", m23}},
		{"hasFeatureEnabled (always one's own: the other-id refusal is gone)", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.FeatureEnabled(ctx, f.caller, "personal-props")
			return outcome("", err)
		}, [4]string{m24, "ok", "ok", "ok"}},
		{"getFeatureFlags", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.ListFeatureFlags(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m25a, m25a, "ok", m25a}},
		{"createFeatureFlag", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.CreateFeatureFlag(ctx, f.caller, ops.FeatureFlagCreate{Name: "made-" + f.other.Name, Enabled: true})
			return outcome("", err)
		}, [4]string{m25b, m25b, "ok", m25b}},
		{"updateFeatureFlag", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.UpdateFeatureFlag(ctx, f.caller, f.flagID, ops.FeatureFlagUpdate{Enabled: true}))
		}, [4]string{m25c, m25c, "ok", m25c}},
		{"getNotificationPreferences", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.GetNotificationPreferences(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m26a, "ok", "ok", "ok"}},
		{"setNotificationPreference", func(t *testing.T, f *otherFixture) string {
			return outcome("", f.svc.SetNotificationPreference(ctx, f.caller, "admin.announcement", ops.NotificationPreferenceUpdate{Enabled: false}))
		}, [4]string{m26b, "ok", "ok", "ok"}},
		{"getAnnouncementAudienceSize", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.AnnouncementAudienceSize(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m27a, m27b, "ok", m27b}},
		{"sendAnnouncement", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.SendAnnouncement(ctx, f.caller, ops.AnnouncementSend{Subject: "s", Body: "b", Test: true})
			return outcome("", err)
		}, [4]string{m27a, m27b, "ok", m27b}},
		{"sendManualEmail", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.SendManualEmail(ctx, f.caller, f.other.ID, ops.ManualEmailSend{Subject: "s", Body: "b"})
			return outcome("", err)
		}, [4]string{m28a, m28b, "ok", m28b}},
		{"getAdminStats", func(t *testing.T, f *otherFixture) string {
			_, err := f.svc.GetAdminStats(ctx, f.caller)
			return outcome("", err)
		}, [4]string{m29a, m29b, "ok", m29b}},
	}
	for _, row := range rows {
		for i, kind := range kinds {
			t.Run(row.operation+"/"+kind, func(t *testing.T) {
				f := newOtherFixture(t, env, kind)
				if got := row.run(t, f); got != row.want[i] {
					t.Errorf("got  %s\nwant %s", got, row.want[i])
				}
			})
		}
	}
}

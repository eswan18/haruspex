package ops_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Feature flags (E40 to E43). Ports the featureEnabled cases of
// tests/integration/core-reads.integration.test.ts under their old names,
// and adds the evaluation table and the admin operations, which the old
// suite did not test against the database.

const (
	ffUnauthorized = "Unauthorized"
	ffListAdmins   = "Only admins can get all feature flags"
	ffCreateAdmins = "Only admins can create feature flags"
	ffUpdateAdmins = "Only admins can update feature flags"
)

// ffRow reads one flag row through the owner; found false when it is gone.
func ffRow(t *testing.T, d *testdb.DB, id int64) (name string, userID *int64, enabled, found bool) {
	t.Helper()
	err := d.Owner.QueryRow(ctx, `SELECT name, user_id, enabled FROM feature_flags WHERE id = $1`, id).Scan(&name, &userID, &enabled)
	if err != nil {
		return "", nil, false, false
	}
	return name, userID, enabled, true
}

func ffCount(t *testing.T, d *testdb.DB, name string) int {
	t.Helper()
	var n int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM feature_flags WHERE name = $1`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFeatureEnabled(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("lets a user-specific row beat a global one", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		d.SetFeatureFlag(t, "flag_beat", nil, false)
		d.SetFeatureFlag(t, "flag_beat", &user.ID, true)
		got, err := svc.FeatureEnabled(ctx, caller(user), "flag_beat")
		wantOK(t, err)
		if !got {
			t.Error("the user's own row did not win")
		}
	})

	t.Run("is false when no row exists", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.FeatureEnabled(ctx, caller(user), "no-such-flag-anywhere")
		wantOK(t, err)
		if got {
			t.Error("an unset flag is on")
		}
	})

	t.Run("refuses an anonymous caller with the old message", func(t *testing.T) {
		_, err := svc.FeatureEnabled(ctx, opstest.Anonymous, "personal-props")
		opstest.WantError(t, err, ops.CodeUnauthorized, ffUnauthorized)
	})

	// The evaluation table of lib/core/feature-flags.ts: the caller's own row,
	// then the default (user_id NULL) row, then off. Someone else's row never
	// counts.
	type row struct {
		who     string // "self", "other" or "default"
		enabled bool
	}
	for _, tc := range []struct {
		name string
		rows []row
		want bool
	}{
		{"no rows", nil, false},
		{"default on", []row{{"default", true}}, true},
		{"default off", []row{{"default", false}}, false},
		{"own on, no default", []row{{"self", true}}, true},
		{"own off, no default", []row{{"self", false}}, false},
		{"own on beats default off", []row{{"default", false}, {"self", true}}, true},
		{"own off beats default on", []row{{"default", true}, {"self", false}}, false},
		{"someone else's row on, no default", []row{{"other", true}}, false},
		{"someone else's row on, default off", []row{{"other", true}, {"default", false}}, false},
		{"someone else's row off, default on", []row{{"other", false}, {"default", true}}, true},
	} {
		t.Run("evaluation: "+tc.name, func(t *testing.T) {
			self := d.CreateUser(t, testdb.UserOpts{})
			other := d.CreateUser(t, testdb.UserOpts{})
			name := "flag_" + self.Name
			for _, r := range tc.rows {
				switch r.who {
				case "self":
					d.SetFeatureFlag(t, name, &self.ID, r.enabled)
				case "other":
					d.SetFeatureFlag(t, name, &other.ID, r.enabled)
				default:
					d.SetFeatureFlag(t, name, nil, r.enabled)
				}
			}
			got, err := svc.FeatureEnabled(ctx, caller(self), name)
			wantOK(t, err)
			if got != tc.want {
				t.Errorf("enabled = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("an impersonating admin gets the target's flag, not their own", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		d.SetFeatureFlag(t, "flag_imp", &admin.ID, true)
		impersonating := &ops.Caller{User: caller(target).User, Impersonator: &caller(admin).User}
		got, err := svc.FeatureEnabled(ctx, impersonating, "flag_imp")
		wantOK(t, err)
		if got {
			t.Error("the admin's own row was applied to the impersonated user")
		}
	})

	t.Run("a bearer caller is evaluated the same way", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		d.SetFeatureFlag(t, "flag_bearer", &user.ID, true)
		got, err := svc.FeatureEnabled(ctx, opstest.BearerCaller(user, ops.ScopeRead), "flag_bearer")
		wantOK(t, err)
		if !got {
			t.Error("bearer caller's own row did not count")
		}
	})
}

func TestFeatureFlagAdministration(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{Name: "Flag Admin"})
	reader := d.CreateUser(t, testdb.UserOpts{Name: "Flag Reader"})

	t.Run("getFeatureFlags: every row, with the targeted user's name, email and admin bit", func(t *testing.T) {
		d.SetFeatureFlag(t, "list-me", nil, true)
		d.SetFeatureFlag(t, "list-me", &reader.ID, false)
		got, err := svc.ListFeatureFlags(ctx, caller(admin))
		wantOK(t, err)
		var blanket, own *ops.VFeatureFlag
		for i := range got {
			if got[i].Name != "list-me" {
				continue
			}
			if got[i].UserID == nil {
				blanket = &got[i]
			} else {
				own = &got[i]
			}
		}
		if blanket == nil || !blanket.Enabled || blanket.UserName != nil || blanket.UserEmail != nil || blanket.UserIsAdmin != nil {
			t.Errorf("blanket row = %+v", blanket)
		}
		if own == nil || own.Enabled || *own.UserID != reader.ID || own.UserName == nil || *own.UserName != "Flag Reader" ||
			own.UserEmail == nil || *own.UserEmail != reader.Email || own.UserIsAdmin == nil || *own.UserIsAdmin {
			t.Errorf("user row = %+v", own)
		}
	})

	t.Run("createFeatureFlag inserts the row as given and returns its id", func(t *testing.T) {
		id, err := svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "made-here", UserID: &reader.ID, Enabled: true})
		wantOK(t, err)
		name, userID, enabled, found := ffRow(t, d, id)
		if !found || name != "made-here" || userID == nil || *userID != reader.ID || !enabled {
			t.Errorf("row = %q %v %v %v", name, userID, enabled, found)
		}
		// No user id is the default row; any name at all is accepted.
		id, err = svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "  odd name / with spaces ", Enabled: false})
		wantOK(t, err)
		if _, userID, enabled, found := ffRow(t, d, id); !found || userID != nil || enabled {
			t.Errorf("default row = %v %v %v", userID, enabled, found)
		}
	})

	t.Run("createFeatureFlag: a second row for the same name and user is the generic database error", func(t *testing.T) {
		_, err := svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "dup", UserID: &reader.ID, Enabled: true})
		wantOK(t, err)
		_, err = svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "dup", UserID: &reader.ID, Enabled: false})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create feature flag")
		// NULLS NOT DISTINCT: two default rows collide too.
		_, err = svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "dup", Enabled: true})
		wantOK(t, err)
		_, err = svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "dup", Enabled: true})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create feature flag")
		if n := ffCount(t, d, "dup"); n != 2 {
			t.Errorf("%d rows named dup, want 2", n)
		}
	})

	t.Run("createFeatureFlag: an unknown user id is the generic database error", func(t *testing.T) {
		_, err := svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "ghost", UserID: testdb.Ptr(missingID), Enabled: true})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create feature flag")
	})

	t.Run("updateFeatureFlag turns a row on and off", func(t *testing.T) {
		id, err := svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "toggle", Enabled: false})
		wantOK(t, err)
		wantOK(t, svc.UpdateFeatureFlag(ctx, caller(admin), id, ops.FeatureFlagUpdate{Enabled: true}))
		if _, _, enabled, _ := ffRow(t, d, id); !enabled {
			t.Error("not turned on")
		}
		wantOK(t, svc.UpdateFeatureFlag(ctx, caller(admin), id, ops.FeatureFlagUpdate{Enabled: false}))
		if _, _, enabled, _ := ffRow(t, d, id); enabled {
			t.Error("not turned off")
		}
	})

	t.Run("updateFeatureFlag on an id that does not exist is a silent success", func(t *testing.T) {
		wantOK(t, svc.UpdateFeatureFlag(ctx, caller(admin), missingID, ops.FeatureFlagUpdate{Enabled: true}))
	})

	t.Run("non-admins and anonymous callers are refused, and nothing is written", func(t *testing.T) {
		id, err := svc.CreateFeatureFlag(ctx, caller(admin), ops.FeatureFlagCreate{Name: "guarded", Enabled: false})
		wantOK(t, err)
		for name, c := range map[string]*ops.Caller{
			"anonymous":           opstest.Anonymous,
			"reader":              caller(reader),
			"impersonating admin": {User: caller(reader).User, Impersonator: &caller(admin).User},
		} {
			_, err := svc.ListFeatureFlags(ctx, c)
			opstest.WantError(t, err, ops.CodeUnauthorized, ffListAdmins)
			_, err = svc.CreateFeatureFlag(ctx, c, ops.FeatureFlagCreate{Name: "guarded-" + name, Enabled: true})
			opstest.WantError(t, err, ops.CodeUnauthorized, ffCreateAdmins)
			err = svc.UpdateFeatureFlag(ctx, c, id, ops.FeatureFlagUpdate{Enabled: true})
			opstest.WantError(t, err, ops.CodeUnauthorized, ffUpdateAdmins)
			if ffCount(t, d, "guarded-"+name) != 0 {
				t.Errorf("%s created a flag", name)
			}
		}
		if _, _, enabled, _ := ffRow(t, d, id); enabled {
			t.Error("a refused update changed the row")
		}
	})
}

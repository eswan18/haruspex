package notify

import (
	"context"
	"reflect"
	"testing"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

// These tests need Docker (testdb skips them cleanly without it) and run as
// the non-owner role, so row-level security is really in force.

func ids(rs []Recipient) []int64 {
	var out []int64
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

func TestPGStorePreferences(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGStore(d.App)
	prefs := NewPreferences(store)
	reader := d.CreateUser(t, testdb.UserOpts{})
	other := d.CreateUser(t, testdb.UserOpts{})

	// No row: the default.
	if on, err := prefs.Enabled(ctx, reader.ID, PropAdded); err != nil || !on {
		t.Fatalf("Enabled with no row = %v, %v", on, err)
	}
	// Written as that reader, passing its own write policy; upsert twice.
	if err := prefs.Set(ctx, reader.ID, PropAdded, false); err != nil {
		t.Fatal(err)
	}
	if err := prefs.Set(ctx, reader.ID, PropAdded, false); err != nil {
		t.Fatal(err)
	}
	if on, _ := prefs.Enabled(ctx, reader.ID, PropAdded); on {
		t.Error("opt-out not honoured")
	}
	if on, _ := prefs.Enabled(ctx, other.ID, PropAdded); !on {
		t.Error("another reader moved")
	}
	// Turning back on updates the same row.
	if err := prefs.Set(ctx, reader.ID, PropAdded, true); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM notification_preferences WHERE user_id = $1`, reader.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v; want exactly one", n, err)
	}
	eff, err := prefs.Effective(ctx, reader.ID)
	if err != nil || !reflect.DeepEqual(eff, map[Type]bool{MemberAdded: true, PropAdded: true, Announcement: true}) {
		t.Fatalf("Effective = %v, %v", eff, err)
	}
	// A seeded row via the factory is read the same way.
	d.SetNotificationPreference(t, other.ID, string(Announcement), false)
	got, err := store.Chosen(ctx, []int64{reader.ID, other.ID}, Announcement)
	if err != nil || !reflect.DeepEqual(got, map[int64]bool{other.ID: false}) {
		t.Fatalf("Chosen = %v, %v; want only the reader with a row", got, err)
	}
}

func TestPGStoreAnnouncementAudience(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGStore(d.App)
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	active := d.CreateUser(t, testdb.UserOpts{})
	optedIn := d.CreateUser(t, testdb.UserOpts{})
	optedOut := d.CreateUser(t, testdb.UserOpts{})
	deactivated := d.CreateDeactivatedUser(t, testdb.UserOpts{})
	// Even one that asked for them: the mark is the admin's say, not theirs.
	testAccount := d.CreateUser(t, testdb.UserOpts{IsTest: true})
	d.SetNotificationPreference(t, testAccount.ID, string(Announcement), true)
	d.SetNotificationPreference(t, optedOut.ID, string(Announcement), false)
	d.SetNotificationPreference(t, optedIn.ID, string(Announcement), true)
	// Turning a different notification off must not count here.
	d.SetNotificationPreference(t, active.ID, string(PropAdded), false)

	got, err := store.AnnouncementAudience(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	have := map[int64]Recipient{}
	for _, r := range got {
		have[r.ID] = r
	}
	for _, u := range []testdb.User{admin, active, optedIn} {
		if _, ok := have[u.ID]; !ok {
			t.Errorf("user %d should be in the audience (sender included)", u.ID)
		}
	}
	for _, u := range []testdb.User{optedOut, deactivated, testAccount} {
		if _, ok := have[u.ID]; ok {
			t.Errorf("user %d should not be in the audience", u.ID)
		}
	}
	if r := have[active.ID]; r != (Recipient{ID: active.ID, Email: active.Email, Name: active.Name}) {
		t.Errorf("recipient = %+v", r)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatal("not ordered by id")
		}
	}
	size, err := store.AnnouncementAudienceSize(ctx, admin.ID)
	if err != nil || size != len(got) {
		t.Errorf("size = %d, %v; want %d", size, err, len(got))
	}
}

func TestPGStorePropAddedAudience(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGStore(d.App)
	author := d.CreateUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	compAdmin := d.CreateUser(t, testdb.UserOpts{})
	optedOut := d.CreateUser(t, testdb.UserOpts{})
	deactivated := d.CreateDeactivatedUser(t, testdb.UserOpts{})
	outsider := d.CreateUser(t, testdb.UserOpts{})
	comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, comp.ID, author.ID, testdb.RoleAdmin)
	d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
	d.AddMember(t, comp.ID, compAdmin.ID, testdb.RoleAdmin)
	d.AddMember(t, comp.ID, optedOut.ID, testdb.RoleForecaster)
	d.AddMember(t, comp.ID, deactivated.ID, testdb.RoleForecaster)
	d.SetNotificationPreference(t, optedOut.ID, string(PropAdded), false)
	_ = outsider

	got, err := store.PropAddedAudience(ctx, author.ID, comp.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Everyone in the competition, admins included, bar the author, the
	// opted-out and the deactivated; by user id.
	if want := []int64{member.ID, compAdmin.ID}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("audience = %v, want %v", ids(got), want)
	}
}

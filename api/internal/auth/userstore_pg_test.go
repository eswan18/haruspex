package auth

import (
	"context"
	"testing"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

// These need Postgres. testdb.New skips each with a clear message when
// Docker is not available.

const pgSub = "0f6b1c7e-5a53-4d7e-9a57-3f1c2b9d4e10"

func TestPGUserStoreFind(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGUserStore(d.App)
	seeded := d.CreateUser(t, testdb.UserOpts{Name: "Pat", Email: "pat@example.com", IDPUserID: pgSub, Username: testdb.Ptr("patty")})

	bySub, err := store.FindByIDPSubject(ctx, pgSub)
	if err != nil || bySub == nil {
		t.Fatalf("FindByIDPSubject: %v, %v", bySub, err)
	}
	if bySub.ID != seeded.ID || bySub.Name != "Pat" || bySub.Email != "pat@example.com" || bySub.IsAdmin ||
		deref(bySub.IDPUserID) != pgSub || deref(bySub.Username) != "patty" || bySub.PictureURL != nil ||
		bySub.DeactivatedAt != nil || bySub.CreatedAt.IsZero() || bySub.UpdatedAt.IsZero() {
		t.Fatalf("user = %+v", bySub)
	}

	byID, err := store.FindByID(ctx, seeded.ID)
	if err != nil || byID == nil || byID.ID != seeded.ID || deref(byID.IDPUserID) != pgSub {
		t.Fatalf("FindByID: %+v, %v", byID, err)
	}

	if u, err := store.FindByIDPSubject(ctx, "5b0e7f0a-0000-4000-8000-000000000000"); err != nil || u != nil {
		t.Fatalf("unknown subject: %+v, %v", u, err)
	}
	if u, err := store.FindByID(ctx, 987654); err != nil || u != nil {
		t.Fatalf("unknown id: %+v, %v", u, err)
	}
	// The column is a uuid: a subject that is not one is an error, which
	// callers treat as "no session".
	if u, err := store.FindByIDPSubject(ctx, "not-a-uuid"); err == nil {
		t.Fatalf("non-uuid subject: got %+v and no error", u)
	}

	gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
	found, err := store.FindByID(ctx, gone.ID)
	if err != nil || found == nil || !found.Deactivated() {
		t.Fatalf("deactivated user: %+v, %v", found, err)
	}
	// The seeded system admin predates identity: no subject.
	system, err := store.FindByID(ctx, 1)
	if err != nil || system == nil || system.IDPUserID != nil || !system.IsAdmin {
		t.Fatalf("system admin: %+v, %v", system, err)
	}
}

func TestPGUserStoreCreateFromClaims(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGUserStore(d.App)

	created, err := store.CreateFromClaims(ctx, NewUser{
		IDPUserID: pgSub, Email: "pat.smith@example.com", Name: "Pat Smith",
		Username: testdb.Ptr("patty"), PictureURL: testdb.Ptr("https://img.test/p.png"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.Name != "Pat Smith" || created.Email != "pat.smith@example.com" || created.IsAdmin ||
		deref(created.IDPUserID) != pgSub || deref(created.Username) != "patty" ||
		deref(created.PictureURL) != "https://img.test/p.png" || created.Deactivated() {
		t.Fatalf("created = %+v", created)
	}
	again, err := store.FindByIDPSubject(ctx, pgSub)
	if err != nil || again == nil || again.ID != created.ID {
		t.Fatalf("not found after create: %+v, %v", again, err)
	}

	bare, err := store.CreateFromClaims(ctx, NewUser{IDPUserID: "7d0b2a7e-1111-4111-8111-111111111111", Email: "b@example.com", Name: "b"})
	if err != nil || bare.Username != nil || bare.PictureURL != nil {
		t.Fatalf("bare user = %+v, %v", bare, err)
	}

	// Whatever the schema enforces on idp_user_id, a subject that is not a
	// uuid cannot be stored.
	if _, err := store.CreateFromClaims(ctx, NewUser{IDPUserID: "not-a-uuid", Email: "x@example.com", Name: "x"}); err == nil {
		t.Fatal("a non-uuid subject was stored")
	}
}

func TestPGUserStoreSyncFromClaims(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGUserStore(d.App)
	seeded := d.CreateUser(t, testdb.UserOpts{Name: "Old Name", Email: "old@example.com", IsAdmin: true,
		Username: testdb.Ptr("old"), PictureURL: testdb.Ptr("https://img.test/old.png")})

	// "should include name in update when provided"
	err := store.SyncFromClaims(ctx, seeded.ID, ProfileSync{
		Email: testdb.Ptr("new@example.com"), Name: testdb.Ptr("New Name"),
		Username: testdb.Ptr("new"), PictureURL: testdb.Ptr("https://img.test/new.png"),
	})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := store.FindByID(ctx, seeded.ID)
	if u.Email != "new@example.com" || u.Name != "New Name" || deref(u.Username) != "new" ||
		deref(u.PictureURL) != "https://img.test/new.png" || !u.IsAdmin {
		t.Fatalf("after full sync: %+v", u)
	}

	// "should exclude name from update when null": name and email left
	// alone, username and picture always written, so nil clears them.
	if err := store.SyncFromClaims(ctx, seeded.ID, ProfileSync{}); err != nil {
		t.Fatal(err)
	}
	u, _ = store.FindByID(ctx, seeded.ID)
	if u.Email != "new@example.com" || u.Name != "New Name" || u.Username != nil || u.PictureURL != nil {
		t.Fatalf("after empty sync: %+v", u)
	}

	// An id that matches no row is not an error, as an UPDATE is not.
	if err := store.SyncFromClaims(ctx, 987654, ProfileSync{}); err != nil {
		t.Fatalf("sync of a missing user: %v", err)
	}
}

func TestPGUserStoreRecordActiveDay(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	store := NewPGUserStore(d.App)
	u := d.CreateUser(t, testdb.UserOpts{})

	for i := 0; i < 2; i++ { // the second is a no-op, not an error
		if err := store.RecordActiveDay(ctx, u.ID, "2026-11-28"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordActiveDay(ctx, u.ID, "2026-11-29"); err != nil {
		t.Fatal(err)
	}
	var days int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM user_active_days WHERE user_id = $1`, u.ID).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 2 {
		t.Fatalf("rows = %d, want 2", days)
	}
}

// Sign-up must not need INSERT on users.is_admin, so that a migration can take
// it away from app_user: then no query the server makes can create a site
// admin.
func TestPGUserStoreCreateFromClaimsDoesNotNeedIsAdmin(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()
	if _, err := d.Owner.Exec(ctx, `REVOKE INSERT (is_admin) ON users FROM app_user`); err != nil {
		t.Fatal(err)
	}
	u, err := NewPGUserStore(d.App).CreateFromClaims(ctx, NewUser{IDPUserID: pgSub, Email: "pat@example.com", Name: "Pat"})
	if err != nil {
		t.Fatalf("sign-up without INSERT (is_admin): %v", err)
	}
	if u.IsAdmin {
		t.Fatal("a new user is a site admin")
	}
}

package db_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func TestCheckRolePassesForTheAppRole(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	role, err := db.CheckRole(context.Background(), d.App)
	if err != nil {
		t.Fatalf("app_user was refused:\n%v", err)
	}
	if role != "app_user" {
		t.Errorf("role = %q, want app_user", role)
	}
}

func TestCheckRoleRefusesTheOwner(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	_, err := db.CheckRole(context.Background(), d.Owner)
	var refused *db.RoleError
	if !errors.As(err, &refused) {
		t.Fatalf("the owner was not refused: %v", err)
	}
	// testdb's owner is the container's bootstrap superuser: all three.
	if !refused.Superuser || !refused.BypassRLS || !slices.Contains(refused.OwnedTables, "public.props") {
		t.Errorf("reasons: %+v", refused)
	}
	msg := err.Error()
	for _, want := range []string{`role "test_user"`, "is a superuser", "BYPASSRLS", `public.props (owner "test_user")`, "Fix:"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
}

// The cases a non-superuser owner, as on Neon, would produce, each on its
// own role. Roles are per cluster, not per database, so names are unique
// to the test process (one container per process), and they are left
// behind with it.
func TestCheckRoleReasonsOneAtATime(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()

	owner := newRole(t, d, "")
	if _, err := d.Owner.Exec(ctx, fmt.Sprintf(`ALTER TABLE public.props OWNER TO %s`, owner)); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		attributes string // after CREATE ROLE ... LOGIN
		grant      string // a role to GRANT to it
		inherit    bool
		superuser  bool
		bypass     bool
		owns       bool
	}{
		{name: "a plain role passes, whatever its name"},
		{name: "BYPASSRLS", attributes: "BYPASSRLS", bypass: true},
		{name: "the tables' owner", owns: true},
		{name: "a member of the owner", grant: owner, inherit: true, owns: true},
		// Membership without INHERIT does not make Postgres treat the
		// member as the owner; it would have to SET ROLE, which the app
		// never does.
		{name: "a member without INHERIT passes", grant: owner},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var role string
			if c.name == "the tables' owner" {
				role = owner
			} else {
				role = newRole(t, d, c.attributes)
			}
			if c.grant != "" {
				if _, err := d.Owner.Exec(ctx, fmt.Sprintf(`GRANT %s TO %s WITH INHERIT %t`, c.grant, role, c.inherit)); err != nil {
					t.Fatal(err)
				}
			}
			pool := openAs(t, d, role)
			got, err := db.CheckRole(ctx, pool)

			if !c.superuser && !c.bypass && !c.owns {
				if err != nil || got != role {
					t.Fatalf("refused, or wrong name %q:\n%v", got, err)
				}
				return
			}
			var refused *db.RoleError
			if !errors.As(err, &refused) {
				t.Fatalf("not refused: %v", err)
			}
			if refused.Role != role || refused.Superuser != c.superuser || refused.BypassRLS != c.bypass {
				t.Errorf("reasons: %+v", refused)
			}
			wantTables := []string(nil)
			if c.owns {
				wantTables = []string{"public.props"}
			}
			if strings.Join(refused.OwnedTables, ",") != strings.Join(wantTables, ",") {
				t.Errorf("owned tables = %v, want %v", refused.OwnedTables, wantTables)
			}
			if c.owns && !strings.Contains(err.Error(), fmt.Sprintf(`public.props (owner %q)`, owner)) {
				t.Errorf("message does not name the table and its owner:\n%v", err)
			}
			if c.bypass && !strings.Contains(err.Error(), "BYPASSRLS") {
				t.Errorf("message does not name BYPASSRLS:\n%v", err)
			}
		})
	}
}

func TestCheckRoleRefusesWhenItCannotAsk(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := db.CheckRole(ctx, d.App)
	if err == nil || errors.As(err, new(*db.RoleError)) || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v; want a wrapped context.Canceled", err)
	}
	if !strings.HasPrefix(err.Error(), "Could not read the database role's attributes") {
		t.Errorf("message: %v", err)
	}
}

var roleCounter atomic.Int64

// newRole creates a login role with the given extra attributes and returns
// its name.
func newRole(t *testing.T, d *testdb.DB, attributes string) string {
	t.Helper()
	name := fmt.Sprintf("rolecheck_%d", roleCounter.Add(1))
	if _, err := d.Owner.Exec(context.Background(),
		fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD 'pw' %s`, name, attributes)); err != nil {
		t.Fatalf("creating role: %v", err)
	}
	return name
}

// openAs opens a pool on d's database as role, through db.Open like the
// server's.
func openAs(t *testing.T, d *testdb.DB, role string) *db.Pool {
	t.Helper()
	u, err := url.Parse(d.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "pw")
	pool, err := db.Open(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

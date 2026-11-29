package schema_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/schema"
	"github.com/eswan18/haruspex/api/internal/schema/manifestgen"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// migrationsDir is where the migrations live relative to this package.
const migrationsDir = "../../../db/migrations"

func TestManifestIsCurrent(t *testing.T) {
	names, err := manifestgen.ReadNames(migrationsDir)
	if err != nil {
		t.Fatalf("reading migrations: %v", err)
	}
	onDisk, err := os.ReadFile("manifest_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(onDisk, manifestgen.Render(names)) {
		t.Fatal("manifest_gen.go is stale relative to db/migrations/. Run `go generate ./internal/schema` from api/ and commit the result.")
	}
	if len(schema.Manifest) != len(names) {
		t.Fatalf("Manifest has %d names, db/migrations/ has %d", len(schema.Manifest), len(names))
	}
}

func TestReadNamesMatchesTheOldGenerator(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"200_second.ts", "100_first.ts", "300_ignored.js", "README.md", "400_notes.ts.bak"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A directory ending in .ts is not a migration.
	if err := os.Mkdir(filepath.Join(dir, "500_dir.ts"), 0o755); err != nil {
		t.Fatal(err)
	}
	names, err := manifestgen.ReadNames(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "100_first,200_second" {
		t.Errorf("names = %v", names)
	}
	if _, err := manifestgen.ReadNames(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing directory should be an error")
	}
}

func TestManifestExcludesTheTestBootstrap(t *testing.T) {
	for _, name := range schema.Manifest {
		if name == "00000000_bootstrap" {
			t.Fatal("the test-only bootstrap migration must never be in the manifest")
		}
	}
}

func TestCompare(t *testing.T) {
	if err := schema.Compare([]string{"b", "a"}, []string{"a", "b"}); err != nil {
		t.Errorf("order must not matter: %v", err)
	}
	if err := schema.Compare(nil, nil); err != nil {
		t.Errorf("two empty sets are equal: %v", err)
	}

	cases := []struct {
		name              string
		expected, applied []string
		missing, unknown  string
		wantText, notText string
	}{
		{"behind", []string{"1_a", "2_b", "3_c"}, []string{"1_a"}, "2_b,3_c", "",
			"the database is behind this build (2)", "ahead of this build ("},
		{"ahead", []string{"1_a"}, []string{"1_a", "2_b"}, "", "2_b",
			"the database is ahead of this build (1)", "behind this build ("},
		{"both", []string{"1_a", "2_b"}, []string{"1_a", "9_z"}, "2_b", "9_z",
			"the database is behind this build (1)", ""},
		{"empty database", []string{"1_a"}, nil, "1_a", "",
			"The database has  0 migration(s), newest: (none)", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := schema.Compare(c.expected, c.applied)
			var mismatch *schema.MismatchError
			if !errors.As(err, &mismatch) {
				t.Fatalf("want *MismatchError, got %v", err)
			}
			if strings.Join(mismatch.Missing, ",") != c.missing || strings.Join(mismatch.Unknown, ",") != c.unknown {
				t.Errorf("missing = %v, unknown = %v", mismatch.Missing, mismatch.Unknown)
			}
			text := err.Error()
			if !strings.HasPrefix(text, "Database schema does not match the migrations this build was compiled with.") {
				t.Errorf("unexpected opening: %s", text)
			}
			if !strings.Contains(text, c.wantText) {
				t.Errorf("message lacks %q:\n%s", c.wantText, text)
			}
			if c.notText != "" && strings.Contains(text, c.notText) {
				t.Errorf("message should not contain %q:\n%s", c.notText, text)
			}
			if !strings.Contains(text, "This check never applies migrations itself.") {
				t.Errorf("message lacks the fix section:\n%s", text)
			}
		})
	}
}

// The snapshot the Go tests run against must itself satisfy the check, as
// app_user. This doubles as the tripwire for a stale schema.sql: add a
// migration, regenerate the manifest, forget the snapshot, and this fails.
func TestCheckPassesAgainstTheSnapshotAsAppUser(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	if err := schema.Check(context.Background(), d.App); err != nil {
		t.Fatalf("testdb's schema.sql does not match the manifest; regenerate it with `node db/scripts/dump-test-schema.ts`:\n%v", err)
	}
}

func TestCheckFailsInBothDirectionsAndWhenUnreadable(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	newest := schema.Manifest[len(schema.Manifest)-1]

	if _, err := d.Owner.Exec(ctx, `DELETE FROM kysely_migration WHERE name = $1`, newest); err != nil {
		t.Fatal(err)
	}
	var mismatch *schema.MismatchError
	if err := schema.Check(ctx, d.App); !errors.As(err, &mismatch) || len(mismatch.Missing) != 1 || mismatch.Missing[0] != newest || len(mismatch.Unknown) != 0 {
		t.Fatalf("database behind: got %v", err)
	}

	if _, err := d.Owner.Exec(ctx, `INSERT INTO kysely_migration (name, timestamp) VALUES ($1, 'x'), ('00000000_bootstrap', 'x')`, newest); err != nil {
		t.Fatal(err)
	}
	mismatch = nil
	if err := schema.Check(ctx, d.App); !errors.As(err, &mismatch) || len(mismatch.Missing) != 0 || len(mismatch.Unknown) != 1 || mismatch.Unknown[0] != "00000000_bootstrap" {
		t.Fatalf("database ahead: got %v", err)
	}

	if _, err := d.Owner.Exec(ctx, `DROP TABLE kysely_migration`); err != nil {
		t.Fatal(err)
	}
	err := schema.Check(ctx, d.App)
	if err == nil || errors.As(err, new(*schema.MismatchError)) || !strings.HasPrefix(err.Error(), "Could not read the kysely_migration table") {
		t.Fatalf("unreadable table: got %v", err)
	}
}

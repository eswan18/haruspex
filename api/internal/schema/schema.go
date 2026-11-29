// Package schema is the fail-closed startup check that the database matches
// the migrations this build was compiled with.
//
// It never applies migrations; the migrate initContainer does that. It only
// refuses, with an explanation, to start against a database that is behind
// the build (a column the code expects is missing) or ahead of it (an old
// image rolled back onto a newer schema). The caller decides how to exit.
//
// The expected names are baked in (manifest_gen.go) because the runtime
// image has no migrations directory to read.
package schema

//go:generate go run ../../cmd/genmanifest

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// MigrationTable is where kysely records applied migrations. The Node
// migration runner still owns and writes it.
const MigrationTable = "kysely_migration"

// MismatchError says the database's migrations differ from the build's.
type MismatchError struct {
	// Expected and Applied are the two full sets, sorted.
	Expected, Applied []string
	// Missing are in the build but not the database: the database is behind.
	Missing []string
	// Unknown are in the database but not the build: the database is ahead.
	Unknown []string
}

func newest(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return names[len(names)-1]
}

func formatList(names []string) string {
	lines := make([]string, len(names))
	for i, name := range names {
		lines[i] = "    - " + name
	}
	return strings.Join(lines, "\n")
}

// Error is the operator-facing explanation, in the shape the migration
// runner's own check prints (db/runner/check.ts) so runbooks still match.
func (e *MismatchError) Error() string {
	sections := []string{
		"Database schema does not match the migrations this build was compiled with.",
		"",
		fmt.Sprintf("  This build expects %d migration(s), newest: %s", len(e.Expected), newest(e.Expected)),
		fmt.Sprintf("  The database has  %d migration(s), newest: %s", len(e.Applied), newest(e.Applied)),
	}
	if len(e.Missing) > 0 {
		sections = append(sections, "",
			fmt.Sprintf("  Missing from the database — the database is behind this build (%d):", len(e.Missing)),
			formatList(e.Missing))
	}
	if len(e.Unknown) > 0 {
		sections = append(sections, "",
			fmt.Sprintf("  Applied in the database but unknown to this build — the database is ahead of this build (%d):", len(e.Unknown)),
			formatList(e.Unknown))
	}
	sections = append(sections, "",
		"  Fix: migrate this database. Staging and prod do that on deploy, in the",
		"  pod's `migrate` initContainer, so look there first:",
		"    kubectl logs <pod> -c migrate",
		"  Anywhere else, run the migrations yourself:",
		"    DATABASE_URL='...' npm exec kysely migrate up",
		"  If the database is ahead instead, deploy the build that matches it.",
		"  This check never applies migrations itself.",
	)
	return strings.Join(sections, "\n")
}

// Compare returns nil when the two sets of names are equal, and a
// *MismatchError otherwise. Only the set matters: order and duplicates are
// ignored, as are kysely's timestamps, which Compare never sees.
func Compare(expected, applied []string) error {
	expectedSorted, appliedSorted := sortedCopy(expected), sortedCopy(applied)
	expectedSet, appliedSet := toSet(expected), toSet(applied)

	var missing, unknown []string
	for _, name := range expectedSorted {
		if !appliedSet[name] {
			missing = append(missing, name)
		}
	}
	for _, name := range appliedSorted {
		if !expectedSet[name] {
			unknown = append(unknown, name)
		}
	}
	if len(missing) == 0 && len(unknown) == 0 {
		return nil
	}
	return &MismatchError{Expected: expectedSorted, Applied: appliedSorted, Missing: missing, Unknown: unknown}
}

func sortedCopy(names []string) []string {
	out := append([]string{}, names...)
	sort.Strings(out)
	return out
}

func toSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

// Check reads the applied migration names through q and compares them with
// Manifest. q is the application's own pool: app_user can read the table,
// and it has no row-level security.
func Check(ctx context.Context, q db.Querier) error {
	return CheckAgainst(ctx, q, Manifest)
}

// CheckAgainst is Check with a stated expectation, for tests.
//
// When the table cannot be read at all (it does not exist, no privilege, the
// database is down) that is also a failure, and the error says so rather
// than pretending the database is merely behind.
func CheckAgainst(ctx context.Context, q db.Querier, expected []string) error {
	applied, err := readApplied(ctx, q)
	if err != nil {
		return fmt.Errorf(strings.Join([]string{
			"Could not read the %s table, so the database schema cannot be",
			"verified against the migrations this build was compiled with.",
			"",
			"  Cause: %w",
			"",
			"  This usually means no migration has ever been applied to this database",
			"  (kysely creates %s on its first run), or the database is unreachable.",
			"  This build expects %d migration(s), newest: %s",
			"",
			"  Fix: run the migrations against this database —",
			"    DATABASE_URL='...' npm exec kysely migrate up",
		}, "\n"), MigrationTable, err, MigrationTable, len(expected), newest(sortedCopy(expected)))
	}
	return Compare(expected, applied)
}

func readApplied(ctx context.Context, q db.Querier) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT name FROM "kysely_migration"`)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return names, nil
}

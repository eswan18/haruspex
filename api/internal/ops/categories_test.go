package ops_test

import (
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Ports lib/db_actions/categories.test.ts (which mocked the database) and
// the listCategories case of tests/integration/core-reads.
func TestGetCategories(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := d.CreateUser(t, testdb.UserOpts{})

	t.Run("should return all categories when user is authenticated", func(t *testing.T) {
		extra := d.CreateCategory(t, "Meteorology "+uniqueName(""))
		list, err := svc.ListCategories(ctx, caller(user))
		wantOK(t, err)
		var stored int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM categories`).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if len(list) != stored {
			t.Errorf("got %d categories, the table holds %d", len(list), stored)
		}
		found := false
		for _, c := range list {
			if c.ID == extra.ID {
				found = c.Name == extra.Name && !c.CreatedAt.IsZero() && c.CreatedAt.Location() == time.UTC
			}
		}
		if !found {
			t.Errorf("the new category is missing or wrong in %+v", list)
		}
	})

	t.Run("returns the seeded categories", func(t *testing.T) {
		list, err := svc.ListCategories(ctx, caller(user))
		wantOK(t, err)
		if len(list) == 0 {
			t.Error("no categories")
		}
	})

	t.Run("should return error when user is not authenticated", func(t *testing.T) {
		_, err := svc.ListCategories(ctx, nil)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to view categories")
	})

	t.Run("should handle empty categories list", func(t *testing.T) {
		empty := opstest.New(t)
		// Props reference categories, so a fresh database with no props can
		// lose them all.
		if _, err := empty.DB.Owner.Exec(ctx, `DELETE FROM categories`); err != nil {
			t.Fatal(err)
		}
		list, err := empty.Svc.ListCategories(ctx, caller(user))
		wantOK(t, err)
		if list == nil || len(list) != 0 {
			t.Errorf("got %#v, want an empty non-nil list", list)
		}
	})

	t.Run("should handle database errors gracefully", func(t *testing.T) {
		broken := opstest.New(t)
		broken.DB.App.Close() // every query now fails
		_, err := broken.Svc.ListCategories(ctx, caller(user))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to fetch categories")
	})
}

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// Category is a categories row. The table has no row-level security and the
// application never writes it.
type Category struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ListCategories returns every category, in no particular order (the old
// query had no ORDER BY).
func ListCategories(ctx context.Context, q db.Querier) ([]Category, error) {
	rows, err := q.Query(ctx, `SELECT id, name, created_at, updated_at FROM categories`)
	if err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (Category, error) {
		var c Category
		if err := row.Scan(&c.ID, &c.Name, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return Category{}, err
		}
		c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
		return c, nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	return out, nil
}

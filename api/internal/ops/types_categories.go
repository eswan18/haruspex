package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.7 Categories", Category{})
}

// Category is a categories row.
type Category struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func categoryFromRow(r store.Category) Category {
	return Category{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

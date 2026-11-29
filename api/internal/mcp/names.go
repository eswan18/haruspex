package mcp

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/rules"
)

// Name resolution for the competition and category arguments
// (lib/mcp/names.ts): an id exactly, or a name by case-insensitive exact
// match. A digit-only string is tried as a name first and then as an id,
// since a model may pass an id as text. Zero or several matches is an error
// that names candidates, so the agent can retry.

// maxCandidates is how many candidates an error lists before "…".
const maxCandidates = 10

// ref is an idOrName argument.
type ref struct {
	isID bool
	id   int64
	text string
}

var allDigits = regexp.MustCompile(`^\d+$`)

// lowerJS lowercases as JavaScript's toLowerCase does for the one
// unconditional special case Go's per-rune mapping differs on (U+0130, I
// with a dot, becomes "i" plus a combining dot). The context-dependent
// final-sigma rule is not reproduced.
func lowerJS(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "\u0130", "i\u0307"))
}

// pick finds the one item ref means, or says why not.
func pick[T any](items []T, r ref, noun string, idOf func(T) int64, nameOf func(T) string) (T, string) {
	var zero T
	byID := func(id int64) (T, bool) {
		for _, item := range items {
			if idOf(item) == id {
				return item, true
			}
		}
		return zero, false
	}
	if r.isID {
		if found, ok := byID(r.id); ok {
			return found, ""
		}
		return zero, noMatch(items, strconv.FormatInt(r.id, 10), noun, idOf, nameOf)
	}

	wanted := lowerJS(rules.TrimText(r.text))
	var matched []T
	for _, item := range items {
		if lowerJS(nameOf(item)) == wanted {
			matched = append(matched, item)
		}
	}
	switch {
	case len(matched) == 1:
		return matched[0], ""
	case len(matched) > 1:
		return zero, fmt.Sprintf(`"%s" matches several %ss: %s — pass an id.`, r.text, noun, describe(matched, idOf, nameOf))
	}
	if allDigits.MatchString(wanted) {
		// Number(wanted): a long digit string is rounded as a double was.
		if n, err := strconv.ParseFloat(wanted, 64); err == nil && n == float64(int64(n)) {
			if found, ok := byID(int64(n)); ok {
				return found, ""
			}
		}
	}
	return zero, noMatch(items, r.text, noun, idOf, nameOf)
}

// describe lists candidates as "Name (id N)", at most ten, then ", …".
func describe[T any](items []T, idOf func(T) int64, nameOf func(T) string) string {
	shown := make([]string, 0, min(len(items), maxCandidates))
	for _, item := range items[:min(len(items), maxCandidates)] {
		shown = append(shown, fmt.Sprintf("%s (id %d)", nameOf(item), idOf(item)))
	}
	out := strings.Join(shown, ", ")
	if len(items) > maxCandidates {
		out += ", …"
	}
	return out
}

func noMatch[T any](items []T, text, noun string, idOf func(T) int64, nameOf func(T) string) string {
	if len(items) == 0 {
		return fmt.Sprintf(`No %s "%s", and none exist.`, noun, text)
	}
	return fmt.Sprintf(`No %s "%s". Did you mean: %s?`, noun, text, describe(items, idOf, nameOf))
}

// resolveCompetition is a competition the caller can see, in the member
// view, by id or name. Candidates are in list_competitions' order.
func (t *tools) resolveCompetition(ctx context.Context, r ref) (ops.CompetitionWithRole, string) {
	rows, err := t.h.ops.ListCompetitions(ctx, t.caller)
	if err != nil {
		return ops.CompetitionWithRole{}, errorText(err, "Failed to retrieve competitions")
	}
	return pick(rows, r, "competition",
		func(c ops.CompetitionWithRole) int64 { return c.ID },
		func(c ops.CompetitionWithRole) string { return c.Name })
}

// resolveCategory is a category, by id or name.
func (t *tools) resolveCategory(ctx context.Context, r ref) (ops.Category, string) {
	rows, err := t.h.ops.ListCategories(ctx, t.caller)
	if err != nil {
		return ops.Category{}, errorText(err, "Failed to fetch categories")
	}
	return pick(rows, r, "category",
		func(c ops.Category) int64 { return c.ID },
		func(c ops.Category) string { return c.Name })
}

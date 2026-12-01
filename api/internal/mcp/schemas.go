package mcp

import (
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// The seven tools' declarations, copied from lib/mcp/server.ts. Names,
// titles, descriptions, schemas and annotations are an API: agents read
// them. Every string here is verbatim; do not edit one without changing what
// agents see.

// The shared Zod schemas of lib/mcp/server.ts.
var (
	// idOrName is an id, or a name matched case-insensitively.
	idOrName = zUnion{zInt(), zStrMin(1)}
	// deadline must carry an offset: one without would be read in the
	// server's zone.
	deadline       = zDateTimeOffset()
	namedType      = zObject{{name: "id", t: zInt()}, {name: "name", t: zStr()}}
	propStatusType = zEnum{"open", "closed", "resolved", "voided"}
	propKinds      = zEnum{"binary", "one_of", "any_of"}

	propResultFields = []field{
		{name: "id", t: zInt()},
		{name: "text", t: zStr()},
		{name: "kind", t: propKinds},
		{name: "options", t: zArray{zObject{
			{name: "id", t: zInt()},
			{name: "text", t: zStr()},
			{name: "outcome", t: zNullable{zBool{}}},
			{name: "your_probability", t: zNullable{zNumberT()}},
		}}},
		{name: "competition", t: zNullable{namedType}},
		{name: "personal", t: zBool{}},
		{name: "category", t: zNullable{namedType}},
		{name: "forecasts_due_date", t: zNullable{zStr()}},
		{name: "resolution_due_date", t: zNullable{zStr()}},
		{name: "status", t: propStatusType},
		{name: "resolution", t: zNullable{zBool{}}},
	}
	propResultType = zObject(propResultFields)
	propDetailType = zObject(append(append([]field{}, propResultFields...),
		field{name: "notes", t: zNullable{zStr()}},
		field{name: "resolution_notes", t: zNullable{zStr()}},
		field{name: "your_forecast", t: zNullable{zNumberT()}},
	))
	competitionResultType = zObject{
		{name: "id", t: zInt()},
		{name: "name", t: zStr()},
		{name: "is_private", t: zBool{}},
		{name: "status", t: zEnum{"upcoming", "forecasts-open", "forecasts-closed", "ended", "private"}},
		{name: "forecasts_open_date", t: zNullable{zStr()}},
		{name: "forecasts_close_date", t: zNullable{zStr()}},
		{name: "end_date", t: zNullable{zStr()}},
		{name: "your_role", t: zNullable{zEnum{"admin", "forecaster"}}},
		{name: "can_add_props", t: zBool{}},
	}
	suggestionResultType = zObject{
		{name: "id", t: zInt()},
		{name: "text", t: zStr()},
		{name: "notes", t: zNullable{zStr()}},
		{name: "suggested_by", t: zObject{{name: "id", t: zInt()}, {name: "name", t: zStr()}, {name: "email", t: zStr()}}},
		{name: "suggested_at", t: zStr()},
		{name: "status", t: zEnum{"undecided", "accepted", "rejected"}},
		{name: "decided_at", t: zNullable{zStr()}},
		{name: "decided_by", t: zNullable{zStr()}},
	}
)

func ptr[T any](v T) *T { return &v }

// readOnly and write are the two annotation sets. The read set is the old
// { readOnlyHint: true, openWorldHint: false }; the Go SDK always writes
// idempotentHint as well, as false, which is its default meaning anyway.
var (
	readOnly = &mcpsdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	write    = &mcpsdk.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: ptr(false), IdempotentHint: false, OpenWorldHint: ptr(false)}
)

// toolName identifies a tool.
type toolName string

// The tools, in the order the old server registered (and listed) them.
const (
	toolListCompetitions  toolName = "list_competitions"
	toolListCategories    toolName = "list_categories"
	toolListProps         toolName = "list_props"
	toolGetProp           toolName = "get_prop"
	toolCreateProp        toolName = "create_prop"
	toolResolveProp       toolName = "resolve_prop"
	toolListSuggestedProp toolName = "list_suggested_props"
)

// toolDef is one tool's declaration.
type toolDef struct {
	name        toolName
	title       string
	description string
	input       zObject
	output      zObject
	annotations *mcpsdk.ToolAnnotations
	// scope is what the token must carry to call the tool: the old
	// per-tool scope challenge, answered as HTTP 403 before the tool runs.
	scope string
	// adminOnly tools are registered only for site admins.
	adminOnly bool
}

// toolDefs is every tool, in registration order.
var toolDefs = []toolDef{
	{
		name:        toolListCompetitions,
		title:       "List competitions",
		description: "List the forecasting competitions (seasons) you can see, with each one's status, deadlines, your role in it, and whether you can add props to it (can_add_props).",
		input:       zObject{},
		output:      zObject{{name: "competitions", t: zArray{competitionResultType}}},
		annotations: readOnly,
		scope:       ops.ScopeRead,
	},
	{
		name:        toolListCategories,
		title:       "List categories",
		description: "List the categories a prop can be filed under, by id and name.",
		input:       zObject{},
		output:      zObject{{name: "categories", t: zArray{namedType}}},
		annotations: readOnly,
		scope:       ops.ScopeRead,
	},
	{
		name:        toolListProps,
		title:       "List props",
		description: "List props (forecasting questions) you can see, newest first: those in one competition, or your personal props, or all of them. Filter by status (open for forecasts, closed awaiting resolution, resolved, or voided) and by whether you have forecast them: status open with forecasted false lists the forecasts you still owe. truncated is true when more matched than limit (default 50).",
		input: zObject{
			{name: "competition", t: idOrName, optional: true, description: "A competition id or name. Omit for every competition."},
			{name: "personal", t: zBool{}, optional: true, description: "true for only your personal props. Not with competition."},
			{name: "status", t: propStatusType, optional: true},
			{name: "forecasted", t: zBool{}, optional: true, description: "true for only props you have forecast, false for only props you have not. Omit for both."},
			{name: "limit", t: zInt().between(1, 200), optional: true},
		},
		output:      zObject{{name: "props", t: zArray{propResultType}}, {name: "truncated", t: zBool{}}},
		annotations: readOnly,
		scope:       ops.ScopeRead,
	},
	{
		name:        toolGetProp,
		title:       "Get a prop",
		description: "One prop in full: its options, deadlines, status, resolution and resolution notes (how it was settled, or why it was voided), notes, and your own forecast.",
		input:       zObject{{name: "prop_id", t: zInt()}},
		output:      propDetailType,
		annotations: readOnly,
		scope:       ops.ScopeRead,
	},
	{
		name:        toolCreateProp,
		title:       "Create a prop",
		description: "Create a prop: in a competition where you can add props (see can_add_props in list_competitions), or a personal prop of your own (personal: true). kind is binary (yes/no, the default), one_of (exactly one option comes true) or any_of (any number can); the choice kinds need options. Deadlines are ISO 8601 with a UTC offset (e.g. 2027-01-31T23:59:00-05:00). A prop in a private competition needs both forecasts_due_date and resolution_due_date; a public competition's props follow the competition's own dates and need a category. Text is at least 8 characters. notify_members emails the competition's members about the new prop.",
		input: zObject{
			{name: "text", t: zStrMin(1)},
			{name: "kind", t: propKinds, optional: true},
			{name: "options", t: zArray{zStrMin(1)}, optional: true},
			{name: "competition", t: idOrName, optional: true},
			{name: "personal", t: zBool{}, optional: true},
			{name: "category", t: idOrName, optional: true},
			{name: "forecasts_due_date", t: deadline, optional: true},
			{name: "resolution_due_date", t: deadline, optional: true},
			{name: "notes", t: zStr(), optional: true},
			{name: "notify_members", t: zBool{}, optional: true},
		},
		output:      propDetailType,
		annotations: write,
		scope:       ops.ScopeWrite,
	},
	{
		name:        toolResolveProp,
		title:       "Resolve a prop",
		description: "Record how a prop turned out: resolution (true/false) for a binary prop, or outcomes (one per option) for a choice prop. Pass voided: true instead, with neither, when the prop's own terms void it (a condition it depended on did not hold) or it cannot be answered; say why in notes. A voided prop is scored for nobody. A prop that is already resolved or voided is left alone unless overwrite is true.",
		input: zObject{
			{name: "prop_id", t: zInt()},
			{name: "resolution", t: zBool{}, optional: true},
			{name: "outcomes", t: zArray{zObject{{name: "option_id", t: zInt()}, {name: "outcome", t: zBool{}}}}, optional: true},
			{name: "voided", t: zBool{}, optional: true},
			{name: "notes", t: zStr(), optional: true},
			{name: "overwrite", t: zBool{}, optional: true},
		},
		output:      propDetailType,
		annotations: write,
		scope:       ops.ScopeWrite,
	},
	{
		name:        toolListSuggestedProp,
		title:       "List suggested props",
		description: "Site admins only. List props readers have suggested, newest first, with who suggested each and any notes on how to settle it. By default only the undecided ones (the review queue); pass status to see accepted, rejected, or all. truncated is true when more matched than limit (default 50).",
		input: zObject{
			{name: "status", t: zEnum{"undecided", "accepted", "rejected", "all"}, optional: true, description: "Which suggestions to list. Default: undecided."},
			{name: "limit", t: zInt().between(1, 200), optional: true},
		},
		output:      zObject{{name: "suggestions", t: zArray{suggestionResultType}}, {name: "truncated", t: zBool{}}},
		annotations: readOnly,
		scope:       ops.ScopeRead,
		adminOnly:   true,
	},
}

// sdkTool is the declaration as the SDK lists it. The SDK never modifies a
// tool, so every per-request server shares these.
func (d toolDef) sdkTool() *mcpsdk.Tool { return sdkTools[d.name] }

var sdkTools = func() map[toolName]*mcpsdk.Tool {
	out := make(map[toolName]*mcpsdk.Tool, len(toolDefs))
	for _, d := range toolDefs {
		out[d.name] = &mcpsdk.Tool{
			Name:         string(d.name),
			Title:        d.title,
			Description:  d.description,
			InputSchema:  inputSchema(d.input),
			OutputSchema: outputSchema(d.output),
			Annotations:  d.annotations,
		}
	}
	return out
}()

// toolsFor is the tools a caller is offered: everything, less the admin-only
// tools unless the caller is a site admin and the suggestions source is
// wired (see Options.Suggestions).
func toolsFor(caller *ops.Caller, haveSuggestions bool) []toolDef {
	out := make([]toolDef, 0, len(toolDefs))
	for _, d := range toolDefs {
		if d.adminOnly && (!caller.IsAdmin() || !haveSuggestions) {
			continue
		}
		out = append(out, d)
	}
	return out
}

package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// The tool bodies: lib/mcp/tools.ts over the ops service. Every tool reads
// in the caller's view, which for a bearer caller is the member view: a site
// admin's agent sees only their own personal props and the private
// competitions they belong to.

const (
	defaultLimit = 50
	maxLimit     = 200
)

// tools runs tool calls for one request's caller.
type tools struct {
	h      *Handler
	caller *ops.Caller
}

// outcome is the old ToolOutcome: data and a one-line summary, or an error
// text.
type outcome struct {
	data    any
	summary string
	err     string
}

func fail(text string) outcome { return outcome{err: text} }

func succeed(data any, summary string) outcome { return outcome{data: data, summary: summary} }

// result is the old toResult. A failure is isError with the text. Success
// is the data as structured content plus two text blocks, the summary and
// the same data as JSON, because some clients show the model only text.
func (o outcome) result() (*mcpsdk.CallToolResult, error) {
	if o.err != "" {
		return errorResult(o.err), nil
	}
	text, err := jsonText(o.data)
	if err != nil {
		return nil, fmt.Errorf("encoding tool result: %w", err)
	}
	return &mcpsdk.CallToolResult{
		StructuredContent: o.data,
		Content:           []mcpsdk.Content{&mcpsdk.TextContent{Text: o.summary}, &mcpsdk.TextContent{Text: text}},
	}, nil
}

// run dispatches a validated call.
func (t *tools) run(ctx context.Context, name toolName, args map[string]any) outcome {
	switch name {
	case toolListCompetitions:
		return t.listCompetitions(ctx)
	case toolListCategories:
		return t.listCategories(ctx)
	case toolListProps:
		return t.listProps(ctx, args)
	case toolGetProp:
		return t.getProp(ctx, args)
	case toolCreateProp:
		return t.createProp(ctx, args)
	case toolResolveProp:
		return t.resolveProp(ctx, args)
	case toolListSuggestedProp:
		return t.listSuggestedProps(ctx, args)
	}
	return fail("Tool " + string(name) + " not found")
}

func (t *tools) now() time.Time { return t.h.now() }

// errorText is the message an operation refused or failed with. Operations
// return *ops.Error; anything else gets the operation's generic text.
func errorText(err error, fallback string) string {
	var opErr *ops.Error
	if errors.As(err, &opErr) {
		return opErr.Message
	}
	return fallback
}

// Argument accessors. The arguments have passed the input schema, so each
// is either absent or of the declared type.

func argBool(args map[string]any, key string) (value, present bool) {
	v, present := args[key].(bool)
	return v, present
}

func argString(args map[string]any, key string) (string, bool) {
	v, ok := args[key].(string)
	return v, ok
}

// argInt reads an integer argument. The schema allows only safe integers,
// which int64 holds exactly.
func argInt(args map[string]any, key string) (int64, bool) {
	v, ok := args[key].(float64)
	return int64(v), ok
}

// argRef reads an idOrName argument: a number or a non-empty string.
func argRef(args map[string]any, key string) (ref, bool) {
	switch v := args[key].(type) {
	case float64:
		return ref{isID: true, id: int64(v)}, true
	case string:
		return ref{text: v}, true
	}
	return ref{}, false
}

// limitArg is the old limit: min(max(floor(limit ?? 50), 1), 200). The
// schema already holds it to an integer from 1 to 200.
func limitArg(args map[string]any) int {
	n, ok := argInt(args, "limit")
	if !ok {
		return defaultLimit
	}
	return int(min(max(n, 1), maxLimit))
}

func (t *tools) listCompetitions(ctx context.Context) outcome {
	rows, err := t.h.ops.ListCompetitions(ctx, t.caller)
	if err != nil {
		return fail(errorText(err, "Failed to retrieve competitions"))
	}
	now := t.now()
	out := competitionsOutput{Competitions: make([]competitionResult, 0, len(rows))}
	for _, c := range rows {
		out.Competitions = append(out.Competitions, competitionResultFrom(c, now))
	}
	return succeed(out, fmt.Sprintf("%d competition(s)", len(out.Competitions)))
}

func (t *tools) listCategories(ctx context.Context) outcome {
	rows, err := t.h.ops.ListCategories(ctx, t.caller)
	if err != nil {
		return fail(errorText(err, "Failed to fetch categories"))
	}
	out := categoriesOutput{Categories: make([]named, 0, len(rows))}
	for _, c := range rows {
		out.Categories = append(out.Categories, named{ID: c.ID, Name: c.Name})
	}
	noun := "categories"
	if len(out.Categories) == 1 {
		noun = "category"
	}
	return succeed(out, fmt.Sprintf("%d %s", len(out.Categories), noun))
}

// listProps is the old listPropsTool, plus the forecasted filter, which is
// new: the old server had no way to ask "which of these have I forecast?"
// short of get_prop on every prop.
//
// TRAP, reproduced: no prop in the list carries its options, not even a
// choice prop's. The old list never attached them (integrations.md Q1);
// get_prop does.
func (t *tools) listProps(ctx context.Context, args map[string]any) outcome {
	competition, hasCompetition := argRef(args, "competition")
	personal, _ := argBool(args, "personal")
	if hasCompetition && personal {
		return fail("Pass either competition or personal: true, not both. Personal props belong to no competition.")
	}
	limit := limitArg(args)

	var competitionIDs, userIDs []ops.NullableID
	if hasCompetition {
		found, problem := t.resolveCompetition(ctx, competition)
		if problem != "" {
			return fail(problem)
		}
		competitionIDs = []ops.NullableID{ops.ID(found.ID)}
	} else if personal {
		competitionIDs = []ops.NullableID{ops.NullID}
	}
	if personal {
		userIDs = []ops.NullableID{ops.ID(t.caller.User.ID)}
	}

	rows, err := t.h.ops.ListProps(ctx, t.caller, competitionIDs, userIDs)
	if err != nil {
		return fail(errorText(err, "Failed to fetch props"))
	}
	// forecasted keeps the props the caller has (true) or has not (false)
	// forecast. A forecast row is what counts, as everywhere else: a choice
	// prop has one once its options are answered. It is a second read, and
	// only when the filter is asked for.
	wantForecasted, byForecast := argBool(args, "forecasted")
	forecasted := map[int64]bool{}
	if byForecast {
		userID := t.caller.User.ID
		filter := ops.ForecastFilter{UserID: &userID}
		if len(competitionIDs) == 1 {
			filter.Competition = &competitionIDs[0]
		}
		forecasts, err := t.h.ops.ListForecasts(ctx, t.caller, filter)
		if err != nil {
			t.h.log.ErrorContext(ctx, "Reading the caller's forecasts for list_props", "error", err)
			return fail("Failed to fetch props")
		}
		for _, f := range forecasts {
			forecasted[f.PropID] = true
		}
	}
	wantStatus, filtered := argString(args, "status")
	now := t.now()
	matching := make([]propResult, 0, len(rows))
	for _, r := range rows {
		p := propResultFrom(r, nil, now)
		if filtered && p.Status != wantStatus {
			continue
		}
		if byForecast && forecasted[p.ID] != wantForecasted {
			continue
		}
		matching = append(matching, p)
	}
	slices.SortStableFunc(matching, func(a, b propResult) int { return cmp.Compare(b.ID, a.ID) })
	props := matching[:min(limit, len(matching))]
	truncated := len(matching) > limit
	summary := fmt.Sprintf("%d prop(s)", len(props))
	if truncated {
		summary = fmt.Sprintf("%d props (newest first); more exist, narrow the filter or raise limit", len(props))
	}
	return succeed(propsOutput{Props: props, Truncated: truncated}, summary)
}

func noProp(id int64) string { return fmt.Sprintf("No prop %d (or not one you can see)", id) }

// readPropDetail is one prop as the caller sees it: the member view, with
// their own forecast. The old code read the forecast in the same
// transaction; ops.GetProp does not return it, so it is a second read here,
// and its failure is reported as the prop read's was.
func (t *tools) readPropDetail(ctx context.Context, propID int64) (propDetail, string) {
	const failed = "Failed to fetch prop"
	prop, err := t.h.ops.GetProp(ctx, t.caller, propID)
	if err != nil {
		return propDetail{}, errorText(err, failed)
	}
	if prop == nil {
		return propDetail{}, noProp(propID)
	}
	userID := t.caller.User.ID
	forecasts, err := t.h.ops.ListForecasts(ctx, t.caller, ops.ForecastFilter{UserID: &userID, PropID: &propID})
	if err != nil {
		t.h.log.ErrorContext(ctx, "Reading the caller's forecast for get_prop", "propId", propID, "error", err)
		return propDetail{}, failed
	}
	// Null for a choice prop (its header row has no value) or none at all.
	var yours *float64
	if len(forecasts) > 0 {
		yours = forecasts[0].Forecast
	}
	return propDetailFrom(*prop, yours, t.now()), ""
}

func (t *tools) getProp(ctx context.Context, args map[string]any) outcome {
	id, _ := argInt(args, "prop_id")
	detail, problem := t.readPropDetail(ctx, id)
	if problem != "" {
		return fail(problem)
	}
	return succeed(detail, fmt.Sprintf("Prop %d (%s)", detail.ID, detail.Status))
}

// parseDeadline is the old parseDate: a date as JavaScript's Date read it.
// The schema has already required ISO 8601 with an offset, so the error is
// normally unreachable. Date kept milliseconds, so the rest is dropped.
func parseDeadline(field string, args map[string]any) (*time.Time, string) {
	value, present := argString(args, field)
	if !present {
		return nil, ""
	}
	d, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil, fmt.Sprintf(`%s: "%s" is not a date. Use ISO 8601, e.g. 2027-01-31T23:59:00-05:00.`, field, value)
	}
	d = d.Truncate(time.Millisecond)
	return &d, ""
}

// createFieldOrder is the order the old createProp collected its field
// errors in, which is the order the agent reads them. ops keeps them in a
// map; any field not listed here follows, alphabetically.
var createFieldOrder = []string{"text", "category_id", "forecasts_due_date", "resolution_due_date", "kind", "options"}

// describeFailure is the old describeFailure: each field error as
// "field: message", joined with "; ", or the error's own text when it
// names no field.
func describeFailure(err error, fallback string) string {
	var opErr *ops.Error
	if !errors.As(err, &opErr) {
		return fallback
	}
	if len(opErr.Fields) == 0 {
		return opErr.Message
	}
	keys := make([]string, 0, len(opErr.Fields))
	for k := range opErr.Fields {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		if i := slices.Index(createFieldOrder, k); i >= 0 {
			return i
		}
		return len(createFieldOrder)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
	var parts []string
	for _, k := range keys {
		for _, message := range opErr.Fields[k] {
			parts = append(parts, k+": "+message)
		}
	}
	if len(parts) == 0 {
		return opErr.Message
	}
	return strings.Join(parts, "; ")
}

// createProp is the old createPropTool.
//
// notify_members defaults to false: an agent sends mail only when asked to.
// (The web form defaults the same choice to true.)
func (t *tools) createProp(ctx context.Context, args map[string]any) outcome {
	competition, hasCompetition := argRef(args, "competition")
	personal, _ := argBool(args, "personal")
	// personal: false with no competition is "neither".
	if hasCompetition == personal {
		return fail("Say where the prop goes: pass either competition (an id or name) or personal: true, not both and not neither.")
	}

	var competitionID *int64
	if hasCompetition {
		found, problem := t.resolveCompetition(ctx, competition)
		if problem != "" {
			return fail(problem)
		}
		if !found.CanAddProps {
			who := "only site admins can add to a public season"
			if found.IsPrivate {
				who = "only its admins can"
			}
			return fail(fmt.Sprintf(`You are not allowed to add props to "%s": %s. Use list_competitions to see where can_add_props is true, or pass personal: true.`, found.Name, who))
		}
		competitionID = &found.ID
	}

	var categoryID *int64
	if category, ok := argRef(args, "category"); ok {
		found, problem := t.resolveCategory(ctx, category)
		if problem != "" {
			return fail(problem)
		}
		categoryID = &found.ID
	}

	forecastsDue, problem := parseDeadline("forecasts_due_date", args)
	if problem != "" {
		return fail(problem)
	}
	resolutionDue, problem := parseDeadline("resolution_due_date", args)
	if problem != "" {
		return fail(problem)
	}

	text, _ := argString(args, "text")
	kind := ops.KindBinary
	if k, ok := argString(args, "kind"); ok {
		kind = ops.PropKind(k)
	}
	var notes *string
	if n, ok := argString(args, "notes"); ok {
		notes = &n
	}
	var options []string
	if raw, ok := args["options"].([]any); ok {
		options = make([]string, len(raw))
		for i, o := range raw {
			options[i], _ = o.(string)
		}
	}
	notify, _ := argBool(args, "notify_members")

	created, err := t.h.ops.CreateProp(ctx, t.caller, ops.PropCreate{
		Text:              text,
		Kind:              ops.Some(kind),
		CategoryID:        categoryID,
		Notes:             notes,
		CompetitionID:     competitionID,
		Personal:          personal,
		ForecastsDueDate:  forecastsDue,
		ResolutionDueDate: resolutionDue,
		Options:           options,
		NotifyMembers:     notify,
	})
	if err != nil {
		return fail(describeFailure(err, "Failed to create proposition"))
	}
	detail, problem := t.readPropDetail(ctx, created.PropID)
	if problem != "" {
		return fail(problem)
	}
	return succeed(detail, fmt.Sprintf("Created prop %d", detail.ID))
}

// resolveProp is the old resolvePropTool. It reads the prop in the member
// view first, so a site admin cannot settle another reader's personal prop,
// or a prop of a private competition they are not in, through an agent.
func (t *tools) resolveProp(ctx context.Context, args map[string]any) outcome {
	propID, _ := argInt(args, "prop_id")
	if _, problem := t.readPropDetail(ctx, propID); problem != "" {
		return fail(problem)
	}

	var in ops.ResolveRequest
	if r, ok := argBool(args, "resolution"); ok {
		in.Resolution = &r
	}
	if raw, ok := args["outcomes"].([]any); ok {
		// Present and empty is still "supplied".
		in.Outcomes = make([]ops.OptionOutcome, 0, len(raw))
		for _, o := range raw {
			m, _ := o.(map[string]any)
			id, _ := argInt(m, "option_id")
			outcome, _ := argBool(m, "outcome")
			in.Outcomes = append(in.Outcomes, ops.OptionOutcome{OptionID: id, Outcome: outcome})
		}
	}
	voided, hasVoided := argBool(args, "voided")
	if hasVoided {
		in.Voided = ops.VoidedFlag{Set: true, Value: voided}
	}
	if n, ok := argString(args, "notes"); ok {
		in.Notes = ops.Some(n)
	}
	in.Overwrite, _ = argBool(args, "overwrite")

	if err := t.h.ops.ResolveProp(ctx, t.caller, propID, in); err != nil {
		text := errorText(err, "Failed to resolve prop")
		if strings.Contains(text, "already has a resolution") {
			text += ". Pass overwrite: true to replace it."
		}
		return fail(text)
	}
	detail, problem := t.readPropDetail(ctx, propID)
	if problem != "" {
		return fail(problem)
	}
	verb := "Resolved"
	if voided {
		verb = "Voided"
	}
	return succeed(detail, verb+" prop "+strconv.FormatInt(detail.ID, 10))
}

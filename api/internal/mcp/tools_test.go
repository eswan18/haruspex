package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The tools end to end against the real operations: a real ops.Service on
// a fresh database (opstest; row-level security in force, as app_user), the
// real gate with the real user lookup, and every call made over HTTP as a
// client makes it. Ported from tests/integration/mcp-tools.integration.test.ts
// and mcp-server.integration.test.ts under their names.

const day = 24 * time.Hour

type toolWorld struct {
	*world
	env *opstest.Env
}

func newToolWorld(t *testing.T) *toolWorld {
	t.Helper()
	env := opstest.New(t) // skips without Docker
	w := newWorld(t, worldOpts{
		users:       auth.NewPGUserStore(env.DB.App),
		ops:         env.Svc,
		suggestions: SuggestionsFrom(env.Svc), // as routes.go wires it
		now:         env.Clock.Now,
	})
	return &toolWorld{world: w, env: env}
}

// reply is a tools/call result as the client received it.
type reply struct {
	IsError bool `json:"isError"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	// rpcError is set when the call was a JSON-RPC error, not a result.
	rpcError string
	status   int
}

func (r reply) texts() []string {
	var out []string
	for _, c := range r.Content {
		out = append(out, c.Text)
	}
	return out
}

// call calls a tool as u with a token carrying scope.
func (w *toolWorld) call(u testdb.User, scope, name string, args map[string]any) reply {
	w.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	rec := w.rpc(w.identity.token(w.t, u.IDPUserID, scope), "tools/call", map[string]any{"name": name, "arguments": args})
	if rec.Code != 200 {
		return reply{status: rec.Code}
	}
	msg := sseData(w.t, rec)
	if e, ok := msg["error"].(map[string]any); ok {
		return reply{rpcError: fmt.Sprint(e["message"]), status: 200}
	}
	raw, err := json.Marshal(msg["result"])
	if err != nil {
		w.t.Fatal(err)
	}
	var r reply
	if err := json.Unmarshal(raw, &r); err != nil {
		w.t.Fatal(err)
	}
	r.status = 200
	return r
}

// data is the successful result's structured content decoded into v, after
// checking it rode in the text too (some clients show the model only text):
// a summary line, then the same data as JSON.
func (w *toolWorld) data(r reply, v any) {
	w.t.Helper()
	if r.status != 200 || r.rpcError != "" || r.IsError {
		w.t.Fatalf("not a success: status %d, rpc error %q, texts %q", r.status, r.rpcError, r.texts())
	}
	if len(r.Content) != 2 || r.Content[0].Type != "text" || r.Content[1].Type != "text" {
		w.t.Fatalf("content = %+v", r.Content)
	}
	var fromText, fromStructured any
	if err := json.Unmarshal([]byte(r.Content[1].Text), &fromText); err != nil {
		w.t.Fatalf("second text block is not JSON: %v", err)
	}
	if err := json.Unmarshal(r.StructuredContent, &fromStructured); err != nil {
		w.t.Fatal(err)
	}
	if !reflect.DeepEqual(fromText, fromStructured) {
		w.t.Errorf("text JSON and structured content differ:\n%s\n%s", r.Content[1].Text, r.StructuredContent)
	}
	if err := json.Unmarshal(r.StructuredContent, v); err != nil {
		w.t.Fatal(err)
	}
}

// failure is the text of a tool error.
func (w *toolWorld) failure(r reply) string {
	w.t.Helper()
	if !r.IsError || len(r.Content) != 1 {
		w.t.Fatalf("not a tool error: status %d, rpc %q, isError %v, texts %q", r.status, r.rpcError, r.IsError, r.texts())
	}
	return r.Content[0].Text
}

func propIDs(out propsOutput) []int64 {
	ids := []int64{}
	for _, p := range out.Props {
		ids = append(ids, p.ID)
	}
	return ids
}

func contains(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func wantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("text = %q\nwant   %q", got, want)
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestMCPToolsUnderRowLevelSecurity(t *testing.T) {
	w := newToolWorld(t)
	d := w.env.DB
	grantFlag := func(u testdb.User) { d.SetFeatureFlag(t, "personal-props", &u.ID, true) }

	t.Run("name resolution", func(t *testing.T) {
		t.Run("finds a competition by id and by name in any case", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "Zeta season " + u.IDPUserID[:8]})
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			for _, ref := range []any{comp.ID, strings.ToUpper(comp.Name), "  " + comp.Name + " ", fmt.Sprint(comp.ID)} {
				var out propsOutput
				w.data(w.call(u, "haruspex:read", "list_props", map[string]any{"competition": ref}), &out)
				if !reflect.DeepEqual(propIDs(out), []int64{prop.ID}) {
					t.Errorf("%v: %v", ref, propIDs(out))
				}
			}
		})
		t.Run("refuses an ambiguous name, listing both ids", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			tag := u.IDPUserID[:6]
			a := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "Q1 " + tag})
			b := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "q1 " + tag})
			text := w.failure(w.call(u, "haruspex:read", "list_props", map[string]any{"competition": "q1 " + tag}))
			// Candidates are in list_competitions' order: name descending.
			wantText(t, text, fmt.Sprintf(`"q1 %s" matches several competitions: q1 %s (id %d), Q1 %s (id %d) — pass an id.`, tag, tag, b.ID, tag, a.ID))
		})
		t.Run("offers candidates for an unknown name or category", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			d.CreateCompetition(t, testdb.CompetitionOpts{})
			comp := w.failure(w.call(u, "haruspex:read", "list_props", map[string]any{"competition": "no-such-season"}))
			if !strings.HasPrefix(comp, `No competition "no-such-season". Did you mean: `) || !strings.HasSuffix(comp, "?") {
				t.Errorf("competition: %q", comp)
			}
			cat := w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "personal": true, "category": "no-such-category"}))
			if !strings.HasPrefix(cat, `No category "no-such-category". Did you mean: `) {
				t.Errorf("category: %q", cat)
			}
		})
		t.Run("an unknown id names the id", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			text := w.failure(w.call(u, "haruspex:read", "list_props", map[string]any{"competition": 99999999}))
			if !strings.HasPrefix(text, `No competition "99999999". Did you mean: `) {
				t.Errorf("text: %q", text)
			}
		})
	})

	t.Run("list tools", func(t *testing.T) {
		t.Run("lists competitions with role and status, and categories", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, u.ID, testdb.RoleForecaster)
			r := w.call(u, "haruspex:read", "list_competitions", nil)
			var out competitionsOutput
			w.data(r, &out)
			var found *competitionResult
			for i := range out.Competitions {
				if out.Competitions[i].ID == comp.ID {
					found = &out.Competitions[i]
				}
			}
			want := competitionResult{ID: comp.ID, Name: comp.Name, IsPrivate: true, Status: "private", YourRole: ptrTo("forecaster")}
			if found == nil || !reflect.DeepEqual(*found, want) {
				t.Errorf("competition = %+v, want %+v", found, want)
			}
			wantText(t, r.texts()[0], fmt.Sprintf("%d competition(s)", len(out.Competitions)))

			cats := w.call(u, "haruspex:read", "list_categories", nil)
			var catOut categoriesOutput
			w.data(cats, &catOut)
			if len(catOut.Categories) == 0 {
				t.Fatal("no categories")
			}
			noun := "categories"
			if len(catOut.Categories) == 1 {
				noun = "category"
			}
			wantText(t, cats.texts()[0], fmt.Sprintf("%d %s", len(catOut.Categories), noun))
		})
		t.Run("a public season's status and dates, and whether a site admin may add to it", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			closeAt := time.Now().Add(7 * day).UTC().Truncate(time.Millisecond)
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: closeAt})
			var out competitionsOutput
			w.data(w.call(admin, "haruspex:read", "list_competitions", nil), &out)
			for _, c := range out.Competitions {
				if c.ID == comp.ID {
					if c.Status != "forecasts-open" || !c.CanAddProps || c.YourRole != nil || c.IsPrivate {
						t.Errorf("competition = %+v", c)
					}
					if c.ForecastsCloseDate == nil || *c.ForecastsCloseDate != closeAt.Format(isoFormat) {
						t.Errorf("forecasts_close_date = %v, want %s", c.ForecastsCloseDate, closeAt.Format(isoFormat))
					}
					return
				}
			}
			t.Error("not listed")
		})
	})

	t.Run("listPropsTool", func(t *testing.T) {
		t.Run("lists voided props under status voided, apart from resolved ones", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			voided := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			answered := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
			d.CreateResolution(t, answered.ID, true, testdb.ResolutionOpts{})
			var onlyVoided, onlyResolved propsOutput
			w.data(w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true, "status": "voided"}), &onlyVoided)
			w.data(w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true, "status": "resolved"}), &onlyResolved)
			if !reflect.DeepEqual(propIDs(onlyVoided), []int64{voided.ID}) || !reflect.DeepEqual(propIDs(onlyResolved), []int64{answered.ID}) {
				t.Errorf("voided %v, resolved %v", propIDs(onlyVoided), propIDs(onlyResolved))
			}
		})
		t.Run("omits another user's personal prop even for a site admin", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			other := d.CreateUser(t, testdb.UserOpts{})
			personal := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})
			var out propsOutput
			w.data(w.call(admin, "haruspex:read", "list_props", map[string]any{"limit": 200}), &out)
			if contains(propIDs(out), personal.ID) {
				t.Error("a site admin's agent was shown another reader's personal prop")
			}
		})
		t.Run("omits a private competition's props from a site admin who is not a member", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			var out propsOutput
			w.data(w.call(admin, "haruspex:read", "list_props", map[string]any{"limit": 200}), &out)
			if contains(propIDs(out), prop.ID) {
				t.Error("shown")
			}
			text := w.failure(w.call(admin, "haruspex:read", "list_props", map[string]any{"competition": comp.ID}))
			if !strings.HasPrefix(text, fmt.Sprintf(`No competition "%d".`, comp.ID)) {
				t.Errorf("by id: %q", text)
			}
		})
		t.Run("forecasted keeps the props the caller has, or has not, forecast", func(t *testing.T) {
			member := d.CreateUser(t, testdb.UserOpts{})
			other := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			d.AddMember(t, comp.ID, other.ID, testdb.RoleForecaster)
			done := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			owed := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			d.CreateForecast(t, member.ID, done.ID, 0.6)
			// Someone else's forecast on a prop is not the caller's.
			d.CreateForecast(t, other.ID, owed.ID, 0.2)

			var yes, no, both, everywhere propsOutput
			w.data(w.call(member, "haruspex:read", "list_props", map[string]any{"competition": comp.ID, "forecasted": true}), &yes)
			w.data(w.call(member, "haruspex:read", "list_props", map[string]any{"competition": comp.ID, "status": "open", "forecasted": false}), &no)
			w.data(w.call(member, "haruspex:read", "list_props", map[string]any{"competition": comp.ID}), &both)
			w.data(w.call(member, "haruspex:read", "list_props", map[string]any{"forecasted": true, "limit": 200}), &everywhere)
			if !reflect.DeepEqual(propIDs(yes), []int64{done.ID}) {
				t.Errorf("forecasted true: %v, want [%d]", propIDs(yes), done.ID)
			}
			if !reflect.DeepEqual(propIDs(no), []int64{owed.ID}) {
				t.Errorf("forecasted false: %v, want [%d]", propIDs(no), owed.ID)
			}
			if len(both.Props) != 2 {
				t.Errorf("without the filter: %v, want both props", propIDs(both))
			}
			// With no competition named it reads across everything the caller sees.
			if !reflect.DeepEqual(propIDs(everywhere), []int64{done.ID}) {
				t.Errorf("forecasted true, every competition: %v, want [%d]", propIDs(everywhere), done.ID)
			}
		})
		t.Run("shows a private competition's props to a member (positive membership branch)", func(t *testing.T) {
			member := d.CreateUser(t, testdb.UserOpts{})
			outsider := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			var mine, theirs propsOutput
			w.data(w.call(member, "haruspex:read", "list_props", map[string]any{"competition": comp.ID}), &mine)
			w.data(w.call(outsider, "haruspex:read", "list_props", map[string]any{"limit": 200}), &theirs)
			if !reflect.DeepEqual(propIDs(mine), []int64{prop.ID}) || contains(propIDs(theirs), prop.ID) {
				t.Errorf("mine %v, theirs %v", propIDs(mine), propIDs(theirs))
			}
		})
		t.Run("shows a user their own personal prop", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			var out propsOutput
			w.data(w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true}), &out)
			if !reflect.DeepEqual(propIDs(out), []int64{personal.ID}) || !out.Props[0].Personal {
				t.Errorf("%+v", out)
			}
		})
		t.Run("shows anyone a public season's prop", func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{})
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			var out propsOutput
			w.data(w.call(reader, "haruspex:read", "list_props", map[string]any{"competition": comp.ID}), &out)
			if !reflect.DeepEqual(propIDs(out), []int64{prop.ID}) || !reflect.DeepEqual(out.Props[0].Competition, &named{ID: comp.ID, Name: comp.Name}) {
				t.Errorf("%+v", out)
			}
			if out.Props[0].Category == nil || out.Props[0].Category.ID != testdb.DefaultCategoryID || out.Props[0].Category.Name == "" {
				t.Errorf("category = %+v", out.Props[0].Category)
			}
		})
		t.Run("filters by status", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			open := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			done := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			past := time.Now().Add(-day)
			closed := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: &past})
			d.CreateResolution(t, done.ID, true, testdb.ResolutionOpts{})
			for status, want := range map[string]int64{"resolved": done.ID, "open": open.ID, "closed": closed.ID} {
				var out propsOutput
				w.data(w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true, "status": status}), &out)
				if !reflect.DeepEqual(propIDs(out), []int64{want}) {
					t.Errorf("%s: %v, want [%d]", status, propIDs(out), want)
				}
			}
		})
		t.Run("limits newest-first and flags truncation", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			newer := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			r := w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true, "limit": 1})
			var out propsOutput
			w.data(r, &out)
			if !reflect.DeepEqual(propIDs(out), []int64{newer.ID}) || !out.Truncated {
				t.Errorf("%+v", out)
			}
			wantText(t, r.texts()[0], "1 props (newest first); more exist, narrow the filter or raise limit")
			all := w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true})
			wantText(t, all.texts()[0], "2 prop(s)")
		})
		t.Run("refuses competition together with personal", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			wantText(t, w.failure(w.call(u, "haruspex:read", "list_props", map[string]any{"competition": 1, "personal": true})),
				"Pass either competition or personal: true, not both. Personal props belong to no competition.")
		})
		t.Run("never attaches options, even to a choice prop (a quirk kept on purpose)", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			choice, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
			var out propsOutput
			w.data(w.call(owner, "haruspex:read", "list_props", map[string]any{"personal": true}), &out)
			if len(out.Props) != 1 || out.Props[0].ID != choice.ID || out.Props[0].Kind != "one_of" || len(out.Props[0].Options) != 0 {
				t.Errorf("%+v", out.Props)
			}
		})
	})

	t.Run("getPropTool", func(t *testing.T) {
		t.Run("returns the caller's forecast on a binary prop", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreateProp(t, testdb.PropOpts{})
			d.CreateForecast(t, u.ID, prop.ID, 0.65)
			r := w.call(u, "haruspex:read", "get_prop", map[string]any{"prop_id": prop.ID})
			var detail propDetail
			w.data(r, &detail)
			if detail.YourForecast == nil || *detail.YourForecast != 0.65 || detail.Status != "open" {
				t.Errorf("%+v", detail)
			}
			wantText(t, r.texts()[0], fmt.Sprintf("Prop %d (open)", prop.ID))
		})
		t.Run("returns your_probability per option on a choice prop", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"a", "b"}, testdb.PropOpts{})
			d.CreateChoiceForecast(t, u.ID, prop.ID, []testdb.OptionProbability{{OptionID: options[0].ID, Probability: 0.3}, {OptionID: options[1].ID, Probability: 0.7}})
			var detail propDetail
			w.data(w.call(u, "haruspex:read", "get_prop", map[string]any{"prop_id": prop.ID}), &detail)
			if detail.YourForecast != nil || len(detail.Options) != 2 || *detail.Options[0].YourProbability != 0.3 || *detail.Options[1].YourProbability != 0.7 {
				t.Errorf("%+v", detail)
			}
			if detail.Options[0].Text != "a" || detail.Options[0].ID != options[0].ID || detail.Options[0].Outcome != nil {
				t.Errorf("option = %+v", detail.Options[0])
			}
		})
		t.Run("says so when a prop is not visible", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			other := d.CreateUser(t, testdb.UserOpts{})
			personal := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})
			wantText(t, w.failure(w.call(admin, "haruspex:read", "get_prop", map[string]any{"prop_id": personal.ID})),
				fmt.Sprintf("No prop %d (or not one you can see)", personal.ID))
		})
		t.Run("a prop that does not exist reads the same", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			wantText(t, w.failure(w.call(u, "haruspex:read", "get_prop", map[string]any{"prop_id": 987654})), "No prop 987654 (or not one you can see)")
		})
		t.Run("every member a detail has, in full", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			due := time.Date(2027, 1, 31, 23, 59, 0, 123_456_000, time.UTC)
			resolveBy := due.Add(30 * day)
			prop := d.CreatePersonalProp(t, u.ID, testdb.PropOpts{Notes: ptrTo("Settle by the count"), ForecastsDueDate: &due, ResolutionDueDate: &resolveBy})
			r := w.call(u, "haruspex:read", "get_prop", map[string]any{"prop_id": prop.ID})
			want := fmt.Sprintf(`{"id":%d,"text":%q,"kind":"binary","options":[],"competition":null,"personal":true,"category":{"id":1,"name":"%s"},"forecasts_due_date":"2027-01-31T23:59:00.123Z","resolution_due_date":"2027-03-02T23:59:00.123Z","status":"open","resolution":null,"notes":"Settle by the count","resolution_notes":null,"your_forecast":null}`,
				prop.ID, prop.Text, categoryName(t, w))
			if len(r.Content) != 2 || r.Content[1].Text != want {
				t.Errorf("text = %q\nwant   %q", r.texts(), want)
			}
		})
	})

	t.Run("createPropTool", func(t *testing.T) {
		t.Run("creates a personal prop with the flag", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			r := w.call(u, bothScopes, "create_prop", map[string]any{"text": "It rains in Lisbon on New Year's Day", "personal": true})
			var detail propDetail
			w.data(r, &detail)
			if !detail.Personal || detail.Competition != nil || detail.Status != "open" || detail.Kind != "binary" {
				t.Errorf("%+v", detail)
			}
			wantText(t, r.texts()[0], fmt.Sprintf("Created prop %d", detail.ID))
		})
		t.Run("create_prop defaults: binary, no category, no notes, no dates, and no mail", func(t *testing.T) {
			admin := d.CreateUser(t, testdb.UserOpts{})
			member := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, admin.ID, testdb.RoleAdmin)
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			var detail propDetail
			w.data(w.call(admin, bothScopes, "create_prop", map[string]any{"text": "A proposition with defaults", "competition": comp.Name}), &detail)
			if detail.Kind != "binary" || detail.Category != nil || detail.Notes != nil || detail.ForecastsDueDate != nil || detail.ResolutionDueDate != nil || detail.Personal {
				t.Errorf("%+v", detail)
			}
			var createdBy, userID *int64
			if err := d.Owner.QueryRow(ctx, `SELECT created_by_user_id, user_id FROM props WHERE id = $1`, detail.ID).Scan(&createdBy, &userID); err != nil {
				t.Fatal(err)
			}
			if createdBy == nil || *createdBy != admin.ID || userID != nil {
				t.Errorf("created_by %v, user_id %v", createdBy, userID)
			}
			w.env.Svc.Wait()
			if calls := w.env.Notifier.PropAddedCalls(); len(calls) != 0 {
				t.Errorf("notify_members defaults to false, but %d notices went out", len(calls))
			}
		})
		t.Run("creates a choice prop with options", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			var detail propDetail
			w.data(w.call(u, bothScopes, "create_prop", map[string]any{"text": "Which team wins the league this year", "personal": true, "kind": "one_of", "options": []string{" Red ", "Blue"}}), &detail)
			if len(detail.Options) != 2 || detail.Options[0].Text != "Red" || detail.Options[1].Text != "Blue" || detail.Kind != "one_of" {
				t.Errorf("%+v", detail.Options)
			}
		})
		t.Run("needs exactly one destination", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			const msg = "Say where the prop goes: pass either competition (an id or name) or personal: true, not both and not neither."
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "competition": 1, "personal": true})), msg)
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition"})), msg)
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "personal": false})), msg)
		})
		t.Run("refuses a reader adding to a public season", func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{})
			wantText(t, w.failure(w.call(reader, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "competition": comp.ID, "category": 1})),
				fmt.Sprintf(`You are not allowed to add props to "%s": only site admins can add to a public season. Use list_competitions to see where can_add_props is true, or pass personal: true.`, comp.Name))
		})
		t.Run("refuses a forecaster adding to a private competition", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, u.ID, testdb.RoleForecaster)
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "competition": comp.ID})),
				fmt.Sprintf(`You are not allowed to add props to "%s": only its admins can. Use list_competitions to see where can_add_props is true, or pass personal: true.`, comp.Name))
		})
		t.Run("a site admin cannot add to a private competition they are not in: it is not there", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			text := w.failure(w.call(admin, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "competition": comp.ID}))
			if !strings.HasPrefix(text, fmt.Sprintf(`No competition "%d".`, comp.ID)) {
				t.Errorf("text = %q", text)
			}
		})
		t.Run("a public season's prop needs a category (the core's field error)", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{})
			wantText(t, w.failure(w.call(admin, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "competition": comp.ID})),
				"category_id: Category is required for public competition props")
		})
		t.Run("names the invalid field", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "short", "personal": true})),
				"text: Proposition text must be at least 8 characters long")
		})
		t.Run("joins several field errors in the old order", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{
				"text": "short", "personal": true, "kind": "one_of", "options": []string{"only"},
				"forecasts_due_date": "2020-01-01T00:00:00Z", "resolution_due_date": "2019-01-01T00:00:00Z",
			})), "text: Proposition text must be at least 8 characters long; "+
				"forecasts_due_date: Forecast deadline must be in the future; "+
				"resolution_due_date: Resolution deadline must be in the future; "+
				"resolution_due_date: Resolution deadline must be after forecast deadline; "+
				"options: At least 2 options are required")
		})
		t.Run("a personal prop needs the flag", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			wantText(t, w.failure(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "personal": true})),
				"You cannot create personal propositions")
		})
		t.Run("deadlines keep their instant, to the millisecond", func(t *testing.T) {
			u := d.CreateUser(t, testdb.UserOpts{})
			grantFlag(u)
			future := time.Now().Add(400 * day).UTC()
			due := future.Format("2006-01-02") + "T23:59:00.123456-05:00"
			resolveBy := future.Add(day).Format("2006-01-02") + "T23:59:00Z"
			var detail propDetail
			w.data(w.call(u, bothScopes, "create_prop", map[string]any{"text": "A long enough proposition", "personal": true, "forecasts_due_date": due, "resolution_due_date": resolveBy}), &detail)
			wantDue, _ := time.Parse(time.RFC3339Nano, due)
			if detail.ForecastsDueDate == nil || *detail.ForecastsDueDate != wantDue.UTC().Truncate(time.Millisecond).Format(isoFormat) {
				t.Errorf("forecasts_due_date = %v", detail.ForecastsDueDate)
			}
			var stored time.Time
			if err := d.Owner.QueryRow(ctx, `SELECT forecasts_due_date FROM props WHERE id = $1`, detail.ID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if !stored.Equal(wantDue.Truncate(time.Millisecond)) {
				t.Errorf("stored %v, want %v (milliseconds, as a JavaScript Date held it)", stored, wantDue.Truncate(time.Millisecond))
			}
		})
		t.Run("notifies members only when notify_members is true", func(t *testing.T) {
			admin := d.CreateUser(t, testdb.UserOpts{})
			member := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, admin.ID, testdb.RoleAdmin)
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			deadlines := map[string]any{
				"forecasts_due_date":  time.Now().Add(7 * day).UTC().Format(time.RFC3339),
				"resolution_due_date": time.Now().Add(30 * day).UTC().Format(time.RFC3339),
			}
			before := len(w.env.Notifier.PropAddedCalls())
			quiet := map[string]any{"text": "A quiet proposition here", "competition": comp.ID}
			for k, v := range deadlines {
				quiet[k] = v
			}
			var q propDetail
			w.data(w.call(admin, bothScopes, "create_prop", quiet), &q)
			w.env.Svc.Wait()
			if got := len(w.env.Notifier.PropAddedCalls()); got != before {
				t.Fatalf("a quiet create sent %d notices", got-before)
			}
			loud := map[string]any{"text": "A loud proposition here", "competition": comp.ID, "notify_members": true}
			for k, v := range deadlines {
				loud[k] = v
			}
			var l propDetail
			w.data(w.call(admin, bothScopes, "create_prop", loud), &l)
			w.env.Svc.Wait()
			calls := w.env.Notifier.PropAddedCalls()
			if len(calls) != before+1 || calls[len(calls)-1].PropID != l.ID {
				t.Errorf("notices = %+v", calls[before:])
			}
		})
	})

	t.Run("resolvePropTool", func(t *testing.T) {
		t.Run("lets the owner void a personal prop", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			r := w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "voided": true, "notes": "condition failed"})
			var detail propDetail
			w.data(r, &detail)
			if detail.Status != "voided" || detail.Resolution != nil || detail.ResolutionNotes == nil || *detail.ResolutionNotes != "condition failed" {
				t.Errorf("%+v", detail)
			}
			wantText(t, r.texts()[0], fmt.Sprintf("Voided prop %d", prop.ID))
		})
		t.Run("lets the owner resolve a personal binary prop", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			r := w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": true})
			var detail propDetail
			w.data(r, &detail)
			if detail.Status != "resolved" || detail.Resolution == nil || !*detail.Resolution {
				t.Errorf("%+v", detail)
			}
			wantText(t, r.texts()[0], fmt.Sprintf("Resolved prop %d", prop.ID))
			wantText(t, w.failure(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": false})),
				fmt.Sprintf("Proposition %d already has a resolution. Pass overwrite: true to replace it.", prop.ID))
			var again propDetail
			w.data(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": false, "overwrite": true}), &again)
			if again.Resolution == nil || *again.Resolution {
				t.Errorf("overwrite: %+v", again)
			}
		})
		t.Run("resolves a choice prop with an outcome per option", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
			var detail propDetail
			w.data(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "outcomes": []map[string]any{
				{"option_id": options[0].ID, "outcome": true}, {"option_id": options[1].ID, "outcome": false},
			}}), &detail)
			if detail.Status != "resolved" || detail.Resolution != nil || *detail.Options[0].Outcome != true || *detail.Options[1].Outcome != false {
				t.Errorf("%+v", detail)
			}
		})
		t.Run("the core's own refusals come back as they are", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
			choice, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"a", "b"}, testdb.PropOpts{UserID: &owner.ID, NoCategory: true})
			wantText(t, w.failure(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID})), "Yes/no propositions resolve with a single true/false")
			wantText(t, w.failure(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "voided": true, "resolution": true})), "A void carries no resolution or outcomes")
			wantText(t, w.failure(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": choice.ID, "resolution": true})), "Choice propositions resolve with an outcome per option")
			wantText(t, w.failure(w.call(owner, bothScopes, "resolve_prop", map[string]any{"prop_id": choice.ID, "outcomes": []any{}})),
				fmt.Sprintf("Missing outcome for option %d; Missing outcome for option %d", choiceOptionIDs(t, w, choice.ID)[0], choiceOptionIDs(t, w, choice.ID)[1]))
		})
		t.Run("refuses a forecaster", func(t *testing.T) {
			forecaster := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, forecaster.ID, testdb.RoleForecaster)
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			wantText(t, w.failure(w.call(forecaster, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": true})),
				"Only the prop's owner, a competition admin or a site admin can resolve it")
		})
		t.Run("resolve_prop reads in the member view first: a site admin cannot settle another reader's personal prop", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			other := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreatePersonalProp(t, other.ID, testdb.PropOpts{})
			wantText(t, w.failure(w.call(admin, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": true})),
				fmt.Sprintf("No prop %d (or not one you can see)", prop.ID))
			var n int
			if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM resolutions WHERE prop_id = $1`, prop.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Error("the admin's agent resolved it anyway")
			}
		})
		t.Run("nor a prop of a private competition they are not in", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			wantText(t, w.failure(w.call(admin, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "voided": true})),
				fmt.Sprintf("No prop %d (or not one you can see)", prop.ID))
		})
		t.Run("a site admin may settle a public season's prop", func(t *testing.T) {
			admin := d.CreateAdminUser(t, testdb.UserOpts{})
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{})
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			var detail propDetail
			w.data(w.call(admin, bothScopes, "resolve_prop", map[string]any{"prop_id": prop.ID, "resolution": true}), &detail)
			if detail.Status != "resolved" {
				t.Errorf("%+v", detail)
			}
		})
	})

	t.Run("a read-only token is refused on write tools", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		grantFlag(owner)
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		create := w.rpc(w.identity.token(t, owner.IDPUserID, "haruspex:read"), "tools/call", map[string]any{"name": "create_prop", "arguments": map[string]any{"text": "A read-only attempt here", "personal": true}})
		wantResponse(t, create, 403, scopeBody, "WWW-Authenticate", scopeChallengeW)
		resolve := w.rpc(w.identity.token(t, owner.IDPUserID, "haruspex:read"), "tools/call", map[string]any{"name": "resolve_prop", "arguments": map[string]any{"prop_id": prop.ID, "resolution": true}})
		wantResponse(t, resolve, 403, scopeBody, "WWW-Authenticate", scopeChallengeW)
		var props, resolutions int
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM props WHERE text = 'A read-only attempt here'`).Scan(&props)
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM resolutions WHERE prop_id = $1`, prop.ID).Scan(&resolutions)
		if props != 0 || resolutions != 0 {
			t.Errorf("written anyway: %d props, %d resolutions", props, resolutions)
		}
	})
}

func categoryName(t *testing.T, w *toolWorld) string {
	t.Helper()
	var name string
	if err := w.env.DB.Owner.QueryRow(ctx, `SELECT name FROM categories WHERE id = $1`, testdb.DefaultCategoryID).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func choiceOptionIDs(t *testing.T, w *toolWorld, propID int64) []int64 {
	t.Helper()
	rows, err := w.env.DB.Owner.Query(ctx, `SELECT id FROM prop_options WHERE prop_id = $1 ORDER BY position`, propID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// Every tool end to end through the server, for a reader who has every shape
// of row (mcp-server.integration.test.ts).
func TestTheServersToolsEndToEnd(t *testing.T) {
	w := newToolWorld(t)
	d := w.env.DB
	u := d.CreateUser(t, testdb.UserOpts{})
	d.SetFeatureFlag(t, "personal-props", &u.ID, true)
	priv := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, priv.ID, u.ID, testdb.RoleForecaster)
	due, resolveBy := time.Now().Add(7*day), time.Now().Add(30*day)
	privProp := d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{ForecastsDueDate: &due, ResolutionDueDate: &resolveBy})
	d.CreateForecast(t, u.ID, privProp.ID, 0.4)
	season := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsOpenDate: time.Now().Add(-30 * day), ForecastsCloseDate: time.Now().Add(-7 * day), EndDate: time.Now().Add(30 * day)})
	choiceProp, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, testdb.PropOpts{CompetitionID: &season.ID})
	d.CreateChoiceResolution(t, choiceProp.ID, []testdb.OptionOutcome{{OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID, Outcome: false}}, testdb.ResolutionOpts{})
	personal := d.CreatePersonalProp(t, u.ID, testdb.PropOpts{})

	t.Run("list_competitions returns a private competition", func(t *testing.T) {
		var out competitionsOutput
		w.data(w.call(u, bothScopes, "list_competitions", nil), &out)
		statuses := map[int64]string{}
		for _, c := range out.Competitions {
			statuses[c.ID] = c.Status
		}
		if statuses[priv.ID] != "private" || statuses[season.ID] != "forecasts-closed" {
			t.Errorf("statuses = %v", statuses)
		}
	})
	t.Run("list_categories returns data", func(t *testing.T) {
		var out categoriesOutput
		w.data(w.call(u, bothScopes, "list_categories", nil), &out)
	})
	t.Run("list_props returns every kind of prop", func(t *testing.T) {
		var out propsOutput
		w.data(w.call(u, bothScopes, "list_props", map[string]any{"limit": 200}), &out)
		for _, id := range []int64{privProp.ID, choiceProp.ID, personal.ID} {
			if !contains(propIDs(out), id) {
				t.Errorf("%d missing from %v", id, propIDs(out))
			}
		}
	})
	t.Run("get_prop returns a resolved choice prop and a forecasted binary one", func(t *testing.T) {
		var choice, binary propDetail
		w.data(w.call(u, bothScopes, "get_prop", map[string]any{"prop_id": choiceProp.ID}), &choice)
		w.data(w.call(u, bothScopes, "get_prop", map[string]any{"prop_id": privProp.ID}), &binary)
		if choice.Status != "resolved" || binary.YourForecast == nil || *binary.YourForecast != 0.4 {
			t.Errorf("choice %+v, binary %+v", choice, binary)
		}
	})
	t.Run("create_prop then resolve_prop on a personal prop", func(t *testing.T) {
		var created, resolved propDetail
		w.data(w.call(u, bothScopes, "create_prop", map[string]any{
			"text": "Will this end-to-end test pass?", "personal": true,
			"forecasts_due_date": time.Now().Add(7 * day).Format(time.RFC3339), "resolution_due_date": time.Now().Add(30 * day).Format(time.RFC3339),
		}), &created)
		w.data(w.call(u, bothScopes, "resolve_prop", map[string]any{"prop_id": created.ID, "resolution": true}), &resolved)
		if resolved.Resolution == nil || !*resolved.Resolution {
			t.Errorf("%+v", resolved)
		}
	})
}

func TestListSuggestedPropsEndToEnd(t *testing.T) {
	w := newToolWorld(t)
	d := w.env.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	suggester := d.CreateUser(t, testdb.UserOpts{})
	notes := "Settle it by the official count."

	t.Run("shows a site admin the undecided queue by default", func(t *testing.T) {
		pending := d.CreateSuggestedProp(t, suggester.ID, testdb.SuggestedPropOpts{Notes: &notes})
		accepted := d.CreateSuggestedProp(t, suggester.ID, testdb.SuggestedPropOpts{Status: "accepted", DecidedBy: &admin.ID})
		r := w.call(admin, "haruspex:read", "list_suggested_props", nil)
		var out suggestionsOutput
		w.data(r, &out)
		var mine *Suggestion
		for i := range out.Suggestions {
			if out.Suggestions[i].ID == accepted.ID {
				t.Error("an accepted suggestion is in the default list")
			}
			if out.Suggestions[i].ID == pending.ID {
				mine = &out.Suggestions[i]
			}
		}
		if mine == nil || mine.Status != "undecided" || mine.SuggestedBy != (SuggestedBy{ID: suggester.ID, Name: suggester.Name, Email: suggester.Email}) ||
			mine.Notes == nil || *mine.Notes != notes || mine.DecidedAt != nil || mine.DecidedBy != nil || mine.Text != pending.Prop {
			t.Errorf("pending = %+v", mine)
		}
		if _, err := time.Parse(isoFormat, mine.SuggestedAt); err != nil {
			t.Errorf("suggested_at = %q", mine.SuggestedAt)
		}
		wantText(t, r.texts()[0], fmt.Sprintf("%d undecided suggestion(s)", len(out.Suggestions)))
	})
	t.Run("shows decided ones, with who decided, when asked", func(t *testing.T) {
		rejected := d.CreateSuggestedProp(t, suggester.ID, testdb.SuggestedPropOpts{Status: "rejected", DecidedBy: &admin.ID})
		r := w.call(admin, "haruspex:read", "list_suggested_props", map[string]any{"status": "all", "limit": 200})
		var out suggestionsOutput
		w.data(r, &out)
		for _, s := range out.Suggestions {
			if s.ID == rejected.ID {
				if s.Status != "rejected" || s.DecidedBy == nil || *s.DecidedBy != admin.Name || s.DecidedAt == nil {
					t.Errorf("rejected = %+v", s)
				}
				wantText(t, r.texts()[0], fmt.Sprintf("%d suggestion(s)", len(out.Suggestions)))
				return
			}
		}
		t.Error("not listed")
	})
	t.Run("newest first, cut to the limit, with the total", func(t *testing.T) {
		r := w.call(admin, "haruspex:read", "list_suggested_props", map[string]any{"status": "all", "limit": 1})
		var out suggestionsOutput
		w.data(r, &out)
		if len(out.Suggestions) != 1 || !out.Truncated {
			t.Fatalf("%+v", out)
		}
		var total, newest int64
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM suggested_props`).Scan(&total)
		_ = d.Owner.QueryRow(ctx, `SELECT id FROM suggested_props ORDER BY date_trunc('milliseconds', created_at) DESC, id DESC LIMIT 1`).Scan(&newest)
		if out.Suggestions[0].ID != newest {
			t.Errorf("first = %d, want %d", out.Suggestions[0].ID, newest)
		}
		wantText(t, r.texts()[0], fmt.Sprintf("1 suggestion(s) of %d", total))
	})
	t.Run("is not offered to anyone but a site admin", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		r := w.call(member, "haruspex:read", "list_suggested_props", nil)
		if r.rpcError != "Tool list_suggested_props not found" {
			t.Errorf("reply = %+v", r)
		}
	})
	t.Run("the operation refuses a non-admin as well, and the tool shows its words", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		caller := opstest.BearerCaller(member, "haruspex:read")
		_, err := SuggestionsFrom(w.env.Svc)(ctx, caller)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can view suggested props")
		// Even were the tool reached (it is never registered for them), the
		// non-admin would get the old core's refusal as a tool error.
		h := New(Options{Ops: w.env.Svc, Suggestions: SuggestionsFrom(w.env.Svc), Now: w.env.Clock.Now})
		res := callDirect(t, h, caller, "list_suggested_props", map[string]any{}, "haruspex:read")
		if !res.IsError || !reflect.DeepEqual(resultTexts(res), []string{"Only admins can view suggested props"}) {
			t.Errorf("result = %v %q", res.IsError, resultTexts(res))
		}
	})
	t.Run("the adapter maps every column of the real row", func(t *testing.T) {
		decided := d.CreateSuggestedProp(t, suggester.ID, testdb.SuggestedPropOpts{Notes: &notes, Status: "accepted", DecidedBy: &admin.ID})
		got, err := SuggestionsFrom(w.env.Svc)(ctx, opstest.BearerCaller(admin, "haruspex:read"))
		if err != nil {
			t.Fatal(err)
		}
		var createdAt, decidedAt time.Time
		if err := d.Owner.QueryRow(ctx, `SELECT created_at, decided_at FROM suggested_props WHERE id = $1`, decided.ID).Scan(&createdAt, &decidedAt); err != nil {
			t.Fatal(err)
		}
		want := Suggestion{
			ID: decided.ID, Text: decided.Prop, Notes: &notes,
			SuggestedBy: SuggestedBy{ID: suggester.ID, Name: suggester.Name, Email: suggester.Email},
			SuggestedAt: createdAt.UTC().Format(isoFormat), Status: "accepted",
			DecidedAt: ptrTo(decidedAt.UTC().Format(isoFormat)), DecidedBy: &admin.Name,
		}
		for _, s := range got {
			if s.ID == decided.ID {
				if !reflect.DeepEqual(s, want) {
					t.Errorf("got  %+v\nwant %+v", s, want)
				}
				return
			}
		}
		t.Error("not returned")
	})
}

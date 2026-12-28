package api_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The generated web/src/api/types.gen.ts is only as true as the Go struct
// tags it is generated from. This file checks those tags against what the
// real handlers put on the wire: for every registered response type, a real
// response (through httptest, on opstest's database) is decoded and its
// member names must be exactly the ones the generator declares for that
// type: every required member present, an optional one allowed to be
// absent, nothing else. Members whose value is itself a registered struct
// (directly, or in a list) are checked the same way, all the way down.
//
// It also reads types.gen.ts and checks it declares those same members, so
// the chain wire = struct tags = TypeScript is closed in one place (the
// generator's own -check and its TestCommittedFileIsCurrent close the last
// link the other way).

// shape is what the generator declares for a registered struct: its members,
// which of them may be absent, and which hold another registered struct.
type shape struct {
	optional map[string]bool         // every member; true when it may be absent
	nested   map[string]reflect.Type // member -> the registered struct it holds
}

// registered maps every registered type to its TypeScript name.
func registered() map[reflect.Type]string {
	out := map[reflect.Type]string{}
	for _, wt := range ops.WireTypes() {
		out[wt.Type] = wt.Name
	}
	return out
}

// shapeOf reads t's members by the generator's rules (render and member in
// cmd/gentypes/gen.go): the json name, or the Go name; "-" and unexported
// fields left out; an untagged embedded struct's members flattened (it is
// "extends"); optional when the json tag says omitempty and the ts tag does
// not say required.
func shapeOf(t reflect.Type, reg map[reflect.Type]string) shape {
	s := shape{optional: map[string]bool{}, nested: map[string]reflect.Type{}}
	for i := range t.NumField() {
		f := t.Field(i)
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous && !tagged && f.Type.Kind() == reflect.Struct {
			inner := shapeOf(f.Type, reg)
			for k, v := range inner.optional {
				s.optional[k] = v
			}
			for k, v := range inner.nested {
				s.nested[k] = v
			}
			continue
		}
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		omitempty := slices.Contains(strings.Split(options, ","), "omitempty")
		required := slices.Contains(strings.Split(f.Tag.Get("ts"), ","), "required")
		s.optional[name] = omitempty && !required
		v := f.Type
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Slice {
			v = v.Elem()
		}
		if _, ok := reg[v]; ok && v.Kind() == reflect.Struct {
			s.nested[name] = v
		}
	}
	return s
}

// wireChecker checks decoded JSON against the declared shapes and remembers
// which types it has seen with a real (non-null) object.
type wireChecker struct {
	t    *testing.T
	reg  map[reflect.Type]string
	seen map[string]bool
}

func newWireChecker(t *testing.T) *wireChecker {
	return &wireChecker{t: t, reg: registered(), seen: map[string]bool{}}
}

// value checks one decoded JSON value that should be a typ object.
func (c *wireChecker) value(where string, typ reflect.Type, v any) {
	c.t.Helper()
	name := c.reg[typ]
	obj, ok := v.(map[string]any)
	if !ok {
		c.t.Errorf("%s: want a %s object, got %T %v", where, name, v, v)
		return
	}
	c.seen[name] = true
	s := shapeOf(typ, c.reg)
	var missing, unknown []string
	for m, optional := range s.optional {
		if _, present := obj[m]; !present && !optional {
			missing = append(missing, m)
		}
	}
	for k := range obj {
		if _, declared := s.optional[k]; !declared {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(unknown)
	if len(missing) > 0 || len(unknown) > 0 {
		c.t.Errorf("%s (%s): missing required %v, not declared %v; on the wire: %v", where, name, missing, unknown, keysOf(obj))
	}
	for m, nt := range s.nested {
		switch nv := obj[m].(type) {
		case nil: // null, or an absent optional member: nothing inside
		case []any:
			for i, item := range nv {
				if item != nil {
					c.value(fmt.Sprintf("%s.%s[%d]", where, m, i), nt, item)
				}
			}
		default:
			c.value(where+"."+m, nt, nv)
		}
	}
}

// body checks a 200 response whose body is one typ object (list false) or a
// non-empty array of them (list true; an empty list would prove nothing).
func (c *wireChecker) body(where string, rec *httptest.ResponseRecorder, zero any, list bool) {
	c.t.Helper()
	typ := reflect.TypeOf(zero)
	if rec.Code != http.StatusOK {
		c.t.Errorf("%s: got %d %s", where, rec.Code, rec.Body.String())
		return
	}
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		c.t.Errorf("%s: body is not JSON: %s", where, rec.Body.String())
		return
	}
	if !list {
		c.value(where, typ, v)
		return
	}
	items, ok := v.([]any)
	if !ok || len(items) == 0 {
		c.t.Errorf("%s: want a non-empty array of %s, got %s", where, c.reg[typ], rec.Body.String())
		return
	}
	for i, item := range items {
		c.value(fmt.Sprintf("%s[%d]", where, i), typ, item)
	}
}

// errorBody checks a non-2xx response's envelope.
func (c *wireChecker) errorBody(where string, rec *httptest.ResponseRecorder, status int) map[string]any {
	c.t.Helper()
	var v map[string]any
	if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		c.t.Errorf("%s: got %d %s, want %d with the envelope", where, rec.Code, rec.Body.String(), status)
		return nil
	}
	c.value(where, reflect.TypeOf(ops.ErrorResponse{}), v)
	inner, _ := v["error"].(map[string]any)
	return inner
}

// requestTypes are the registered types that are only ever request bodies,
// so no response shows them. Every other registered struct must be seen.
var requestTypes = []string{
	"BenchmarkCreate", "BenchmarkUpdate", "BenchmarkBatch", "BenchmarkPrediction", "BenchmarkInputOption",
	"CompetitionCreate", "CompetitionUpdate", "MemberAdd", "MemberRoleUpdate",
	"PropCreate", "PropUpdate", "PropOptionsUpdate", "PropOptionLabel",
	"ForecastCreate", "ForecastUpdate", "ChoiceForecastSave", "OptionProbability",
	"ResolveRequest", "OptionOutcome",
	"UserActiveUpdate", "UserTestUpdate", "UserUpdate",
	"SuggestedPropCreate", "SuggestedPropStatusUpdate",
	"FeatureFlagCreate", "FeatureFlagUpdate",
	"NotificationPreferenceUpdate",
	"AnnouncementSend", "ManualEmailSend",
	"ImpersonationStart",
}

func TestResponsesHaveExactlyTheGeneratedMembers(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	c := newWireChecker(t)
	w := newScoresWorld(t, h) // two settled props (one a choice) in the private competition, forecast
	priv := "/competitions/" + id(w.private.ID)

	// More to read: an open prop of each kind, a void, a decided
	// suggestion, flags, a stored preference.
	open := w.privateProp(t, h)
	untouched := w.privateProp(t, h)
	openChoice, oc := w.privateChoice(t, h, testdb.KindAnyOf)
	voided := w.privateProp(t, h)
	d.CreateForecast(t, w.forecaster.ID, voided.ID, 0.3)
	d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
	notes := "Some notes"
	suggestion := d.CreateSuggestedProp(t, w.outsider.ID, testdb.SuggestedPropOpts{Notes: &notes, Status: "accepted", DecidedBy: &w.siteAdmin.ID})
	d.CreateSuggestedProp(t, w.forecaster.ID, testdb.SuggestedPropOpts{})
	d.SetFeatureFlag(t, "personal-props", nil, false)
	d.SetFeatureFlag(t, "personal-props", &w.forecaster.ID, true)
	d.SetNotificationPreference(t, w.forecaster.ID, string(notify.PropAdded), false)

	fc, ad, sa := session(w.forecaster), session(w.admin), session(w.siteAdmin)

	t.Run("competitions (E1, E2, E3)", func(t *testing.T) {
		c.body("E1", h.do(fc, "GET", "/competitions", ""), ops.CompetitionWithRole{}, true)
		c.body("E2", h.do(ad, "GET", "/competitions/writable", ""), ops.Competition{}, true)
		c.body("E3", h.do(fc, "GET", priv, ""), ops.Competition{}, false)
	})

	t.Run("benchmark with choice probabilities", func(t *testing.T) {
		path := priv + "/benchmarks"
		body := fmt.Sprintf(`{"name":"Baseline","forecasts":[{"prop_id":%d,"probabilities":[{"option_id":%d,"probability":0.1},{"option_id":%d,"probability":0.2},{"option_id":%d,"probability":0.3}]}]}`, openChoice.ID, oc[0].ID, oc[1].ID, oc[2].ID)
		c.body("create benchmark", h.do(ad, "POST", path, body), ops.IdResponse{}, false)
		c.body("manage benchmarks", h.do(ad, "GET", path+"?manage=true", ""), ops.Benchmark{}, true)
	})
	t.Run("members (E7 to E11)", func(t *testing.T) {
		c.body("E7", h.do(ad, "GET", priv+"/members", ""), ops.VCompetitionMember{}, true)
		c.body("E8", h.do(fc, "GET", priv+"/role", ""), ops.RoleResponse{}, false)
		c.body("E9", h.do(fc, "GET", priv+"/member-count", ""), ops.CountResponse{}, false)
		c.body("E10", h.do(ad, "GET", priv+"/eligible-members", ""), ops.EligibleMember{}, true)
		c.body("E11", h.do(ad, "POST", priv+"/members", fmt.Sprintf(`{"user_id":%d,"role":"forecaster"}`, w.outsider.ID)),
			ops.CompetitionMember{}, false)
	})

	t.Run("props and their options (E14, E15, E16, E24, E25)", func(t *testing.T) {
		c.body("E14", h.do(fc, "GET", "/props?competition_id="+id(w.private.ID), ""), ops.VProp{}, true)
		c.body("E15 choice, settled", h.do(fc, "GET", "/props/"+id(w.choice.ID), ""), ops.PropWithOptions{}, false)
		c.body("E15 choice, open", h.do(fc, "GET", "/props/"+id(openChoice.ID), ""), ops.PropWithOptions{}, false)
		c.body("E15 binary", h.do(fc, "GET", "/props/"+id(w.binary.ID), ""), ops.PropWithOptions{}, false)
		c.body("E15 void", h.do(fc, "GET", "/props/"+id(voided.ID), ""), ops.PropWithOptions{}, false)
		c.body("E16", h.do(ad, "POST", "/props", fmt.Sprintf(`{"text":"A brand new proposition","competition_id":%d}`, w.private.ID)),
			ops.PropCreated{}, false)
		c.body("E24", h.do(fc, "GET", priv+"/unforecasted-props?user_id="+id(w.forecaster.ID), ""), ops.VProp{}, true)
		c.body("E25", h.do(fc, "GET", "/props/with-forecasts?user_id="+id(w.forecaster.ID)+"&competition_id="+id(w.private.ID), ""),
			ops.PropWithUserForecast{}, true)
	})

	t.Run("forecasts (E20, E21, E23, E26)", func(t *testing.T) {
		c.body("E20", h.do(fc, "GET", "/forecasts?competition_id="+id(w.private.ID), ""), ops.VForecast{}, true)
		c.body("E21", h.do(fc, "POST", "/forecasts", fmt.Sprintf(`{"prop_id":%d,"forecast":0.4}`, open.ID)), ops.IdResponse{}, false)
		c.body("E23", h.do(fc, "PUT", "/props/"+id(openChoice.ID)+"/choice-forecast", fmt.Sprintf(
			`{"probabilities":[{"option_id":%d,"probability":0.5},{"option_id":%d,"probability":0.2},{"option_id":%d,"probability":0.9}]}`,
			oc[0].ID, oc[1].ID, oc[2].ID)), ops.IdResponse{}, false)
		c.body("E26", h.do(fc, "GET", "/forecasts/recently-resolved?user_id="+id(w.forecaster.ID), ""), ops.ForecastWithOptions{}, true)
	})

	t.Run("reads after a resolution and a void written through E27", func(t *testing.T) {
		wantNoContent(t, h.do(ad, "PUT", "/props/"+id(open.ID)+"/resolution", `{"resolution":true,"notes":"Settled"}`))
		wantNoContent(t, h.do(ad, "PUT", "/props/"+id(untouched.ID)+"/resolution", `{"voided":true}`))
		wantNoContent(t, h.do(ad, "PUT", "/props/"+id(openChoice.ID)+"/resolution", fmt.Sprintf(
			`{"outcomes":[{"option_id":%d,"outcome":true},{"option_id":%d,"outcome":false},{"option_id":%d,"outcome":true}]}`,
			oc[0].ID, oc[1].ID, oc[2].ID)))
		for _, p := range []testdb.Prop{open, untouched, openChoice} {
			c.body("E15 after E27", h.do(fc, "GET", "/props/"+id(p.ID), ""), ops.PropWithOptions{}, false)
		}
		c.body("E14 after E27", h.do(fc, "GET", "/props?competition_id="+id(w.private.ID), ""), ops.VProp{}, true)
		c.body("E20 after E27", h.do(fc, "GET", "/forecasts?prop_id="+id(open.ID), ""), ops.VForecast{}, true)
		c.body("E25 after E27", h.do(fc, "GET", "/props/with-forecasts?user_id="+id(w.forecaster.ID)+"&competition_id="+id(w.private.ID), ""),
			ops.PropWithUserForecast{}, true)
		c.body("E26 after E27", h.do(fc, "GET", "/forecasts/recently-resolved?user_id="+id(w.forecaster.ID), ""), ops.ForecastWithOptions{}, true)
	})

	t.Run("categories (E30)", func(t *testing.T) {
		c.body("E30", h.do(fc, "GET", "/categories", ""), ops.Category{}, true)
	})

	t.Run("scores (E46, E47)", func(t *testing.T) {
		c.body("E46", h.do(fc, "GET", priv+"/scores", ""), ops.CompetitionScore{}, false)
		c.body("E47", h.do(fc, "GET", priv+"/scores/users/"+id(w.forecaster.ID), ""), ops.UserScoreBreakdown{}, false)
	})

	t.Run("users and admin stats (E31, E32, E33, E35, E57)", func(t *testing.T) {
		c.body("E31", h.do(sa, "GET", "/users", ""), ops.VUser{}, true)
		c.body("E32", h.do(sa, "GET", "/users/"+id(w.forecaster.ID), ""), ops.VUser{}, false)
		c.body("E33", h.do(sa, "PUT", "/users/"+id(w.outsider.ID)+"/active", `{"active":false}`), ops.VUser{}, false)
		c.body("E57", h.do(sa, "PUT", "/users/"+id(w.outsider.ID)+"/test", `{"is_test":true}`), ops.VUser{}, false)
		c.body("E35", h.do(sa, "GET", "/stats", ""), ops.AdminStats{}, false)
	})

	t.Run("suggested props (E36, E37)", func(t *testing.T) {
		c.body("E36", h.do(sa, "GET", "/suggested-props", ""), ops.VSuggestedProp{}, true)
		c.body("E37", h.do(sa, "GET", "/suggested-props/"+id(suggestion.ID), ""), ops.VSuggestedProp{}, false)
	})

	t.Run("feature flags (E40, E41, E42)", func(t *testing.T) {
		c.body("E40", h.do(fc, "GET", "/me/feature-flags/personal-props", ""), ops.EnabledResponse{}, false)
		c.body("E41", h.do(sa, "GET", "/feature-flags", ""), ops.VFeatureFlag{}, true)
		c.body("E42", h.do(sa, "POST", "/feature-flags", `{"name":"wire-check","enabled":true}`), ops.IdResponse{}, false)
	})

	t.Run("notification preferences (E44)", func(t *testing.T) {
		c.body("E44", h.do(fc, "GET", "/me/notification-preferences", ""), ops.NotificationPreferences{}, false)
	})

	t.Run("announcements and email (E48, E49, E50)", func(t *testing.T) {
		c.body("E48", h.do(sa, "GET", "/announcements/audience-size", ""), ops.CountResponse{}, false)
		c.body("E49", h.do(sa, "POST", "/announcements", `{"subject":"Hello there","body":"Some **news**.","test":true}`),
			ops.AnnouncementResult{}, false)
		c.body("E50", h.do(sa, "POST", "/users/"+id(w.forecaster.ID)+"/email", `{"subject":"Hello there","body":"A note."}`),
			ops.ManualEmailResult{}, false)
	})

	t.Run("the error envelope, with and without fields", func(t *testing.T) {
		withFields := c.errorBody("E16 field errors", h.do(ad, "POST", "/props", `{"text":"short"}`), http.StatusBadRequest)
		if _, ok := withFields["fields"]; !ok {
			t.Errorf("E16's field errors carry no fields: %v", withFields)
		}
		without := c.errorBody("E3 unknown", h.do(fc, "GET", "/competitions/2147483000", ""), http.StatusNotFound)
		if _, ok := without["fields"]; ok {
			t.Errorf("a plain error carries fields: %v", without)
		}
	})

	t.Run("session and shell (E51, E55, E56)", func(t *testing.T) {
		sw := newSessionWorld(t)
		reader := sw.users.Add(ops.User{Name: "Reader", Email: "reader@example.com"})
		c.body("E51 anonymous", sw.do(nil, "GET", "/api/v1/me", ""), ops.Me{}, false)
		c.body("E51", sw.do(&ops.Caller{User: reader}, "GET", "/api/v1/me", ""), ops.Me{}, false)
		c.body("E55", sw.do(nil, "GET", "/api/v1/config", ""), ops.AppConfig{}, false)
		token, err := notify.NewSigner(opstest.JWTSecret).Sign(reader.ID, notify.Announcement)
		if err != nil {
			t.Fatal(err)
		}
		c.body("E56", sw.do(nil, "GET", "/api/v1/unsubscribe-preview?t="+url.QueryEscape(token), ""), ops.UnsubscribePreview{}, false)
	})

	// Every registered struct that a response can carry was seen at least
	// once with a real object, so a new response type cannot go unchecked.
	for _, wt := range ops.WireTypes() {
		if wt.Type.Kind() != reflect.Struct || slices.Contains(requestTypes, wt.Name) {
			continue
		}
		if !c.seen[wt.Name] {
			t.Errorf("no response checked here carried a %s object; add an endpoint that returns one", wt.Name)
		}
	}
}

// The generated TypeScript declares, for every registered struct, exactly
// the members shapeOf reads from the Go tags, with the same optionality.
func TestGeneratedTypeScriptDeclaresTheTaggedMembers(t *testing.T) {
	path := filepath.Join("..", "..", "..", "web", "src", "api", "types.gen.ts")
	src, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skipf("%s is not here (api checked out alone)", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	declared := parseInterfaces(t, src)
	reg := registered()
	for typ, name := range reg {
		if typ.Kind() != reflect.Struct {
			continue
		}
		ts, ok := declared.members(name)
		if !ok {
			t.Errorf("%s is not declared in %s", name, path)
			continue
		}
		if want := shapeOf(typ, reg).optional; !maps.Equal(ts, want) {
			t.Errorf("%s: types.gen.ts declares %v, the Go tags say %v (name: optional?); regenerate with `make types`", name, ts, want)
		}
	}
}

// tsInterfaces is what parseInterfaces read: each interface's own members
// (name: optional?) and what it extends.
type tsInterfaces map[string]struct {
	own     map[string]bool
	extends []string
}

// members flattens name's members with those it extends.
func (d tsInterfaces) members(name string) (map[string]bool, bool) {
	decl, ok := d[name]
	if !ok {
		return nil, false
	}
	out := map[string]bool{}
	for _, base := range decl.extends {
		inherited, ok := d.members(base)
		if !ok {
			return nil, false
		}
		for k, v := range inherited {
			out[k] = v
		}
	}
	for k, v := range decl.own {
		out[k] = v
	}
	return out, true
}

var (
	tsInterfaceHead = regexp.MustCompile(`^export interface (\w+)(?: extends ([\w, ]+))? \{$`)
	tsMember        = regexp.MustCompile(`^  ("[^"]+"|[A-Za-z_$][\w$]*)(\??): .+;$`)
)

// parseInterfaces reads the interfaces of the generated file, which has one
// member per line and no nesting: enough for gentypes' own output, not for
// TypeScript at large.
func parseInterfaces(t *testing.T, src []byte) tsInterfaces {
	t.Helper()
	out := tsInterfaces{}
	var current string
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		line := sc.Text()
		if m := tsInterfaceHead.FindStringSubmatch(line); m != nil {
			current = m[1]
			entry := out[current]
			entry.own = map[string]bool{}
			if m[2] != "" {
				for _, base := range strings.Split(m[2], ",") {
					entry.extends = append(entry.extends, strings.TrimSpace(base))
				}
			}
			out[current] = entry
			continue
		}
		if current == "" {
			continue
		}
		if line == "}" {
			current = ""
			continue
		}
		if m := tsMember.FindStringSubmatch(line); m != nil {
			name := m[1]
			if unquoted, err := strconv.Unquote(name); err == nil {
				name = unquoted
			}
			out[current].own[name] = m[2] == "?"
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

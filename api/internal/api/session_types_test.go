package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
)

// The four session and shell types (Me, ImpersonationStart, AppConfig,
// UnsubscribePreview) are mirrored in ops/types_session.go for the type
// generator; auth and notify encode their own unexported structs. This test
// calls the real handlers and checks that what they read and write has
// exactly the mirrored types' JSON member names. No database: auth runs on
// its in-memory user store.

// jsonMembers lists a struct type's JSON member names, as encoding/json
// would write them (embedded structs flattened, "-" and unexported left out).
func jsonMembers(t reflect.Type) []string {
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous && !tagged && f.Type.Kind() == reflect.Struct {
			out = append(out, jsonMembers(f.Type)...)
			continue
		}
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func wantSameMembers(t *testing.T, what string, got map[string]any, mirror any) {
	t.Helper()
	want := jsonMembers(reflect.TypeOf(mirror))
	if have := keysOf(got); !slices.Equal(have, want) {
		t.Errorf("%s: the handler writes %v, the mirror declares %v", what, have, want)
	}
}

type sessionWorld struct {
	mux   *http.ServeMux
	users *auth.MemoryUserStore
}

func newSessionWorld(t *testing.T) sessionWorld {
	t.Helper()
	users := auth.NewMemoryUserStore()
	cfg := config.Config{
		Env: "staging", IDPPublicURL: "https://identity.test", AppBaseURL: opstest.BaseURL,
		JWTSecret: opstest.JWTSecret, IDPAudience: "ethanswan:haruspex",
	}
	svc := auth.New(auth.Options{Config: cfg, Users: users})
	t.Cleanup(svc.Wait)
	mux := http.NewServeMux()
	svc.Register(mux)
	notify.NewHandlers(notify.NewSigner(opstest.JWTSecret), notify.NewPreferences(&notify.MemStore{}), opstest.BaseURL, nil).Register(mux)
	return sessionWorld{mux: mux, users: users}
}

func (w sessionWorld) do(caller *ops.Caller, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(httpx.WithCaller(req.Context(), caller))
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req)
	return rec
}

func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	return out
}

func TestSessionTypeMirrorsMatchTheRealHandlers(t *testing.T) {
	w := newSessionWorld(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	admin := w.users.Add(ops.User{Name: "Admin", Email: "admin@example.com", IsAdmin: true, CreatedAt: now, UpdatedAt: now})
	sub := "11111111-2222-3333-4444-555555555555"
	reader := w.users.Add(ops.User{Name: "Reader", Email: "reader@example.com", CreatedAt: now, UpdatedAt: now, IDPUserID: &sub})

	t.Run("Me (E51), anonymous and signed in; its user is a VUser", func(t *testing.T) {
		anon := decodeObject(t, w.do(nil, "GET", "/api/v1/me", ""))
		wantSameMembers(t, "E51 anonymous", anon, ops.Me{})
		if anon["user"] != nil || anon["impersonating"] != false {
			t.Errorf("anonymous me = %v", anon)
		}
		me := decodeObject(t, w.do(&ops.Caller{User: reader}, "GET", "/api/v1/me", ""))
		wantSameMembers(t, "E51", me, ops.Me{})
		user, ok := me["user"].(map[string]any)
		if !ok {
			t.Fatalf("me.user = %v", me["user"])
		}
		wantSameMembers(t, "E51 user", user, ops.VUser{})
		// And E31's VUser, which ops writes itself, has the same members.
		if got := jsonMembers(reflect.TypeOf(ops.VUser{})); !slices.Equal(got, keysOf(user)) {
			t.Errorf("ops.VUser = %v, auth's user = %v", got, keysOf(user))
		}
	})

	t.Run("AppConfig (E55)", func(t *testing.T) {
		cfg := decodeObject(t, w.do(nil, "GET", "/api/v1/config", ""))
		wantSameMembers(t, "E55", cfg, ops.AppConfig{})
		if cfg["environment"] != "staging" || cfg["idp_public_url"] != "https://identity.test" || cfg["mcp_url"] != opstest.BaseURL+"/mcp" {
			t.Errorf("config = %v", cfg)
		}
	})

	t.Run("ImpersonationStart (E52): the handler reads the mirrored member and requires it", func(t *testing.T) {
		body, err := json.Marshal(ops.ImpersonationStart{UserID: 2147483000})
		if err != nil {
			t.Fatal(err)
		}
		if members := jsonMembers(reflect.TypeOf(ops.ImpersonationStart{})); !slices.Equal(members, []string{"user_id"}) {
			t.Fatalf("mirror members = %v", members)
		}
		// Read: an unknown id gets past the body check to the lookup.
		wantError(t, w.do(&ops.Caller{User: admin}, "POST", "/api/v1/impersonation", string(body)), 404, "NOT_FOUND", "User not found")
		// Required: without it the body is refused.
		wantError(t, w.do(&ops.Caller{User: admin}, "POST", "/api/v1/impersonation", `{"userId":2147483000}`), 400, "VALIDATION_ERROR", "Invalid request body")
		// And a real target is impersonated.
		body, _ = json.Marshal(ops.ImpersonationStart{UserID: reader.ID})
		if rec := w.do(&ops.Caller{User: admin}, "POST", "/api/v1/impersonation", string(body)); rec.Code != http.StatusNoContent {
			t.Errorf("impersonating the reader: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("UnsubscribePreview (E56)", func(t *testing.T) {
		token, err := notify.NewSigner(opstest.JWTSecret).Sign(reader.ID, notify.PropAdded)
		if err != nil {
			t.Fatal(err)
		}
		preview := decodeObject(t, w.do(nil, "GET", "/api/v1/unsubscribe-preview?t="+url.QueryEscape(token), ""))
		wantSameMembers(t, "E56", preview, ops.UnsubscribePreview{})
		if typ, _ := preview["type"].(string); !slices.Contains(ops.OptionalNotificationType("").Values(), typ) || typ != "competition.prop_added" {
			t.Errorf("type = %v, want an OptionalNotificationType", preview["type"])
		}
	})
}

// Every type of API.md section 3 is registered for the generator: the 83
// names below are the contract's, in its order.
func TestEveryContractTypeIsRegistered(t *testing.T) {
	contract := []string{
		// 3.1
		"ErrorCode", "PropKind", "CompetitionRole", "SuggestedPropStatus", "OptionalNotificationType", "SeasonState", "ErrorResponse", "ErrorBody",
		// 3.2
		"IdResponse", "CountResponse", "RoleResponse", "EnabledResponse", "PropCreated",
		// 3.3
		"Competition", "CompetitionWithRole", "CompetitionCreate", "CompetitionUpdate", "CompetitionMember", "VCompetitionMember",
		"EligibleMember", "MemberAdd", "MemberRoleUpdate",
		// 3.4
		"VProp", "PropOptionSummary", "PropWithOptions", "PropWithUserForecast", "PropCreate", "PropUpdate", "PropOptionLabel", "PropOptionsUpdate",
		// 3.5
		"VForecast", "ForecastWithOptions", "ForecastCreate", "ForecastUpdate", "OptionProbability", "ChoiceForecastSave",
		// 3.6
		"OptionOutcome", "ResolveRequest",
		// 3.7
		"Category",
		// 3.8
		"VUser", "UserActiveUpdate", "UserTestUpdate", "UserUpdate", "AdminStats", "UserCounts", "ForecastCounts", "PropCounts", "CompetitionsStats",
		"CompetitionStats", "SuggestionCounts", "NotificationOptOut", "ActiveUserStats", "PeriodCount",
		// 3.9
		"VSuggestedProp", "SuggestedPropCreate", "SuggestedPropStatusUpdate",
		// 3.10
		"VFeatureFlag", "FeatureFlagCreate", "FeatureFlagUpdate",
		// 3.11
		"NotificationPreferences", "NotificationPreferenceUpdate",
		// 3.12
		"CompetitionScore", "UserScore", "UserCategoryScore", "UserScoreBreakdown", "UserForecastScore", "ScoredOption",
		// 3.13
		"AnnouncementSend", "AnnouncementResult", "ManualEmailSend", "ManualEmailResult",
		// 3.14
		"Me", "ImpersonationStart", "AppConfig", "UnsubscribePreview",
		// 3.15
		"Benchmark", "BenchmarkEntry", "BenchmarkOption", "BenchmarkCreate", "BenchmarkUpdate", "BenchmarkBatch", "BenchmarkPrediction", "BenchmarkInputOption",
	}
	if len(contract) != 83 {
		t.Fatalf("the list has %d names, the contract 83", len(contract))
	}
	registered := map[string]bool{}
	for _, wt := range ops.WireTypes() {
		registered[wt.Name] = true
	}
	for _, name := range contract {
		if !registered[name] {
			t.Errorf("%s is not registered", name)
		}
	}
	for name := range registered {
		if !slices.Contains(contract, name) {
			t.Errorf("%s is registered but not in the contract", name)
		}
	}
}

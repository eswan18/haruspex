package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Bearer callers on the prop, forecast and resolution endpoints: the scope
// each method needs, and the member view on the reads that have one (E14,
// E15) and on E27's read-before-write.

func TestBearerScopeBackstopPropsForecastsResolutions(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	prop := w.privateProp(t, h)
	choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
	forecast := d.CreateForecast(t, w.admin.ID, prop.ID, 0.5)
	read := opstest.BearerCaller(w.admin, ops.ScopeRead)
	write := opstest.BearerCaller(w.admin, ops.ScopeWrite)
	const scope = "Insufficient scope"

	t.Run("a GET needs haruspex:read", func(t *testing.T) {
		gets := []string{"/props", "/props/" + id(prop.ID), "/forecasts", "/forecasts/recently-resolved?user_id=" + id(w.admin.ID),
			"/props/with-forecasts?user_id=" + id(w.admin.ID) + "&competition_id=" + id(w.private.ID),
			"/competitions/" + id(w.private.ID) + "/unforecasted-props?user_id=" + id(w.admin.ID)}
		for _, path := range gets {
			wantError(t, h.do(write, "GET", path, ""), 403, "UNAUTHORIZED", scope)
			if rec := h.do(read, "GET", path, ""); rec.Code != 200 {
				t.Errorf("GET %s with haruspex:read = %d %s", path, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("every other method needs haruspex:write, and a refused one writes nothing", func(t *testing.T) {
		createBody := fmt.Sprintf(`{"text":"Made with a bearer token","competition_id":%d}`, w.private.ID)
		probabilities := fmt.Sprintf(`{"probabilities":[{"option_id":%d,"probability":0.1},{"option_id":%d,"probability":0.2},{"option_id":%d,"probability":0.3}]}`,
			o[0].ID, o[1].ID, o[2].ID)
		labels := fmt.Sprintf(`{"options":[{"id":%d,"text":"X"},{"id":%d,"text":"Y"},{"id":%d,"text":"Z"}]}`, o[0].ID, o[1].ID, o[2].ID)
		other := w.privateProp(t, h)
		writes := []struct{ method, path, body string }{
			{"POST", "/props", createBody},
			{"PATCH", "/props/" + id(prop.ID), `{"notes":"by a read token"}`},
			{"DELETE", "/props/" + id(prop.ID), ""},
			{"PUT", "/props/" + id(choice.ID) + "/options", labels},
			{"POST", "/forecasts", fmt.Sprintf(`{"prop_id":%d,"forecast":0.5}`, other.ID)},
			{"PATCH", "/forecasts/" + id(forecast.ID), `{"forecast":0.9}`},
			{"PUT", "/props/" + id(choice.ID) + "/choice-forecast", probabilities},
			{"PUT", "/props/" + id(prop.ID) + "/resolution", `{"resolution":true}`},
			{"DELETE", "/props/" + id(prop.ID) + "/resolution", ""},
			{"DELETE", "/resolutions/1", ""},
		}
		for _, c := range writes {
			wantError(t, h.do(read, c.method, c.path, c.body), 403, "UNAUTHORIZED", scope)
		}
		if row := h.propRow(t, prop.ID); row == nil || row.Notes != nil {
			t.Errorf("prop = %+v", row)
		}
		if h.resolutionOf(t, prop.ID) != nil || *h.forecastRow(t, forecast.ID).Forecast != 0.5 {
			t.Error("a read-only token wrote something")
		}
		// The same requests with haruspex:write go through.
		object(t, h.do(write, "POST", "/props", createBody))
		wantNoContent(t, h.do(write, "PATCH", "/props/"+id(prop.ID), `{"notes":"by a write token"}`))
		wantNoContent(t, h.do(write, "PUT", "/props/"+id(choice.ID)+"/options", labels))
		object(t, h.do(write, "POST", "/forecasts", fmt.Sprintf(`{"prop_id":%d,"forecast":0.5}`, other.ID)))
		wantNoContent(t, h.do(write, "PATCH", "/forecasts/"+id(forecast.ID), `{"forecast":0.9}`))
		object(t, h.do(write, "PUT", "/props/"+id(choice.ID)+"/choice-forecast", probabilities))
		wantNoContent(t, h.do(write, "PUT", "/props/"+id(prop.ID)+"/resolution", `{"resolution":true}`))
		wantNoContent(t, h.do(write, "DELETE", "/props/"+id(prop.ID)+"/resolution", ""))
	})
}

func TestBearerMemberViewOfProps(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	private := w.privateProp(t, h)
	public := d.CreateCompetitionProp(t, w.public.ID, testdb.PropOpts{})
	someonesOwn := d.CreatePersonalProp(t, w.outsider.ID, testdb.PropOpts{})
	bearer := opstest.BearerCaller(w.siteAdmin, ops.ScopeRead, ops.ScopeWrite)

	t.Run("E14: a session site admin gets everything, their bearer token only what they are part of", func(t *testing.T) {
		asSession := array(t, h.do(session(w.siteAdmin), "GET", "/props", ""))
		asBearer := array(t, h.do(bearer, "GET", "/props", ""))
		for _, propID := range []int64{private.ID, public.ID, someonesOwn.ID} {
			if find(asSession, "prop_id", propID) == nil {
				t.Errorf("the session did not list prop %d", propID)
			}
		}
		if find(asBearer, "prop_id", public.ID) == nil || find(asBearer, "prop_id", private.ID) != nil || find(asBearer, "prop_id", someonesOwn.ID) != nil {
			t.Errorf("bearer list = %v", propIDs(asBearer))
		}
	})
	t.Run("E15: the same prop is null for the bearer token", func(t *testing.T) {
		object(t, h.do(session(w.siteAdmin), "GET", "/props/"+id(someonesOwn.ID), ""))
		wantNullBody(t, h.do(bearer, "GET", "/props/"+id(someonesOwn.ID), ""))
		wantNullBody(t, h.do(bearer, "GET", "/props/"+id(private.ID), ""))
		object(t, h.do(bearer, "GET", "/props/"+id(public.ID), ""))
	})
	t.Run("E27 reads in the member view before writing; E28 has no view", func(t *testing.T) {
		wantError(t, h.do(bearer, "PUT", "/props/"+id(someonesOwn.ID)+"/resolution", `{"resolution":true}`), 404, "NOT_FOUND", "Proposition not found")
		wantError(t, h.do(bearer, "PUT", "/props/"+id(private.ID)+"/resolution", `{"resolution":true}`), 404, "NOT_FOUND", "Proposition not found")
		if h.resolutionOf(t, someonesOwn.ID) != nil || h.resolutionOf(t, private.ID) != nil {
			t.Fatal("a bearer site admin resolved a prop outside their member view")
		}
		wantNoContent(t, h.do(bearer, "PUT", "/props/"+id(public.ID)+"/resolution", `{"resolution":true}`))
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", "/props/"+id(someonesOwn.ID)+"/resolution", `{"resolution":true}`))
		wantNoContent(t, h.do(bearer, "DELETE", "/props/"+id(someonesOwn.ID)+"/resolution", ""))
	})
	t.Run("the other reads have no view: a bearer site admin lists the private competition's forecasts", func(t *testing.T) {
		f := d.CreateForecast(t, w.forecaster.ID, private.ID, 0.5)
		if find(array(t, h.do(bearer, "GET", "/forecasts?prop_id="+id(private.ID), "")), "forecast_id", f.ID) == nil {
			t.Error("E20 was narrowed to the member view")
		}
	})
}

// The same through the real gate: the cross-site check and the
// authentication middleware in front of the handlers.
func TestBearerPropsThroughTheRealGate(t *testing.T) {
	g := newGate(t)
	d := g.env.DB
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	owner := d.CreateUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, private.ID, member.ID, testdb.RoleForecaster)
	due := time.Now().Add(24 * time.Hour)
	privateProp := d.CreateCompetitionProp(t, private.ID, testdb.PropOpts{ForecastsDueDate: &due})
	personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: &due})
	standalone := d.CreateProp(t, testdb.PropOpts{})
	read := "Bearer " + g.token(siteAdmin, "haruspex:read")
	write := "Bearer " + g.token(siteAdmin, "haruspex:write")
	resolved := func(propID int64) bool {
		var n int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM resolutions WHERE prop_id = $1`, propID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}

	t.Run("GET /props with a read token is the member view, even for a site admin", func(t *testing.T) {
		list := array(t, g.do("GET", "/props", read, ""))
		if find(list, "prop_id", standalone.ID) == nil || find(list, "prop_id", privateProp.ID) != nil || find(list, "prop_id", personal.ID) != nil {
			t.Errorf("list = %v", propIDs(list))
		}
		for _, p := range list {
			wantMembers(t, p, vPropMembers...)
		}
		wantNullBody(t, g.do("GET", "/props/"+id(personal.ID), read, ""))
	})
	t.Run("a member's read token lists their private competition's props", func(t *testing.T) {
		list := array(t, g.do("GET", "/props?competition_id="+id(private.ID), "Bearer "+g.token(member, "haruspex:read"), ""))
		if find(list, "prop_id", privateProp.ID) == nil {
			t.Errorf("list = %v", propIDs(list))
		}
	})
	t.Run("GET with a write-only token is refused by the gate", func(t *testing.T) {
		rec := g.do("GET", "/forecasts", write, "")
		wantError(t, rec, 403, "UNAUTHORIZED", "Insufficient scope")
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Error("no WWW-Authenticate challenge")
		}
	})
	t.Run("POST /forecasts with a read token is refused by the gate and writes nothing", func(t *testing.T) {
		rec := g.do("POST", "/forecasts", read, fmt.Sprintf(`{"prop_id":%d,"forecast":0.5}`, standalone.ID))
		wantError(t, rec, 403, "UNAUTHORIZED", "Insufficient scope")
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Error("no WWW-Authenticate challenge")
		}
		var n int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, standalone.ID).Scan(&n); err != nil || n != 0 {
			t.Errorf("forecasts written: %d (%v)", n, err)
		}
	})
	t.Run("PUT resolution with a read token is refused; with a write token it reads in the member view first", func(t *testing.T) {
		wantError(t, g.do("PUT", "/props/"+id(standalone.ID)+"/resolution", read, `{"resolution":true}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantError(t, g.do("PUT", "/props/"+id(personal.ID)+"/resolution", write, `{"resolution":true}`), 404, "NOT_FOUND", "Proposition not found")
		wantError(t, g.do("PUT", "/props/"+id(privateProp.ID)+"/resolution", write, `{"voided":true}`), 404, "NOT_FOUND", "Proposition not found")
		if resolved(standalone.ID) || resolved(personal.ID) || resolved(privateProp.ID) {
			t.Fatal("something was resolved")
		}
		wantNoContent(t, g.do("PUT", "/props/"+id(standalone.ID)+"/resolution", write, `{"resolution":true}`))
		if !resolved(standalone.ID) {
			t.Error("the write token did not resolve a prop in its view")
		}
	})
	t.Run("a write token forecasts as its user through the gate", func(t *testing.T) {
		open := d.CreateProp(t, testdb.PropOpts{ForecastsDueDate: &due})
		out := object(t, g.do("POST", "/forecasts", "Bearer "+g.token(member, "haruspex:write"), fmt.Sprintf(`{"prop_id":%d,"forecast":0.25}`, open.ID)))
		var userID int64
		if err := d.Owner.QueryRow(ctx, `SELECT user_id FROM forecasts WHERE id = $1`, int64(wantNumber(t, out, "id"))).Scan(&userID); err != nil || userID != member.ID {
			t.Errorf("user_id = %d (%v), want %d", userID, err, member.ID)
		}
	})
	t.Run("a write with neither a token nor a same-origin header is refused by the cross-site rule", func(t *testing.T) {
		rec := g.do("POST", "/forecasts", "", fmt.Sprintf(`{"prop_id":%d,"forecast":0.5}`, standalone.ID))
		wantError(t, rec, 403, "UNAUTHORIZED", "Cross-site request refused")
	})
}

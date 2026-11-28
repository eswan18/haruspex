package main

import (
	"net/http"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/db"
)

// Deps is everything a package needs to register its routes. Add a field
// here when a new long-lived dependency appears (the IdP client, the
// publisher); construct it in main.
type Deps struct {
	Config config.Config
	// Pool connects as app_user. Row-level security applies to it.
	Pool *db.Pool
	// Auth is sign-in and sessions. newHandler builds it from Config and
	// Pool when it is nil; tests may supply one with a fake user store.
	Auth *auth.Service
}

// Routes registers every route on mux. This is the one place the packages
// are wired together: a package that serves HTTP exports a
// Register(mux, ...) function and gets ONE line here.
//
// Patterns use the standard library's method syntax ("GET /api/v1/props").
// Do not register "/": the frontend is not in the mux. A path nothing here
// matches gets a JSON 404 under the API prefixes (and a JSON 405 with Allow
// when the path exists for other methods), and the frontend's index.html
// elsewhere. Request id, panic recovery, request logging and (for
// /api/v1/) the cross-site check are already applied around the whole mux;
// do not add them again.
func Routes(mux *http.ServeMux, d Deps) {
	registerHealth(mux)

	d.Auth.Register(mux)

	// One line per package, for example:
	//   api.Register(mux, d.Config, d.Pool)
	//   mcp.Register(mux, d.Config, d.Pool, d.Auth)
}

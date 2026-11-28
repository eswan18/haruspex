package main

import (
	"log/slog"
	"net/http"

	"github.com/eswan18/haruspex/api/internal/api"
	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/mcp"
	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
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
	// Publisher is where notification events go. fill uses the Pub/Sub
	// publisher when it is nil; run builds that one itself so it can close
	// it at shutdown, and tests may supply a notify.Recording.
	Publisher notify.Publisher
	// Notifier turns operations' notices into events. Built by fill from
	// Pool, Publisher and Config when nil.
	Notifier *notify.Notifier
	// Ops is the operations service every API handler (and MCP tool) calls.
	// Built by fill when nil.
	Ops *ops.Service
}

// fill builds every dependency that was not supplied, from Config and Pool.
// It makes no database or network call (the Pub/Sub client is created at the
// first publish), and calling it twice changes nothing.
func (d *Deps) fill() {
	if d.Auth == nil {
		d.Auth = auth.NewFromPool(d.Config, d.Pool)
	}
	if d.Publisher == nil {
		d.Publisher = notify.NewPublisher(d.Config.GCPProjectID, d.Config.PubSubTopic, slog.Default())
	}
	if d.Notifier == nil {
		d.Notifier = notify.NewNotifier(notify.NewPGStore(d.Pool), d.Publisher,
			notify.NewBuilder(d.Config.AppBaseURL, d.Config.JWTSecret.Reveal()), slog.Default())
	}
	if d.Ops == nil {
		d.Ops = ops.New(ops.Options{
			Pool:     d.Pool,
			Notifier: d.Notifier,
			Prefs:    d.Notifier.Prefs,
			Config:   ops.Config{AppBaseURL: d.Config.AppBaseURL},
			Log:      slog.Default(),
		})
	}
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
	d.fill()
	registerHealth(mux)

	d.Auth.Register(mux)

	// POST /api/unsubscribe (outside /api/v1: a mail client's one-click
	// target) and GET /api/v1/unsubscribe-preview (E56). Both are public: the
	// signed token is the credential. E56 needs no exemption from the session
	// middleware, which never refuses a request without a session.
	notify.NewHandlers(notify.NewSigner(d.Config.JWTSecret.Reveal()), d.Notifier.Prefs, d.Config.AppBaseURL, slog.Default()).Register(mux)

	api.Register(mux, d.Ops)

	// /mcp and /.well-known/oauth-protected-resource/mcp. Until Suggestions
	// is set (the adapter is in docs/rewrite/notes/mcp.md), the admin-only
	// list_suggested_props is offered to nobody.
	mcp.Register(mux, mcp.Options{Config: d.Config, Ops: d.Ops, Auth: d.Auth})
}

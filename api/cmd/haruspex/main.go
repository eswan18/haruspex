// Command haruspex is the whole backend: the JSON API, MCP, sign-in and the
// built frontend, in one process on one origin.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/schema"
	"github.com/eswan18/haruspex/api/internal/web"
)

// Timeouts. The schema check must not hang a pod in a state the probes
// cannot see; shutdown must finish inside Kubernetes' 30 s grace period.
const (
	schemaCheckTimeout = 30 * time.Second
	shutdownTimeout    = 20 * time.Second
	readHeaderTimeout  = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		// Written directly as well as logged: the schema check's message is
		// many lines, and this is what `kubectl logs` should show last.
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(httpx.NewLogHandler(os.Stdout, os.Stderr, cfg.LogLevel)))

	flushSentry, err := initSentry(cfg)
	if err != nil {
		// Error reporting is not worth refusing to serve for.
		slog.Error("Sentry could not be initialised; carrying on without it", "error", err)
	}
	defer flushSentry()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL.Reveal())
	if err != nil {
		return err
	}
	defer pool.Close()

	// Fail closed: a build on the wrong schema must not serve, and must not
	// look healthy. Exiting non-zero keeps the pod out of rotation while
	// the old pods carry on.
	checkCtx, cancel := context.WithTimeout(ctx, schemaCheckTimeout)
	err = schema.Check(checkCtx, pool)
	cancel()
	if err != nil {
		slog.Error("Refusing to start: the database schema does not match this build")
		return err
	}
	// Fail closed on the role too: as the tables' owner (or a superuser, or
	// a BYPASSRLS role) every row-level security policy is silently skipped.
	checkCtx, cancel = context.WithTimeout(ctx, schemaCheckTimeout)
	role, err := db.CheckRole(checkCtx, pool)
	cancel()
	if err != nil {
		slog.Error("Refusing to start: the database role is exempt from row-level security")
		return err
	}
	slog.Info("Connected to the database as a role subject to row-level security", "role", role)

	var idpOrigin []string
	if u, err := url.Parse(cfg.IDPPublicURL); err == nil && u.Scheme != "" && u.Host != "" {
		idpOrigin = []string{u.Scheme + "://" + u.Host}
	}
	frontend := web.New(cfg.WebDist).WithPolicy(cfg.CSPImgSrc, cfg.CSPConnectSrc, idpOrigin)
	if !frontend.Available() {
		slog.Warn("No built frontend found; serving the API only", "webDist", cfg.WebDist)
	}

	listener, err := net.Listen("tcp", cfg.ListenAddress())
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.ListenAddress(), err)
	}
	// Built here, not left to fill, so they can be shut down in order once
	// the server has stopped: first the notifications still in flight, then
	// the Pub/Sub client they publish through. (Deferred calls run last in,
	// first out.)
	publisher := notify.NewPublisher(cfg.GCPProjectID, cfg.PubSubTopic, slog.Default())
	defer func() {
		if err := publisher.Close(); err != nil {
			slog.Error("Closing the Pub/Sub publisher failed", "error", err)
		}
	}()
	deps := Deps{Config: cfg, Pool: pool, Publisher: publisher}
	deps.fill()
	// Background work (courtesy mail, the day's sign-in record) finishes
	// before the pool and the publisher above are closed.
	defer deps.Ops.Wait()
	defer deps.Auth.Wait()

	slog.Info("Haruspex is listening", "port", cfg.Port, "env", cfg.Env)
	return serve(ctx, listener, newHandler(deps, frontend))
}

// serve runs the server until ctx is cancelled (SIGTERM), then stops
// accepting connections and lets requests in flight finish.
func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		// A client that dribbles its body, or holds a connection open and
		// silent, is let go. Bodies are small (capped per route).
		ReadTimeout: 60 * time.Second,
		IdleTimeout: 120 * time.Second,
	}

	failed := make(chan error, 1)
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("serving HTTP: %w", err)
		}
	}()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	slog.Info("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	return nil
}

// Package db is the connection pool and the one way the application tells
// Postgres who is acting.
//
// Authorization lives in the database: twelve tables have row-level security
// whose policies read the transaction-local setting app.current_user_id.
// WithRLS opens a transaction, sets that as its first statement, and runs the
// caller's function inside it. That is the whole mechanism; there is no
// SET ROLE and no per-user database role.
//
// Two traps, both silent:
//
//  1. It only works for a non-owner role. Nothing is FORCE ROW LEVEL
//     SECURITY, so a connection as the table owner (or a superuser, or a
//     BYPASSRLS role) is exempt from every policy and WithRLS changes
//     nothing. The application must connect as app_user. Tests must use
//     testdb's App pool, never its Owner pool.
//
//  2. A query outside such a transaction is anonymous, not an error.
//     Pool.Query, Pool.QueryRow and Pool.Exec run with no current user: on a
//     table with row-level security they see what a signed-out visitor sees
//     (public competitions and props, their forecasts, every notification
//     preference) and their writes are mostly refused. Use them only for the
//     tables that have no policies at all (users, categories, feature_flags,
//     kysely_migration), as the old app used its bare handle.
//
// Also worth knowing: a policy that hides a row from UPDATE or DELETE does
// not raise; the statement affects zero rows. Only a WITH CHECK failure is
// an error (see IsRLSRefusal). And two constraints are deferred, so WithRLS
// can fail at commit after fn returned nil.
package db

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier is what SQL is written against: satisfied by pgx.Tx (inside
// WithRLS) and by *Pool (anonymous, no transaction).
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Pool is the application's connection pool. Its own Query/QueryRow/Exec are
// anonymous (trap 2 in the package comment).
type Pool struct {
	pool *pgxpool.Pool
}

var _ Querier = (*Pool)(nil)

// Actor is who a transaction runs as: a user id, or nobody.
type Actor struct {
	id    int64
	known bool
}

// Nobody is the signed-out actor. current_user_id() is NULL for it.
var Nobody = Actor{}

// User is the actor for a signed-in user. Pass the EFFECTIVE user: while an
// admin impersonates someone, that is the impersonated person.
func User(id int64) Actor { return Actor{id: id, known: true} }

// ID returns the user id, or false for Nobody.
func (a Actor) ID() (int64, bool) { return a.id, a.known }

// settingValue is what gets bound to set_config: the id as text, or SQL NULL
// for nobody. NULL is what the old withRLS bound for an undefined user (the
// driver sent undefined as NULL), so "nobody" behaves identically.
func (a Actor) settingValue() *string {
	if !a.known {
		return nil
	}
	s := strconv.FormatInt(a.id, 10)
	return &s
}

// Pool settings, matching lib/database-factory.ts and the pg driver's
// defaults it left alone: at most ten connections, opened lazily, idle ones
// closed after ten seconds, no connect or statement timeout.
const (
	maxConns        = 10
	maxConnIdleTime = 10 * time.Second
	// connectTimeout bounds opening one connection. Without it a database
	// that stops answering holds every request for the TCP timeout.
	connectTimeout = 5 * time.Second
)

// Open creates the pool. It does not connect: like the old pool, connections
// are opened on first use, so a bad URL host shows up at the first query (the
// startup schema check).
//
// TLS, when the connection string names no sslmode (see withSSLMode): off if
// every host it names is localhost, 127.0.0.1 or ::1, and otherwise on with
// the server's certificate checked against the system's trust store and its
// name against the host (sslmode=verify-full). A connection string that names
// an sslmode is taken at its word, so sslmode=require there still means TLS
// without verification.
func Open(ctx context.Context, connString string) (*Pool, error) {
	cfg, err := parseConfig(connString)
	if err != nil {
		return nil, err
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("opening database pool: %w", err)
	}
	return &Pool{pool: pool}, nil
}

// parseConfig is Open without the pool: the connection string with the TLS
// rule applied, and the pool's settings.
func parseConfig(connString string) (*pgxpool.Config, error) {
	if strings.TrimSpace(connString) == "" {
		return nil, fmt.Errorf("opening database pool: empty connection string")
	}
	withMode, mode := withSSLMode(connString)
	cfg, err := pgxpool.ParseConfig(withMode)
	if err != nil {
		// pgx's parse error can quote the connection string, password
		// included, so it is deliberately not wrapped.
		return nil, fmt.Errorf("opening database pool: connection string is not valid")
	}
	if mode != "" && !usesSSLMode(&cfg.ConnConfig.Config, mode) {
		// The string is read some way the rule did not foresee. Refuse
		// rather than connect with whatever pgx made of it.
		return nil, fmt.Errorf("opening database pool: could not apply sslmode=%s to the connection string; name an sslmode in it", mode)
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = maxConnIdleTime
	cfg.HealthCheckPeriod = maxConnIdleTime

	cfg.ConnConfig.ConnectTimeout = connectTimeout

	// Every query goes to the server in one round trip, with no prepared
	// statement, unless the URL chose a mode itself. A transaction-mode
	// pooler (Neon's "-pooler" host is PgBouncer) hands the server
	// connection to someone else between round trips, so pgx's default
	// (named prepared statements) and its describe-then-execute mode both
	// break there for any query outside a transaction, which includes the
	// user lookup on every request. The old app's driver sent each query in
	// one round trip too. It is used on every host, not only a pooled one,
	// so the tests run in the mode production does.
	if !strings.Contains(connString, "default_query_exec_mode") {
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}
	return cfg, nil
}

// localHosts are the hosts that get no TLS when the connection string names
// no sslmode: how a developer's database and a test container are reached.
// Each is compared with a whole host name, never searched for in the string,
// so a password or database called "localhost" changes nothing and
// localhost.example.com is remote. db/runner/ssl.ts, the migration runner's
// copy of this rule, keeps the same list.
var localHosts = []string{"localhost", "127.0.0.1", "::1"}

// withSSLMode names an sslmode when the connection string has none:
// "disable" when every host it names is in localHosts, and otherwise
// "verify-full", which in pgx is TLS with no plaintext fallback, the server's
// certificate checked against the system's trust store (the image's CA
// bundle) and the certificate's names checked against the host.
//
// It returns the string to parse and the mode pgx must then use, or "" when
// the string names an sslmode itself and is taken at its word.
func withSSLMode(connString string) (string, string) {
	mode := "verify-full"
	if onlyLocalHosts(connString) {
		mode = "disable"
	}

	if strings.HasPrefix(connString, "postgres://") || strings.HasPrefix(connString, "postgresql://") {
		query, hasQuery := urlQuery(connString)
		if namesSSLMode(query) {
			return connString, ""
		}
		// Last, because pgx takes the last value of a repeated parameter.
		sep := "?"
		switch {
		case hasQuery && (query == "" || strings.HasSuffix(query, "&")):
			sep = ""
		case hasQuery:
			sep = "&"
		}
		return connString + sep + "sslmode=" + mode, mode
	}

	// Keyword/value. Ours goes first: pgx, like libpq, takes the last value
	// of a repeated keyword, so an sslmode the string names still wins. When
	// the string does not mention sslmode at all, ours is the only one.
	if strings.Contains(connString, "sslmode") {
		return "sslmode=" + mode + " " + connString, ""
	}
	return "sslmode=" + mode + " " + connString, mode
}

// urlQuery returns the query of a postgres:// URL, without its '?', read as
// pgx and libpq read it, which is not how net/url does: the user information
// ends at the first '@' that comes before any '/', so a '?' or '#' in a
// password is part of the password, and the query begins at the first '?'
// after that.
func urlQuery(connString string) (string, bool) {
	_, rest, _ := strings.Cut(connString, "://")
	if i := strings.IndexAny(rest, "@/"); i >= 0 && rest[i] == '@' {
		rest = rest[i+1:]
	}
	_, query, ok := strings.Cut(rest, "?")
	return query, ok
}

// namesSSLMode reports whether a URL query sets sslmode, or ssl, the alias
// pgx accepts for it.
func namesSSLMode(query string) bool {
	for _, pair := range strings.Split(query, "&") {
		key, _, _ := strings.Cut(pair, "=")
		key = strings.Trim(key, " ")
		if decoded, err := url.PathUnescape(key); err == nil {
			key = decoded
		}
		if key == "sslmode" || key == "ssl" {
			return true
		}
	}
	return false
}

// onlyLocalHosts reports whether every host the connection string would
// connect to is in localHosts. The hosts are the ones pgx itself reads from
// it, so a ?host= parameter, a list of hosts and PGHOST all count as they do
// when connecting. A string pgx cannot parse is not local.
func onlyLocalHosts(connString string) bool {
	cfg, err := pgconn.ParseConfig(connString)
	if err != nil {
		return false
	}
	hosts := []string{cfg.Host}
	for _, fallback := range cfg.Fallbacks {
		hosts = append(hosts, fallback.Host)
	}
	for _, host := range hosts {
		if !slices.ContainsFunc(localHosts, func(local string) bool { return strings.EqualFold(host, local) }) {
			return false
		}
	}
	return true
}

// usesSSLMode reports whether every connection attempt in cfg does what
// withSSLMode asked for: no TLS for "disable", and for "verify-full" TLS whose
// certificate is verified and whose name is checked against the host. A Unix
// socket never uses TLS in pgx, whatever the mode, and is not checked.
func usesSSLMode(cfg *pgconn.Config, mode string) bool {
	attempts := append([]*pgconn.FallbackConfig{{Host: cfg.Host, TLSConfig: cfg.TLSConfig}}, cfg.Fallbacks...)
	for _, a := range attempts {
		c := a.TLSConfig
		switch {
		case strings.HasPrefix(a.Host, "/"):
		case mode == "disable":
			if c != nil {
				return false
			}
		default:
			if c == nil || c.InsecureSkipVerify || c.VerifyPeerCertificate != nil || c.ServerName != a.Host {
				return false
			}
		}
	}
	return true
}

// Close closes every connection. Call it once at shutdown.
func (p *Pool) Close() { p.pool.Close() }

// Ping checks that a connection can be made.
func (p *Pool) Ping(ctx context.Context) error {
	if err := p.pool.Ping(ctx); err != nil {
		return fmt.Errorf("pinging database: %w", err)
	}
	return nil
}

// Exec runs a statement with NO current user and no transaction. Only for
// tables without row-level security; see the package comment.
func (p *Pool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return p.pool.Exec(ctx, sql, args...)
}

// Query runs a query with NO current user and no transaction. Only for
// tables without row-level security; see the package comment.
func (p *Pool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return p.pool.Query(ctx, sql, args...)
}

// QueryRow runs a query with NO current user and no transaction. Only for
// tables without row-level security; see the package comment.
func (p *Pool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return p.pool.QueryRow(ctx, sql, args...)
}

// rollbackTimeout bounds the rollback issued after a failure, which runs on
// a context detached from the (possibly already cancelled) request.
const rollbackTimeout = 5 * time.Second

// WithRLS runs fn in a transaction acting as actor. The first statement is
// SELECT set_config('app.current_user_id', $1, true): transaction-local, so
// it cannot leak to the next user of the pooled connection.
//
// If fn returns nil the transaction commits, and a commit error (the deferred
// constraints fire here) is returned. If fn returns an error or panics, the
// transaction rolls back and the error is returned unchanged, or the panic
// continues. An operation that wants "returned a refusal" to also mean
// "nothing was written" (the old withRLSAction) returns that refusal as the
// error.
//
// Isolation is Postgres's default, READ COMMITTED. There are no savepoints
// and no retries. Everything fn runs is serialised on one connection.
func (p *Pool) WithRLS(ctx context.Context, actor Actor, fn func(tx pgx.Tx) error) (err error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}

	committed := false
	defer func() {
		if committed {
			return
		}
		// Runs on error and on panic alike; a panic keeps unwinding after
		// this. The request context may be the reason we are here, so the
		// rollback does not use it.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && err != nil {
			err = fmt.Errorf("%w (and rolling back failed: %v)", err, rbErr)
		}
	}()

	if _, err = tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true)`, actor.settingValue()); err != nil {
		return fmt.Errorf("setting current user: %w", err)
	}
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	committed = true
	return nil
}

// WithoutUser runs fn in a transaction as nobody: the deliberate anonymous
// read. It is WithRLS(ctx, Nobody, fn) under a name that shows at the call
// site that no user was intended, not forgotten.
func (p *Pool) WithoutUser(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return p.WithRLS(ctx, Nobody, fn)
}

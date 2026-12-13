// Package db is the connection pool and the one way the application tells
// Postgres who is acting.
//
// Authorization lives in the database: eleven tables have row-level security
// whose policies read the transaction-local setting app.current_user_id.
// users is not one of them; it has no policies at all.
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
	"errors"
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
	pool   *pgxpool.Pool
	limits Limits
}

// Limits are the bounds every transaction WithRLS opens runs under. They are
// set with set_config(..., true) in the transaction's first statement, so
// they are transaction-local: production reaches Postgres through Neon's
// pooler (PgBouncer in transaction mode), which neither keeps session state
// between transactions nor passes arbitrary startup parameters on, so a
// connection-level setting would not hold. Statements on the bare pool have
// no transaction to carry them; the request deadline (the server's) is what
// bounds those.
type Limits struct {
	// Statement is statement_timeout: the longest one statement may run,
	// COMMIT (and the deferred constraints it fires) included. Postgres
	// cancels it with SQLSTATE 57014.
	Statement time.Duration
	// IdleInTransaction is idle_in_transaction_session_timeout: the longest
	// the server waits for the next statement of an open transaction.
	// Postgres ends the whole session with SQLSTATE 25P03, releasing its
	// locks.
	IdleInTransaction time.Duration
	// LockWait is lock_timeout: the longest one statement waits for a lock.
	// Postgres cancels it with SQLSTATE 55P03.
	LockWait time.Duration
}

// DefaultLimits are the limits Open gives the pool. Why these values:
//
//   - Statement, 15 s. The heaviest reads (the leaderboards and calibration
//     over v_forecasts) take milliseconds at today's size once JIT is held
//     back (jitAboveCost); every write is a handful of rows. The longest
//     transaction is a benchmark import, which runs a few short statements
//     per row, so the limit is per statement and never adds up. 15 s is
//     hundreds of times what anything legitimate takes, and well inside the
//     server's request deadline, so a runaway statement is ended by
//     Postgres, on the server too, before the request gives up on it.
//   - IdleInTransaction, 10 s. Nothing the code does inside a transaction
//     waits on anything but Postgres: notifications are published after the
//     commit (ops' after, and the announcement reads its audience in one
//     transaction and publishes outside it), and the session refresh calls
//     identity with no transaction open. So the legitimate gap between two
//     statements is microseconds of Go; anything idle for seconds is stuck,
//     and holds a connection and its row locks while it is.
//   - LockWait, 5 s. Transactions here are short, so a lock is normally
//     released within milliseconds. A statement still waiting after five
//     seconds is queued behind something abnormal (a stuck transaction, a
//     migration's ACCESS EXCLUSIVE lock), and failing it frees the
//     connection instead of letting every request pile up behind it.
var DefaultLimits = Limits{
	Statement:         15 * time.Second,
	IdleInTransaction: 10 * time.Second,
	LockWait:          5 * time.Second,
}

// jitAboveCost is jit_above_cost for every transaction. Postgres JIT-compiles
// a query whose estimated cost passes it (default 100,000), and the planner's
// estimate for a sorted read of v_forecasts grows with the number of
// forecasts, mostly from the choice-prop scoring subquery it prices for every
// row: about 41,000 at 1,467 forecasts, so the default would be crossed near
// 3,500 and a millisecond query would spend a second being compiled. Raised
// tenfold, JIT is still there for a genuinely huge query. It used to be set
// only by hand on the role (ALTER ROLE app_user SET jit_above_cost), which a
// rebuilt database would not have had. The test databases run with jit=off,
// which this does not turn back on.
const jitAboveCost = 1_000_000

// WithLimits returns a pool that shares p's connections and runs its
// transactions under l instead. Tests use it to shorten a limit rather than
// wait out the real one.
func (p *Pool) WithLimits(l Limits) *Pool {
	return &Pool{pool: p.pool, limits: l}
}

// Limits returns the limits p's transactions run under.
func (p *Pool) Limits() Limits { return p.limits }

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

// Pool settings: at most ten connections, opened lazily, idle ones closed
// after ten seconds. Opening a connection is bounded by connectTimeout and
// every statement in a transaction by Limits (set by WithRLS); a statement on
// the bare pool is bounded by the caller's context, which the server gives a
// deadline.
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
	return &Pool{pool: pool, limits: DefaultLimits}, nil
}

// parseConfig is Open without the pool: the connection string with the TLS
// rule applied, and the pool's settings.
func parseConfig(connString string) (*pgxpool.Config, error) {
	if strings.TrimSpace(connString) == "" {
		return nil, fmt.Errorf("opening database pool: empty connection string")
	}
	withMode, mode, err := withSSLMode(connString)
	if err != nil {
		return nil, err
	}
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

// withSSLMode names an sslmode when the connection string gives pgx none:
// "disable" when every host it names is in localHosts, and otherwise
// "verify-full", which in pgx is TLS with no plaintext fallback, the server's
// certificate checked against the system's trust store (the image's CA
// bundle) and the certificate's names checked against the host.
//
// It returns the string to parse and the mode pgx must then use, or "" when
// the string gives pgx a mode itself and is taken at its word. An empty
// sslmode gives none, so the rule applies. An ssl parameter pgx would not turn
// into a mode is refused (errSSLParameter).
func withSSLMode(connString string) (string, string, error) {
	isURL := strings.HasPrefix(connString, "postgres://") || strings.HasPrefix(connString, "postgresql://")
	var named string
	var err error
	if isURL {
		named, err = urlSSLMode(connString)
	} else {
		named, err = keywordValueSSLMode(connString)
	}
	if err != nil {
		return "", "", err
	}
	if named != "" {
		return connString, "", nil
	}

	mode := "verify-full"
	if onlyLocalHosts(connString) {
		mode = "disable"
	}

	// Ours goes last in both forms: pgx takes the last value of a repeated
	// parameter, so it also replaces an empty sslmode the string gives.
	if isURL {
		query, hasQuery := urlQuery(connString)
		sep := "?"
		switch {
		case hasQuery && (query == "" || strings.HasSuffix(query, "&")):
			sep = ""
		case hasQuery:
			sep = "&"
		}
		return connString + sep + "sslmode=" + mode, mode, nil
	}
	// A keyword/value string that ends right after a keyword's '=' would take
	// ours as that keyword's value; close it first with '', which is the
	// same empty value.
	if _, dangling, _ := keywordValueSettings(connString); dangling {
		connString += "''"
	}
	return connString + " sslmode=" + mode, mode, nil
}

// errSSLParameter refuses an ssl parameter that gives pgx no mode. pgx would
// send it to the server as a setting and fall back to its default, TLS
// without verification. It quotes nothing from the connection string.
var errSSLParameter = errors.New("opening database pool: the connection string has an ssl parameter pgx does not read as a TLS mode (only ssl=true, and only in a URL); use sslmode")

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

// urlSSLMode returns the TLS mode a postgres:// URL gives pgx, resolved as
// pgx resolves it: the last value of a repeated parameter counts, and
// ssl=true is pgx's alias for sslmode=require when it comes after the last
// sslmode. An empty sslmode gives no mode. Any other value of ssl gives none
// either, and is refused.
func urlSSLMode(connString string) (string, error) {
	query, _ := urlQuery(connString)
	var sslmode, ssl string
	var sawSSL, sslWasLast bool
	for _, pair := range strings.Split(query, "&") {
		rawKey, rawValue, found := strings.Cut(pair, "=")
		if !found {
			continue // pgx refuses the whole string
		}
		switch uriDecode(rawKey) {
		case "sslmode":
			sslmode, sslWasLast = uriDecode(rawValue), false
		case "ssl":
			ssl, sawSSL, sslWasLast = uriDecode(rawValue), true, true
		}
	}
	switch {
	case sawSSL && ssl != "true":
		return "", errSSLParameter
	case sawSSL && sslWasLast:
		return "require", nil
	}
	return sslmode, nil
}

// uriDecode percent-decodes a URL component. Wherever it and pgx's decoding
// differ (a %00, a space inside), pgx refuses the string anyway.
func uriDecode(s string) string {
	s = strings.Trim(s, " ")
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}

// keywordValueSSLMode returns the TLS mode a keyword/value string gives pgx:
// its last sslmode, or none if that is empty. ssl is not a keyword pgx knows
// in this form (the alias is URL-only), so any ssl is refused.
func keywordValueSSLMode(connString string) (string, error) {
	settings, _, ok := keywordValueSettings(connString)
	if !ok {
		return "", nil // pgx refuses it too
	}
	if _, ok := settings["ssl"]; ok {
		return "", errSSLParameter
	}
	return settings["sslmode"], nil
}

// keywordValueSettings reads a keyword/value connection string as pgx (and
// libpq) does: keyword = value pairs separated by white space, each value a
// run of non-space characters or single-quoted, a backslash escaping the next
// character in either, and the last value of a repeated keyword winning.
// (So an unquoted empty value is only empty at the very end: elsewhere the
// next pair becomes the value.) dangling reports that the string ends right
// after a keyword's '='. ok is false where pgx would refuse the string.
func keywordValueSettings(s string) (settings map[string]string, dangling bool, ok bool) {
	const space = " \t\n\r\v\f"
	settings = map[string]string{}
	s = strings.TrimLeft(s, space)
	for s != "" {
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return nil, false, false
		}
		key := strings.Trim(s[:eq], space)
		if key == "" || strings.ContainsAny(key, space) {
			return nil, false, false
		}
		s = strings.TrimLeft(s[eq+1:], space)
		dangling = s == ""
		var raw string
		if strings.HasPrefix(s, "'") {
			s = s[1:]
			end := 0
			for ; end < len(s) && s[end] != '\''; end++ {
				if s[end] == '\\' {
					end++
				}
			}
			if end >= len(s) {
				return nil, false, false // unterminated
			}
			raw, s = s[:end], s[end+1:]
		} else {
			end := 0
			for ; end < len(s) && strings.IndexByte(space, s[end]) < 0; end++ {
				if s[end] == '\\' {
					end++
					if end == len(s) {
						break
					}
				}
			}
			raw, s = s[:end], s[end:]
		}
		var value strings.Builder
		for i := 0; i < len(raw); i++ {
			if raw[i] == '\\' {
				i++
				if i == len(raw) {
					break
				}
			}
			value.WriteByte(raw[i])
		}
		settings[key] = value.String()
		s = strings.TrimLeft(s, space)
	}
	return settings, dangling, true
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

// openTransaction is the first statement of every WithRLS transaction: the
// acting user, the limits and the JIT threshold, all transaction-local
// (set_config's third argument), so none can leak to the next user of the
// pooled connection, and all in one round trip.
const openTransaction = `SELECT set_config('app.current_user_id', $1, true),
       set_config('statement_timeout', $2, true),
       set_config('idle_in_transaction_session_timeout', $3, true),
       set_config('lock_timeout', $4, true),
       set_config('jit_above_cost', $5, true)`

// milliseconds is a duration as a Postgres time setting with no unit (which
// Postgres reads as milliseconds). Zero turns the limit off, as it does in
// Postgres; a positive duration under a millisecond rounds up, so it never
// becomes "off" by accident.
func milliseconds(d time.Duration) string {
	ms := d.Milliseconds()
	if d > 0 && ms == 0 {
		ms = 1
	}
	return strconv.FormatInt(ms, 10)
}

// WithRLS runs fn in a transaction acting as actor. The first statement
// (openTransaction) sets app.current_user_id, the pool's Limits and
// jit_above_cost, each transaction-local, so none can leak to the next user
// of the pooled connection.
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
		// ErrTxClosed is not a failure: a COMMIT that Postgres refused (the
		// deferred constraints fire there) has already ended the
		// transaction, and there is nothing left to roll back.
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err != nil {
			err = fmt.Errorf("%w (and rolling back failed: %v)", err, rbErr)
		}
	}()

	if _, err = tx.Exec(ctx, openTransaction, actor.settingValue(),
		milliseconds(p.limits.Statement), milliseconds(p.limits.IdleInTransaction),
		milliseconds(p.limits.LockWait), strconv.Itoa(jitAboveCost)); err != nil {
		return fmt.Errorf("setting current user and limits: %w", err)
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

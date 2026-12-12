package ops

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/notify"
)

// Notifier is the part of *notify.Notifier that operations call, as an
// interface so a test can pass a fake. *notify.Notifier satisfies it.
//
// MemberAdded and PropAdded return nothing: a mail that cannot go out never
// fails the operation that caused it. ManualEmail and Announce report, and
// the operation turns the error into the admin's refusal.
type Notifier interface {
	MemberAdded(ctx context.Context, in notify.MemberAddedNotice)
	PropAdded(ctx context.Context, in notify.PropAddedNotice)
	ManualEmail(ctx context.Context, in notify.ManualEmailNotice) (correlationID string, err error)
	Announce(ctx context.Context, in notify.AnnounceInput) (notify.AnnounceResult, error)
	AnnouncementAudienceSize(ctx context.Context, adminID int64) (int, error)
}

var _ Notifier = (*notify.Notifier)(nil)

// Config is the configuration operations read. It is copied from
// config.Config in main so this package does not depend on the environment.
type Config struct {
	// AppBaseURL is the site's own origin (APP_BASE_URL), for links.
	AppBaseURL string
}

// Options is what New needs.
type Options struct {
	// Pool connects as app_user, so row-level security applies. Required.
	Pool *db.Pool
	// Notifier sends the mail operations cause. Required by the operations
	// that notify; nil is tolerated by the rest.
	Notifier Notifier
	// Prefs reads and writes readers' notification preferences (E44, E45).
	// In production it is the notifier's own (notify.Notifier.Prefs), so the
	// account page and the mail share one set of rules. Required by those two
	// operations only.
	Prefs *notify.Preferences
	// Now is the clock. Defaults to time.Now.
	Now func() time.Time
	// Config holds the settings operations read.
	Config Config
	// Log defaults to slog.Default().
	Log *slog.Logger
}

// Service is the object every operation is a method of. It holds what they
// share: the pool, the notifier, the clock, configuration and a logger. It
// is safe for concurrent use.
type Service struct {
	pool     *db.Pool
	notifier Notifier
	prefs    *notify.Preferences
	now      func() time.Time
	cfg      Config
	log      *slog.Logger

	// background counts side effects still running after their operation
	// returned (notifications); Wait waits for them.
	background sync.WaitGroup
}

// New builds a Service. It makes no database or network call.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{pool: o.Pool, notifier: o.Notifier, prefs: o.Prefs, now: o.Now, cfg: o.Config, log: o.Log}
}

// Wait blocks until every side effect started by an operation that has
// already returned is finished. Call it at shutdown before closing the
// publisher, and in tests before asserting on what was sent.
//
// It then gives announcements still publishing (notify.Notifier.Drain) a
// few seconds more and stops them, each logging who it did not reach: by
// the time main calls this, the HTTP server has already waited for them as
// requests in flight, and the pod's grace period is nearly spent.
func (s *Service) Wait() {
	s.background.Wait()
	if d, ok := s.notifier.(interface{ Drain(context.Context) }); ok {
		ctx, cancel := context.WithTimeout(context.Background(), drainGrace)
		defer cancel()
		d.Drain(ctx)
	}
}

// drainGrace is how long Wait lets announcements still publishing carry on.
// main's server shutdown has already taken up to twenty of the pod's thirty
// seconds.
const drainGrace = 5 * time.Second

// after runs fn once the operation has returned, as the old code did with a
// promise it did not await. fn gets a context that outlives the request. A
// panic in fn is logged, never propagated: it must not take the process down
// for a courtesy email.
func (s *Service) after(ctx context.Context, name string, fn func(ctx context.Context)) {
	// Outlives the request, but not for long: the pod gets thirty seconds
	// to stop, and this must be done well inside them.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	s.background.Add(1)
	go func() {
		defer cancel()
		defer s.background.Done()
		defer func() {
			if rec := recover(); rec != nil {
				s.log.ErrorContext(ctx, "Panic in a background side effect",
					"sideEffect", name, "error", fmt.Sprint(rec), "stack", string(debug.Stack()))
			}
		}()
		fn(ctx)
	}()
}

// actor is who the database session runs as for this caller: the effective
// user, or nobody.
func actor(caller *Caller) db.Actor {
	if id, ok := caller.UserID(); ok {
		return db.User(id)
	}
	return db.Nobody
}

// withRLS runs fn in ONE transaction acting as caller (nobody when
// anonymous). Returning an error from fn, including an *Error refusal, rolls
// everything back, which is what the old withRLSAction did.
func (s *Service) withRLS(ctx context.Context, caller *Caller, fn func(tx pgx.Tx) error) error {
	return s.pool.WithRLS(ctx, actor(caller), fn)
}

// failure is the end of every operation's error path, the old catch block.
// An *Error (a refusal the operation chose) passes through unchanged.
// Anything else is a database failure or refusal: it is logged with the
// operation's name and replaced by the operation's generic DATABASE_ERROR
// message, because the driver's text can quote row contents and must not
// reach the client. Operations that give a particular database refusal its
// own message test for it (db.IsUniqueViolation and friends) before calling
// this.
func (s *Service) failure(ctx context.Context, operation, message string, err error) error {
	var opErr *Error
	if errors.As(err, &opErr) {
		return opErr
	}
	s.logFailure(ctx, operation, message, err)
	return Database(message).WithCause(err)
}

// logFailure logs an operation's unexpected error under its message. When a
// time limit ended it (db.TimeoutOf: a statement, lock or idle-transaction
// timeout, or the request's deadline), the line says so in its text and in
// a "timeout" attribute naming the limit, so a slow database is not mistaken
// for a broken query. What the client is sent does not change.
func (s *Service) logFailure(ctx context.Context, operation, message string, err error) {
	if limit, ok := db.TimeoutOf(err); ok {
		s.log.ErrorContext(ctx, message+" (timed out: "+string(limit)+")",
			"operation", operation, "timeout", string(limit), "error", err)
		return
	}
	s.log.ErrorContext(ctx, message, "operation", operation, "error", err)
}

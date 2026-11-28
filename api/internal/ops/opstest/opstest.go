// Package opstest is the harness for tests of operations and of anything
// built on them (HTTP handlers, MCP tools): a real ops.Service on a testdb
// database, with a fake notifier and a clock the test controls.
//
// It is not a _test file so other packages' tests can import it. Nothing
// outside tests may.
package opstest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// BaseURL is the APP_BASE_URL the harness configures.
const BaseURL = "https://haruspex.test"

// JWTSecret is the secret the harness signs unsubscribe links with.
const JWTSecret = "test-secret"

// Env is one test's service and everything around it.
type Env struct {
	// DB is the test's private database. Svc uses DB.App, so row-level
	// security is in force; seed and assert through DB.Owner.
	DB  *testdb.DB
	Svc *ops.Service
	// Notifier records what operations asked to be sent.
	Notifier *FakeNotifier
	// Clock is the service's clock.
	Clock *Clock
}

// New builds a service on a fresh database with a FakeNotifier. It skips the
// test when Docker is unavailable.
func New(t testing.TB) *Env {
	t.Helper()
	fake := &FakeNotifier{}
	env := NewWithNotifier(t, testdb.New(t), fake)
	env.Notifier = fake
	return env
}

// NewWithNotifier builds a service on d with the given notifier, for tests
// that want a real *notify.Notifier (see RealNotifier). Env.Notifier is nil.
func NewWithNotifier(t testing.TB, d *testdb.DB, n ops.Notifier) *Env {
	t.Helper()
	clock := &Clock{}
	svc := ops.New(ops.Options{
		Pool:     d.App,
		Notifier: n,
		// The real preferences over the real table, whatever the notifier:
		// E44 and E45 are tested against the database.
		Prefs:  notify.NewPreferences(notify.NewPGStore(d.App)),
		Now:    clock.Now,
		Config: ops.Config{AppBaseURL: BaseURL},
	})
	// Registered after testdb's cleanup, so it runs first: nothing is still
	// publishing when the database is dropped.
	t.Cleanup(svc.Wait)
	return &Env{DB: d, Svc: svc, Clock: clock}
}

// RealNotifier is the production notifier over d (preferences read from the
// real table) with a recording publisher in place of Pub/Sub.
func RealNotifier(d *testdb.DB) (*notify.Notifier, *notify.Recording) {
	rec := &notify.Recording{}
	return notify.NewNotifier(notify.NewPGStore(d.App), rec, notify.NewBuilder(BaseURL, JWTSecret), nil), rec
}

// Clock is a settable clock. The zero value follows the wall clock.
type Clock struct {
	mu    sync.Mutex
	fixed *time.Time
}

// Now returns the fixed time, or the real one when none is set.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fixed != nil {
		return *c.fixed
	}
	return time.Now()
}

// Set fixes the clock at t.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fixed = &t
}

// Caller is a session caller (the rls view) for a seeded user.
func Caller(u testdb.User) *ops.Caller {
	return &ops.Caller{User: ops.User{
		ID: u.ID, Name: u.Name, Email: u.Email, IsAdmin: u.IsAdmin, DeactivatedAt: u.DeactivatedAt,
		Username: u.Username, PictureURL: u.PictureURL,
	}}
}

// BearerCaller is a bearer-token caller for a seeded user: the member view,
// limited to scopes.
func BearerCaller(u testdb.User, scopes ...string) *ops.Caller {
	c := Caller(u)
	c.Bearer = true
	c.View = ops.ViewMember
	c.Scopes = scopes
	return c
}

// Anonymous is nobody: a nil caller.
var Anonymous *ops.Caller

// WantError fails the test unless err is an *ops.Error with exactly this
// code and message.
func WantError(t testing.TB, err error, code ops.Code, message string) {
	t.Helper()
	var opErr *ops.Error
	if !errors.As(err, &opErr) {
		t.Fatalf("error = %v, want %s %q", err, code, message)
	}
	if opErr.Code != code || opErr.Message != message {
		t.Fatalf("error = %s %q, want %s %q", opErr.Code, opErr.Message, code, message)
	}
}

// FakeNotifier records every call an operation makes. Set the Err fields to
// make the reporting methods fail, and Panic to make the swallowing ones
// blow up (an operation must survive both).
type FakeNotifier struct {
	mu sync.Mutex

	memberAdded []notify.MemberAddedNotice
	propAdded   []notify.PropAddedNotice
	manual      []notify.ManualEmailNotice
	announced   []notify.AnnounceInput

	// Panic makes MemberAdded and PropAdded panic after recording.
	Panic bool
	// ManualEmailErr and AnnounceErr are returned by those methods.
	ManualEmailErr, AnnounceErr error
	// AnnounceResult is what Announce returns.
	AnnounceResult notify.AnnounceResult
	// AudienceSize and AudienceSizeErr are what AnnouncementAudienceSize
	// returns.
	AudienceSize    int
	AudienceSizeErr error
}

var _ ops.Notifier = (*FakeNotifier)(nil)

// MemberAdded implements ops.Notifier.
func (f *FakeNotifier) MemberAdded(_ context.Context, in notify.MemberAddedNotice) {
	f.mu.Lock()
	f.memberAdded = append(f.memberAdded, in)
	boom := f.Panic
	f.mu.Unlock()
	if boom {
		panic("opstest: FakeNotifier.MemberAdded was told to panic")
	}
}

// PropAdded implements ops.Notifier.
func (f *FakeNotifier) PropAdded(_ context.Context, in notify.PropAddedNotice) {
	f.mu.Lock()
	f.propAdded = append(f.propAdded, in)
	boom := f.Panic
	f.mu.Unlock()
	if boom {
		panic("opstest: FakeNotifier.PropAdded was told to panic")
	}
}

// ManualEmail implements ops.Notifier.
func (f *FakeNotifier) ManualEmail(_ context.Context, in notify.ManualEmailNotice) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manual = append(f.manual, in)
	return "fake-correlation", f.ManualEmailErr
}

// Announce implements ops.Notifier.
func (f *FakeNotifier) Announce(_ context.Context, in notify.AnnounceInput) (notify.AnnounceResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.announced = append(f.announced, in)
	return f.AnnounceResult, f.AnnounceErr
}

// AnnouncementAudienceSize implements ops.Notifier.
func (f *FakeNotifier) AnnouncementAudienceSize(context.Context, int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.AudienceSize, f.AudienceSizeErr
}

// MemberAddedCalls returns the MemberAdded notices so far. Call Svc.Wait
// first: notifications run after the operation returns.
func (f *FakeNotifier) MemberAddedCalls() []notify.MemberAddedNotice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.MemberAddedNotice(nil), f.memberAdded...)
}

// PropAddedCalls returns the PropAdded notices so far.
func (f *FakeNotifier) PropAddedCalls() []notify.PropAddedNotice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.PropAddedNotice(nil), f.propAdded...)
}

// ManualEmailCalls returns the ManualEmail notices so far.
func (f *FakeNotifier) ManualEmailCalls() []notify.ManualEmailNotice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.ManualEmailNotice(nil), f.manual...)
}

// AnnounceCalls returns the Announce inputs so far.
func (f *FakeNotifier) AnnounceCalls() []notify.AnnounceInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.AnnounceInput(nil), f.announced...)
}

# notify task: running note

## State (2026-11-28)

Everything in the brief is written. `gofmt`, `go vet ./internal/notify/...`,
`go build ./...` pass; all non-database tests pass (also under `-race`).

**NOT VERIFIED: the 3 database tests (`pgstore_test.go`) have never run.**
They skip (after testdb's ~20 s Docker probe) because the Docker daemon does
not answer. Run from `api/` once it does:
`go test -count=1 ./internal/notify`.

Package rule: `notify` must not import `ops` or `httpx` (ops imports notify).
So the E56 error envelope is written locally in the same shape.

## Files (`api/internal/notify/`)

types.go (registry), preferences.go (Preferences + store interfaces),
memstore.go (in-memory Store for tests), pgstore.go (pgx Store), publish.go
(Event, Publisher, Pub/Sub, Recording fake, PublishAll), events.go (Builder),
announcement.go (validation of the admin's announcement), notifier.go
(Notifier: what ops calls), unsubscribe.go (Signer, links), handlers.go (HTTP).
`testdata/*.json` are the golden messages.

## Exported API

```go
// types.go
type Type string // MemberAdded, PropAdded, Announcement, ManualEmail
type Spec struct { Type; Optional, Default bool; Label, Description string }
func Registry() []Spec; func Lookup(string) (Spec, bool); func IsOptional(string) bool
func OptionalTypes() []Type; func DefaultFor(Type) bool

// preferences.go
type Recipient struct { ID int64; Email, Name string }
type PreferenceStore interface { Chosen; UserChoices; SetPreference }
type AudienceStore interface { PropAddedAudience; AnnouncementAudience; AnnouncementAudienceSize }
type Store interface { PreferenceStore; AudienceStore }
func NewPreferences(PreferenceStore) *Preferences
func (*Preferences) Enabled(ctx, userID int64, Type) (bool, error)
func (*Preferences) Filter(ctx, []Recipient, Type) ([]Recipient, error)
func (*Preferences) Effective(ctx, userID int64) (map[Type]bool, error)   // E44
func (*Preferences) Set(ctx, userID int64, Type, enabled bool) error      // E45; ErrNotOptional
func NewPGStore(*db.Pool) *PGStore; type MemStore struct{...}

// publish.go
type Event, Target; func Marshal(Event) ([]byte, error)
type Publisher interface { Publish(ctx, Event) (messageID string, err error) }
func NewPublisher(projectID, topic string, log *slog.Logger) *PubSubPublisher // Close()
type Recording struct{ Err; FailFor }  // Events(), Reset()
func PublishAll(ctx, Publisher, *slog.Logger, []Event) BatchResult
var ErrNoneQueued; type ErrMissingConfig

// events.go
func NewBuilder(baseURL, jwtSecret string) *Builder
func (*Builder) MemberAdded(MemberAddedInput) (Event, error)
func (*Builder) PropAdded([]Recipient, PropAddedInput, correlationID string) ([]Event, error)
func (*Builder) AnnouncementEvents([]Recipient, AnnouncementContent, correlationID string) ([]Event, error)
func (*Builder) ManualEmail(ManualEmailInput) Event

// announcement.go
func ValidateAnnouncement(AnnouncementInput, baseURL string) (AnnouncementContent, error) // *ValidationError
func ResolveButtonLink(link, baseURL string) (string, bool)
func TrimJS, JSLen; consts SubjectMaxLength...

// notifier.go
func NewNotifier(Store, Publisher, *Builder, *slog.Logger) *Notifier
// SWALLOW: no error result
func (*Notifier) MemberAdded(ctx, MemberAddedNotice)
func (*Notifier) PropAdded(ctx, PropAddedNotice)
// REPORT
func (*Notifier) ManualEmail(ctx, ManualEmailNotice) (correlationID string, err error)
func (*Notifier) Announce(ctx, AnnounceInput) (AnnounceResult, error) // ErrNoneQueued, ErrNoTestAddress
func (*Notifier) AnnouncementAudienceSize(ctx, adminID int64) (int, error)

// unsubscribe.go
func NewSigner(secret string) Signer
func (Signer) Sign(userID int64, Type) (string, error)
func (Signer) Verify(token string) (Claims, error) // ErrInvalidToken, ErrNoSecret
func (Signer) UnsubscribeLinks(base string, userID int64, Type) (Links, error)
func EncodeURIComponent(string) string

// handlers.go
func NewHandlers(Signer, *Preferences, baseURL string, *slog.Logger) *Handlers
func (*Handlers) Unsubscribe  // POST /api/unsubscribe
func (*Handlers) UnsubscribePreview // GET /api/v1/unsubscribe-preview (E56)
func (*Handlers) Register(*http.ServeMux)
```

## Wiring (cmd/haruspex)

```go
store := notify.NewPGStore(d.Pool)
pub := notify.NewPublisher(d.Config.GCPProjectID, d.Config.PubSubTopic, slog.Default()) // defer pub.Close()
n := notify.NewNotifier(store, pub, notify.NewBuilder(d.Config.AppBaseURL, d.Config.JWTSecret.Reveal()), slog.Default())
notify.NewHandlers(notify.NewSigner(d.Config.JWTSecret.Reveal()), n.Prefs, d.Config.AppBaseURL, slog.Default()).Register(mux)
```
`n` (a `*notify.Notifier`) is what ops receives; E44/E45 use `n.Prefs`.
E56 sits under `/api/v1` but must be reachable without a session: the auth
middleware must treat `GET /api/v1/unsubscribe-preview` as public.

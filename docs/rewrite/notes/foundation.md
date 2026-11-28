# Foundation task: running note

## State (2026-11-28)

Everything in the brief is written. `gofmt`, `go build ./...`, `go vet ./...`
pass for the whole module (including `internal/rules`). Tests that need no
database pass.

**NOT VERIFIED: the 11 tests that need Postgres have never run.** The local
Docker daemon (OrbStack) stopped answering partway through the task
(`docker version` and `/_ping` hang) and did not recover; those tests skip.
The snapshot itself was generated twice, byte-identical, before the hang.
Once Docker answers, from `api/`:

    go test -count=1 ./internal/testdb ./internal/db ./internal/schema ./cmd/haruspex

Unrun tests: testdb (5: RLS enforced via App, not via Owner, role is
unprivileged, isolation + seed rows, factories), db (3: WithRLS sets/clears
the user, commit/rollback/panic, error classification), schema (2: check
passes on the snapshot as app_user; fails both directions and unreadable),
cmd/haruspex (1: TestServer).

## Regenerating

- Schema snapshot: `node scripts/dump-test-schema.ts` (repo root, Docker).
- Migration manifest: `go generate ./internal/schema` (from `api/`).

## Exported API

### ops (imports nothing from the module)
```go
type Code string // CodeUnauthorized, CodeNotFound, CodeValidation, CodeDatabase, CodeUnknown
type Error struct { Code Code; Message string; Fields map[string][]string }
func (e *Error) Error() string
func (e *Error) Unwrap() error
func (e *Error) WithCause(cause error) *Error
func Unauthorized(message string) *Error
func NotFound(message string) *Error
func Validation(message string) *Error
func ValidationFields(message string, fields map[string][]string) *Error
func Database(message string) *Error
func Unknown(message string) *Error

type View string // ViewRLS, ViewMember
const ScopeRead = "haruspex:read"; const ScopeWrite = "haruspex:write"
type User struct { ID int64; Name, Email string; IsAdmin bool; DeactivatedAt *time.Time;
    CreatedAt, UpdatedAt time.Time; IDPUserID, Username, PictureURL *string }
func (u User) Deactivated() bool
type Caller struct { User User; Impersonator *User; View View; Bearer bool; Scopes []string }
// nil-safe; nil or zero Caller is anonymous
func (c *Caller) Anonymous() bool
func (c *Caller) UserID() (int64, bool)
func (c *Caller) IsAdmin() bool
func (c *Caller) Impersonated() bool
func (c *Caller) RealUser() (User, bool)
func (c *Caller) EffectiveView() View
func (c *Caller) HasScope(scope string) bool
```

### db
```go
type Querier interface { Exec; Query; QueryRow } // pgx.Tx and *Pool
type Pool struct{ ... }
func Open(ctx context.Context, url string) (*Pool, error)
func (p *Pool) Close()
func (p *Pool) Ping(ctx context.Context) error
func (p *Pool) Exec / Query / QueryRow            // ANONYMOUS, no transaction
func (p *Pool) WithRLS(ctx context.Context, actor Actor, fn func(tx pgx.Tx) error) error
func (p *Pool) WithoutUser(ctx context.Context, fn func(tx pgx.Tx) error) error
type Actor struct{ ... }
var Nobody Actor
func User(id int64) Actor
func (a Actor) ID() (int64, bool)

type ViolationKind int // UniqueViolation, ForeignKeyViolation, CheckViolation, RLSRefusal, TriggerException
type Violation struct { Kind ViolationKind; Constraint, Message, Table string }
func AsViolation(err error) (Violation, bool)
func IsUniqueViolation(err error) bool
func IsForeignKeyViolation(err error) bool
func IsCheckViolation(err error) (constraint string, ok bool)
func IsRLSRefusal(err error) bool
func IsTriggerException(err error) (message string, ok bool)
```

### testdb
```go
type DB struct { App *db.Pool; Owner *pgxpool.Pool; AppURL, OwnerURL string }
func New(t testing.TB) *DB
func Ptr[T any](v T) *T
const RoleAdmin, RoleForecaster; KindBinary, KindOneOf, KindAnyOf; DefaultCategoryID int64 = 1
func (d *DB) CreateUser(t, UserOpts) User
func (d *DB) CreateAdminUser(t, UserOpts) User
func (d *DB) CreateDeactivatedUser(t, UserOpts) User
func (d *DB) CreateCompetition(t, CompetitionOpts) Competition        // public
func (d *DB) CreatePrivateCompetition(t, CompetitionOpts) Competition // no dates
func (d *DB) AddMember(t, competitionID, userID int64, role string)
func (d *DB) CreateCategory(t, name string) Category
func (d *DB) CreateProp(t, PropOpts) Prop
func (d *DB) CreateCompetitionProp(t, competitionID int64, PropOpts) Prop
func (d *DB) CreatePersonalProp(t, userID int64, PropOpts) Prop
func (d *DB) CreateChoiceProp(t, kind string, labels []string, PropOpts) (Prop, []PropOption)
func (d *DB) CreateForecast(t, userID, propID int64, probability float64) Forecast
func (d *DB) CreateChoiceForecast(t, userID, propID int64, []OptionProbability) Forecast
func (d *DB) CreateResolution(t, propID int64, outcome bool, ResolutionOpts) Resolution
func (d *DB) CreateVoidResolution(t, propID int64, ResolutionOpts) Resolution
func (d *DB) CreateChoiceResolution(t, propID int64, []OptionOutcome, ResolutionOpts) Resolution
func (d *DB) SetFeatureFlag(t, name string, userID *int64, enabled bool)
func (d *DB) CreateSuggestedProp(t, suggesterUserID int64, SuggestedPropOpts) SuggestedProp
func (d *DB) SetNotificationPreference(t, userID int64, notificationType string, enabled bool)
```

### config
```go
type Secret string // Reveal(); prints as "[redacted]" everywhere else
type Config struct { DatabaseURL Secret; IDPBaseURL, IDPPublicURL, IDPClientID string;
    IDPClientSecret Secret; IDPAudience, MCPResourceURL, AppBaseURL string; JWTSecret Secret;
    PubSubTopic, GCPProjectID, Env, NodeEnv, SentryDSN string; SentryEnabled bool;
    SentryTracesSampleRate float64; LogLevel slog.Level; Port int; WebDist string }
func (c Config) Production() bool
func Load() (Config, error)
```

### httpx
```go
const MaxBodyBytes = 1 << 20
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error // unknown members ignored; body must be one object; *ops.Error VALIDATION_ERROR "Invalid request body"
func DecodeJSONMembers(w http.ResponseWriter, r *http.Request, dst any) (Members, error) // same, plus top-level member names in document order
type Members []string // Has(name) bool: tells an absent member from a null one
func WriteJSON(w http.ResponseWriter, status int, v any)
func WriteError(w http.ResponseWriter, r *http.Request, err error)
func StatusFor(code ops.Code, hasCaller bool) int
func NotFound(w http.ResponseWriter, r *http.Request)
func MethodNotAllowed(w http.ResponseWriter, allow string) // 405 + Allow, code VALIDATION_ERROR (API.md 1.4)
func WithCaller(ctx context.Context, caller *ops.Caller) context.Context
func CallerFrom(ctx context.Context) *ops.Caller
type Middleware func(http.Handler) http.Handler
func Chain(h http.Handler, middlewares ...Middleware) http.Handler
const RequestIDHeader = "X-Request-Id"
func WithRequestID(next http.Handler) http.Handler
func RequestID(ctx context.Context) string
func Recover(next http.Handler) http.Handler
func LogRequests(next http.Handler) http.Handler
type CrossSite struct { AllowedOrigin string; Exempt func(*http.Request) bool } // Exempt skips only the origin half; Content-Type: application/json is always required; every refusal is 403 UNAUTHORIZED "Cross-site request refused"
func (c CrossSite) Check(r *http.Request) *ops.Error
func (c CrossSite) Middleware(next http.Handler) http.Handler
type LogHandler struct{ ... } // slog.Handler, old "[ISO] LEVEL: msg | {json}" format
func NewLogHandler(out, errOut io.Writer, level slog.Leveler) *LogHandler
```

### schema
```go
var Manifest []string // generated
const MigrationTable = "kysely_migration"
type MismatchError struct { Expected, Applied, Missing, Unknown []string }
func Compare(expected, applied []string) error
func Check(ctx context.Context, q db.Querier) error
func CheckAgainst(ctx context.Context, q db.Querier, expected []string) error
// schema/manifestgen: ReadNames(dir string) ([]string, error); Render(names []string) []byte
```

### web
```go
func New(dist string) *Handler // http.Handler
func (h *Handler) Available() bool
func IsAPIPath(p string) bool
```

### cmd/haruspex (package main)
```go
type Deps struct { Config config.Config; Pool *db.Pool }
func Routes(mux *http.ServeMux, d Deps) // routes.go: one line per package
```

## Left
Nothing to write. Run the database tests once Docker answers.

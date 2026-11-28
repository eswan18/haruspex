# Foundation task: running note

Order: ops, db, testdb, config, httpx, schema, web, cmd/haruspex, then
`go mod tidy` + `internal/deps/deps.go`.

## Finished

### Schema snapshot
- `scripts/dump-test-schema.ts` writes `api/internal/testdb/schema.sql`.
  Regenerate: `node scripts/dump-test-schema.ts` from the repo root (Docker
  needed, about 4 s). Two runs produce identical bytes.
- It is schema + the seed rows the migrations leave (5 categories, user 1
  "System Admin", competitions 1-3, one feature flag) + 47 `kysely_migration`
  rows (bootstrap row removed) + `app_user` and its grants.

### `ops` (types only; imports nothing from the module)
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
// all nil-safe; nil or zero Caller is anonymous
func (c *Caller) Anonymous() bool
func (c *Caller) UserID() (int64, bool)
func (c *Caller) IsAdmin() bool
func (c *Caller) Impersonated() bool
func (c *Caller) RealUser() (User, bool)
func (c *Caller) EffectiveView() View
func (c *Caller) HasScope(scope string) bool
```

## Left
db, testdb, config, httpx, schema (+ cmd/genmanifest), web, cmd/haruspex,
go mod tidy + deps.go, final gates.

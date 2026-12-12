# Auth task (2a): running note

## State (2026-11-28)

DONE, except that the four Postgres tests have never run (Docker is down).

`gofmt -l api/internal/auth` prints nothing. From `api/`:
`go vet ./internal/auth/... ./cmd/...`, `go test -count=1 ./internal/auth/... ./cmd/...`
(also with `-race`) and `go build ./...` pass. 29 top-level tests, 362
subtests pass with no database.

**NOT VERIFIED: `userstore_pg.go` has never run against Postgres.** Its four
tests skip without Docker: `TestPGUserStoreFind`,
`TestPGUserStoreCreateFromClaims`, `TestPGUserStoreSyncFromClaims`,
`TestPGUserStoreRecordActiveDay` (all in `userstore_pg_test.go`). Once Docker
answers: `cd api && go test -count=1 -run TestPGUserStore ./internal/auth/`.
The wiring in `cmd/haruspex/server.go` is likewise only exercised by
`TestServer`, which also needs Docker; the auth tests reproduce that wiring
in `helpers_test.go` (`wire`).

## Files (`api/internal/auth/`)

| File | What |
|---|---|
| `service.go` | `Service`, `New`, `NewFromPool`, `Register`, `Wait` |
| `validate.go`, `jwks.go` | Token validation (session and bearer), the remote key set |
| `caller.go` | Token subject -> `ops.Caller`; impersonation resolution |
| `impersonation.go` | The `impersonate` cookie value: sign and verify |
| `middleware.go` | The `/api/v1` session middleware and the refresh rules |
| `refresh.go` | Collapsing concurrent refreshes; remembering results |
| `idp.go` | Calls to identity: code exchange, refresh (+ classification), userinfo |
| `bearer.go` | The bearer gate shared with MCP; challenges; `HasAuthorization` |
| `oauth.go` | `GET /oauth/login`, `GET /oauth/callback` |
| `endpoints.go` | E51 `/me`, E52/E53 `/impersonation`, E54 `/logout`, E55 `/config` |
| `userstore.go` | The `UserStore` interface (all database access) |
| `userstore_pg.go` | pgx implementation |
| `memstore.go` | `MemoryUserStore`, the in-memory fake (usable by other packages' tests) |
| `activedays.go`, `cookies.go`, `encoding.go` | Active-day record; cookie attributes; JS-compatible encoders |

Outside the directory: `cmd/haruspex/routes.go` (import, `Deps.Auth` field,
the line `d.Auth.Register(mux)`) and `cmd/haruspex/server.go` (import; build
`d.Auth` when nil; `Exempt: auth.HasAuthorization` on the cross-site check;
`d.Auth.Middleware(mux)` inside it). `server.go` had to change because that
is where `httpx.CrossSite` is built and where `/api/v1/` is wrapped.

## Exported API

```go
// Service
type Options struct { Config config.Config; Users UserStore; HTTPClient *http.Client; Now func() time.Time; Random io.Reader }
type Service struct{ ... }
func New(o Options) *Service
func NewFromPool(cfg config.Config, pool *db.Pool) *Service
func (s *Service) Register(mux *http.ServeMux)               // /oauth/login, /oauth/callback, E51-E55
func (s *Service) Middleware(next http.Handler) http.Handler // around everything under /api/v1/
func (s *Service) Wait()                                     // background active-day writes
func (s *Service) Validator() *Validator
func Impersonating(ctx context.Context) bool                 // the E51 flag for this request
func HasAuthorization(r *http.Request) bool                  // pass as httpx.CrossSite.Exempt

// Validation
type ValidatorConfig struct { IDPBaseURL, Issuer, SessionAudience, BearerResource string; HTTPClient *http.Client; Now func() time.Time }
type Validator struct{ ... }
func NewValidator(c ValidatorConfig) *Validator
func (v *Validator) ValidateSession(ctx context.Context, token string) (SessionClaims, error)
func (v *Validator) ValidateBearer(ctx context.Context, token string) (BearerClaims, error)
func (v *Validator) BearerConfigured() bool
type SessionClaims struct { Subject string; Username, Email *string; ExpiresAt time.Time }
type BearerClaims struct { Subject, ClientID string; Scopes []string; ExpiresAt time.Time }
func (c BearerClaims) HasScope(scope string) bool
var ErrNoToken, ErrInvalidToken, ErrKeysUnreachable, ErrInsufficientScope,
    ErrNotConfigured, ErrAudienceNotConfigured, ErrUnknownUser, ErrDeactivated error

// Resolving the caller
type SessionCaller struct { Caller *ops.Caller; Real ops.User; ImpersonationCookieValid bool }
func (s *Service) ResolveSession(ctx context.Context, subject, impersonateCookie string) (SessionCaller, error)
func (s *Service) ResolveBearer(ctx context.Context, claims BearerClaims) (*ops.Caller, error)

// The bearer gate, for /mcp (and used by Middleware)
type BearerError struct { Kind error; Status int; Message, OAuthError, Challenge, RetryAfter string }
func (e *BearerError) Error() string
func (e *BearerError) Unwrap() error
func (e *BearerError) WriteHeaders(w http.ResponseWriter)   // WWW-Authenticate, Retry-After
func (s *Service) VerifyBearer(ctx context.Context, r *http.Request) (BearerClaims, error)
func (s *Service) RequireScope(claims BearerClaims, scope string) error
func (s *Service) ResolveBearerRequest(ctx context.Context, r *http.Request, claims BearerClaims) (*ops.Caller, error)
func (s *Service) AuthenticateBearer(ctx context.Context, r *http.Request) (*ops.Caller, BearerClaims, error)
func (s *Service) ResourceMetadataURL() string

// Users
type UserStore interface {
    FindByIDPSubject(ctx context.Context, sub string) (*ops.User, error) // (nil, nil) when none
    FindByID(ctx context.Context, id int64) (*ops.User, error)
    CreateFromClaims(ctx context.Context, u NewUser) (*ops.User, error)
    SyncFromClaims(ctx context.Context, id int64, p ProfileSync) error
    RecordActiveDay(ctx context.Context, userID int64, day string) error
}
type NewUser struct { IDPUserID, Email, Name string; Username, PictureURL *string }
type ProfileSync struct { Email, Name, Username, PictureURL *string }
type PGUserStore struct{ ... }
func NewPGUserStore(pool *db.Pool) *PGUserStore
type MemoryUserStore struct { FindErr, CreateErr, SyncErr, ActiveDayErr error; ... }
func NewMemoryUserStore() *MemoryUserStore
func (m *MemoryUserStore) Add(u ops.User) ops.User
func (m *MemoryUserStore) Update(id int64, change func(*ops.User)) bool
func (m *MemoryUserStore) Delete(id int64)
func (m *MemoryUserStore) Len() int
func (m *MemoryUserStore) ActiveDayWrites(userID int64, day string) int
```

For MCP: call `AuthenticateBearer(ctx, r)`; on a `*BearerError` call
`WriteHeaders(w)`, write `Status`, and build the MCP body from `OAuthError`
and `Message` (a no-token refusal has an empty `OAuthError`: the old body had
only `error_description`). Per-tool scope: `RequireScope(claims, scope)`.

## Which queries run as whom

All four user queries run on the pool directly, with no current user, as the
old code used its bare connection (`users` / `v_users` have no row-level
security). Only `RecordActiveDay` runs under `WithRLS(db.User(id))`.

## Deviations from the old behaviour

1. **`IDP_AUDIENCE` unset refuses every session token** (old: audience
   unchecked). `config` still treats the variable as optional, so it is
   enforced here: `ValidateSession` returns `ErrAudienceNotConfigured`, and
   `New` logs an error once at start. `config` should make it required.
2. **Session tokens: algorithm pinned to ES256** (old: whatever the key
   allowed).
3. **Session tokens: `exp` is required** (old: a token without one never
   expired as far as validation went) and `sub` must be a non-empty string.
4. **Every `/api/v1` request validates the token fully** (old proxy read only
   `exp`). Per DESIGN.
5. **Concurrent refreshes are collapsed per process, and the result is
   remembered**: success and rejection for 60 s, a no-verdict failure for
   30 s. Requests still carrying the spent refresh token get the same new
   cookies. Side effect: for 60 s this process hands the new tokens to anyone
   presenting the old refresh token. Two replicas can still race.
6. **The middleware never redirects or answers for a cookie request.** The
   proxy's "signed-out response" is now an anonymous caller. Two visible
   consequences: a token within 60 s of expiry with no refresh token still
   works until it expires (the proxy redirected at once); and after a
   rejected grant the request is anonymous even on `/`-like endpoints (the
   proxy let a still-valid token render that one page).
7. **Impersonation cookie numbers must be plain decimal integers** (old:
   `parseInt`, so `12abc` read as 12 before re-signing). Unobservable for
   cookies the app issued.
8. **A database error loading the impersonation target ignores the cookie**
   (old: threw, page error).
9. **Code exchange and userinfo have a 15 s timeout** (old: none).
10. **Log lines**: the state-mismatch line no longer includes the received
    state; identity's error bodies are never logged (only the status and the
    OAuth error code); an unreachable key source during cookie validation is
    now logged at error (old: silent).
11. `Cache-Control: no-store` is set by the middleware on every `/api/v1`
    response (API.md requires it; nothing else set it).

## Quirks reproduced on purpose

- Sign-out cleared only `token` (T5 / quirk 6). Reproduced at first; fixed
  on 2026-12-01, when it began clearing `refresh_token`, `impersonate` and
  `refresh_backoff` too (DECISIONS.md, 36).
- The callback syncs the profile before the deactivated check, which reads
  the pre-sync row (quirk 7, issue #253).
- A failed profile sync is ignored (quirk 8).
- The `oauth_*` cookies are cleared only on success (quirk 9).
- A lookup error in the callback is treated as "not found" and surfaces as
  "Failed to create user".
- `/login?error=` carries identity's `error_description` verbatim (quirk 5).
- State compared with plain `!=`.
- Unreachable keys, database errors and forged tokens all look like "signed
  out" to a cookie session (quirk 13).
- No clock tolerance on `exp` (quirk 15); 10 min key reuse, 30 s unknown-kid
  cooldown, 5 s fetch timeout (quirk 16). Ported as "stale keys are never
  used when a refetch fails"; since DECISIONS.md 79 the last good set is kept
  for an hour past its 10 minutes while the refetch fails.
- Session path does not check `typ`, scope, `email_verified` or revocation.
- An invalid `impersonate` cookie is ignored, not cleared (quirk 21); the
  target's `is_admin` is not re-checked at resolution; future-dated cookies
  pass; `stopImpersonation` has no authorization check (quirk 20).
- `impersonating` in `/me` is computed from the admin and the cookie alone.
- A `refresh_token` cookie with no `token` cookie is never used. Since the
  `token` cookie's Max-Age equals the token's lifetime, the browser drops it
  at expiry, so a refresh only happens for a request in the last 60 s.
- A `token` cookie that is not a JWT at all triggers a refresh when a refresh
  token is present.
- `redirect_uri` is `APP_BASE_URL + "/oauth/callback"` by plain concatenation.
- Bearer: scope floor checked before the user lookup; `invalid_client`,
  `server_error`, `temporarily_unavailable` keep the session; an unknown
  `kid` is 401, not 503.
- Cookie values are percent-encoded on write and decoded on read, as the old
  framework's jar did, so cookies already in browsers at the cutover parse.

## Not done / for others

- Active days are recorded here (cookie sessions, real user), because the old
  `getUserFromCookies` did it; the old callback did not.
- `/oauth/logout` appears in DESIGN.md's path table but in no inventory and
  not in the brief. Not built; sign-out is E54.
- `internal/deps/deps.go` can drop its `go-jose` import now (not my file).
  `go-oidc` and `oauth2` are not used by this package.

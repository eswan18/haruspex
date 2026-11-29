# Platform inventory: authentication, sessions, request gating, configuration, deployment

Scope: what the existing Next.js 16 app does today, for people who will reimplement it without reading it.
Nothing here is a proposal. Paths are relative to the haruspex repo root unless they start with a sibling
repo name (`identity/`, `bifrost/`, `infra/`). Citations are `path:line`.

Versions in use: `next` 16.4.6, `jose` 6.2.18, `@sentry/nextjs` 11.16.0, Node 24 (`.nvmrc` 24.5.0, `Dockerfile:1`).

Things I could not verify from code, flagged where they appear:
- The redirect URIs actually registered for the haruspex client (they live in identity's database, not in any repo).
- Whether server-side Sentry events arrive from staging/prod (section 8 explains why the code suggests they do not).
- The live values of any secret.

---

## 1. Summary and traps

1. Haruspex stores no passwords. Sign-in is OAuth 2.0 authorization-code + PKCE (S256) against the fleet's `identity` IdP.
2. The **session is the IdP's access token itself**, a 1-hour ES256 JWT, kept verbatim in an httpOnly cookie named `token`.
3. A second cookie `refresh_token` (30 days) holds the IdP refresh token. There is no server-side session store.
4. Every request passes `proxy.ts` (Next 16's name for middleware). It never verifies a signature; it only reads `exp`.
5. Signature, issuer and audience are verified later, per request, by `validateIDPToken` inside `getUserFromCookies`.
6. The proxy refreshes the access token when it is within 60 s of expiry, and forwards the new token to the same request.
7. Only an OAuth error body from the IdP ends a session. Timeouts, 5xx, 429 and unparseable bodies keep it and set a 30 s backoff cookie.
8. Users are rows in `users`, keyed to the IdP by `idp_user_id` = the token's `sub`. First sign-in creates the row.
9. Every sign-in overwrites `email`, `username`, `picture_url` (and `name` when the IdP has one) from the IdP.
10. `deactivated_at` is checked **after** that sync, and again on every request.
11. Admins can impersonate non-admin, active users for 1 hour via an HMAC-SHA256 cookie `impersonate` keyed by `JWT_SECRET`.
12. Row-level security follows whatever user id the caller passes to `withRLS`, so impersonation changes RLS too.
13. `/mcp` is separate: bearer token, never cookies, audience `MCP_RESOURCE_URL`, scopes `haruspex:read` / `haruspex:write`.
14. Two IdP URLs exist: `IDP_PUBLIC_URL` (browser redirects, expected `iss`) and `IDP_BASE_URL` (server-to-server, in-cluster).
15. `APP_BASE_URL` is the app's own public origin; redirects and `redirect_uri` are built from it, not from the request.
16. One Docker image serves staging, prod and previews. Nothing environment-specific is baked in except a shared public Sentry DSN.
17. Build: Cloud Build on push to `main`, tag = 7-char short SHA only. No `latest` tag.
18. Staging auto-deploys via ArgoCD Image Updater (`regexp:^[a-f0-9]{7,}$`); prod moves only on `bif promote haruspex`.
19. A `migrate` initContainer (`node /app/migrate/index.js`) runs before the app, as the database owner, from its own secret.
20. The app itself runs as the unprivileged `app_user` role and **exits non-zero at boot** if the schema does not match its build.
21. Health: `GET /api/health` -> 200 `{"status":"ok","timestamp":<ISO>}` with permissive CORS. It touches no database.
22. Staging is `staging.haruspex.fyi` (tailnet only, nginx ingress + cert-manager). Prod is `haruspex.fyi` via Cloudflare Tunnel (no Ingress object).
23. Bifrost previews render from `k8s/haruspex-base` plus `k8s/haruspex-staging/configmap-env.yaml` and need `cloudbuild-preview.yaml`.
24. Logs are single text lines `[ISO] LEVEL: message | {json}` on stdout/stderr. Not JSON-structured.
25. The e2e suite runs the real standalone server against Testcontainers Postgres and a stub IdP on ports 3100/3101.
26. CI (`pr-checks.yml`) has two jobs, `PR Checks` and `Smoke`, each about 2 minutes.

### Traps

| # | Trap | Where |
|---|---|---|
| T1 | `IDP_AUDIENCE` must equal the haruspex client's default resource in identity (`ethanswan:haruspex`). identity signs every app's tokens with one key; without the check any other app's token is a valid haruspex session. Unset means **unchecked**. Change one side only and everyone is signed out. | `lib/idp/client.ts:228-235` |
| T2 | identity refresh tokens are single-use with reuse detection: presenting a spent one revokes the whole sign-in. The proxy does not serialise refreshes (two parallel requests, or two pods, can both spend the same token) and uses a 3 s timeout. | `proxy.ts:158-180`, `lib/idp/client.ts:106,169`, `identity/docs/client-integration.md` "Step 3b" |
| T3 | The proxy passes any unexpired-looking `token` cookie. A forged or wrong-audience token is not redirected to `/login`; pages render their signed-out state in place. | `proxy.ts:143-145`, `e2e/signed-out.e2e.ts:48` |
| T4 | `redirect` on `/login` is double-encoded by the proxy and decoded once more by the page. | `proxy.ts:117-120`, `app/login/page.tsx:9-11` |
| T5 | Sign-out clears only `token`. `refresh_token` and `impersonate` survive; the IdP session is untouched. | `lib/auth/logout.ts:9-15` |
| T6 | Token exchange, refresh, userinfo and JWKS go to `IDP_BASE_URL`; the authorize redirect and the expected `iss` use `IDP_PUBLIC_URL`. Swap them and either pods cannot reach the IdP or every token fails issuer validation. | `lib/idp/client.ts:14-17,71,82,158,197,217,271` |
| T7 | The token/authorize `redirect_uri` is `${APP_BASE_URL}/oauth/callback` and must match byte-for-byte between the two calls and the IdP's registration. | `app/oauth/login/route.ts:25`, `app/oauth/callback/route.ts:77` |
| T8 | `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` is a build arg. Unpinned, every deploy breaks forms on already-open pages. (Specific to Next server actions; the rewrite needs whatever equivalent keeps open pages working across a deploy.) | `Dockerfile:24-30`, `cloudbuild.yaml:14-15,37` |
| T9 | The base Deployment's image tag `:override-required` must never exist. ArgoCD's kustomize image override replaces it by image **name**; the initContainer uses the same name so both are replaced together. | `k8s/haruspex-base/deployment.yaml:29-44`, `k8s/manifests.test.ts:45-57` |
| T10 | The app container must never receive the owner database URL. | `k8s/manifests.test.ts:96-109` |
| T11 | A throw at startup leaves Next serving 500s forever (including `/api/health`); the schema check therefore calls `process.exit(1)`. | `lib/migrations/startup.ts:17-41` |
| T12 | Outside K8s (`K8S` != `"1"`) the app loads `.env.<ENV>` with `override: true` and fails if the file is missing. The e2e harness sets `K8S=1` for exactly this reason. | `instrumentation.ts:5-9`, `lib/environment.ts:34-45`, `e2e/global-setup.ts:57-60` |

---

## 2. Sign-in, sign-out, refresh, per-request validation

### 2.1 Cookies (complete list for this area)

All are set with `Path=/`, `HttpOnly`, `SameSite=Lax`, and `Secure` only when `NODE_ENV === "production"`. None sets `Domain`.

| Name | Value | Max-Age | Set by | Cleared by |
|---|---|---|---|---|
| `oauth_state` | 64 hex chars (32 random bytes) | 600 s | `app/oauth/login/route.ts:31-37` | callback success `app/oauth/callback/route.ts:163` |
| `oauth_code_verifier` | 128 hex chars (64 random bytes) | 600 s | `app/oauth/login/route.ts:40-46` | callback success `:164` |
| `oauth_return_url` | a same-site path (output of `safeReturnPath`), default `/` | 600 s | `app/oauth/login/route.ts:49-55` | callback success `:165` |
| `token` | the IdP access token (JWT), verbatim | `expires_in` from the IdP (identity: 3600) | callback `:143-149`; proxy refresh `proxy.ts:169-172` | `logout()` `lib/auth/logout.ts:9-15` (empty value, Max-Age 0); proxy on rejected grant `proxy.ts:207` |
| `refresh_token` | the IdP refresh token, verbatim; only set if the IdP returned one | 2592000 s (30 days) | callback `:152-160`; proxy on rotation `proxy.ts:174-179` | proxy on rejected grant `proxy.ts:208-211`. **Not** by logout. |
| `refresh_backoff` | `"1"` | 30 s | proxy on a non-terminal refresh failure `proxy.ts:193-196` | proxy on rejected grant `proxy.ts:212-215`; otherwise expires |
| `impersonate` | `{userId}:{adminId}:{timestampMs}:{hex hmac}` | 3600 s | `lib/auth/impersonation.ts:89-95` | `stopImpersonation()` `:113` |

The three `oauth_*` cookies are **not** cleared on any failure path, including the deactivated-user refusal
(`app/oauth/callback/route.test.ts:291`). They expire on their own.

### 2.2 Sign-in, step by step

All redirects produced by the app are `NextResponse.redirect`, i.e. HTTP **307**.
`baseUrl` below means `process.env.APP_BASE_URL ?? <request origin>` (`app/oauth/login/route.ts:15`, `app/oauth/callback/route.ts:24`, `proxy.ts:110`).

1. **Browser requests a gated page while signed out**, e.g. `GET /account?tab=1`.
   Proxy answers `307 Location: {baseUrl}/login?redirect=<double-encoded path+query>` (`proxy.ts:110-122`).
   For `/` no `redirect` parameter is added (`proxy.ts:113`); `/` and `/help` are served in place anyway (section 3).
2. **`GET /login?redirect=...&error=...`** (`app/login/page.tsx:3-14`). Server component. Reads `redirect` (applies `decodeURIComponent`
   once on top of the framework's own decoding; default `/`) and `error`. Renders the sheet (`app/login/login-sheet.tsx:155-200`):
   heading "Sign in"; if `error` is present an alert block labelled "Authentication failed" with the error text verbatim;
   one button "Continue" (shows "Redirecting…" and is disabled once clicked or while the route is loading); note
   "You'll be redirected to your identity provider."
   The button does a client-side navigation to `/oauth/login?returnUrl=<encodeURIComponent(redirect)>` (`login-sheet.tsx:164-167`).
3. **`GET /oauth/login?returnUrl=...`** (`app/oauth/login/route.ts:11-72`):
   - `returnUrl = safeReturnPath(query.returnUrl, baseUrl)` (section 3.4). Missing -> `/`.
   - `state` = 32 random bytes as lowercase hex (64 chars). `code_verifier` = 64 random bytes as hex (128 chars)
     (`lib/idp/client.ts:289-295`, Web Crypto `getRandomValues`). 128 is the RFC 7636 maximum.
   - `code_challenge` = base64url-without-padding(SHA-256(ASCII verifier)) (`lib/idp/client.ts:301-306`); 43 chars.
   - Sets `oauth_state`, `oauth_code_verifier`, `oauth_return_url`.
   - `307 Location: {IDP_PUBLIC_URL}/oauth/authorize?response_type=code&client_id={IDP_CLIENT_ID}&redirect_uri={baseUrl}/oauth/callback&scope=openid+profile+email&state=...&code_challenge=...&code_challenge_method=S256`
     (`lib/idp/client.ts:56-72`; parameter order as listed, `URLSearchParams` encoding). No `resource`, no `nonce`, no `prompt`.
   - Any exception: logs "Failed to initiate OAuth login" and `307 -> {baseUrl}/login?error=Failed+to+start+login` (`:66-71`).
4. **IdP** authenticates the user (password, MFA, consent are all the IdP's) and redirects the browser to
   `{baseUrl}/oauth/callback?code=...&state=...` (identity also appends `iss`, which haruspex ignores), or with `error` / `error_description`.
5. **`GET /oauth/callback`** (`app/oauth/callback/route.ts:17-182`), checks in this exact order:

   | Order | Condition | Response | Log |
   |---|---|---|---|
   | a | `error` query param present | `307 -> /login?error=<encodeURIComponent(error_description or error)>` | error "OAuth error from IDP" (`:27-38`) |
   | b | `code` or `state` missing | `307 -> /login?error=Missing+authorization+code` | error (`:40-45`) |
   | c | no `oauth_state` cookie, or `state` != cookie (plain `!==`, not constant-time) | `307 -> /login?error=Invalid+state` | error with the received state (`:58-66`) |
   | d | no `oauth_code_verifier` cookie | `307 -> /login?error=Missing+code+verifier` | error (`:68-73`) |
   | e | token exchange (below) | | |
   | f | `validateIDPToken(access_token)` (2.6) | | |
   | g | `fetchUserInfo(access_token)` | | |
   | h | look up user by `idp_user_id = claims.sub` in `v_users` | | |
   | i | create or sync (2.3) | create returned null -> `307 -> /login?error=Failed+to+create+user` (`:105-113`) | |
   | j | `user.deactivated_at` set | `307 -> /login?error=Account+is+deactivated`; no session cookies set; `oauth_*` cookies kept (`:131-139`) | warn |
   | k | success | set `token`, maybe `refresh_token`, delete the three `oauth_*` cookies, `307 -> new URL(returnUrl, baseUrl)` (`:143-173`) | info "Successful IDP login" |
   | any throw in e-k | | `307 -> /login?error=Authentication+failed` (`:174-181`) | error "OAuth callback error" |

   `returnUrl` here is `safeReturnPath(cookie oauth_return_url, baseUrl)`, re-validated because the cookie is client-held (`:52-55`).
   It is computed before the state check but used only on success.

   **Token exchange** (`lib/idp/client.ts:77-103`): `POST {IDP_BASE_URL}/oauth/token`,
   `Content-Type: application/x-www-form-urlencoded`, body
   `grant_type=authorization_code&code=...&redirect_uri={baseUrl}/oauth/callback&client_id=...&client_secret=...&code_verifier=...`.
   Client authentication is `client_secret_post` (credentials in the body, no `Authorization` header). No timeout.
   Non-2xx throws `Failed to exchange code for tokens: <body>`. Response JSON fields read: `access_token`, `expires_in`,
   `refresh_token` (optional). `token_type`, `scope`, `id_token` are ignored. **The ID token is never used.**

   **Why the internal URL:** pods cannot resolve the IdP's external hostname (Cloudflare / Tailscale MagicDNS), and the
   in-cluster hop avoids ingress and TLS (`lib/idp/client.ts:14-15`, fleet notes "Inter-service communication").
   The browser-facing authorize URL and the JWT `iss` are the public URL.

   **Userinfo** (`lib/idp/client.ts:270-284`): `GET {IDP_BASE_URL}/oauth/userinfo` with `Authorization: Bearer <access_token>`.
   Non-2xx throws (-> "Authentication failed"). Fields read: `given_name`, `family_name`, `picture`.

### 2.3 What the callback does with the user

Source: `app/oauth/callback/route.ts:88-128`, `lib/db_actions/identity-login-flag.ts`.

`nameFromIdp` = `given_name` and `family_name`, each trimmed, empties dropped, joined by one space; null if none (`lib/idp/client.ts:312-317`).

| Case | Column | Value |
|---|---|---|
| **No row with `idp_user_id = sub`** -> `INSERT INTO users` (`identity-login-flag.ts:63-74`) | `idp_user_id` | `claims.sub` |
| | `email` | `claims.email` (access-token claim, not userinfo) |
| | `name` | first truthy of: `nameFromIdp`, `claims.username`, `claims.email.split("@")[0]` (`route.ts:96`) |
| | `username` | `claims.username` or null |
| | `picture_url` | `userinfo.picture` or null |
| | `is_admin` | `false` |
| **Row exists** -> `UPDATE users ... WHERE id` (`identity-login-flag.ts:118-131`) | `email` | `claims.email` (always overwritten) |
| | `username` | `claims.username` or null (always overwritten, so it can be nulled) |
| | `picture_url` | `userinfo.picture` or null (always overwritten) |
| | `name` | `nameFromIdp` only when non-empty; otherwise left alone |

Notes that matter:
- Both writes use the plain `db` connection, **not** `withRLS` (no `app.current_user_id` set).
- An insert failure (for example a database constraint) is caught, logged, and surfaces as "Failed to create user" (`identity-login-flag.ts:93-102`).
- A sync failure is caught and returns `false`, which the callback **ignores**; sign-in proceeds (`route.ts:122-127`).
- **Order:** create/sync happens first, then the `deactivated_at` check on the row as read *before* the sync (`route.ts:88,131`).
  So a deactivated user's email/username/picture/name are still updated by a refused sign-in.
- There is no matching by email: a new `sub` always creates a new row. (`scripts/merge-duplicate-user.ts` exists for cleaning that up by hand; it reads `ADMIN_DATABASE_URL`.)
- `email_verified` is carried in the claims type but never checked.

### 2.4 Sign-out

`logout()` is a server action (`lib/auth/logout.ts:6-17`): sets `token` to `""` with `Max-Age=0` (same flags), then `revalidatePath("/")`.
The client hook (`hooks/useLogout.ts:5-18`) calls it, `console.log("Logged out")`, re-fetches `/api/me`, and optionally navigates.

What it does **not** do: clear `refresh_token`, clear `impersonate`, clear `refresh_backoff`, call the IdP's revoke endpoint, or end the
IdP's own browser session. After sign-out, the next gated request has no `token`, so the proxy redirects to `/login`
without attempting a refresh (`proxy.ts:137-140`); the leftover `refresh_token` is inert until overwritten or expired.

### 2.5 Token refresh

Performed only in `proxy.ts`, only on non-public routes, only when a `token` cookie is present.

- **When:** `isTokenNearExpiry(token, now, 60)` (`proxy.ts:36,143`; `lib/auth/token-refresh.ts:29-37`). The payload is base64url-decoded
  **without signature verification**. True when `exp * 1000 < now + 60000`, and also when the token is not decodable, has fewer
  than two dot-separated parts, or has no numeric `exp`.
- **How:** `POST {IDP_BASE_URL}/oauth/token`, form body `grant_type=refresh_token&refresh_token=...&client_id=...&client_secret=...`,
  3000 ms abort timeout (`lib/idp/client.ts:155-181`). No `scope`, no `resource`.
- **Success** (`proxy.ts:160-180`): response must have truthy `access_token` and `expires_in`, else it is treated as a transient failure.
  The new token is written into the **incoming request's** cookies so handlers in the same request see it (`:167-168`), and
  `Set-Cookie: token=<new>; Max-Age=<expires_in>`. If the response includes `refresh_token`, that cookie is replaced with `Max-Age=2592000`.
- **Failure classification** (`lib/idp/client.ts:112-144,172-178`): on a non-2xx response the body is parsed as JSON.
  If `body.error` is a string **and** not one of `server_error`, `temporarily_unavailable`, `invalid_client`, the grant is finished
  (`RefreshTokenRejectedError`). Everything else (those three codes, non-JSON bodies, JSON that is not an object with a string `error`,
  network errors, the timeout) is a plain error.

  | IdP answer | Verdict | Test |
  |---|---|---|
  | 400 `invalid_grant`, `invalid_scope`, `invalid_request`, or any other string code | session over | `lib/idp/client.test.ts:133-169` |
  | `server_error` (any status), 401 `invalid_client`, 429 plain text, 500/504 empty, 502 HTML | keep session | `:171-186` |
  | 400 with body `null`, `"invalid_grant"` (bare string), `[]`, `7` | keep session | `:188-200` |

- **Session over** (`proxy.ts:200-216`): log info; respond as for a signed-out request (pass through on `/` and `/help`, 401 for a server
  action, else redirect to login) **and** clear `token`, `refresh_token`, `refresh_backoff`.
- **Keep session** (`proxy.ts:187-198`, `keepSession` `:80-94`): log warn "Token refresh failed; keeping the session"; set `refresh_backoff=1`
  for 30 s; cookies untouched. Then: if the token is not yet actually expired (buffer 0) pass through; if expired, pass through on `/` and `/help`,
  otherwise respond as signed-out (redirect/401) **without clearing cookies**.
- **Backoff** (`proxy.ts:153-156`): while `refresh_backoff` is present the IdP is not called at all and the same `keepSession` answer is given.
  The backoff cookie is not re-set on skipped requests (`proxy.test.ts:425`).
- **Races (as built):** no lock, no de-duplication. Parallel requests carrying the same near-expiry token each call the IdP with the same
  refresh token. identity rotates refresh tokens on every use and treats reuse of a spent one as theft, revoking the whole sign-in
  (`identity/docs/client-integration.md`, "Refresh tokens are single-use"). Prod runs 2 replicas, so in-process de-duplication would not cover it either.
  Also: sign-ins stop refreshing 90 days after the original sign-in regardless of rotation (same document).
- `/api/me` is a public route, so it never triggers a refresh; with an expired token it returns `null` until some gated request refreshes.

### 2.6 Per-request session validation

Entry points (`lib/get-user.ts`): `getUserFromCookies()` (`:73-116`, honours impersonation), `getRealUserFromCookies()` (`:122-128`),
`getImpersonatingAdmin()` (`:134-157`), `getUserFromToken(token)` (`:191-193`). All funnel through `getUserFromIDPToken` (`:163-186`):

1. `validateIDPToken(token)`.
2. `SELECT * FROM v_users WHERE idp_user_id = claims.sub`, exactly one row required.
3. If `deactivated_at` is set: warn "Deactivated user attempted access via IDP", return null.
4. **Any** exception (bad token, IdP keys unreachable, no such user, database error) returns null. Nothing is logged for these.

There is no per-request cache in this module: a page that calls `getUserFromCookies()` several times verifies the token and queries the user several times.

`getUserFromCookies` additionally schedules `recordActiveDay(realUser.id)` after the response (`:90`, `lib/active-days.ts:33-55`):
at most one `INSERT ... ON CONFLICT DO NOTHING` into `user_active_days (user_id, day)` per user per UTC day per process, always for the
**real** user, never the impersonated one.

`validateIDPToken` (`lib/idp/client.ts:213-264`):

| Aspect | Behaviour |
|---|---|
| Library call | `jose.jwtVerify(token, jwks, { issuer: IDP_PUBLIC_URL })` (`:216-218`) |
| Algorithm | Not pinned in code. Whatever the matching JWKS key allows; identity signs ES256 (`identity/pkg/jwt/jwt.go:96`). |
| Key source | `GET {IDP_BASE_URL}/.well-known/jwks.json` via `jose.createRemoteJWKSet` (`:197-198`), selected by `kid`. |
| Key caching | The key-set object is rebuilt every 60 minutes (`:184-199`). Inside it jose applies its defaults: keys reused for up to 10 minutes, at most one refetch per 30 s when an unknown `kid` appears, 5 s fetch timeout. Module-level, per process. Shared with the `/mcp` gate (`lib/mcp/auth.ts:142-146`). |
| Issuer | Must equal `IDP_PUBLIC_URL` exactly (string compare; a trailing slash matters). |
| Audience | Checked by hand after verification (`:219-235`): `aud` normalised to an array; if `IDP_AUDIENCE` (trimmed) is non-empty it must be an element. Missing `aud` fails. If `IDP_AUDIENCE` is unset or blank the audience is **not checked**. |
| MCP exclusion | If `MCP_RESOURCE_URL` (trimmed) is non-empty and is an element of `aud`, reject (`:243-251`). Exact element match, not substring (`lib/idp/client.test.ts:348`). |
| Expiry | `exp` enforced when present; `nbf` likewise. `exp` is not a required claim here. |
| Clock skew | None (jose default tolerance 0). |
| `typ` header | Not checked (the MCP gate does require `at+jwt`; the web session does not). |
| Revocation | Not checked; no introspection call (`:207-211`). A revoked access token works until `exp`. |
| Scope | Not checked. |
| Returned claims | `sub`, `username`, `email`, `email_verified`, `scope`, `iss`, `aud`, `exp`, `iat` (unchecked casts). Only `sub`, `email`, `username` are used. |
| Refusal logs | warn "Refused a token minted for another audience" `{sub, aud}`; warn "Refused an MCP access token as a web session token" `{sub}`. The token itself is never logged. |

Module load requires `IDP_BASE_URL` and `IDP_PUBLIC_URL`; importing `lib/idp/client.ts` without them throws
`Missing required environment variable: <NAME>` (`:8-17`). That is why the Docker build and CI set dummy values.

### 2.7 The three small API routes

| Route | Gate | Behaviour |
|---|---|---|
| `GET /api/me` (`app/api/me/route.ts`) | public | 200 JSON: the current user's full `v_users` row, or the JSON literal `null`. Honours impersonation. Row fields: `id`, `name`, `email`, `is_admin`, `deactivated_at`, `idp_user_id`, `username`, `picture_url`, `created_at`, `updated_at` (`types/db_types.ts:349-360`). Consumed by `hooks/useCurrentUser.ts` (SWR key `/api/me`, `cache: "no-store"`, non-2xx -> null). |
| `GET /api/feature-flags/{featureName}` (`app/api/feature-flags/[featureName]/route.ts`) | gated by the proxy | 200 JSON boolean. `false` when there is no valid user, when the lookup fails, or when it throws (failures go to `console.error`, not the logger). Otherwise `hasFeatureEnabled({featureName, userId})`. Because the route is not public, a request with no `token` cookie gets the proxy's 307 to `/login` instead of `false`. |
| `GET` / `OPTIONS /api/health` | public | section 8.3 |

---

## 3. Request gating (`proxy.ts`)

### 3.1 Which requests reach the proxy

Matcher (`proxy.ts:220-231`): every path **except** those starting `_next/static`, `_next/image`, `favicon.ico`, and any path that
**ends** in `.svg .png .jpg .jpeg .gif .webp .ico`. Those bypass gating entirely.

### 3.2 Public routes (complete list)

A path is public when it equals an entry or starts with the entry plus `/` (`proxy.ts:56-60`). Public routes skip everything, including refresh.

| Prefix | Why (from the source comments, `proxy.ts:13-34`) |
|---|---|
| `/login` | the sign-in page |
| `/oauth` | `/oauth/login`, `/oauth/callback` |
| `/api/health` | probes, uptime check |
| `/api/me` | returns null when signed out; used by client components |
| `/unsubscribe` | signed-token link, reads no session |
| `/api/unsubscribe` | RFC 8058 one-click POST from mail clients, never carries cookies |
| `/monitoring` | the Sentry tunnel route; behind login, browser telemetry was silently lost |
| `/mcp` | bearer-token authenticated; a login redirect would strand the client |
| `/.well-known/oauth-protected-resource` | RFC 9728 metadata for `/mcp` |

Two more paths, `/` and `/help` (exact match only), are **not** public but "serve anonymous": they are passed through when there is
no restorable session, yet still get the refresh when there is one (`proxy.ts:62-73`).

### 3.3 Rules in order

`proxy(request)` (`proxy.ts:125-218`):

| # | Condition | Result |
|---|---|---|
| 1 | path is public | pass through |
| 2 | no `token` cookie | `/` or `/help`: pass through. Otherwise **signed-out response** |
| 3 | token not within 60 s of `exp` | pass through (no verification) |
| 4 | no `refresh_token` cookie | `/` or `/help`: pass through. Otherwise signed-out response (cookies untouched) |
| 5 | `refresh_backoff` cookie present | `keepSession`: token not actually expired -> pass through; expired -> `/`,`/help` pass through, else signed-out response. No IdP call, no cookie changes. |
| 6 | refresh succeeds | pass through with the new token on the request; set `token` (and `refresh_token` if rotated) |
| 7 | refresh fails, not a rejected grant | as rule 5, plus set `refresh_backoff=1; Max-Age=30` |
| 8 | refresh rejected by the IdP | `/`,`/help`: pass through; else signed-out response. In all cases clear `token`, `refresh_token`, `refresh_backoff` |

**Signed-out response** (`redirectToLogin`, `proxy.ts:96-123`):
- If method is `POST` **and** a `next-action` header is present (a Next server action call): **HTTP 401**, `content-type: text/plain`,
  body exactly `You've been signed out. Sign in again to send this.` (`lib/thrown-error.ts:24-25`). The client recognises the message
  by string equality (`lib/thrown-error.ts:45-47`).
- Otherwise **307** to `{APP_BASE_URL or request origin}/login`. Unless the path is exactly `/`, add query parameter `redirect` whose
  value is `encodeURIComponent(pathname + search)` passed through `URLSearchParams.set`, which encodes again.
  Example: request `/competitions/3?x=1` -> `Location: .../login?redirect=%252Fcompetitions%252F3%253Fx%253D1`.
  The hash is never included (browsers do not send it).

Note that API routes (`/api/...` other than the public ones) get the same 307 to the HTML login page; there is no JSON 401 for them.

Tests pinning these: `proxy.test.ts:51-494` (public routes; unsubscribe; `/monitoring`; `/mcp`; `/help`; no token; fresh token; expired token
with and without refresh token; rotation; rejected grant; transient failures x3 for near-expiry and expired; backoff set / honoured / not extended;
landing page under IdP failure; server-action 401 with and without cookie clearing).

### 3.4 Return-path safety (`lib/safe-return-path.ts:12-32`)

`safeReturnPath(returnUrl, baseUrl)`:
1. Falsy input -> `/`.
2. Parse `returnUrl` relative to `baseUrl` with WHATWG URL rules. Different origin -> `/`.
3. Build `pathname + search + hash` and parse **that** against `baseUrl` again. Different origin -> `/`. (Catches paths that normalise to `//host`.)
4. Return that string. Any parse error -> `/`.

Applied twice: on `returnUrl` at `/oauth/login` and on the `oauth_return_url` cookie at `/oauth/callback`.
The reimplementation must reproduce WHATWG URL parsing (backslash treated as slash for http(s), tab/newline stripped, dot-segment removal) or these vectors will differ.

Test vectors, base `https://haruspex.example` (`lib/safe-return-path.test.ts`):

| Input | Output |
|---|---|
| `/` | `/` |
| `/competitions/3` | `/competitions/3` |
| `/props?status=open&page=2` | `/props?status=open&page=2` |
| `/help#scoring` | `/help#scoring` |
| `https://haruspex.example/account?tab=1` | `/account?tab=1` |
| `standings` | `/standings` |
| `https://evil.example/` | `/` |
| `//evil.example/` | `/` |
| `/\evil.example` | `/` |
| `\/evil.example` | `/` |
| `/<TAB>/evil.example` | `/` |
| `/<LF>/evil.example` | `/` |
| `http://haruspex.example/` (scheme differs) | `/` |
| `https://haruspex.example:8443/` | `/` |
| `https://haruspex.example.evil.example/` | `/` |
| `https://haruspex.example@evil.example/` | `/` |
| `/.//evil.example` | `/` |
| `https://haruspex.example//evil.example` | `/` |
| `https://haruspex.example/\evil.example` | `/` |
| `/a/..//evil.example` | `/` |
| `javascript:alert(1)` | `/` |
| `data:text/html,<script>alert(1)</script>` | `/` |
| `""`, `null`, `undefined` | `/` |
| `https://` | `/` |
| any input with base `not a url` | `/` |
| `//evil.example//`, `/\/evil.example`, `///evil.example`, `/./\evil.example`, `https://haruspex.example//evil.example/path?q=1#h` | whatever is returned must resolve to the base origin |

Route-level vectors: `/oauth/login?returnUrl=` with `https://evil.example/`, `//evil.example/`, `/%5Cevil.example` each store `/`
(`app/oauth/login/route.test.ts:89-98`); a stored cookie of `https://evil.example/`, `//evil.example/`, `/\evil.example` each lands on
`{base}/` still signed in, and `/competitions/3` lands on `{base}/competitions/3` (`app/oauth/callback/route.test.ts:338-358`).

---

## 4. Impersonation

Sources: `lib/auth/impersonation.ts`, `lib/get-user.ts:12-157`, `components/status-indicators/impersonation-indicator*.tsx`.

**Who can start it** (`startImpersonation(targetUserId)`, a server action, `impersonation.ts:38-106`). Checks in order, each returning
`{success:false, error}`:

| Check | Error text |
|---|---|
| real user (ignoring any current impersonation) resolves | `Not authenticated` |
| real user `is_admin` | `Not authorized` |
| target exists in `v_users` | `User not found` |
| target id != real user id | `Cannot impersonate yourself` |
| target is not an admin | `Cannot impersonate another admin` |
| target `deactivated_at` is null | `User is deactivated` |

Because the check uses the real user, an admin already impersonating can switch targets directly.
UI entry points: the admin users table row menu and the user detail card (`app/admin/users/user-actions-cell.tsx:50-63`,
`app/admin/users/[userId]/user-detail-card.tsx:210-222`); the control is offered only for non-admin, active users. On success: toast
"Impersonating" / "Now viewing as {name}", navigate to `/`, refresh.

**Token** (`impersonation.ts:25-33`): `data = "{targetUserId}:{adminId}:{Date.now()}"` (decimal integers, milliseconds);
`signature = hex(HMAC-SHA256(key = JWT_SECRET as UTF-8, data))`; cookie value `data + ":" + signature`. Despite the variable's name this is
not a JWT. Missing `JWT_SECRET` throws `JWT_SECRET is not set` when creating. Cookie `impersonate`, Max-Age 3600 (section 2.1).
Logged at info: "Admin started impersonation" `{adminId, adminName, targetUserId, targetName}`. Then `revalidatePath("/")`.

**Verification** (`get-user.ts:19-66`), null on any failure: `JWT_SECRET` set; exactly 4 colon-separated parts; the first three parse as
integers (`parseInt`, base 10); `now - timestamp <= 3600000` ms; recompute the HMAC over the **re-serialised parsed integers**; compare
hex-decoded buffers with length check plus constant-time equality.

**Effect on "current user"** (`get-user.ts:93-115`): only when the real user is an admin **and** the token verifies **and** its `adminId`
equals the real user's id **and** the target row exists and is not deactivated does `getUserFromCookies()` return the target's row.
In every other case the cookie is silently ignored and the real user is returned. Debug log "Admin impersonating user" per call.

Consequences:
- Every page and action that uses `getUserFromCookies()` sees the target, including `is_admin = false`. The admin area therefore shows
  "No access" / "Only admins can see this page." while impersonating (`app/admin/layout.tsx:9-18`).
- `/api/me` returns the target.
- **RLS:** there is no separate mechanism. Code passes the current user's id to `withRLS(userId, fn)`, which opens a transaction and runs
  `SELECT set_config('app.current_user_id', <id>, true)` (transaction-local) before the queries (`lib/db-helpers.ts:21-33`, same in
  `withRLSAction` `:68-78`). Policies read it via `NULLIF(current_setting('app.current_user_id', true), '')::INTEGER`
  (`migrations/1742987477096_enable-rls-on-props-table.ts:12,20`). So under impersonation the database sees the target's id.
- Activity (`user_active_days`) is recorded for the admin, not the target.
- `/mcp` never impersonates (`lib/mcp/auth.ts:30`).

**How it ends:** `stopImpersonation()` (server action, `impersonation.ts:111-116`) deletes the cookie, logs "Impersonation stopped",
`revalidatePath("/")`. It performs no authorization check of its own. Otherwise: the cookie's 1 h Max-Age, the server-side 1 h check,
the target being deactivated or deleted, the admin losing `is_admin`, or `JWT_SECRET` changing. Sign-out does not clear it.

**What is shown:** a full-width warning banner above the navbar, rendered when `getImpersonatingAdmin()` and `getUserFromCookies()` both
resolve: "Viewing as **{target name}**" and a button "Stop impersonating" ("Stopping…" while pending). Stopping navigates to `/admin/users`
and refreshes; on failure a destructive toast "Error" / "Failed to stop impersonation. Please try again."
(`impersonation-indicator-wrapper.tsx:4-15`, `impersonation-indicator.tsx:19-53`). Banner order at the top of every page:
environment, impersonation, admin-panel (`status-indicator-stack.tsx:16-24`, mounted in `app/layout.tsx:50`).

Tests: `lib/auth/impersonation.test.ts:58-196` (each refusal; cookie value matches `^2:1:\d+:[a-f0-9]+$`), `lib/get-user.test.ts:204-346`
(valid; invalid signature; wrong admin id; expired; non-admin ignored).

---

## 5. Identity provider contract, as haruspex uses it

### 5.1 Calls made

| # | Method and URL | Base | Auth | When | Timeout | Source |
|---|---|---|---|---|---|---|
| 1 | browser `GET /oauth/authorize` | `IDP_PUBLIC_URL` | none | sign-in start | n/a | `lib/idp/client.ts:56-72` |
| 2 | `POST /oauth/token` `grant_type=authorization_code` | `IDP_BASE_URL` | `client_id` + `client_secret` in form body | callback | none | `:77-103` |
| 3 | `POST /oauth/token` `grant_type=refresh_token` | `IDP_BASE_URL` | same | proxy | 3 s | `:155-181` |
| 4 | `GET /oauth/userinfo` | `IDP_BASE_URL` | `Authorization: Bearer` | callback only | none | `:270-284` |
| 5 | `GET /.well-known/jwks.json` | `IDP_BASE_URL` | none | on demand by jose | 5 s (jose default) | `:191-202` |
| 6 | browser link to the IdP's account pages | `IDP_PUBLIC_URL` | n/a | account page | n/a | `app/account/page.tsx:17` |

Not called: OIDC discovery, `/oauth/introspect`, `/oauth/revoke`, end-session/logout, dynamic registration.

### 5.2 Client and token facts

| Item | Value | Source |
|---|---|---|
| Client type | confidential; authorization code + PKCE S256 | `identity/docs/superpowers/specs/2026-10-27-resource-indicators-and-mcp-clients-design.md:88` |
| Client id / secret | env `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET`; Secret Manager `haruspex_{env}_idp_client_id`, `haruspex_{env}_idp_client_secret` | `k8s/*/secret-provider-class.yaml` |
| Scopes requested by the web login | `openid profile email` | `lib/idp/client.ts:65` |
| Redirect URI sent | `{APP_BASE_URL}/oauth/callback`: `https://haruspex.fyi/oauth/callback` (prod), `https://staging.haruspex.fyi/oauth/callback` (staging), `https://haruspex-<tag>.preview.footstrike.run/oauth/callback` (previews, from `APP_BASE_URL: "{{ url self }}"`), `http://localhost:3100/oauth/callback` (e2e stub) | configmaps; `bifrost/internal/registry/registry.yaml:69`; `e2e/support/idp-stub.ts:38` |
| Redirect URIs registered | In identity's database; **not verifiable from the repos**. Fleet notes: register in both identity databases because staging's is periodically overwritten from prod. | fleet `CLAUDE.md` section 6 |
| Web audience | `ethanswan:haruspex`, the client's default resource; arrives as a one-element `aud` array | configmaps `IDP_AUDIENCE`; `identity/docs/client-integration.md:246` |
| Issuer | `https://identity.ethanswan.com` (prod), `https://identity-staging.tailc06f30.ts.net` (staging) | configmaps `IDP_PUBLIC_URL` |
| Access token | RFC 9068 JWT, ES256, header `typ: at+jwt`, 1 hour. Claims: `sub` (UUID), `aud` (array), `client_id`, `scope`, `username`, `email`, `email_verified`, `iss`, `exp`, `iat`, `jti` | `identity/docs/client-integration.md:240-256`, `identity/pkg/httpserver/credentials.go:26` |
| Refresh token | opaque, 30 days, single-use (rotated on every refresh), reuse revokes the sign-in, 90-day cap per sign-in | `identity/pkg/httpserver/credentials.go:27`, `identity/docs/client-integration.md` Step 3b |
| Userinfo | requires `openid` scope on the token; `email`/`email_verified` need `email`; `username`, `given_name`, `family_name`, `picture` need `profile` | `identity/pkg/httpserver/oauth.go:661` |
| Token endpoint errors | JSON `{error, error_description}`; `invalid_client` is 401; `server_error` is 500; rate limit is 429 plain text | `identity/pkg/httpserver/oauth.go:610-640`, client-integration doc |
| IdP rate limits | `/oauth/token`, JWKS and metadata share 300 req/min per caller IP; other routes 20/min. A server-side client inside the cluster is one IP for all its users. | `identity/docs/client-integration.md:330-338`, `identity/pkg/httpserver/ratelimit.go:161-191` |
| PKCE | mandatory at identity; missing challenge yields `invalid_request` back at the callback | fleet `CLAUDE.md` "PKCE is required" |

### 5.3 The MCP side (`haruspex:read`, `haruspex:write`)

Only the gate is in this area; tools belong elsewhere.

- Scopes are constants `haruspex:read`, `haruspex:write` (`lib/mcp/config.ts:4-6`), issued by identity to MCP clients, never requested by the web login.
- Resource / audience: `MCP_RESOURCE_URL` exactly as configured (`https://haruspex.fyi/mcp`, `https://staging.haruspex.fyi/mcp`).
- `GET /.well-known/oauth-protected-resource/mcp` -> 200
  `{"resource": MCP_RESOURCE_URL, "authorization_servers": [IDP_PUBLIC_URL], "scopes_supported": ["haruspex:read","haruspex:write"], "bearer_methods_supported": ["header"], "resource_name": "Haruspex"}`,
  or 404 `{"error":"not_found"}` when either env var is unset (`app/.well-known/oauth-protected-resource/mcp/route.ts:16-28`). Values are passed through un-normalised.
- Gate (`lib/mcp/auth.ts:170-270`), in order:

  | Condition | Response |
  |---|---|
  | `MCP_RESOURCE_URL` or `IDP_PUBLIC_URL` unset | 503 `{"error":"unavailable","error_description":"MCP is not configured here"}` |
  | no `Authorization: Bearer <token>` (regex `^Bearer\s+(\S+)\s*$`, case-insensitive) | 401 `{"error_description":"Sign in required"}` with `WWW-Authenticate: Bearer resource_metadata="<metadata url>", scope="haruspex:read haruspex:write"` |
  | key set unreachable (jose codes `ERR_JWKS_TIMEOUT`, `ERR_JOSE_GENERIC`, `ERR_JWKS_INVALID`, or a non-jose error) | 503 `{"error":"temporarily_unavailable", ...}` with `Retry-After: 30` |
  | token fails verification: ES256 only, `typ` `at+jwt`, `iss` = `IDP_PUBLIC_URL`, `aud` contains `MCP_RESOURCE_URL`, required claims `exp iat sub client_id` | 401 `invalid_token` bearer challenge |
  | token has neither scope (`scope` split on whitespace) | 403 `insufficient_scope` challenge naming `haruspex:read` |
  | no `users` row for `sub` | 403 `{"error":"access_denied","error_description":"No haruspex account for this sign-in yet. Sign in at <APP_BASE_URL or request origin> once, then reconnect."}` |
  | user deactivated | 403 `access_denied` "This haruspex account is deactivated." |

  Users are never created here. Same JWKS cache as the web path.

---

## 6. Environment variables

"SM" = the value comes from GCP Secret Manager through the Secrets Store CSI driver, synced to a Kubernetes Secret and injected with `secretKeyRef`.

### 6.1 Read by the running app

| Name | Read at | Required? | Default | Staging | Prod |
|---|---|---|---|---|---|
| `DATABASE_URL` | `lib/database-factory.ts:24` (app); `lib/migrations/runner.ts:375` (initContainer) | yes; module load throws without it. SSL is off when the string contains `localhost`, else on with `rejectUnauthorized:false`; pool max 10 (`:34-43`) | none | SM `haruspex_staging_database_url` (role `app_user`) | SM `haruspex_prod_database_url` |
| `IDP_BASE_URL` | `lib/idp/client.ts:16` | yes, throws at import | none | `http://identity.identity-staging.svc.cluster.local` | `http://identity.identity-prod.svc.cluster.local` |
| `IDP_PUBLIC_URL` | `lib/idp/client.ts:17`, `lib/mcp/config.ts:23`, `app/account/page.tsx:17` | yes, throws at import | none | `https://identity-staging.tailc06f30.ts.net` | `https://identity.ethanswan.com` |
| `IDP_CLIENT_ID` | `lib/idp/client.ts:18` | effectively yes | `""` | SM `haruspex_staging_idp_client_id` | SM `haruspex_prod_idp_client_id` |
| `IDP_CLIENT_SECRET` | `lib/idp/client.ts:19` | effectively yes | `""` | SM `haruspex_staging_idp_client_secret` | SM `haruspex_prod_idp_client_secret` |
| `IDP_AUDIENCE` | `lib/idp/client.ts:228` (read per call, trimmed) | optional; unset = audience unchecked | unset | `ethanswan:haruspex` | `ethanswan:haruspex` |
| `MCP_RESOURCE_URL` | `lib/idp/client.ts:243`, `lib/mcp/config.ts:22`, `app/help/links.ts:11` | optional; unset = `/mcp` answers 503 and the help page falls back to `{APP_BASE_URL}/mcp` | unset | `https://staging.haruspex.fyi/mcp` | `https://haruspex.fyi/mcp` |
| `APP_BASE_URL` | `proxy.ts:110`, `app/oauth/login/route.ts:15`, `app/oauth/callback/route.ts:24`, `lib/mcp/auth.ts:235`, `sentry.server.config.ts:13`, `sentry.edge.config.ts:13`, `app/help/links.ts:12`, plus notification link builders (`app/api/unsubscribe/route.ts:63`, `lib/db_actions/admin-announcement.ts:102`, `lib/db_actions/competition-members.ts:630`, `lib/notifications/preferences.ts:105`, `lib/notifications/prop-added.ts:121`, `lib/notifications/unsubscribe-token.ts:95`) | optional for auth (falls back to the request origin, which behind a proxy is the internal one) | request origin | `https://staging.haruspex.fyi` | `https://haruspex.fyi` |
| `JWT_SECRET` | `lib/auth/impersonation.ts:14`, `lib/get-user.ts:22`, `lib/notifications/unsubscribe-token.ts:28` | needed for impersonation and unsubscribe links | none | SM `haruspex_staging_jwt_secret` | SM `haruspex_prod_jwt_secret` |
| `ARGON2_SALT` | **nowhere in code** (vestige of local password auth) | no | n/a | SM `haruspex_staging_argon2_salt` | SM `haruspex_prod_argon2_salt` |
| `PUBSUB_TOPIC` | `lib/pubsub/client.ts:60` | required at first publish | none | `haruspex-events-staging` | `haruspex-events-prod` |
| `GCP_PROJECT_ID` | `lib/pubsub/client.ts:54` | required at first publish | none | `ethans-services` (base configmap) | same |
| `K8S` | `instrumentation.ts:5` | `"1"` disables dotenv loading (and, as written, the server Sentry import) | unset | `"1"` (base configmap) | `"1"` |
| `NODE_ENV` | `Secure` cookie flag (`proxy.ts:51`, oauth routes, `lib/auth/*`), logger (`lib/logger.ts:15`), Sentry rates, `lib/database-factory.ts:10` | | | `production` (base configmap and `Dockerfile:52`) | same |
| `ENV` | `lib/environment.ts:35,51` | optional | `local` | `staging` | `prod` |
| `SENTRY_DSN` | `sentry.server.config.ts:12`, `sentry.edge.config.ts:12` | optional; empty disables | unset | shared DSN, in the configmap in clear | same DSN |
| `SENTRY_ENABLED` | `sentry.server.config.ts:10` | optional; `"false"` skips server init | unset | not set | not set |
| `SENTRY_TRACES_SAMPLE_RATE` | server, edge, client configs | optional; parsed to [0,1] else default | 0.2 when `NODE_ENV=production`, else 1 | not set | not set |
| `SENTRY_REPLAYS_SESSION_SAMPLE_RATE`, `SENTRY_REPLAYS_ON_ERROR_SAMPLE_RATE` | `instrumentation-client.ts:30,34` | browser bundle; not `NEXT_PUBLIC_`, so effectively always the defaults | 0.1, 1.0 | n/a | n/a |
| `LOG_LEVEL` | `lib/logger.ts:33` | optional: `debug`/`info`/`warn`/`error`, case-insensitive | `info` | not set | not set |
| `NEXT_RUNTIME` | `instrumentation.ts:5,15,20` | set by Next | | | |
| `VERCEL` | `components/status-indicators/environment-indicator.tsx:8` | `"1"` hides the environment banner | unset | not set | not set |
| `PORT`, `HOSTNAME` | Next standalone `server.js` | | `3000`, `0.0.0.0` (`Dockerfile:53-54`) | | |
| `TEST_USE_CONTAINERS`, `TEST_DATABASE_URL` | `lib/database-factory.ts:11,16` | tests only, and only when `NODE_ENV=test` | | | |

Configmaps: `k8s/haruspex-base/configmap.yaml` (`K8S`, `NODE_ENV`, `GCP_PROJECT_ID`),
`k8s/haruspex-staging/configmap-env.yaml`, `k8s/haruspex-prod/configmap-env.yaml` (8 keys each: `ENV`, `APP_BASE_URL`, `IDP_AUDIENCE`,
`MCP_RESOURCE_URL`, `IDP_BASE_URL`, `IDP_PUBLIC_URL`, `PUBSUB_TOPIC`, `SENTRY_DSN`).

### 6.2 Secret Manager secrets (names only)

| Secret | Consumer | Env var |
|---|---|---|
| `haruspex_{staging,prod}_database_url` | app container | `DATABASE_URL` |
| `haruspex_{staging,prod}_migrate_database_url` | `migrate` initContainer only | `DATABASE_URL` |
| `haruspex_{staging,prod}_jwt_secret` | app | `JWT_SECRET` |
| `haruspex_{staging,prod}_argon2_salt` | app (unused) | `ARGON2_SALT` |
| `haruspex_{staging,prod}_idp_client_id` | app | `IDP_CLIENT_ID` |
| `haruspex_{staging,prod}_idp_client_secret` | app | `IDP_CLIENT_SECRET` |
| `forecasting_sentry_auth_token` (old name kept on purpose) | Cloud Build | build arg `SENTRY_AUTH_TOKEN` |
| `haruspex_server_actions_encryption_key` | Cloud Build | build arg `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` |

Declared and granted in `infra/__main__.py:516-535,654-676,722-731`.

### 6.3 Build-time only

| Name | Where | Value in the main build | Preview build |
|---|---|---|---|
| `SENTRY_ORG` | `next.config.mjs:38` | `haruspex` (`cloudbuild.yaml:5`) | empty |
| `SENTRY_PROJECT` | `next.config.mjs:39` | `haruspex-app` (`cloudbuild.yaml:6`) | empty |
| `SENTRY_AUTH_TOKEN` | Sentry build plugin | secret | absent, upload skipped |
| `SENTRY_RELEASE` | `next.config.mjs:69-71` | `$SHORT_SHA` | absent |
| `SENTRY_VERBOSE` | `next.config.mjs:50` | `1` | absent |
| `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` | Next build | secret | empty, so random per build |
| `NEXT_PUBLIC_SENTRY_DSN` | `instrumentation-client.ts:14`, inlined into browser code | hard-coded `ENV` in `Dockerfile:37` | same |
| `DATABASE_URL`, `IDP_BASE_URL`, `IDP_PUBLIC_URL` | dummies so module evaluation during `next build` does not throw | `Dockerfile:41-43`; same dummies in CI `pr-checks.yml:45-47,84-86` | same |

### 6.4 Local development loading

`instrumentation.ts:5-9`: in the Node runtime and when `K8S` is not `"1"`, `loadEnvironment()` reads `ENV` (default `local`), maps
`local|dev|staging|prod` to `.env.local|.env.dev|.env.staging|.env.prod` (`lib/environment.ts:11-16`), and loads that file from the
working directory with `override: true`. Unknown `ENV` throws `Invalid ENV value: <x>. Must be one of: local, dev, staging, prod`;
a missing file throws `Failed to load <file>: ...`. Prints `🌍 Loaded environment: <env> (<file>)`. All four files are gitignored.

The environment banner (`environment-indicator.tsx`) shows `<ENV uppercased> ENVIRONMENT` unless `ENV` is `prod` or `VERCEL=1`.
Staging and previews therefore show "STAGING ENVIRONMENT".

---

## 7. Deployment as it is

### 7.1 Dockerfile (`Dockerfile`, 74 lines)

| Stage | Base | What happens |
|---|---|---|
| `deps` (`:1-4`) | `node:24-alpine` | copy `package.json`, `package-lock.json`; `npm ci` (dev dependencies included) |
| `builder` (`:6-45`) | `node:24-alpine` | copy `node_modules` and the source; declare build args (6.3); set the dummy env; `npm run build` = `node scripts/build-migration-runner.ts` (esbuild bundle of every migration plus kysely and pg into `dist/migrate/index.js`) then `next build` with `output: "standalone"` (`next.config.mjs:11`), type-checking skipped (`:18-20`) |
| `runner` (`:47-74`) | `node:24-alpine` | `adduser -D -u 1001 appuser`; `NODE_ENV=production`, `PORT=3000`, `HOSTNAME=0.0.0.0`; copy `.next/standalone` to `/app`, `.next/static` to `/app/.next/static`, `dist/migrate` to `/app/migrate`; `USER appuser`; `EXPOSE 3000`; `CMD ["node", "server.js"]` |

Final image contents: the traced standalone server (`/app/server.js` and its pruned `node_modules`), static assets, and the self-contained
migration runner `/app/migrate/index.js`. No `npm`-installed dev tooling, no `migrations/` loader, no `public/` copy step.
`.dockerignore`: `node_modules`, `.next`, `dist`, `.git`, `.env*`, `*.md`, `tests/`, `stories/`, `.storybook/`, `storybook-static/`.

### 7.2 One image for every environment

Stated in `cloudbuild.yaml:18-22`. What it forces today:
- No per-environment build args. The IdP URLs, app URL, audience, topic and DSN are runtime env from configmaps.
- The only environment-ish values baked in are shared by all environments: `NEXT_PUBLIC_SENTRY_DSN` and the server-action key.
- The browser cannot be told its environment at build time, so the Sentry environment is derived from the hostname (section 8.1).
- `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` is pinned from a secret so server-action IDs are stable across builds (`Dockerfile:24-30`).
- The image's own migrations travel with it; the initContainer uses the same image so a build applies exactly its own set.

### 7.3 Cloud Build

`cloudbuild.yaml` (trigger `haruspex-build`, push to `^main$`, `infra/__main__.py:799-812`): one step, `gcr.io/cloud-builders/docker`
running `docker buildx create --use --driver docker-container` then `docker buildx build` with
`--cache-from type=registry,ref=<image>:buildcache`, `--cache-to type=registry,ref=<image>:buildcache,mode=max`, the six build args, 
`-t us-central1-docker.pkg.dev/ethans-services/containers/haruspex:${SHORT_SHA}`, `--push`. Logging `CLOUD_LOGGING_ONLY`.
No tests run in Cloud Build. No `latest` tag is pushed (the fleet notes still say `{sha}` + `latest`; the file does not).

`cloudbuild-preview.yaml` (trigger `haruspex-preview-build`, manual invocation only, config pinned to `main`, source = the named branch;
`infra/__main__.py:855-870`): same buildx pattern, `--cache-from` only (never writes the shared cache), **no build args and no secrets**,
tag `:preview-${SHORT_SHA}`.

### 7.4 Tags and the image updater

| Tag | Produced by | Matches `regexp:^[a-f0-9]{7,}$`? |
|---|---|---|
| `<7 hex>` | main build | yes; staging auto-deploys |
| `preview-<7 hex>` | preview build | no, by design |
| `buildcache` | BuildKit cache | no |
| `override-required` | never published; placeholder in manifests | n/a |

`k8s/argocd/image-updater.yaml`: `ImageUpdater` CR `haruspex-staging` in namespace `argocd`, `writeBackConfig.method: argocd`,
application `haruspex-staging`, image alias `haruspex`, `updateStrategy: newest-build`, `allowTags: "regexp:^[a-f0-9]{7,}$"`.
Prod has no CR. The CR is applied by hand (`kubectl apply`); merging a change to it does nothing on its own.

`k8s/argocd/applications.yaml`: two Applications (`haruspex-staging`, `haruspex-prod`), repo `https://github.com/eswan18/haruspex`,
`targetRevision: main`, paths `k8s/haruspex-staging` and `k8s/haruspex-prod`, automated sync with `prune` and `selfHeal`. Prod carries a
seeded `kustomize.images` override (`...:6588852`), the same field `bif promote` rewrites. **Manifest changes reach prod as soon as they
merge to `main`; only the image waits for promotion.**

### 7.5 The Deployment

Base (`k8s/haruspex-base/deployment.yaml`), patched per environment (`k8s/haruspex-{staging,prod}/deployment-patch.yaml`):

| Field | Value |
|---|---|
| Name / label | `haruspex` / `app: haruspex` |
| Replicas | base 2; staging 1; prod 2 |
| Spread | `topologySpreadConstraints` maxSkew 1 on `kubernetes.io/hostname`, `ScheduleAnyway` |
| Tolerations | `cloud.google.com/gke-spot=true:NoSchedule` |
| Container | `haruspex`, image `us-central1-docker.pkg.dev/ethans-services/containers/haruspex:override-required` |
| Port | containerPort 3000 |
| Readiness | HTTP GET `/api/health` port 3000, initialDelay 5 s, period 10 s |
| Liveness | HTTP GET `/api/health` port 3000, initialDelay 10 s, period 30 s |
| Resources | requests memory `128Mi`, cpu `5m`; no limits |
| Security context | `runAsNonRoot: true`, `runAsUser: 1001`, `allowPrivilegeEscalation: false`, drop `ALL` capabilities. Root filesystem is not read-only. |
| Volume mount | `secrets-store` at `/mnt/secrets`, read-only (CSI `secrets-store.csi.k8s.io`) |
| Service account | `haruspex-{env}-ksa`, annotated for GCP SA `haruspex-{env}-sa@ethans-services.iam.gserviceaccount.com` (workload identity) |
| envFrom | configmaps `haruspex-config`, `haruspex-{env}-env-config` |
| env from Secret `haruspex-{env}-secrets` | `DATABASE_URL`, `JWT_SECRET`, `ARGON2_SALT`, `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` |
| Volumes | `secrets-store` -> SecretProviderClass `haruspex-{env}-secrets`; `migrate-secrets` -> `haruspex-{env}-migrate-secrets` |

**`migrate` initContainer** (in each overlay's patch, deliberately not in the base):

| Field | Value |
|---|---|
| Image | identical string to the app container's, so the kustomize image override replaces both |
| Command | `["node", "/app/migrate/index.js"]` |
| Env | only `DATABASE_URL`, from Secret `haruspex-{env}-migrate-secrets` key `DATABASE_URL` (Secret Manager `haruspex_{env}_migrate_database_url`: the `neondb_owner` string on Neon's **direct** host) |
| Volume mount | `migrate-secrets` at `/mnt/migrate`, read-only; mounted by this container only |
| Resources | requests `64Mi` / `5m` |
| Security context | same as the app container |

Runner contract (`README.md` "Applying migrations from inside the image", `lib/migrations/runner.ts`): exit 0 only when every migration is
applied and the startup check then passes; exit 1 when `DATABASE_URL` is unset or its host contains `-pooler`, the database is unreachable,
a migration fails or waits more than 5 s for a lock (`LOCK_WAIT_MS`, `runner.ts:102`), the database is ahead of the build, or the compiled set
differs from the manifest. kysely runs the batch in one transaction and holds a session advisory lock (hence no pooled host).

Then the app container's own boot check (`instrumentation.ts:15-18`, `lib/migrations/startup.ts`): compares `kysely_migration` names with
the compiled manifest; any difference in either direction writes the explanation to fd 2 synchronously and `process.exit(1)`.

Secret plumbing: each SecretProviderClass (`provider: gcp`) lists Secret Manager `versions/latest` resources and syncs them to a Kubernetes
Secret of the same name via `secretObjects`; the pod must mount the CSI volume for that sync to happen. The owner credential has its own
class and volume so it is neither in the app container's env nor its files. (README notes this is not a hard boundary: one service account fetches both.)

Service (`k8s/haruspex-base/service.yaml`): `ClusterIP`, port 80 -> targetPort 3000, selector `app: haruspex`.
Namespaces: `haruspex-staging`, `haruspex-prod`.

`k8s/manifests.test.ts` pins: the base has no initContainer and no `migrate-secrets` volume; each overlay has exactly one initContainer named
`migrate` whose image, command, security context and mount are as above; it reads its own environment's owner secret; the migrate
SecretProviderClass has the expected name, namespace, single resource and secret object and is listed in the kustomization; neither the
app container nor the app's SecretProviderClass mentions `migrate-secrets` / `migrate_database_url`.

### 7.6 Ingress

| Env | Host | Mechanism |
|---|---|---|
| Staging | `staging.haruspex.fyi` | `Ingress` `haruspex-staging-ingress`, `ingressClassName: nginx`, annotation `cert-manager.io/cluster-issuer: letsencrypt-dns01`, rule host -> path `/` Prefix -> service `haruspex:80`, TLS secret `staging-haruspex-fyi-tls` (`k8s/haruspex-staging/haruspex-ingress.yaml`). The shared ingress-nginx Service is a Tailscale LoadBalancer; the hostname is a DNS-only CNAME to it, so only tailnet members can connect. |
| Prod | `haruspex.fyi` | No Ingress object in the repo. Cloudflare Tunnel route (configured in the Cloudflare dashboard) to `http://haruspex.haruspex-prod.svc.cluster.local` (`infra/docs/cloudflare-tunnel.md:54`). `forecasting.ethanswan.com` 301s to `haruspex.fyi` at Cloudflare's edge. Uptime check: `haruspex.fyi` `/api/health` (`infra/__main__.py:1584`). |

In both cases TLS ends before the pod and the pod receives plain HTTP on 3000, which is why `APP_BASE_URL` rather than the request origin
is used for every absolute URL.

### 7.7 What bifrost's registry and previews require from this repo

Registry entry: `bifrost/internal/registry/registry.yaml:22-90`.

| Requirement | Detail |
|---|---|
| Registry key = service name = trigger prefix | `haruspex`; triggers `haruspex-build` and `haruspex-preview-build` |
| `urls` | staging `https://staging.haruspex.fyi`, prod `https://haruspex.fyi` |
| `cloudbuild-preview.yaml` at the repo root on `main` | must push `<image>:preview-$SHORT_SHA`; takes no substitutions |
| `baseDir: haruspex-base`, `stagingDir: haruspex-staging` | bifrost renders previews from `k8s/haruspex-base` and seeds env from `k8s/haruspex-staging/configmap-env.yaml`. Renaming either directory breaks previews unless the registry changes too. |
| Base must have no initContainer and no migrate volume | bifrost adds its own `migrate` initContainer and strips the base's volumes (`k8s/manifests.test.ts:31-37`) |
| `migrate: ["node", "/app/migrate/index.js"]` | run as an initContainer with the preview image and the same `envFrom`; it reads `DATABASE_URL` |
| `neon` | project `blue-term-48495338`, database `neondb`, app `role: app_user`, `migrateRole: neondb_owner`, `parent: dev` (this project's staging branch; its prod branch is `main`) |
| Secrets | bifrost copies the `haruspex-staging-secrets` Secret into `preview-<tag>` with `DATABASE_URL` replaced by the preview branch's URI, plus `MIGRATE_DATABASE_URL` for the owner role (`bifrost/docs/preview-environments.md` step 6) |
| Env templating | `APP_BASE_URL: "{{ url self }}"`, `IDP_BASE_URL: "{{ internalUrl identity }}"`, `IDP_PUBLIC_URL: "{{ url identity }}"`, `SENTRY_DSN: ""`. Everything else (`ENV=staging`, `IDP_AUDIENCE`, `MCP_RESOURCE_URL`, `PUBSUB_TOPIC`) is inherited unchanged from staging's configmap. |
| Readiness | bifrost marks a preview ready only when the Deployment's pods are ready, so the probes and the initContainer exit code are part of the contract |

Consequences visible in that entry: previews publish to staging's Pub/Sub topic (real notifications), inherit staging's
`MCP_RESOURCE_URL` (so `/mcp` on a preview expects staging's audience and the help page prints staging's URL), and an empty `SENTRY_DSN`
turns server Sentry off. Preview hostnames are `haruspex-<tag>.preview.footstrike.run`; preview builds get a random server-action key.

---

## 8. Observability

### 8.1 Sentry

| Side | File | Init |
|---|---|---|
| Server (Node) | `sentry.server.config.ts` | `Sentry.init({dsn: SENTRY_DSN or undefined, environment: sentryEnvironment(APP_BASE_URL), tracesSampleRate, debug:false})` unless `SENTRY_ENABLED === "false"` |
| Edge | `sentry.edge.config.ts` | same minus the `SENTRY_ENABLED` switch; imported only when `NEXT_RUNTIME === "edge"` (`instrumentation.ts:20-22`) |
| Browser | `instrumentation-client.ts` | `dsn: NEXT_PUBLIC_SENTRY_DSN`, `environment: sentryEnvironment(window.location.hostname)`, `integrations: [replayIntegration()]`, traces rate, replay session 0.1, replay on error 1.0, `debug` on outside production; exports `onRouterTransitionStart` |
| Request errors | `instrumentation.ts:25` | `onRequestError = Sentry.captureRequestError` |
| Logger | `lib/logger.ts:68-74` | `logger.error(msg, error, ctx)` calls `Sentry.captureException(error, {tags: ctx, extra: ctx})` when `NODE_ENV !== "development"` and an `Error` was passed |
| Global error page | `app/global-error.tsx:20` | `Sentry.captureException(error)` |

**As written, the server config is imported only when `K8S` is not `"1"`** (`instrumentation.ts:5-9`: it sits inside the same `if` as the
dotenv loader), and nothing else imports it. In staging and prod `K8S=1`, so server-side `Sentry.init` does not appear to run there; see section 11.

Environment tagging (`lib/sentry-utils.ts:34-60`), from a URL or bare hostname, lowercased:

| Input | Result |
|---|---|
| empty / unparseable | `local` |
| `localhost`, `127.0.0.1`, `[::1]`, `*.localhost` | `local` |
| any DNS label equal to `preview` | `preview` |
| any label equal to `staging` or ending `-staging` | `staging` |
| anything else | `production` |

Vectors (`lib/sentry-utils.test.ts`): `haruspex.fyi` -> production; `staging.haruspex.fyi` and `haruspex-staging.tailc06f30.ts.net` -> staging;
`haruspex.my-branch.preview.footstrike.run` -> preview; `upstaging.example.com` -> production; `STAGING.Haruspex.fyi` -> staging;
`http://127.0.0.1:3100`, `http://[::1]:3000`, `http://app.localhost:3000` -> local.

Sample-rate parsing (`:9-16`): `parseFloat`; non-finite or outside [0,1] falls back.

Build integration (`next.config.mjs:34-72`): `withSentryConfig` with org/project from env, `silent: !SENTRY_VERBOSE`,
`widenClientFileUpload: true`, **`tunnelRoute: "/monitoring"`** (browser telemetry is posted to the app and forwarded to Sentry; the path
is public in the proxy), release name = `SENTRY_RELEASE` when set. Release naming: the 7-char short SHA, equal to the image tag.
Source maps are uploaded during `next build` in the main Cloud Build only (org `haruspex`, project `haruspex-app`, token from
`forecasting_sentry_auth_token`); preview builds upload nothing. One DSN is shared by staging and prod.

### 8.2 Logging (`lib/logger.ts`)

- Format: `[<ISO-8601 UTC timestamp>] <LEVEL>: <message>` followed by ` | <JSON.stringify(context)>` when a context object is given.
  Emitted with `console.debug/info/warn/error`. Plain text lines, not JSON.
- `error(message, error?, context?)` adds `error: {name, message, stack}` to the context (key present as `undefined`, so omitted from the JSON, when no error).
- Level filter: everything when `NODE_ENV === "development"`; otherwise `LOG_LEVEL` (default `info`) and above.
- Helpers: `dbOperation` (info "Database operation: <op>"), `dbError` (error "Database operation failed: <op>"), `dbPerformance`
  (info, or warn above 1000 ms: "Database operation completed: <op> (<n>ms)").
- Not everything uses it: several places write `console.log`/`console.error` directly (`lib/environment.ts:47`, `lib/pubsub/client.ts`,
  `app/api/feature-flags/[featureName]/route.ts:27,34`, `hooks/useLogout.ts:11`).
- Auth log lines worth preserving for operators: "Initiating OAuth login" (debug), "OAuth error from IDP", "Missing code or state in OAuth
  callback", "OAuth state mismatch", "Missing code verifier in OAuth callback", "Created new user from IDP login", "Deactivated user
  attempted IDP login", "Successful IDP login", "OAuth callback error", "Token refresh failed; keeping the session" (warn, `operation:
  proxy.refreshAccessToken`), "Refresh token rejected by the IdP, clearing session" (info), "Refused a token minted for another audience",
  "Deactivated user attempted access via IDP", "Admin started impersonation", "Impersonation stopped".

### 8.3 Health endpoint (`app/api/health/route.ts`)

| Request | Response |
|---|---|
| `GET /api/health` | `200`, `Content-Type: application/json`, body `{"status":"ok","timestamp":"<new Date().toISOString()>"}`, headers `Access-Control-Allow-Origin: *`, `Access-Control-Allow-Methods: GET, OPTIONS`, `Access-Control-Allow-Headers: *` |
| `OPTIONS /api/health` | `200`, empty body, same three CORS headers |

Never cached (`dynamic = "force-dynamic"`), Node runtime, no database or IdP call. Used by the readiness and liveness probes, the GCP
uptime check, and the e2e readiness loop. Tests: `app/api/health/route.test.ts`.

---

## 9. The e2e harness (`e2e/`, `playwright.config.ts`)

Run with `npm run test:e2e` (= `playwright test`) after `npm run build`. Needs Docker. Chromium only ("Desktop Chrome"), `workers: 1`,
not parallel, `retries: 0`, reporter `list`, trace kept on failure, output `test-results/`, `forbidOnly` in CI, specs match `**/*.e2e.ts`.

### 9.1 Ports and addresses

| Thing | Default | Override | Address |
|---|---|---|---|
| App | 3100 | `E2E_APP_PORT` | listens on `127.0.0.1`; addressed as `http://localhost:3100` (cookie domain `localhost`) |
| Stub IdP | 3101 | `E2E_IDP_PORT` | `http://127.0.0.1:3101` |
| Postgres | random host port | n/a | Testcontainers |

An invalid port value throws (`e2e/support/harness.ts:25-33`).

### 9.2 Global setup order (`e2e/global-setup.ts:107-172`)

1. Require `.next/BUILD_ID`.
2. `clearEarlierRun()`: refuse if another run's runner process is alive (pidfile `e2e/.state/pids.json`, matched by pid **and** start time);
   stop a leftover app process group; wipe and recreate `e2e/.state/` (gitignored).
3. Assert both ports are free on `127.0.0.1` and `::1`.
4. **Postgres:** set `TEST_USE_CONTAINERS=true` and call `tests/globalSetup.ts` `setup()`: container `postgres:16-alpine`, database
   `test_forecasting`, user `test_user` / `test_password`, 120 s startup limit; run all migrations to latest via the test migrator (which
   prepends a `00000000_bootstrap` baseline); create role `app_user` (password `app_password`) with `USAGE` on schema `public`,
   `SELECT/INSERT/UPDATE/DELETE` on all tables, `USAGE, SELECT` on all sequences. Exposes `TEST_DATABASE_URL` (owner) and `TEST_RLS_DATABASE_URL` (`app_user`).
5. **Stub IdP** started on the IdP port.
6. Through the owner connection: `DELETE FROM kysely_migration WHERE name = '00000000_bootstrap'` (the app's boot check would otherwise
   refuse the database as ahead of the build), then **seed**, then write state files.
7. **App:** `node .next/standalone/server.js` with `.next/static` copied in beside it (as the image lays it out), cwd `.next/standalone`,
   its own process group, output to `test-results/app.log`. It connects as **`app_user`**, so RLS applies as in production.

App environment, exhaustively (`global-setup.ts:46-73`): inherited `PATH HOME TMPDIR USER LANG TZ` only; `NODE_ENV=production`, `K8S=1`,
`NEXT_TELEMETRY_DISABLED=1`, `DATABASE_URL=<app_user url>`, `IDP_BASE_URL` = `IDP_PUBLIC_URL` = the stub URL,
`IDP_AUDIENCE=ethanswan:haruspex`, `IDP_CLIENT_ID=e2e`, `IDP_CLIENT_SECRET=e2e`, `JWT_SECRET=e2e`, `APP_BASE_URL=http://localhost:3100`,
`PUBSUB_TOPIC=e2e`, `GCP_PROJECT_ID=e2e`, plus `PORT` and `HOSTNAME=127.0.0.1`. No `MCP_RESOURCE_URL`, no `SENTRY_DSN`.
Because `NODE_ENV=production` over plain HTTP, the app's `Secure` cookies only work because the host is `localhost`.

Readiness (`harness.ts:363-460`), 60 s limit, polled every 250 ms: `GET /api/health` returns 200, **then** `GET /api/me` with
`Cookie: token=<reader token>` returns the seeded reader's `id`, `idp_user_id` and `email` (proving it is this run's app, key and database);
a different user fails immediately; afterwards nothing may be listening on `[::1]:<port>` and the child must still be alive.
Teardown (`e2e/global-teardown.ts`): stop app (SIGTERM to the group, SIGKILL after 10 s), stub, database; all three always attempted.

### 9.3 The stub IdP (`e2e/support/idp-stub.ts`)

In memory, one ES256 key pair generated per run, `kid` `e2e`. Issuer = its own URL. Constants: audience `ethanswan:haruspex`, client
`e2e` / `e2e`, registered redirect `http://localhost:3100/oauth/callback`. It signs in one fixed person without any prompt: `NEWCOMER`
(`email newcomer@example.com`, `username e2e-newcomer`, `given_name E2E`, `family_name Newcomer`) with a fresh random `sub` each run.

| Endpoint | Behaviour |
|---|---|
| `GET /.well-known/jwks.json` | `{keys:[{...public JWK, kid:"e2e", alg:"ES256", use:"sig"}]}` |
| `GET /oauth/authorize` | 400 text `IdP stub: <reason>` unless `response_type=code`, `client_id=e2e`, `redirect_uri` equals the registered one, `code_challenge` present and `code_challenge_method=S256`. Otherwise 302 to the redirect URI with `code` (32 hex) and the given `state`. |
| `POST /oauth/token` | 401 `{"error":"invalid_client"}` on wrong client id/secret; 400 `unsupported_grant_type` for anything but `authorization_code` (**refresh is not implemented**); codes are single-use; 400 `invalid_grant` for unknown code, redirect mismatch, missing verifier, or `base64url(sha256(verifier)) != challenge`. Success: `{access_token, token_type:"Bearer", expires_in:3600, refresh_token:<32 hex>, scope:"openid profile email"}` |
| `GET /oauth/userinfo` | Bearer token verified against its own key and issuer; returns the newcomer profile plus `email_verified:true` only for the newcomer's `sub`; otherwise 401 `{"error":"invalid_token"}` |
| `GET /_stub/token-requests` | test-only log: array of `{grant_type, pkce: "verified"|"mismatch"|"missing"|"not checked", outcome}` |
| anything else | 404 text |

Minted tokens: header `{alg:ES256, kid:e2e, typ:JWT}`, claims `iss`, `sub`, `aud` (a string, default the audience), `iat`, `exp` = +1 h,
`email`, optional `username`. Differences from real identity: `typ` is `JWT` not `at+jwt`, `aud` is a string not an array, no `client_id`/`scope`/`jti`.

### 9.4 Seeding and signing in

Seed (`e2e/support/seed.ts:58-179`), written with the owner connection using `tests/helpers/testFactories.ts`:

| Key | Row |
|---|---|
| `user` | "E2E Reader", `reader@example.com`, random UUID `idp_user_id` |
| `admin` | "E2E Admin", `admin@example.com`, site admin |
| `competition` | "E2E Competition", public, opened 7 days ago, closes in 30, ends in 60 |
| `openProp` | "E2E open prop", binary, unresolved, no forecasts |
| `resolvedProp` | "E2E resolved prop", binary, reader forecast 0.8, resolved true |
| `standingsCompetition` + its prop | "E2E Standings Competition"; "E2E standings prop", reader forecast 0.8, resolved true (Brier 0.040) |
| `resolveCompetition`, `resolvableProp` | "E2E Resolve Competition"; "E2E prop to resolve", unresolved |
| `privateCompetition`, `privateProp` | "E2E Private Competition", private, null dates, reader is its one member (`forecaster`); "E2E private prop", forecasts due +7 d, resolution due +30 d |
| feature flag | `personal-props` enabled for the reader |
| `personalProp` | "E2E personal prop", the reader's, in no competition, same due dates |

State files in `e2e/.state/`: `seed.json`; `user.json` and `admin.json` (Playwright storage states holding one cookie:
`token` = a stub-minted token for that user's `idp_user_id`, domain `localhost`, path `/`, httpOnly, not secure, SameSite Lax, session
lifetime); `wrong-audience-token.txt` (a reader token with `aud: "ethanswan:other"`).

**How tests sign in:** by loading one of those storage states (`test.use({ storageState })`). There is no app-side bypass: the app
verifies the cookie against the stub's JWKS exactly as it would identity's. Only `sign-in.e2e.ts` walks the real OAuth redirect flow.
There is no `refresh_token` cookie in the storage states, and the tokens last an hour, so the refresh path is never exercised end to end.

Fixture (`e2e/support/fixtures.ts`): every test's `page` fails the test afterwards if the page threw an uncaught error or any response had status >= 500.

### 9.5 Specs and what each asserts

`e2e/health.e2e.ts`
- `GET /api/health returns 200`

`e2e/signed-out.e2e.ts` (describe "signed out")
- `/ shows signed-out visitors the landing page in place, not a redirect to /login`: URL stays `/`; link "Sign in to forecast" visible.
- `/login renders the sign-in sheet`: heading "Sign in"; button matching /Continue/ enabled.
- `a page behind login redirects to /login with the way back`: `/account` ends at path `/login` whose `redirect` parameter contains `account`.
- `GET /oauth/login redirects to the IdP with a PKCE S256 challenge`: 3xx; Location origin = stub, path `/oauth/authorize`, `code_challenge` matches `^[\w-]{43}$`, method `S256`.
- `SURPRISE: rejects a token with the wrong audience by treating it as signed out, not by redirecting`: with the wrong-audience cookie, `/account` shows "You are not signed in.", no "E2E Reader", a "Sign in" link; `/` shows "Sign in to forecast" and no "Public competitions".
- `/help is served to signed-out visitors`: URL stays `/help`; level-1 heading "Help".

`e2e/sign-in.e2e.ts`
- `signing in through the IdP creates the new user and signs them in`: `/account` -> sign-in sheet -> click Continue -> lands on `http://localhost:3100/account` showing `newcomer@example.com` and "E2E Newcomer"; navigation log contains the stub's `/oauth/authorize` followed later by the app's `/oauth/callback`; the stub's issued token requests equal exactly `[{grant_type:"authorization_code", pkce:"verified", outcome:"issued"}]`.
- `the stub IdP refuses a code traded with the wrong PKCE verifier`: direct calls to the stub; 400 `{"error":"invalid_grant"}` and a logged `pkce:"mismatch"`.

`e2e/reader.e2e.ts` (describe "reader", signed in as the reader)
- `/ shows the dashboard with the seeded competition`
- `the competition overview shows its name and links to its prop lists` (links "Open props" -> `/competitions/{id}/props/open`, "Resolved" -> `.../props/resolved`)
- `the open props list, unfiltered, lists the open prop and not the resolved one` (clicks the "All" filter)
- `resolved props lists the resolved prop and not the open one`
- `forecasting an open prop at 70% survives a reload` ("Not set" -> enter 70 -> Save -> "Forecast recorded" -> reload shows "70%")
- `standings rank the reader with their score` ("0.040", "of 1 ·", a button naming "E2E Reader")
- `/account shows the reader's name` (and `reader@example.com`)
- `/help renders`
- `/admin refuses a non-admin with a No access page` (URL stays `/admin`; "Only admins can see this page."; "No access")

`e2e/admin.e2e.ts` (describe "admin", signed in as the admin)
- `/admin renders the admin index` (level-1 heading "Admin")
- `/admin/users lists both seeded users`
- `resolving a prop as true marks it resolved and lists it under resolved` (heading /^Open/; "Resolve" -> dialog "Resolve proposition" -> radio "True" -> "Resolve"; shows "Resolved · Yes"; appears under `/props/resolved`)

`e2e/routes.e2e.ts`
- `every page in app/ is swept here, covered by another spec, or skipped with a reason`: walks `app/**/page.*` (route groups and `@slots` dropped, `_private` folders ignored) and fails for any page not in `SWEEP`, `COVERED` or `SKIPPED`, and for any listed route that no longer exists.
- describe "as a reader", one test per route named `<route> renders` (URL must stay as requested; level-1 heading, plus a level-2 where noted):
  `/competitions`; `/competitions/[competitionId]/forecast-stats`; `/competitions/[competitionId]/members` (private competition, "Members · 1");
  `/competitions/[competitionId]/props/awaiting`; `/competitions/[competitionId]/scores/user/[userId]` ("Your forecasts · 1 resolved");
  `/props`; `/props/new`; `/props/[propId]`; `/props/suggest`; `/standalone/calibration`;
  `/unsubscribe` (with a token `{userId}:competition.prop_added:{hex hmac-sha256 under JWT_SECRET}`; heading "Stop sending new props?").
- describe "as an admin": `/competitions/[competitionId]/props/new`; `/admin/announcements`; `/admin/competitions`; `/admin/feature-flags`;
  `/admin/forecast-progress`; `/admin/stats`; `/admin/suggested-props`; `/admin/users/[userId]`; `/admin/users/[userId]/email`.
- `COVERED` (rendered by other specs): `/`, `/login`, `/help`, `/account`, `/admin`, `/admin/users`, `/competitions/[competitionId]`,
  `.../standings`, `.../props/open`, `.../props/resolved`, `.../props/[propId]`. `SKIPPED` is empty.

Not covered by any browser check: sign-out, token refresh, impersonation, the deactivated-user refusal, `/mcp`.

---

## 10. CI (`.github/workflows/pr-checks.yml`)

Trigger: every `pull_request`. Permissions `contents: read`. Concurrency group `pr-checks-<ref>`, in-progress runs cancelled.
Both jobs: `ubuntu-latest`, 10-minute timeout, Node 24 with npm cache, `npm ci`. Timings below are from one successful run
(run 46103108554, 2026-11-28); treat them as typical, not guaranteed.

| Job `PR Checks` step | Command | Time |
|---|---|---|
| Install dependencies | `npm ci` | 25 s |
| Run ESLint | `npm run lint` (`eslint .`) | 8 s |
| Run TypeScript type check | `npx tsc --noEmit` | 8 s |
| Run tests with containers | `npm run test:containers` (`TEST_USE_CONTAINERS=true vitest run`: all unit tests plus the Postgres-backed ones) | 29 s |
| Build application | `npm run build` with `NODE_ENV=production` and dummy `DATABASE_URL`, `IDP_BASE_URL`, `IDP_PUBLIC_URL` | 19 s |
| **Job total** | | **about 1 min 40 s** |

| Job `Smoke` step | Command | Time |
|---|---|---|
| Install dependencies | `npm ci` | 29 s |
| Get Playwright version / cache browsers | cache key `playwright-<os>-<version>` at `~/.cache/ms-playwright` | 1 s |
| Install Playwright browser and system dependencies | `npx playwright install --with-deps chromium` | 35 s |
| Build application | same as above | 20 s |
| Run smoke suite | `npm run test:e2e` | 30 s |
| Upload test results | on failure only: artifact `smoke-test-results` from `test-results/` | n/a |
| **Job total** | | **about 2 min 15 s** |

The `main` ruleset requires `Guard`, `PR Checks` and `Smoke` (`README.md`, "What it needs to run"). Cloud Build runs no tests.
Other workflows in `.github/workflows/` (`guard.yml`, `issue-agent.yml`, `issue-fix.yml`, `factory-agent.yml`, `bump-fix.yml`) belong
to the "software factory" and are outside this area.

---

## 11. Surprises, quirks and apparent bugs

Each is a description of present behaviour. Whether to keep it is not decided here.

| # | What | Where |
|---|---|---|
| 1 | **Server-side Sentry appears never to initialise in the cluster.** `sentry.server.config` is imported inside `if (NEXT_RUNTIME === "nodejs" && !(K8S === "1"))`, and `K8S=1` in every deployed environment; no other file imports it. If so, `logger.error`'s `captureException`, `onRequestError` and server traces are no-ops in staging and prod; browser Sentry is unaffected. Not confirmed against the Sentry project. | `instrumentation.ts:5-9`, `k8s/haruspex-base/configmap.yaml:6` |
| 2 | Concurrent refreshes are not serialised, while the IdP revokes a sign-in on refresh-token reuse. Any page that fires parallel gated requests at the moment the token nears expiry can sign the user out. | `proxy.ts:158-180`; `identity/docs/client-integration.md` Step 3b |
| 3 | 3 s refresh timeout: a refresh that completes at the IdP after the abort leaves the browser holding a spent refresh token; the next attempt (after the 30 s backoff) is reuse. | `lib/idp/client.ts:106,169` |
| 4 | `redirect` is double-encoded by the proxy, and the login page calls `decodeURIComponent` on an already-decoded value. A stray `%` (for example `/login?redirect=%25`) makes that call throw and the page errors. | `proxy.ts:117-120`, `app/login/page.tsx:9-11`, `proxy.test.ts:187-188` |
| 5 | `/login?error=<anything>` is displayed verbatim (escaped) under "Authentication failed". Anyone can craft a link showing arbitrary text there; IdP `error_description` text is shown to users unfiltered. | `app/login/login-sheet.tsx:176-181`, `app/oauth/callback/route.ts:32-37` |
| 6 | Sign-out leaves `refresh_token`, `impersonate` and the IdP session. Clicking "Continue" afterwards signs straight back in with no prompt if the IdP session is alive; an admin who signs out and back in within the hour is still impersonating. | `lib/auth/logout.ts:9-15` |
| 7 | A deactivated user's profile columns are still overwritten on a refused sign-in (sync precedes the check), and the check uses the row read before the sync. | `app/oauth/callback/route.ts:88-139` |
| 8 | A failed profile sync is silently ignored at sign-in. | `app/oauth/callback/route.ts:122-127`, `lib/db_actions/identity-login-flag.ts:145-152` |
| 9 | The failure-path redirects do not clear `oauth_state` / `oauth_code_verifier` / `oauth_return_url`. | `app/oauth/callback/route.test.ts:291` |
| 10 | The proxy trusts `exp` from an unverified token: any syntactically valid JWT with a future `exp` passes the gate and reaches the page, which then renders a signed-out state instead of redirecting. The source notes some routes dereference a missing user and crash. | `proxy.ts:143-145`, `:87-89`, `e2e/signed-out.e2e.ts:48-79` |
| 11 | `/api/me` is public, so it is never refreshed; `/api/feature-flags/*` is not, so signed-out callers get a 307 to an HTML page rather than `false`. API routes in general get HTML redirects, not 401s. | `proxy.ts:13-34`, `app/api/feature-flags/[featureName]/route.ts:15-17` |
| 12 | Any path ending in an image extension skips the proxy entirely, whatever its prefix. | `proxy.ts:229` |
| 13 | `getUserFromIDPToken` swallows every error and logs nothing: an unreachable IdP JWKS endpoint, a database failure and a forged token all look like "signed out". | `lib/get-user.ts:183-185` |
| 14 | The web session accepts any `typ` and does not pin the algorithm; with `IDP_AUDIENCE` unset it also accepts any audience (an ID token, signed by the same key, would pass). `email_verified` and `scope` are never checked. | `lib/idp/client.ts:216-235` |
| 15 | No clock-skew tolerance on `exp`. The proxy's 60 s early refresh is what hides small skews. | `lib/idp/client.ts:216-218` |
| 16 | The "1 hour" JWKS cache only replaces the wrapper; jose's own 10-minute key reuse and 30 s refetch cooldown are what actually govern fetches. | `lib/idp/client.ts:184-202` |
| 17 | `IDP_CLIENT_ID` / `IDP_CLIENT_SECRET` default to empty strings rather than failing at start, so a missing secret shows up only as IdP errors at sign-in. | `lib/idp/client.ts:18-19` |
| 18 | `ARGON2_SALT` is provisioned in Secret Manager and injected into both environments but read by no code. | `k8s/haruspex-*/deployment-patch.yaml:66-70` |
| 19 | The cookie the code calls a "signed impersonation token" under `JWT_SECRET` is a colon-joined HMAC string, not a JWT. `JWT_SECRET` also keys the unsubscribe links, which never expire, so rotating it invalidates every link already mailed. | `lib/auth/impersonation.ts:25-33`, `lib/notifications/unsubscribe-token.ts:28` |
| 20 | `stopImpersonation` has no authorization check and no audit detail (the log line carries no ids). | `lib/auth/impersonation.ts:111-116` |
| 21 | An invalid, expired or mismatched `impersonate` cookie is ignored without being cleared or logged; the admin simply sees their own account again. | `lib/get-user.ts:93-115` |
| 22 | The session cookie comment says the same name `token` is reused "for simplicity"; the 30-day refresh cookie lifetime is hard-coded in two places and matches identity's refresh lifetime only by convention. | `app/oauth/callback/route.ts:141-142,156`, `proxy.ts:37` |
| 23 | `proxy.ts`'s comment says identity rate-limits 20 req/min on the pod IP for these calls; identity's own docs put `/oauth/token` and JWKS in a separate 300 req/min bucket. | `proxy.ts:42-45` vs `identity/docs/client-integration.md:330-338` |
| 24 | Database TLS: certificate verification is off for every non-`localhost` connection string, and "localhost" is detected by substring. | `lib/database-factory.ts:34-36` |
| 25 | `SENTRY_REPLAYS_*` and `SENTRY_TRACES_SAMPLE_RATE` are read in the browser bundle without a `NEXT_PUBLIC_` prefix, so there they are always undefined and the defaults apply. | `instrumentation-client.ts:23-36` |
| 26 | The Sentry DSN is committed in three places (Dockerfile and both configmaps). It is public by design, but all three must change together. | `Dockerfile:37`, `k8s/haruspex-*/configmap-env.yaml:13` |
| 27 | Staging's SecretProviderClass has no `metadata.namespace` while prod's does; kustomize supplies it. | `k8s/haruspex-staging/secret-provider-class.yaml:3-4` vs `k8s/haruspex-prod/secret-provider-class.yaml:3-5` |
| 28 | The kustomize directories are `haruspex-base` / `haruspex-staging` / `haruspex-prod`, not the fleet's `base` / `staging` / `prod`; bifrost carries two registry keys solely for this. | `bifrost/internal/registry/registry.yaml:27-39` |
| 29 | Prod's Application has a hard-coded starting image override in git (`:6588852`); the live value is whatever `bif promote` last wrote. | `k8s/argocd/applications.yaml:43-52` |
| 30 | Fleet notes describe image tags as `{sha}` + `latest` and call bifrost's registry key and trigger names rename "holdouts"; the code pushes only `{sha}`, and the key and triggers are `haruspex`. Only the `forecasting_sentry_auth_token` secret keeps the old name. | `cloudbuild.yaml:38`, `infra/__main__.py:796-812` |
| 31 | Previews inherit staging's `MCP_RESOURCE_URL`, `IDP_AUDIENCE` and `PUBSUB_TOPIC`: `/mcp` on a preview validates against staging's audience, and previews send real notification events. | `bifrost/internal/registry/registry.yaml:68-90` |
| 32 | The environment banner reads `ENV`, so previews announce themselves as "STAGING ENVIRONMENT". | `components/status-indicators/environment-indicator.tsx:5-18` |
| 33 | The e2e stub's tokens differ from identity's (`typ: JWT`, string `aud`, no `client_id`/`scope`) and its token endpoint has no refresh grant, so the refresh path and any `typ`/array-`aud` handling are untested end to end. | `e2e/support/idp-stub.ts:126-139,186-188` |
| 34 | The e2e suite deletes the `00000000_bootstrap` row from `kysely_migration` before starting the app; a reimplemented boot check must tolerate the same test baseline or the harness must change with it. | `e2e/global-setup.ts:134-141` |
| 35 | `next.config.mjs` sets `typescript.ignoreBuildErrors: true`; type safety of what is deployed rests entirely on the PR check. | `next.config.mjs:18-20` |

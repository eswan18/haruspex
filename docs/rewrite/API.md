# Haruspex HTTP API contract (`/api/v1`)

This is the contract between the Go backend (`api/`) and the frontend (`web/`).
Both are built against this file. It replaces the Next.js server actions; the
operations it implements are recorded in `docs/rewrite/inventory/operations.md`
(called **ops.md** below), and every endpoint names the operation(s) it
implements so the implementer can find the SQL and the tests there.

Where this file and ops.md disagree about a **wire shape** (paths, JSON names,
status codes), this file wins. Where they disagree about **behaviour** (who
may do what, which query, which message), ops.md and the old code win; tell
the coordinator.

Contents: 1 Conventions · 2 Endpoint index · 3 Types · 4 Endpoints in detail ·
5 Operation → endpoint map · 6 Operations not exposed · 7 What the frontend
must do itself · 8 Deliberate differences from the old behaviour.

---

## 1. Conventions

### 1.1 Base, format

- Base path: **`/api/v1`**. Every path below is relative to it.
- Request and response bodies are JSON, UTF-8. Responses carry
  `Content-Type: application/json`. Responses are never cached:
  `Cache-Control: no-store` on every `/api/v1` response. The declared
  `Content-Type` is final: every response says
  `X-Content-Type-Options: nosniff`.
- JSON member names are **snake_case** everywhere, in requests, responses and
  query parameters. Path parameters are written `{like_this}`.
- **Success** is `200` with the bare result (an object, an array, or the JSON
  literal `null` where an endpoint says so), or **`204`** with no body where the
  old operation returned nothing. There is no `{success, data}` wrapper and no
  `201`.
- **Ids are JSON integers** (Postgres `integer`/`serial`). A path id that is
  not a base-10 integer, or is outside the int4 range, is a `400` (§1.4,
  generic errors).

### 1.2 The error envelope

Every non-2xx response from `/api/v1` has this body (type `ErrorResponse`):

```json
{ "error": { "code": "VALIDATION_ERROR", "message": "Please fix the validation errors", "fields": { "text": ["Proposition text must be at least 8 characters long"] } } }
```

- `code` is one of exactly five strings (type `ErrorCode`).
- `message` is the text the user sees. The frontend shows it verbatim, so the
  strings in §4 are part of the contract, character for character.
- `fields` is present **only** where §4 says an error carries field errors
  (the old `validationErrors`); otherwise the member is absent. It maps a
  field name to a non-empty array of messages.

| `code` | HTTP status |
|---|---|
| `VALIDATION_ERROR` | 400 |
| `UNAUTHORIZED` | **401** when the request has no session (§1.3); **403** when it has one |
| `NOT_FOUND` | 404 |
| `DATABASE_ERROR` | 500 |
| `UNKNOWN_ERROR` | 500 (503 in the one bearer-token case in §1.3) |

So one `(code, message)` pair in §4 such as `UNAUTHORIZED — "Only admins can
create competitions"` yields 401 for an anonymous caller and 403 for a
signed-in non-admin. §4 writes such errors as `401/403`. The frontend treats
**401 as "go to `/login`"** and 403 as a refusal to show.

### 1.3 Authentication

A request is authenticated in one of two ways. The handler receives a
**caller** (a `VUser`) or no caller ("anonymous").

**(a) Session cookie** — what the frontend uses. The `token` cookie holds the
identity access token; the server validates it on every request and resolves
it to a user (platform.md §2.6). Sign-in itself is not part of this API: the
browser is sent to **`GET /oauth/login?returnUrl=<path>`** and comes back
through **`GET /oauth/callback`** (platform.md §2.2); both live outside
`/api/v1` and are owned by the `auth` package.

- A missing session, a rejected grant, and an unknown or deactivated user
  produce an anonymous caller. When a temporary Identity failure prevents
  validation or renewal, an expired session receives 503 with a retry delay.
- The web client sends `Haruspex-Session: defer-renewal`. When rotation is
  due the API returns 428 with `Haruspex-Session: renew` before dispatching
  the operation. The client POSTs to `/api/v1/session/renew`, receives 204,
  then retries the original request. Other cookie clients can renew inline.
- Cookie responses identify the real and effective caller in `Haruspex-Account`.
  A client can echo the value learned from `/me`; a mismatch returns 409
  with `Haruspex-Session: changed` before dispatch.
- **Impersonation.** A site admin with a valid `impersonate` cookie *is* the
  impersonated user for every endpoint: the caller, its `is_admin = false`,
  and the row-level-security identity are all the target's (platform.md §4).
  The only endpoints that look at the real user are E52 and E53 and the
  `impersonating` flag of E51.
- Every authenticated request records an "active day" for the **real** user
  (ops.md §2.14); nothing in the contract depends on it.

**(b) Bearer token** — the user-facing API. `Authorization: Bearer <token>`,
validated exactly as the MCP gate validates one (integrations.md §2.3: ES256,
`typ` `at+jwt`, issuer, audience `MCP_RESOURCE_URL`, required claims, user must
already exist and be active). When an `Authorization` header is present the
cookies are ignored entirely, so a bearer caller is never impersonating.

- Scopes: `GET` endpoints need `haruspex:read`; every other method needs
  `haruspex:write`.
- Bearer tokens may call every endpoint **except** E52, E53, E54 and browser session renewal (session
  management; cookie only), which answer 403 `UNAUTHORIZED` — "This needs a
  browser session".
- Gate failures use the normal envelope. These strings come from the MCP gate;
  the 401s and the scope 403s also carry the MCP gate's `WWW-Authenticate`
  header unchanged:

| Condition | Status | `code` | `message` |
|---|---|---|---|
| `Authorization` present but not `Bearer <token>` | 401 | `UNAUTHORIZED` | `Sign in required` |
| token fails verification | 401 | `UNAUTHORIZED` | `Token not accepted` |
| token has neither scope | 403 | `UNAUTHORIZED` | `This needs haruspex:read or haruspex:write` |
| token lacks the scope this method needs | 403 | `UNAUTHORIZED` | `Insufficient scope` |
| no `users` row for the token's `sub` | 403 | `UNAUTHORIZED` | `No haruspex account for this sign-in yet. Sign in at {APP_BASE_URL} once, then reconnect.` |
| user is deactivated | 403 | `UNAUTHORIZED` | `This haruspex account is deactivated.` |
| identity's keys unreachable | 503, `Retry-After: 30` | `UNKNOWN_ERROR` | `The sign-in service (identity) is unreachable. Retry shortly.` |
| bearer auth not configured (`MCP_RESOURCE_URL` or `IDP_PUBLIC_URL` unset) | 503 | `UNKNOWN_ERROR` | `MCP is not configured here` |

  A request with a bad bearer token is refused; it is never downgraded to
  anonymous.

**What each endpoint requires** is stated per endpoint in §2 and §4 with these
words:

| Word | Meaning |
|---|---|
| **anyone** | Anonymous callers are served (usually with less data). |
| **signed in** | A caller is required. Without one: 401 `UNAUTHORIZED` with the message that endpoint lists first. |
| **site admin** | Caller with `is_admin = true`. |
| other rules | Spelled out per endpoint (competition admin, owner, self). |

### 1.4 Cross-site rule, and generic request errors

Every request to `/api/v1` whose method is not `GET` (or `HEAD`) must:

1. carry `Content-Type: application/json` (parameters such as `; charset=utf-8`
   allowed) — **even when it has no body** (`DELETE`, E53, E54); and
2. if it carries no `Authorization` header: carry either an `Origin` header
   equal to the app's own origin, or `Sec-Fetch-Site: same-origin`. (A request
   with an `Authorization` header is exempt from 2: it does not ride on
   cookies.)

A request that fails either test is refused **before** authentication and
before the handler: 403 `UNAUTHORIZED` — "Cross-site request refused".

These generic errors can come from any endpoint and are not repeated in §4.
None existed in the old app (server actions had no HTTP surface of their own),
so their wording is new:

| Condition | Status | `code` | `message` |
|---|---|---|---|
| fails the cross-site rule | 403 | `UNAUTHORIZED` | `Cross-site request refused` |
| body is not valid JSON, is not an object, or a member has the wrong JSON type (e.g. a string where a number is required); a **required member is missing**; or a member is `null` where its type does not include null (endpoints that say otherwise: E16 `text`, E17, E22). Both rules hold **at every depth**, in the body and in every object in it that has a type of §3 (an E23 `OptionProbability`, an E27 `OptionOutcome`, an E19 `PropOptionLabel`, a benchmark's `BenchmarkPrediction` and `BenchmarkInputOption`; that last one's `probability` is the exception, absent or `null` being refused by the operation as `Row N (prop P): missing option probability`), and such an object, as an array element, may not itself be `null` (`DECISIONS.md`, 83); or, in the body or any object in it that has a type of §3 (every endpoint, the raw-member ones included), **two member names are equal ignoring case** (exact repeats included) or a member's name matches one of the type's members **only when case is ignored** (`Name` for `name`) | 400 | `VALIDATION_ERROR` | `Invalid request body` |
| a path id, or a query parameter, is not of the stated type; a path id is outside the int4 range; a query parameter is outside its stated range (E26 `limit`); a required query parameter is missing (or, for E20, all three of its narrowing ones are); or a query parameter that is not repeatable is given twice | 400 | `VALIDATION_ERROR` | `Invalid request parameters` |
| unknown `sort` key or `order` value (§1.6) | 400 | `VALIDATION_ERROR` | `Unknown sort key` |
| no such route under `/api/v1` | 404 | `NOT_FOUND` | `Not found` |
| route exists, method does not | 405 (with `Allow`) | `VALIDATION_ERROR` | `Method not allowed` |
| a panic or any error that is not an `ops.Error` | 500 | `UNKNOWN_ERROR` | `Something went wrong` |

Request-body rules that hold everywhere unless an endpoint says otherwise:

- **Unknown members are ignored.** (Exceptions, where the old code inspected
  the keys: E17 `kind`, E22, E34.)
- **Enum-typed members are not validated by the handler.** The old code did
  not validate them either; a string outside the enum reaches the database and
  comes back as that endpoint's `DATABASE_ERROR` (ops.md §6.3 item 22). Only
  the JSON *type* is checked by the decoder.
- No trimming or length check is applied unless the endpoint lists it.

### 1.5 The "view": `rls` and `member`

The API chooses a view from how the caller authenticated:

| Caller | View |
|---|---|
| session cookie (or anonymous) | **`rls`** — whatever row-level security shows; for a site admin, everything |
| bearer token | **`member`** — `rls` further narrowed to public competitions, private competitions the caller is a member of, and (among personal props) the caller's own, **even for a site admin** |

**A bearer caller has the member view on every read and before every
write.** Every competition, member, prop, forecast and resolution endpoint
applies it (E1–E3, E5–E29; E4 creates and is scoped to nothing), and so do
the score reads (E46, E47). A session caller is bounded by row-level security and each
endpoint's own checks alone, exactly as in the old app.

**Hidden answers as missing.** A competition or prop that the member view
hides answers *exactly* what that endpoint answers for an id that does not
exist — the same status, code and message, for every body — so a bearer
caller cannot tell hidden from missing, and nothing is written. What that
answer is differs per endpoint (an empty list, `null`, `0`, a silent 204, a
403, a 404 or a 500) and is stated in each entry of §4.1–§4.6 under
**View**.

**Held-back forecasts.** In both views, other people's forecasts on a prop,
and every average of them, are held back until the prop's effective deadline
passes or it is settled (an answer or a void). A prop with no deadline holds
them back until it is settled, and un-resolving a prop, or moving its deadline
later, holds them back again. The caller's own forecasts are always given. A
site admin (by cookie or by bearer token; not while impersonating) is given
everything on the props in their view; a private competition's admins are not
an exception. A held-back forecast answers as one that does not exist, and a
held-back average is `null`. *That* somebody has forecast, and how many have,
is not held back: E24, and the completeness in E46, count every forecast.
Enforced by row-level security (DECISIONS.md, 87).

The two views differ only for a site admin: row-level security already
hides from everyone else what the member view hides. A site admin's bearer
token keeps its site-admin powers over what the view shows (public
competitions; private ones the admin belongs to) and over things with no
competition or prop behind them (E4). The cost is deliberate: a site admin
cannot administer other people's private competitions, or read other
people's personal props, through a token; only through the site.

### 1.6 Pagination and sorting

**There is no pagination** anywhere: no old operation has it. Lists are
returned whole. The single limit is E26's `limit` (at most 100).

Order is stated per endpoint. Where §4 says "**order unspecified**" the old
query has no `ORDER BY`; the server must not add one that clients could come
to rely on, and the frontend sorts for display, as it does today.

Two endpoints accept a caller-chosen order (the old ones took an arbitrary
order-by expression; ops.md §1 item 20). The contract is an allow-list:

- Query parameters `sort=<key>` and `order=asc|desc` (`order` defaults to
  `asc`; `order` without `sort` is ignored). One key only. Anything outside the
  list is the generic 400 "Unknown sort key". The key is always mapped to a
  column name from a table in the code, never interpolated.
- **E20 `GET /forecasts`** keys: `forecast_id`, `forecast_created_at`,
  `forecast_updated_at`, `forecast`, `score`, `prop_id`, `user_id`,
  `user_name`, `competition_id`, `category_id`, `resolution_updated_at`.
- **E31 `GET /users`** keys: `id`, `name`, `email`, `username`, `is_admin`,
  `created_at`, `updated_at`, `deactivated_at`.

No caller in the old web UI passes a sort to either, so the lists are a
judgement, not a record; extend them only by editing this file.

### 1.7 Dates and times

- Every timestamp is an **RFC 3339 date-time string with an offset**.
- **Responses** are always UTC with the literal `Z`:
  `2026-11-27T12:34:56Z` or, when the stored value has a fraction,
  `2026-11-27T12:34:56.789Z` (up to microseconds, trailing zeros dropped — Go's
  `time.RFC3339Nano` on a UTC time). Clients parse with `new Date(s)`.
- **Requests** may use any offset (`2027-01-31T23:59:00-05:00`); a string with
  no offset, or a bare date, is the generic 400 "Invalid request body".
- There are no date-only values on the wire.
- All deadline comparisons are made by the server against its own clock.

### 1.8 Null, absent, and PATCH

- **Responses always include every member of the type.** A member with no
  value is `null`; it is never left out. The only member that may be absent is
  `error.fields` (§1.2). Arrays are `[]`, never `null`.
- **Requests:** a member marked *optional* may be left out. For a member whose
  type includes `null`, **absent and `null` mean the same thing** — except in
  the four places below, where the old code told them apart:
  - **PATCH bodies (E5, E17):** absent = leave the column alone; `null` = set
    it to NULL. (In Go: decode into a type that records presence.)
  - **E4's three dates:** absent = the column is left out of the `INSERT`
    (its default applies); `null` = NULL. See E4.
  - **E27 `notes`:** absent = "not supplied"; `null` = clear. See E27.
  - **E27 `voided`:** absent = `false`; `null` is an error. See E27.

### 1.9 Numbers

- Probabilities, forecasts, scores and averages are **JSON numbers** in the
  range 0–1 (never percentages, never strings). Counts are JSON integers.
- Postgres hands some of these back as text (`numeric`, and the results of
  `AVG`/`COUNT`; ops.md §1 item 29). The server converts **every** one to a
  number before encoding: `AVG(...)`, `score`, `forecast`, `probability` →
  float64 (cast `::float8` in SQL or parse on scan); `COUNT(...)` → integer.
  A numeric string in a response is a bug.
- Floats are encoded in Go's default shortest round-trip form (`0.09`, not
  `0.0900`). Clients must not compare them for exact equality.

### 1.10 Side effects the frontend relies on

`revalidatePath` is gone. After a successful mutation the frontend invalidates
its own queries; §4 lists, per mutation, which **endpoints' data changes**
("Invalidates"), which is what the hooks should invalidate.

---

## 2. Endpoint index

"Who" uses the words of §1.3. "Operation" names the ops.md entries (`A/` =
`lib/db_actions`, `C/` = `lib/core`); the section is where to find them.

| # | Method | Path | Who may call | Operation(s) | ops.md |
|---|---|---|---|---|---|
| **Competitions** | | | | | §2.1 |
| E1 | GET | `/competitions` | anyone | `A/getCompetitions`, `C/listCompetitions` | |
| E2 | GET | `/competitions/writable` | signed in | `A/getWritableCompetitions`, `C/listWritableCompetitions` | |
| E3 | GET | `/competitions/{competition_id}` | anyone (private: members and site admins) | `A/getCompetitionById` | |
| E4 | POST | `/competitions` | site admin | `A/createCompetition` | |
| E5 | PATCH | `/competitions/{competition_id}` | site admin; or admin of that private competition | `A/updateCompetition` | |
| E6 | DELETE | `/competitions/{competition_id}` | site admin | `A/deleteCompetition` | |
| **Competition members** | | | | | §2.2 |
| E7 | GET | `/competitions/{competition_id}/members` | anyone (rows only for members and site admins) | `A/getCompetitionMembers` | |
| E8 | GET | `/competitions/{competition_id}/role` | anyone | `A/getCurrentUserRole` | |
| E9 | GET | `/competitions/{competition_id}/member-count` | anyone | `A/getMemberCount` | |
| E10 | GET | `/competitions/{competition_id}/eligible-members` | site admin; or admin of that competition | `A/getEligibleMembers` | |
| E11 | POST | `/competitions/{competition_id}/members` | site admin; or admin of that competition | `A/addCompetitionMemberById` | |
| E12 | DELETE | `/competitions/{competition_id}/members/{user_id}` | admin of that competition (site admin alone is not enough) | `A/removeCompetitionMember` | |
| E13 | PATCH | `/competitions/{competition_id}/members/{user_id}` | admin of that competition (site admin alone is not enough) | `A/updateMemberRole` | |
| **Props** | | | | | §2.3 |
| E14 | GET | `/props` | anyone | `A/getProps`, `C/listProps` | |
| E15 | GET | `/props/{prop_id}` | anyone | `A/getPropById`, `C/getProp` | |
| E16 | POST | `/props` | signed in, then the write-access rules | `A/createProp`, `C/createProp` | |
| E17 | PATCH | `/props/{prop_id}` | signed in, then row-level security | `A/updateProp` | |
| E18 | DELETE | `/props/{prop_id}` | signed in, then row-level security | `A/deleteProp` | |
| **Prop options** | | | | | §2.4 |
| E19 | PUT | `/props/{prop_id}/options` | signed in, then row-level security | `A/updatePropOptions` | |
| **Forecasts** | | | | | §2.5 |
| E20 | GET | `/forecasts` | anyone | `A/getForecasts` | |
| E21 | POST | `/forecasts` | signed in, then row-level security | `A/createForecast` | |
| E22 | PATCH | `/forecasts/{forecast_id}` | signed in, then row-level security | `A/updateForecast` | |
| E23 | PUT | `/props/{prop_id}/choice-forecast` | signed in | `A/saveChoiceForecast` | |
| E24 | GET | `/competitions/{competition_id}/unforecasted-props` | anyone | `A/getUnforecastedProps` | |
| E25 | GET | `/props/with-forecasts` | anyone | `A/getPropsWithUserForecasts` | |
| E26 | GET | `/forecasts/recently-resolved` | anyone | `A/getRecentlyResolvedForecasts` | |
| **Resolutions and voids** | | | | | §2.6 |
| E27 | PUT | `/props/{prop_id}/resolution` | prop's owner, admin of its competition, or site admin | `A/resolveProp`, `C/resolveProp`, `C/resolveRefusal` | |
| E28 | DELETE | `/props/{prop_id}/resolution` | same | `A/unresolveProp`, `C/resolveRefusal` | |
| E29 | DELETE | `/resolutions/{resolution_id}` | same | `A/deleteResolution`, `C/resolveRefusal` | |
| **Categories** | | | | | §2.7 |
| E30 | GET | `/categories` | signed in | `A/getCategories`, `C/listCategories` | |
| **Users and site administration** | | | | | §2.8 |
| E31 | GET | `/users` | site admin | `A/getUsers` | |
| E32 | GET | `/users/{user_id}` | site admin | `A/getUserById` | |
| E33 | PUT | `/users/{user_id}/active` | site admin | `A/setUserActive` | |
| E34 | PATCH | `/users/{user_id}` | that user only | `A/updateUser` | |
| E35 | GET | `/stats` | site admin | `A/getAdminStats` | |
| **Suggested props** | | | | | §2.9 |
| E36 | GET | `/suggested-props` | site admin | `A/getSuggestedProps`, `C/listSuggestedProps` | |
| E37 | GET | `/suggested-props/{suggested_prop_id}` | site admin | `A/getSuggestedPropById` | |
| E38 | POST | `/suggested-props` | signed in | `A/createSuggestedProp` | |
| E39 | PUT | `/suggested-props/{suggested_prop_id}/status` | site admin | `A/setSuggestedPropStatus` | |
| **Feature flags** | | | | | §2.10 |
| E40 | GET | `/me/feature-flags/{feature_name}` | signed in | `A/hasFeatureEnabled`, `C/featureEnabled`, old `GET /api/feature-flags/{name}` | |
| E41 | GET | `/feature-flags` | site admin | `A/getFeatureFlags` | |
| E42 | POST | `/feature-flags` | site admin | `A/createFeatureFlag` | |
| E43 | PATCH | `/feature-flags/{feature_flag_id}` | site admin | `A/updateFeatureFlag` | |
| **Notification preferences** | | | | | §2.11 |
| E44 | GET | `/me/notification-preferences` | signed in | `A/getNotificationPreferences` | |
| E45 | PUT | `/me/notification-preferences/{notification_type}` | signed in | `A/setNotificationPreference` | |
| **Scores** | | | | | §2.12 |
| E46 | GET | `/competitions/{competition_id}/scores` | signed in | `A/getCompetitionScores` | |
| E47 | GET | `/competitions/{competition_id}/scores/users/{user_id}` | signed in | `A/getUserScoreBreakdown` | |
| **Announcements and manual email** | | | | | §2.13 |
| E48 | GET | `/announcements/audience-size` | site admin | `A/getAnnouncementAudienceSize` | |
| E49 | POST | `/announcements` | site admin | `A/sendAnnouncement` | |
| E50 | POST | `/users/{user_id}/email` | site admin | `A/sendManualEmail` | |
| **Session and shell** (operations outside the two folders) | | | | | §2.14 |
| E51 | GET | `/me` | anyone | "Who am I" (old `GET /api/me`), `getImpersonatingAdmin` | |
| E52 | POST | `/impersonation` | real user is a site admin; cookie session only | `startImpersonation` | |
| E53 | DELETE | `/impersonation` | anyone; cookie session only | `stopImpersonation` | |
| E54 | POST | `/logout` | anyone; cookie session only | `logout` | |
| E55 | GET | `/config` | anyone | none (values the server used to render into pages) | |
| E56 | GET | `/unsubscribe-preview` | anyone | none (the token check `/unsubscribe` did while rendering) | |
| E57 | PUT | `/users/{user_id}/test` | site admin | none (added since) | |

Routing note for Go's `ServeMux`: `/competitions/writable`,
`/props/with-forecasts` and `/forecasts/recently-resolved` are literal
segments that sit beside an `{id}` wildcard; the literal pattern wins, and no
id can collide because ids are integers.

Not under `/api/v1`, unchanged, referenced only: `GET /oauth/login`,
`GET /oauth/callback` (platform.md §2.2); `POST /api/unsubscribe`
(integrations.md §5.3 — the mail client's one-click target and the target of
the `/unsubscribe` page's plain HTML form); `GET /api/health`; `/mcp`.

---

## 3. Types

Names are PascalCase; they become Go structs in `api/internal/api` (or `ops`)
and generated TypeScript interfaces in `web/src/api/types.gen.ts`. Where the
old app already had a type of the same shape, the old name is kept (`VProp`,
`VForecast`, `VUser`, `PropWithUserForecast`, …) so ported components keep
their imports and their field accesses (`prop.prop_id`, `prop.prop_text`,
`prop.competition_forecasts_close_date`, `prop.resolution_voided`, …).

Notation: `T | null` = nullable (always present in responses, §1.8);
`datetime` = RFC 3339 string (§1.7); `int` = JSON integer; `number` = JSON
float (§1.9). "A + B" means every member of A followed by the members listed
for B (flat, not nested). In request types, **req** = required, **opt** =
optional.

### 3.1 Enums and the envelope

| Type | Values |
|---|---|
| `ErrorCode` | `"UNAUTHORIZED"`, `"NOT_FOUND"`, `"VALIDATION_ERROR"`, `"DATABASE_ERROR"`, `"UNKNOWN_ERROR"` |
| `PropKind` | `"binary"`, `"one_of"`, `"any_of"` |
| `CompetitionRole` | `"admin"`, `"forecaster"` |
| `SuggestedPropStatus` | `"accepted"`, `"rejected"` (a pending suggestion has `null`) |
| `OptionalNotificationType` | `"competition.member_added"`, `"competition.prop_added"`, `"admin.announcement"` |
| `SeasonState` | `"upcoming"`, `"open"`, `"scoring"`, `"final"` (ops.md §3.6) |

**`ErrorResponse`** `{ error: ErrorBody }`

**`ErrorBody`**

| Member | Type | Notes |
|---|---|---|
| `code` | `ErrorCode` | |
| `message` | string | shown to the user verbatim |
| `fields` | `{ [field: string]: string[] }` | **absent** unless the endpoint says the error carries field errors |

### 3.2 Small shared shapes

| Type | Shape | Used by |
|---|---|---|
| `IdResponse` | `{ id: int }` | E21, E23, E42 |
| `CountResponse` | `{ count: int }` | E9, E48 |
| `RoleResponse` | `{ role: CompetitionRole \| null }` | E8 |
| `EnabledResponse` | `{ enabled: boolean }` | E40 |
| `PropCreated` | `{ prop_id: int }` | E16 |

The old operations returned these as bare scalars; they are wrapped so every
response is an object, an array or `null`.

### 3.3 Competitions and members

**`Competition`** — a `competitions` row.

| Member | Type | Notes |
|---|---|---|
| `id` | int | |
| `name` | string | |
| `forecasts_open_date` | datetime \| null | all three dates are null for a private competition, set for a public one |
| `forecasts_close_date` | datetime \| null | |
| `end_date` | datetime \| null | |
| `is_private` | boolean | |
| `created_by_user_id` | int \| null | |
| `created_at` | datetime | |
| `updated_at` | datetime | |

**`CompetitionWithRole`** = `Competition` +

| Member | Type | Notes |
|---|---|---|
| `role` | `CompetitionRole` \| null | the caller's membership role; null for non-members, for anonymous, and for every public competition |
| `can_add_props` | boolean | `canCreateProps` (ops.md §3.8): private ⇒ `role == "admin"`; public ⇒ caller is a site admin |

**`CompetitionCreate`** (request, E4)

| Member | Type | Req | Rules |
|---|---|---|---|
| `name` | string | req | no server-side validation (the 8–1000 rule is the form's, §7) |
| `is_private` | boolean | opt | default `false` |
| `forecasts_open_date` | datetime \| null | opt | **absent ≠ null** here (E4): absent leaves the column to its default |
| `forecasts_close_date` | datetime \| null | opt | same |
| `end_date` | datetime \| null | opt | same |

No `created_by_user_id`: it is the caller (the old code already overwrote it;
SURPRISE S1). No `id`, `created_at`, `updated_at`.

**`CompetitionUpdate`** (request, E5; PATCH semantics §1.8)

| Member | Type | Req | Rules |
|---|---|---|---|
| `name` | string | opt | |
| `forecasts_open_date` | datetime \| null | opt | absent = unchanged, null = set NULL |
| `forecasts_close_date` | datetime \| null | opt | same |
| `end_date` | datetime \| null | opt | same |

`is_private` is not a member: if sent it is ignored like any unknown member,
which is what the old code did on purpose (SURPRISE S5).

**`CompetitionMember`** — a `competition_members` row (E11's result).

| Member | Type |
|---|---|
| `id` | int |
| `competition_id` | int |
| `user_id` | int |
| `role` | `CompetitionRole` |
| `created_at` | datetime |
| `updated_at` | datetime |

**`VCompetitionMember`** — a `v_competition_members` row (E7). (ops.md calls it `CompetitionMemberRow`.)

| Member | Type | Notes |
|---|---|---|
| `membership_id` | int | |
| `competition_id` | int | |
| `user_id` | int | |
| `role` | `CompetitionRole` | |
| `membership_created_at` | datetime | |
| `membership_updated_at` | datetime | |
| `competition_name` | string | |
| `competition_is_private` | boolean | |
| `user_name` | string | |
| `user_email` | string \| null | **null for every row** unless the caller is a site admin or an admin of this competition |
| `user_username` | string \| null | |
| `user_picture_url` | string \| null | |

**`EligibleMember`** (E10) `{ id: int, name: string, username: string | null }`

**`MemberAdd`** (request, E11)

| Member | Type | Req | Rules |
|---|---|---|---|
| `user_id` | int | req | |
| `role` | `CompetitionRole` | req | not validated by the handler (§1.4) |

**`MemberRoleUpdate`** (request, E13) `{ role: CompetitionRole }` — req; not validated by the handler. (Old name of the field: `newRole`.)

### 3.4 Props and options

**`VProp`** — a `v_props` row.

| Member | Type | Notes |
|---|---|---|
| `prop_id` | int | |
| `prop_text` | string | |
| `prop_notes` | string \| null | |
| `prop_kind` | `PropKind` | |
| `prop_user_id` | int \| null | set ⇒ a personal prop owned by that user |
| `prop_forecasts_due_date` | datetime \| null | the prop's own forecast deadline |
| `prop_resolution_due_date` | datetime \| null | |
| `prop_created_by_user_id` | int \| null | |
| `category_id` | int \| null | |
| `category_name` | string \| null | |
| `competition_id` | int \| null | |
| `competition_name` | string \| null | |
| `competition_is_private` | boolean \| null | null when the prop has no competition |
| `competition_forecasts_close_date` | datetime \| null | **the effective forecast deadline**: `COALESCE(prop's own, competition's)` — despite the name (ops.md §1 item 15) |
| `competition_forecasts_open_date` | datetime \| null | `COALESCE(prop's own due date, competition's open date)` |
| `resolution_id` | int \| null | non-null ⇔ settled (answer **or** void) |
| `resolution` | boolean \| null | binary answer only; null for choice props and voids |
| `resolution_user_id` | int \| null | |
| `resolution_notes` | string \| null | |
| `resolution_voided` | boolean \| null | null while unsettled; true for a void |

**`PropOptionSummary`** — one option of a choice prop.

| Member | Type | Notes |
|---|---|---|
| `option_id` | int | |
| `text` | string | |
| `position` | int | 0-based; arrays of options are always in `position` order |
| `outcome` | boolean \| null | null until resolved (and for a void) |
| `user_forecast` | number \| null | the probability given by "the user" — which user is stated per endpoint |
| `community_average` | number \| null | mean probability over everyone's forecasts; null with none, and while they are held back (§1.5) |

**`PropWithOptions`** (E15) = `VProp` + `options: PropOptionSummary[]` (`[]` for a binary prop).

**`PropWithUserForecast`** (E25) = `VProp` +

| Member | Type | Notes |
|---|---|---|
| `user_forecast` | number \| null | binary props only; null for choice props and when not forecasted |
| `user_forecast_id` | int \| null | set for both kinds; **the** "has this user forecasted" test |
| `community_average` | number \| null | binary props only: mean of `forecast` over everyone's forecasts, the user's own included; null for choice props, for props with no forecasts and while they are held back (§1.5) |
| `options` | `PropOptionSummary[]` | `[]` for binary props |

**`PropCreate`** (request, E16)

| Member | Type | Req | Rules |
|---|---|---|---|
| `text` | string | opt | in effect required, but a **missing** `text` is E16's field error (as a too-short one is), not §1.4's "Invalid request body". `trim` length ≥ 8, else field error; no maximum; stored **untrimmed** |
| `kind` | `PropKind` | opt | default `"binary"`; any other string ⇒ field error `kind` |
| `category_id` | int \| null | opt | required in two cases, see E16 |
| `notes` | string \| null | opt | stored as given |
| `competition_id` | int \| null | opt | the competition the prop goes into |
| `personal` | boolean | opt | default `false`. `true` ⇒ the prop is the caller's personal prop (`props.user_id = caller`). Replaces the old client-supplied `user_id` |
| `forecasts_due_date` | datetime \| null | opt | validated only when both dates are given, see E16 |
| `resolution_due_date` | datetime \| null | opt | |
| `options` | string[] | opt | labels of a choice prop, in display order; absent = none |
| `notify_members` | boolean | opt | default `false` (old name `notifyMembers`) |

Removed owner fields: `user_id` (now `personal`) and `created_by_user_id`
(always the caller). The old request nested the prop under `prop`; this one is
flat.

**`PropUpdate`** (request, E17; PATCH semantics §1.8)

| Member | Type | Req | Rules |
|---|---|---|---|
| `text` | string | opt | if non-empty and `trim` length < 8 ⇒ error (an empty string is **not** caught; ops.md §6.3 item 20) |
| `notes` | string \| null | opt | |
| `category_id` | int \| null | opt | |
| `competition_id` | int \| null | opt | |
| `forecasts_due_date` | datetime \| null | opt | no date validation on update |
| `resolution_due_date` | datetime \| null | opt | |

`kind` present in the body (with any value, including `null`) is an error,
see E17. Removed owner fields: `user_id`, `created_by_user_id` (ignored if
sent).

**`PropOptionsUpdate`** (request, E19) `{ options: PropOptionLabel[] }` (req)

**`PropOptionLabel`** `{ id: int, text: string }` — both req, neither nullable (§1.4).

### 3.5 Forecasts

**`VForecast`** — a `v_forecasts` row.

| Member | Type | Notes |
|---|---|---|
| `forecast_id` | int | |
| `forecast` | number \| null | binary props; null for choice props |
| `forecast_created_at` | datetime | |
| `forecast_updated_at` | datetime | |
| `user_id` | int | the forecaster |
| `user_name` | string | |
| `prop_id` | int | |
| `prop_text` | string | |
| `prop_notes` | string \| null | |
| `prop_kind` | `PropKind` | |
| `prop_user_id` | int \| null | |
| `prop_forecasts_due_date` | datetime \| null | |
| `prop_resolution_due_date` | datetime \| null | |
| `prop_created_by_user_id` | int \| null | |
| `category_id` | int \| null | |
| `category_name` | string \| null | |
| `competition_id` | int \| null | |
| `competition_name` | string \| null | |
| `competition_is_private` | boolean \| null | |
| `competition_forecasts_close_date` | datetime \| null | effective deadline, as on `VProp` |
| `competition_forecasts_open_date` | datetime \| null | |
| `resolution_id` | int \| null | |
| `resolution` | boolean \| null | |
| `resolution_user_id` | int \| null | |
| `resolution_notes` | string \| null | |
| `resolution_created_at` | datetime \| null | |
| `resolution_updated_at` | datetime \| null | |
| `resolution_voided` | boolean \| null | |
| `score` | number \| null | per-prop score 0–1, lower is better; null while unresolved and for a void (ops.md §3.3) |

**`ForecastWithOptions`** (E26) = `VForecast` + `options: PropOptionSummary[]`.

**`ForecastCreate`** (request, E21)

| Member | Type | Req | Rules |
|---|---|---|---|
| `prop_id` | int | req | |
| `forecast` | number | req | must be a finite number from 0 to 1, else 400 `VALIDATION_ERROR` — "Forecast must be between 0 and 1" (the database column has no range check of its own) |

No `user_id`: the forecast is always the caller's.

**`ForecastUpdate`** (request, E22) `{ forecast: number }` — the body must have **exactly** this one member, see E22. The number must be a finite number from 0 to 1, else 400 `VALIDATION_ERROR` — "Forecast must be between 0 and 1".

**`ChoiceForecastSave`** (request, E23) `{ probabilities: OptionProbability[] }` (req)

**`OptionProbability`** `{ option_id: int, probability: number }` — both req, neither nullable (§1.4: an item without either, or with either `null`, is 400 "Invalid request body"; it is never read as 0) (old name `optionId`).

### 3.6 Resolutions

**`ResolveRequest`** (request, E27)

| Member | Type | Req | Rules |
|---|---|---|---|
| `resolution` | boolean | opt | binary props. `null` = absent |
| `outcomes` | `OptionOutcome[]` | opt | choice props. `null` = absent (an empty array is *present*) |
| `voided` | boolean | opt | absent = `false`; present with any non-boolean JSON value (including `null`) ⇒ error — this one member is decoded by hand |
| `notes` | string \| null | opt | absent ≠ null, see E27 |
| `overwrite` | boolean | opt | default `false` |

**`OptionOutcome`** `{ option_id: int, outcome: boolean }` — both req, neither nullable (§1.4: an item without either, or with either `null`, is 400 "Invalid request body"; it is never read as `false`).

### 3.7 Categories

**`Category`** `{ id: int, name: string, created_at: datetime, updated_at: datetime }`

### 3.8 Users and stats

**`VUser`** — a `v_users` row. Returned only to the user themself (E51) and to site admins.

| Member | Type |
|---|---|
| `id` | int |
| `name` | string |
| `email` | string |
| `is_admin` | boolean |
| `deactivated_at` | datetime \| null |
| `idp_user_id` | string \| null |
| `username` | string \| null |
| `picture_url` | string \| null |
| `is_test` | boolean — a test account, see E57 |
| `created_at` | datetime |
| `updated_at` | datetime |

**`UserActiveUpdate`** (request, E33) `{ active: boolean }` — req.

**`UserTestUpdate`** (request, E57) `{ is_test: boolean }` — req.

**`UserUpdate`** (request, E34) `{ name?: string }` — opt; **any other member is an error, `email` included**, see E34. No format or emptiness validation. (The Go type and the generated TypeScript have no `email` member.)

**`AdminStats`** (E35) — ops.md §3.9 defines every number. (Old member names were camelCase; see §8.)

| Member | Type |
|---|---|
| `as_of` | datetime |
| `users` | `UserCounts` |
| `forecasts` | `ForecastCounts` |
| `props` | `PropCounts` |
| `competitions` | `CompetitionsStats` |
| `suggestions` | `SuggestionCounts` |
| `notifications` | `NotificationOptOut[]` — one per `OptionalNotificationType`, registry order |
| `active_users` | `ActiveUserStats` |
| `signups_by_month` | `PeriodCount[]` — 12 UTC months, oldest first |
| `forecasters_by_week` | `PeriodCount[]` — 12 UTC weeks (Monday start), oldest first |

| Type | Members |
|---|---|
| `UserCounts` | `active: int`, `deactivated: int`, `new_this_month: int`, `new_last_month: int` |
| `ForecastCounts` | `total: int`, `last_7_days: int` |
| `PropCounts` | `in_competitions: int`, `personal: int` |
| `CompetitionsStats` | `total: int`, `taking_forecasts: int`, `rows: CompetitionStats[]` (ordered `created_at DESC, id DESC`) |
| `CompetitionStats` | `id: int`, `name: string`, `state: SeasonState`, `members: int \| null` (null for a public competition), `forecasters: int`, `props: int`, `forecasts: int`, `complete: number \| null` (null when the denominator is 0) |
| `SuggestionCounts` | `pending: int`, `accepted: int`, `rejected: int` |
| `NotificationOptOut` | `type: OptionalNotificationType`, `label: string`, `description: string`, `off: int` |
| `ActiveUserStats` | `today: int`, `last_7_days: int`, `last_30_days: int`, `last_30_days_still_active: int`, `daily: PeriodCount[]` (30), `weekly: PeriodCount[]` (26), `monthly: PeriodCount[]` (12) — each oldest first |
| `PeriodCount` | `start: datetime` (first instant of the UTC period), `count: int` |

### 3.9 Suggested props

**`VSuggestedProp`** — a `v_suggested_props` row.

| Member | Type | Notes |
|---|---|---|
| `id` | int | |
| `prop_text` | string | |
| `notes` | string \| null | |
| `created_at` | datetime | |
| `user_id` | int | the suggester |
| `user_name` | string | |
| `user_email` | string | |
| `status` | `SuggestedPropStatus` \| null | null = pending |
| `decided_at` | datetime \| null | |
| `decided_by_name` | string \| null | may be null on a decided suggestion |

**`SuggestedPropCreate`** (request, E38)

| Member | Type | Req | Rules (ops.md §2.9; first failure only) |
|---|---|---|---|
| `prop` | string | req | trimmed; length < 8 ⇒ "Say a little more — at least 8 characters"; > 500 ⇒ "Keep the claim under 500 characters" (exactly 500 is accepted) |
| `notes` | string \| null | opt | trimmed, blank ⇒ null; > 500 ⇒ "Keep the notes under 500 characters" |

Lengths are counted in UTF-16 code units, as JavaScript's `.length` did.

**`SuggestedPropStatusUpdate`** (request, E39) `{ status: SuggestedPropStatus | null }` — req (must be present; `null` reopens). Not validated by the handler.

### 3.10 Feature flags

**`VFeatureFlag`** — a `v_feature_flags` row.

| Member | Type | Notes |
|---|---|---|
| `id` | int | |
| `name` | string | |
| `user_id` | int \| null | null = the default row for everyone |
| `enabled` | boolean | |
| `user_name` | string \| null | |
| `user_email` | string \| null | |
| `user_is_admin` | boolean \| null | |

**`FeatureFlagCreate`** (request, E42) `{ name: string, user_id: int | null, enabled: boolean }` — `name` and `enabled` req; `user_id` opt (absent = null). No validation; any name is accepted. (`user_id` here is the *subject* of the flag, not an owner field, and stays.)

**`FeatureFlagUpdate`** (request, E43) `{ enabled: boolean }` — req.

### 3.11 Notification preferences

**`NotificationPreferences`** (E44) — an object with **exactly** the three `OptionalNotificationType` keys, each a boolean (the stored choice, or the registry default — all three default `true`):

```json
{ "competition.member_added": true, "competition.prop_added": true, "admin.announcement": false }
```

**`NotificationPreferenceUpdate`** (request, E45) `{ enabled: boolean }` — req.

### 3.12 Scores

(Old member names were camelCase; see §8.)

**`CompetitionScore`** (E46)

| Member | Type | Notes |
|---|---|---|
| `overall_scores` | `UserScore[]` | order unspecified (database group order) |
| `category_scores` | `UserCategoryScore[]` | order unspecified |
| `incomplete_user_ids` | int[] | never filtered by `exclude_incomplete` |

**`UserScore`** `{ user_id: int, user_name: string, score: number }`

**`UserCategoryScore`** `{ user_id: int, user_name: string, category_id: int, score: number }`

**`UserScoreBreakdown`** (E47)

| Member | Type |
|---|---|
| `user_id` | int |
| `user_name` | string |
| `overall_score` | number |
| `category_scores` | `UserCategoryScore[]` |
| `forecast_scores` | `UserForecastScore[]` — ordered `category_id ASC, prop_id ASC` |

**`UserForecastScore`**

| Member | Type | Notes |
|---|---|---|
| `forecast_id` | int | |
| `prop_id` | int | |
| `prop_text` | string | |
| `category_id` | int \| null | |
| `category_name` | string \| null | |
| `kind` | `PropKind` | |
| `forecast` | number \| null | binary only |
| `resolution` | boolean \| null | binary only |
| `score` | number \| null | in practice never null here (only scored forecasts are listed) |
| `options` | `ScoredOption[]` | `[]` for binary; by position for choice props |

**`ScoredOption`** `{ text: string, user_forecast: number, outcome: boolean }` — a missing per-option forecast is `0` and a missing outcome is `false`, not null (ops.md §6.4 item 39).

### 3.13 Announcements and email

**`AnnouncementSend`** (request, E49)

| Member | Type | Req | Rules |
|---|---|---|---|
| `subject` | string | req | all four strings are trimmed first; see E49 for every message |
| `body` | string | req | markdown source |
| `button_label` | string | opt | absent = `""` (old name `buttonLabel`) |
| `button_link` | string | opt | absent = `""` (old name `buttonLink`) |
| `test` | boolean | req | `true` = send only to the caller |

**`AnnouncementResult`** `{ queued: int, failed: int }`

**`ManualEmailSend`** (request, E50) `{ subject: string, body: string }` — both req. (The old `userId` is the path parameter.)

**`ManualEmailResult`** `{ email: string }`

### 3.14 Session and shell

**`Me`** (E51)

| Member | Type | Notes |
|---|---|---|
| `user` | `VUser` \| null | the caller (impersonation applied); null when anonymous |
| `impersonating` | boolean | true ⇔ the **real** user is a site admin holding a valid `impersonate` cookie that names them as the admin (the old `getImpersonatingAdmin() != null`). Always false for anonymous and bearer callers |

**`ImpersonationStart`** (request, E52) `{ user_id: int }` — req.

**`AppConfig`** (E55)

| Member | Type | Notes |
|---|---|---|
| `environment` | string | the `ENV` variable, default `"local"` (`"local"`, `"dev"`, `"staging"`, `"prod"`) |
| `idp_public_url` | string \| null | `IDP_PUBLIC_URL`; the account page links to it |
| `mcp_url` | string \| null | `MCP_RESOURCE_URL` trimmed, else `{APP_BASE_URL without trailing slashes}/mcp`, else null (old `helpLinks()`) |

**`UnsubscribePreview`** (E56) `{ type: OptionalNotificationType }`

---

### 3.15 Benchmarks

`Benchmark` contains `id`, `name`, `description`, `score` (nullable mean Brier),
`scored` (count), and `forecasts` (array of `BenchmarkEntry`). Each entry
contains `prop_id`, `prop_text`, nullable `forecast`, `notes`, nullable `score`,
and `options` (array of `BenchmarkOption` with option ID, text, and probability).
`BenchmarkCreate` and `BenchmarkBatch` accept `BenchmarkPrediction` rows with
either a binary probability or per-option `BenchmarkInputOption` records.
See [Competition benchmarks](#competition-benchmarks) for requests and examples.

## 4. Endpoints in detail

How to read an entry:

- **Who** uses the words of §1.3. **RLS** says which identity the database
  session runs as (`db.WithRLS(caller)`), or "none" for the tables without
  row-level security.
- **Errors** are listed in the order the checks run, as
  `status CODE — "message" — when`. `401/403` follows §1.2. The generic
  errors of §1.4 and the bearer-gate errors of §1.3 apply everywhere and are
  not repeated. Every `500 DATABASE_ERROR` is the catch-all for any exception
  in that operation, including a refusal by a database constraint, trigger or
  row-level-security `WITH CHECK`.
- **Invalidates** lists the endpoints whose results a successful call changes
  (§1.10).
- "TRAP" marks behaviour that looks like a bug and must be reproduced.

**The signed-out message.** Three old writes had no sign-in check of their
own and so no message for it (E18, E21, E22); in the browser the old proxy
answered them with HTTP 401 and a fixed text. Those endpoints, when anonymous,
answer 401 `UNAUTHORIZED` — **"You've been signed out. Sign in again to send
this."**

### 4.1 Competitions (ops.md §2.1)

#### E1 `GET /competitions` — list competitions

- **Implements:** `A/getCompetitions`, `C/listCompetitions`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5.
- **Success:** 200 `CompetitionWithRole[]`, ordered by **`name` descending**.
  Anonymous callers get public competitions only, each with `role: null`,
  `can_add_props: false`.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve competitions".

#### E2 `GET /competitions/writable` — competitions the caller may add props to

- **Implements:** `A/getWritableCompetitions`, `C/listWritableCompetitions`.
- **Who:** signed in. **RLS:** caller. **View:** §1.5 (it changes nothing
  here: a private competition is listed only for its member-admins).
- **Success:** 200 `Competition[]` (plain rows, no `role`), **order
  unspecified**: private competitions where the caller's role is `admin`, plus
  every public competition if the caller is a site admin.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 500 `DATABASE_ERROR` — "Failed to retrieve competitions"

#### E3 `GET /competitions/{competition_id}` — one competition

- **Implements:** `A/getCompetitionById`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5.
- **Success:** 200 `Competition`.
- **Errors:**
  - 404 `NOT_FOUND` — "Competition not found" — no such row, **or** hidden by
    row-level security (private, and the caller is neither a member nor a site
    admin, or is anonymous), **or** hidden by the member view (private, and a
    bearer caller is not a member, site admin or not)
  - 500 `DATABASE_ERROR` — "Failed to retrieve competition"

#### E4 `POST /competitions` — create a competition

- **Implements:** `A/createCompetition`.
- **Who:** site admin. **RLS:** caller; one transaction. **View:** none.
  Creating is not scoped to an existing competition, so the member view does
  not restrict it: a site admin's bearer token may create a public or a
  private competition, as their session may (and, as the creator, is a member
  of the private one).
- **Body:** `CompetitionCreate`.
- **Behaviour:** date validation runs **only when all three dates are
  non-null**. Insert with `created_by_user_id = caller`. If `is_private` is
  true, also insert the caller into `competition_members` with role `admin`
  in the same transaction.
- **Success:** 204. (The new id is not returned; the old operation did not
  return it.)
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can create competitions" —
    anonymous or not a site admin
  - 400 `VALIDATION_ERROR` — "Open date must be before close date" —
    `open >= close`
  - 400 `VALIDATION_ERROR` — "Close date must be before end date" —
    `close >= end`
  - 500 `DATABASE_ERROR` — "Failed to create competition" — any database
    refusal, including a **duplicate name** (`competitions.name` is unique).
    TRAP (SURPRISE S2–S4): a public competition missing a date, and a
    private competition given dates, are **not** validation errors; they pass
    validation and are refused by the CHECK constraints with this message.
    TRAP (S3): an **absent** date is left out of the `INSERT`, so the column
    default applies, and `forecasts_open_date` defaults to the Unix epoch — a
    private competition whose dates are omitted rather than sent as `null` is
    therefore refused with this message. The frontend must send the three
    dates as explicit `null` for a private competition (the old form did).
- **Invalidates:** E1, E2, E35.

#### E5 `PATCH /competitions/{competition_id}` — update a competition

- **Implements:** `A/updateCompetition`.
- **Who:** signed in; then a site admin may update any competition, anyone
  else only a **private** competition in which their membership role is
  `admin`. **RLS:** caller; one transaction, rolled back on any error.
  **View:** §1.5 — a competition hidden from a bearer caller answers as an
  unknown id does for the same body, and is not changed: for a site admin 404
  "Competition not found", or the 500 below when the body has no recognised
  member.
- **Body:** `CompetitionUpdate` (PATCH semantics, §1.8).
- **Behaviour, in order:**
  1. Authorization, read inside the transaction (membership role, then
     `is_private`).
  2. Only if the body contains at least one of the three date members: load
     the existing dates (404 if no row), overlay each member that is present
     (`null` overlays as null), and run the same date validation as E4 —
     skipped when any of the three resulting dates is null.
  3. `UPDATE … WHERE id`; zero rows ⇒ 404.
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only admins can update competitions" — not a site
    admin and not a member-admin of a private competition. TRAP: a non-admin
    gets this, not 404, for a competition that does not exist and for any
    public competition
  - 404 `NOT_FOUND` — "Competition not found" — no row (site admins)
  - 400 `VALIDATION_ERROR` — "Open date must be before close date"
  - 400 `VALIDATION_ERROR` — "Close date must be before end date"
  - 500 `DATABASE_ERROR` — "Failed to update competition" — a database
    refusal (SURPRISE S6: giving a private competition a date; nulling a
    public competition's date; also a **duplicate name**), **and a body with no recognised member** (the
    old empty `SET`; e.g. a body of only `is_private`)
- **Invalidates:** E1, E2, E3, E35.

#### E6 `DELETE /competitions/{competition_id}` — delete a competition

- **Implements:** `A/deleteCompetition`.
- **Who:** site admin (a private competition's own admin is refused).
  **RLS:** caller. The count and the delete are two separate transactions, as
  before. **View:** §1.5 — a site admin's bearer token deletes only public
  competitions and private ones the admin belongs to; a hidden one is 404
  "Competition not found" whether or not it has props.
- **Behaviour:** count the competition's props; if zero, delete it
  (memberships cascade); zero rows deleted ⇒ 404.
- **Success:** 204.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can delete competitions"
  - 400 `VALIDATION_ERROR` — "This competition still has {n} prop. Delete or
    move them first." when n = 1; "This competition still has {n} props.
    Delete or move them first." otherwise
  - 404 `NOT_FOUND` — "Competition not found"
  - 500 `DATABASE_ERROR` — "Failed to delete competition"
- **Invalidates:** E1, E2, E3, E35.

### 4.2 Competition members (ops.md §2.2)

#### E7 `GET /competitions/{competition_id}/members` — the roster

- **Implements:** `A/getCompetitionMembers`.
- **Who:** anyone. **RLS:** caller (or nobody): only members of the
  competition and site admins get rows. **View:** §1.5 — a competition hidden
  from a bearer caller gives `[]`, as an unknown id does.
- **Success:** 200 `VCompetitionMember[]`, ordered `role ASC, user_name ASC`
  (admins first). A non-member, an anonymous caller, an unknown id and a
  public competition all get **`[]`**, not an error.
  `user_email` is nulled on every row unless the caller is a site admin or
  their own row in the result has role `admin`.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve competition members".

#### E8 `GET /competitions/{competition_id}/role` — the caller's role

- **Implements:** `A/getCurrentUserRole`.
- **Who:** anyone. **RLS:** caller. Anonymous ⇒ `{ "role": null }` with no
  query. **View:** §1.5 (it cannot change the answer: a hidden competition is
  one the caller has no role in).
- **Success:** 200 `RoleResponse`. `null` for non-members — including a site
  admin who is not a member, and everyone in a public competition.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve user role".

#### E9 `GET /competitions/{competition_id}/member-count`

- **Implements:** `A/getMemberCount`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5.
- **Success:** 200 `CountResponse`. `0` for anyone who cannot see the roster
  (including a bearer site admin who is not a member), and for public
  competitions.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to get member count".

#### E10 `GET /competitions/{competition_id}/eligible-members` — who could be added

- **Implements:** `A/getEligibleMembers`.
- **Who:** signed in, and a site admin or a member of this competition with
  role `admin`. **RLS:** caller. **View:** §1.5.
- **Success:** 200 `EligibleMember[]`, ordered `name ASC`: every user with
  `deactivated_at IS NULL` who is not already a member. No limit (the whole
  active directory). TRAP: for a site admin an unknown competition id gives
  **every** active user (nobody is a member of nothing); a competition hidden
  from a site admin's bearer token gives that same full list, its own members
  included.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only competition admins can view eligible members"
  - 500 `DATABASE_ERROR` — "Failed to fetch eligible users"

#### E11 `POST /competitions/{competition_id}/members` — add a member

- **Implements:** `A/addCompetitionMemberById`.
- **Who:** signed in, and a site admin or a member-admin of this competition.
  **RLS:** caller; one transaction. **View:** §1.5 — a competition hidden
  from a site admin's bearer token is treated as one that does not exist: 404
  for an unknown `user_id`, otherwise the 500 below (never "already a
  member"), and no row is written.
- **Body:** `MemberAdd`.
- **Success:** 200 `CompetitionMember` (the inserted row).
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only competition admins can add members"
  - 404 `NOT_FOUND` — "No active user found with that ID" — unknown or
    deactivated `user_id`
  - 400 `VALIDATION_ERROR` — "User is already a member of this competition"
  - 500 `DATABASE_ERROR` — "Failed to add member" — any database refusal,
    including a **public** competition (trigger), a competition that does not
    exist (foreign key), and a `role` outside the enum
- **Side effect:** after commit, if the competition is private and the new
  member has `competition.member_added` enabled (default on), publish that
  event to them (ops.md §2.2; integrations.md §3.1). Fire-and-forget: a
  publish failure is logged and the response is still 200.
- **Invalidates:** E7, E9, E10, E35; for the added user E1, E8.

#### E12 `DELETE /competitions/{competition_id}/members/{user_id}` — remove a member

- **Implements:** `A/removeCompetitionMember`.
- **Who:** signed in, and the caller's **own membership role in this
  competition is `admin`**. TRAP: being a site admin does not count.
  **RLS:** caller; one transaction. **View:** §1.5 (a hidden competition is
  one the caller is not a member of: the 403 below, as for an unknown id).
- **Behaviour:** if `user_id` is the caller, refuse unless another member is an
  admin whose account is active. TRAP (SURPRISE S7): the last-admin guard applies only
  to self-removal; an admin may remove any other admin. Then delete; zero rows
  ⇒ 404. The removed member's forecasts are untouched.
- **Concurrency:** the competition's membership is locked (a
  transaction-scoped advisory lock) before the caller's role is read, and E13
  takes the same lock, so two of these on one competition run one after the
  other. Of two admins who leave at once, the second gets the last-admin 400;
  of two who remove each other, the second gets the 403, being no longer an
  admin (`DECISIONS.md`, 84).
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only competition admins can remove members"
  - 400 `VALIDATION_ERROR` — "Cannot remove the last admin from a competition"
  - 404 `NOT_FOUND` — "Member not found in this competition"
  - 500 `DATABASE_ERROR` — "Failed to remove member"
- **Invalidates:** E7, E9, E10, E35.

#### E13 `PATCH /competitions/{competition_id}/members/{user_id}` — change a role

- **Implements:** `A/updateMemberRole`.
- **Who:** as E12 (own membership role `admin`; site admin alone is refused).
  **RLS:** caller; one transaction. **View:** §1.5, as E12.
- **Body:** `MemberRoleUpdate`.
- **Behaviour:** load the target's current role (404 if not a member). If the
  target is `admin` and the new role is not `admin`: refuse unless another
  member is an admin whose account is active. Then set `role` and `updated_at = now`.
- **Concurrency:** as E12, under the same lock.
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only competition admins can update roles"
  - 404 `NOT_FOUND` — "Member not found in this competition"
  - 400 `VALIDATION_ERROR` — "Cannot demote the last admin"
  - 500 `DATABASE_ERROR` — "Failed to update role" — including a `role`
    outside the enum
- **Invalidates:** E7; for the target user E1, E2, E8.

### 4.3 Props (ops.md §2.3)

#### E14 `GET /props` — list props

- **Implements:** `A/getProps`, `C/listProps`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5 — in the `rls`
  view a site admin gets every prop, including every user's personal props.
- **Query:**

  | Parameter | Type | Meaning |
  |---|---|---|
  | `competition_id` | int or the literal `null`; **repeatable** | filter on `competition_id`. Several values are ORed: `competition_id=3&competition_id=null` ⇒ `competition_id IN (3) OR competition_id IS NULL`. Absent ⇒ no filter |
  | `user_id` | int or `null`; repeatable | the same, on `prop_user_id` (the personal prop's owner) |

  The two filters are ANDed.
- **Success:** 200 `VProp[]` (no options attached), ordered **`prop_id`
  ascending**, no limit.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to fetch props".

#### E15 `GET /props/{prop_id}` — one prop, with its options

- **Implements:** `A/getPropById`, `C/getProp`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5.
- **Success:** 200 `PropWithOptions`, or **200 with the body `null`** when the
  prop does not exist or the caller cannot see it (the old operation's
  "success with null"; there is no 404 here). In `options`, `user_forecast`
  is the **caller's** probability (null when anonymous or not forecasted).
- **Errors:** 500 `DATABASE_ERROR` — "Failed to fetch prop".
- Not exposed: `C/getProp`'s `withUserForecast` option (the caller's binary
  forecast on the row). Only the MCP tools use it; the web gets that from
  E20/E25.

#### E16 `POST /props` — create a prop

- **Implements:** `A/createProp`, `C/createProp`.
- **Who:** signed in; then: a **personal** prop needs the `personal-props`
  feature flag; a prop in a **private** competition needs membership role
  `admin` there (TRAP: a site admin who is not a member-admin is refused); a
  prop in a **public** competition needs a site admin. A prop that is neither
  personal nor in a competition has no application check; row-level security
  allows it to site admins only (anyone else: 500).
- **Body:** `PropCreate`. The row is written with `user_id = caller` when
  `personal` is true (else NULL) and `created_by_user_id = caller`, always.
- **Checks, in order:**
  1. Signed in.
  2. **Field validation, collecting every failure** into `fields`:
     - `text`: missing, or `trim` length < 8 ⇒
       `text: ["Proposition text must be at least 8 characters long"]`
     - `category_id` null **and** not `personal` **and** `competition_id` null
       ⇒ `category_id: ["Category is required"]`
     - only when **both** dates are non-null: `forecasts_due_date <= now` ⇒
       `forecasts_due_date: ["Forecast deadline must be in the future"]`;
       `resolution_due_date <= now` ⇒
       `resolution_due_date: ["Resolution deadline must be in the future"]`;
       `resolution_due_date <= forecasts_due_date` ⇒ **append**
       `"Resolution deadline must be after forecast deadline"` to
       `resolution_due_date` (so that array can hold two messages)
     - `kind` present and not a `PropKind` ⇒
       `kind: ["Unknown proposition type"]` (options are then not examined)
     - otherwise, choice kind ⇒ `options:` the messages of
       `validateOptionLabels` on the **trimmed** labels (ops.md §3.2), all that
       apply, in this order: "At least 2 options are required", "At most 20
       options are allowed", "Options cannot be blank", "Options must be at
       most 200 characters", "Options must be unique"
     - otherwise (binary) with one or more options ⇒
       `options: ["Yes/no propositions do not have options"]`
  3. `personal` true and the caller's `personal-props` flag is off ⇒ refuse.
  4. In one transaction as the caller, when `competition_id` is non-null:
     load the competition in the caller's view (§1.5; not found, hidden by
     row-level security, or hidden from a bearer caller by the member view ⇒
     404 — so a site admin's token gets 404, not the 403 below, for a private
     competition the admin is not in); public and
     `category_id` null ⇒ field error; `canCreateProps` false ⇒ refuse.
  5. Insert the prop; for a choice kind insert the options **trimmed**, with
     `position` = their 0-based index.
- **Success:** 200 `PropCreated`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to create propositions"
  - 400 `VALIDATION_ERROR` — "Please fix the validation errors" — with
    `fields` from step 2
  - 403 `UNAUTHORIZED` — "You cannot create personal propositions" — step 3
  - 404 `NOT_FOUND` — "Competition not found"
  - 400 `VALIDATION_ERROR` — "Please fix the validation errors" — with
    `fields: { "category_id": ["Category is required for public competition props"] }`
  - 403 `UNAUTHORIZED` — "Only competition admins can create props" — TRAP:
    the same text when the real rule is "site admins only" (public)
  - 400 `VALIDATION_ERROR` — "A proposition with this text already exists" —
    any unique violation. Unreachable with the current schema: `props.text`
    has no unique constraint, so two props with the same text are both
    created
  - 500 `DATABASE_ERROR` — "Failed to create proposition" — anything else
    (e.g. `personal: true` together with a `competition_id`)
- **Not checked** (TRAP): that a private-competition prop has both dates; the
  dates at all when only one is given.
- **Side effect:** after commit, if `notify_members` is true and the
  competition is private with no season dates, publish
  `competition.prop_added` to each other active member who has not turned it
  off (ops.md §2.3 "Side effects"). Never affects the response.
- **Invalidates:** E14, E24, E25, E35 (and E46's completeness for that
  competition).

#### E17 `PATCH /props/{prop_id}` — edit a prop

- **Implements:** `A/updateProp`.
- **Who:** signed in; which rows can be touched is decided by row-level
  security alone (owner of a personal prop, admin of its competition, site
  admin). **RLS:** caller. **View:** §1.5, twice. A prop hidden from a bearer
  caller is the silent 204 with nothing changed (or the 500 below where an
  unknown id gives it: no recognised member, or a value the database cannot
  take). And a non-null `competition_id` naming a competition hidden from a
  bearer caller answers as a destination that does not exist: the 500 below
  when the prop is one the caller can edit, and nothing is changed.
- **Body:** `PropUpdate` (PATCH semantics, §1.8).
- **Success:** 204. TRAP: **also when nothing was updated** — an unknown id,
  or a prop the caller may not edit, is a silent success (row count is not
  checked).
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You must be logged in to update propositions"
  - 400 `VALIDATION_ERROR` — "The kind of a proposition cannot be changed" —
    the body has a member named `kind`
  - 400 `VALIDATION_ERROR` — "Proposition text must be at least 8 characters
    long" — with `fields: { "text": ["Text is too short"] }` — `text` is a
    non-empty string whose `trim` length is < 8
  - 500 `DATABASE_ERROR` — "Failed to update proposition" — a database
    refusal (including a `competition_id` that does not exist), **and a body
    with no recognised member** (the old empty `SET`)
- **Invalidates:** E14, E15, E20, E25, E26 for that prop.

#### E18 `DELETE /props/{prop_id}` — delete a prop

- **Implements:** `A/deleteProp`. (No caller in the old web UI.)
- **Who:** signed in; then row-level security alone. **RLS:** caller.
  **View:** §1.5 — a prop hidden from a bearer caller is the silent 204 and
  is not deleted.
- **Success:** 204. TRAP: also when nothing was deleted (unknown id, or not
  allowed).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You've been signed out. Sign in again to send
    this." (the old function had no check; see the top of §4 and §8)
  - 500 `DATABASE_ERROR` — "Failed to delete prop" — including a prop that
    has a forecast or a resolution: those rows do not cascade from `props`
    (its options do), so such a prop cannot be deleted
- **Invalidates:** E14, E15, E20, E24, E25, E35.

### 4.4 Prop options (ops.md §2.4)

#### E19 `PUT /props/{prop_id}/options` — rename a choice prop's options

- **Implements:** `A/updatePropOptions`.
- **Who:** signed in; then row-level security (owner of the personal prop,
  admin of its competition, site admin). **RLS:** caller; one transaction.
  **View:** §1.5 — a prop hidden from a bearer caller is the first 404 below.
- **Body:** `PropOptionsUpdate`. The set of `id`s must be exactly the prop's
  existing option ids: nothing added, removed or repeated. Only labels change;
  ids and positions stay.
- **Behaviour, in order:** validate the labels (`validateOptionLabels` on the
  trimmed texts) before any query; load the prop's option ids (none ⇒ 404);
  compare the sorted id lists; for each option
  `UPDATE prop_options SET text = trim(text) WHERE id AND prop_id` (zero rows
  ⇒ 404: visible but not writable). The `(prop_id, text)` uniqueness is
  deferred to commit, so swapping or rotating labels in one call works.
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to edit propositions"
  - 400 `VALIDATION_ERROR` — "Please fix the validation errors" — with
    `fields: { "options": [...] }` (messages as in E16)
  - 404 `NOT_FOUND` — "Proposition not found or has no options" — also a
    binary prop, and a prop the caller cannot see
  - 400 `VALIDATION_ERROR` — "Options cannot be added or removed; only their
    labels can change"
  - 404 `NOT_FOUND` — "Proposition not found or you cannot edit it"
  - 400 `VALIDATION_ERROR` — "Options must be unique" — the commit violates
    constraint `prop_options_prop_text_unique` (match on the constraint
    name). Unreachable through this endpoint: validation has already refused
    duplicate trimmed labels and every option is renamed in the one call
  - 500 `DATABASE_ERROR` — "Failed to update options"
- **Invalidates:** E15, E25, E26, E47 for that prop.

### 4.5 Forecasts (ops.md §2.5)

Every forecast write is refused once the prop's **effective deadline**
(`competition_forecasts_close_date`) is reached: the test is
`deadline <= now`, so a write at exactly the deadline fails. This holds for
every caller, site admins included. TRAP: nothing checks
`forecasts_open_date`.

Every forecast write (E21, E22, E23) is also refused once the prop is
**settled** — it has a resolution, an answer or a void: 400
`VALIDATION_ERROR` — "This prop has been resolved; forecasts are closed". It
is checked right after the deadline, so a prop that is both past its deadline
and settled answers with the deadline message. (Not closed: a resolution
racing a forecast; both can commit.)

A **binary forecast must be a finite number from 0 to 1** (E21, E22), else 400
`VALIDATION_ERROR` — "Forecast must be between 0 and 1". It is checked after
the prop's own refusals (deadline, settled, kind) and before the write.

#### E20 `GET /forecasts` — list forecasts

- **Implements:** `A/getForecasts`.
- **Who:** anyone. **RLS:** caller (or nobody): their own forecasts, and
  anyone's on a prop they can see once it is closed or settled (§1.5,
  "Held-back forecasts"). **View:** §1.5 — a bearer
  caller gets no forecast on a prop outside the member view, whatever the
  filters.
- **Query** (ANDed; **at least one of `user_id`, `competition_id` and
  `prop_id` is required**, `competition_id=null` included, because nothing
  else bounds the answer; the rest are optional):

  | Parameter | Type | Meaning |
  |---|---|---|
  | `user_id` | int | the forecaster (any user, not only the caller) |
  | `competition_id` | int or the literal `null` | `null` ⇒ `competition_id IS NULL`; absent ⇒ no filter |
  | `prop_id` | int | |
  | `resolution` | `true`, `false` or `null`; **repeatable** | `resolution IN (the booleans given) OR resolution IS NULL (if null is given)`. TRAP: this is the boolean header column, so resolved **choice** props and **voided** props count as `null` here |
  | `sort`, `order` | §1.6 | absent ⇒ **order unspecified** |

- **Success:** 200 `VForecast[]`, no limit.
- **Errors:**
  - 400 `VALIDATION_ERROR` — "Invalid request parameters" with none of
    `user_id`, `competition_id` and `prop_id` (checked after the types of the
    parameters and the sort key)
  - 500 `DATABASE_ERROR` — "Failed to retrieve forecasts"
- Not expressible: the old "empty `resolution` array matches nothing".

#### E21 `POST /forecasts` — forecast a binary prop

- **Implements:** `A/createForecast`.
- **Who:** signed in; then row-level security (the prop must be one the caller
  may forecast: their own personal prop, an ownerless or public-competition
  prop, or a prop of a competition they belong to). **RLS:** caller; one
  transaction.
  **View:** §1.5 — a prop hidden from a bearer caller is the 500 below, as an
  unknown prop is, and nothing is inserted.
- **Body:** `ForecastCreate`. The row is inserted with `user_id = caller`.
- **Behaviour:** read `prop_kind`, the effective deadline and the resolution
  from `v_props`. Deadline reached ⇒ refuse. Settled ⇒ refuse. Choice kind ⇒
  refuse. `forecast` not a finite number from 0 to 1 ⇒ refuse. TRAP: if the
  prop is not found or not visible those checks are skipped and the insert
  goes ahead (and fails in the database ⇒ 500).
- **Success:** 200 `IdResponse` (the new forecast's id).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You've been signed out. Sign in again to send this."
  - 400 `VALIDATION_ERROR` — "Cannot create forecasts past the due date"
  - 400 `VALIDATION_ERROR` — "This prop has been resolved; forecasts are
    closed" — the prop has a resolution (an answer or a void)
  - 400 `VALIDATION_ERROR` — "Use the per-option form for this proposition"
  - 400 `VALIDATION_ERROR` — "Forecast must be between 0 and 1" — `forecast`
    is not finite, is below 0 or is above 1
  - 500 `DATABASE_ERROR` — "Failed to create forecast" — everything else: a
    prop the caller may not forecast, a second forecast on the same prop
    (unique `(prop_id, user_id)`), an unknown prop
- **Invalidates:** E20, E24, E25, E35, E46 for that prop / competition.

#### E22 `PATCH /forecasts/{forecast_id}` — change a binary forecast

- **Implements:** `A/updateForecast`.
- **Who:** signed in; then row-level security (own forecasts; site admins any
  — the `admin_all_access` policy is unchanged). **RLS:** caller; one
  transaction. **View:** §1.5 — a forecast on a prop hidden from a bearer
  caller is "Forecast not found", as an unknown id is.
- **Body:** `ForecastUpdate`. TRAP: the body must be an object with **exactly
  one member, `forecast`**; anything else — `{}`, an extra member — is an
  `UNAUTHORIZED` error, checked before any database access. (The handler must
  look at the raw member names; §1.4's "unknown members are ignored" does not
  apply here.)
- **Behaviour:** read `prop_kind`, the effective deadline and the resolution
  from `v_forecasts` by id; a non-null `forecast` must be a finite number
  from 0 to 1; then `UPDATE forecasts SET forecast WHERE id`. The row count
  is not checked, but nobody can reach that: someone else's forecast is held
  back (§1.5), so "Forecast not found", until its prop is closed or settled,
  which refuses the change itself.
- **Success:** 204.
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You've been signed out. Sign in again to send this."
  - 403 `UNAUTHORIZED` — "Unauthorized" — the body's members are not exactly
    `["forecast"]`
  - 400 `VALIDATION_ERROR` — "Forecast not found" — not visible or absent
    (TRAP: the code is `VALIDATION_ERROR`, not `NOT_FOUND`)
  - 400 `VALIDATION_ERROR` — "Cannot update forecasts past the due date"
  - 400 `VALIDATION_ERROR` — "This prop has been resolved; forecasts are
    closed" — the prop has a resolution (an answer or a void)
  - 400 `VALIDATION_ERROR` — "Use the per-option form for this proposition"
  - 400 `VALIDATION_ERROR` — "Forecast must be between 0 and 1" — `forecast`
    is a number that is not finite, is below 0 or is above 1
  - 500 `DATABASE_ERROR` — "Failed to update forecast" — including
    `{"forecast": null}` (the null reaches the database, whose kind trigger
    refuses it)
- **Invalidates:** E20, E25, E46.

#### E23 `PUT /props/{prop_id}/choice-forecast` — forecast a choice prop (upsert)

- **Implements:** `A/saveChoiceForecast`.
- **Who:** signed in; always forecasts as the caller. **RLS:** caller; one
  transaction (a failed save leaves the previous forecast intact). **View:**
  §1.5 — a prop hidden from a bearer caller is the 404 below.
- **Body:** `ChoiceForecastSave`.
- **Validation** (`validateChoiceForecast`, ops.md §3.2), messages joined with
  `"; "` into one `message`, in order of discovery: for each item given,
  "Unknown option {id}" / "Option {id} appears more than once"; then for each
  of the prop's options not given, "Missing probability for option {id}"; then
  one "Probabilities must be between 0 and 1" if any value is non-finite, < 0
  or > 1; then, only for `one_of` and only if there are no errors so far,
  "Probabilities for a pick-one prop must sum to 100%" when
  `|Σp − 1| > 1e-6`. `any_of` has no sum rule.
- **Write:** upsert the header row (`forecast = NULL`, on conflict
  `(prop_id, user_id)` update — which bumps `updated_at`), delete its
  `forecast_options`, insert one per option.
- **Success:** 200 `IdResponse` (the header forecast's id).
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You must be logged in to forecast"
  - 404 `NOT_FOUND` — "Proposition not found" — absent or not visible
  - 400 `VALIDATION_ERROR` — "This is a yes/no proposition; submit a single
    probability instead"
  - 400 `VALIDATION_ERROR` — "Cannot save forecasts past the due date"
  - 400 `VALIDATION_ERROR` — "This prop has been resolved; forecasts are
    closed" — the prop has a resolution (an answer or a void)
  - 400 `VALIDATION_ERROR` — the joined validator messages (no `fields`)
  - 500 `DATABASE_ERROR` — "Failed to save forecast"
- Before any of these, §1.4's 400 `VALIDATION_ERROR` — "Invalid request
  body" — answers an item of `probabilities` that leaves out `option_id` or
  `probability`, gives either as `null`, or is itself `null`. (Until
  2026-12 the decoder checked only the top level, so `{"option_id": 5}` was
  saved as probability 0: always for `any_of`, and for `one_of` whenever the
  other values summed to 1.)
- **Invalidates:** E15, E20, E24, E25, E35, E46.

#### E24 `GET /competitions/{competition_id}/unforecasted-props` — props a user has not forecasted

- **Implements:** `A/getUnforecastedProps`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5 — `[]` for a
  competition hidden from a bearer caller, as for an unknown id.
- **Query:** `user_id` (int, **required**) — any user.
- **Success:** 200 `VProp[]`, **order unspecified**: the competition's props
  that are not voided (`resolution_voided IS NOT TRUE`) and have no forecast
  row by that user (a choice prop's header row counts as forecasted). This
  is answered truly for another user on a prop still open, too.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve unforecasted props".

#### E25 `GET /props/with-forecasts` — props with one user's forecasts and the community average

- **Implements:** `A/getPropsWithUserForecasts`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5 — a bearer
  caller gets no prop outside the member view: `[]` for a hidden competition,
  and for another user's personal props.
- **Query** (both **required**):

  | Parameter | Type | Meaning |
  |---|---|---|
  | `user_id` | int | whose forecasts to attach (any user) |
  | `competition_id` | int or the literal `null` | an int ⇒ that competition's props. `null` ⇒ **that user's personal props**: `competition_id IS NULL AND prop_user_id = user_id` |

- **Success:** 200 `PropWithUserForecast[]`, **order unspecified**. In
  `options`, `user_forecast` is the probability of the **requested**
  `user_id`, not the caller. While forecasts on a prop are held back (§1.5)
  its averages are null, and so are another user's `user_forecast` and
  `user_forecast_id`: use E24 to ask whether they have forecast.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve props with user
  forecasts".

#### E26 `GET /forecasts/recently-resolved` — a user's latest settled forecasts

- **Implements:** `A/getRecentlyResolvedForecasts`.
- **Who:** anyone. **RLS:** caller (or nobody). **View:** §1.5 — applied
  before `limit`, so a forecast hidden from a bearer caller does not use up a
  place.
- **Query:** `user_id` (int, **required**, any user); `limit` (int from 1 to
  **100**, optional, default **3**; outside that range is the generic 400
  "Invalid request parameters", DECISIONS.md 75).
- **Success:** 200 `ForecastWithOptions[]`: that user's forecasts with
  `resolution_id IS NOT NULL AND resolution_voided = false`, ordered
  **`resolution_updated_at` descending**, at most `limit`. `options[].
  user_forecast` is the requested user's.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve recently resolved
  forecasts".

### 4.6 Resolutions and voids (ops.md §2.6)

**Who may resolve, void, overwrite or unresolve** (`canResolveProp`, ops.md
§3.8): a site admin; or a member with role `admin` in the prop's competition;
or the owner of a personal prop. The refusal is 403 `UNAUTHORIZED` — "Only
the prop's owner, a competition admin or a site admin can {verb} it", with
`{verb}` = `resolve` (E27) or `unresolve` (E28 **and** E29).

#### E27 `PUT /props/{prop_id}/resolution` — resolve or void a prop

- **Implements:** `A/resolveProp`, `C/resolveProp`, `C/resolveRefusal`.
- **Who:** signed in, then the rule above. **RLS:** caller; one transaction.
  **View:** §1.5 — a prop hidden from a bearer caller is the 404 below.
- **Body:** `ResolveRequest`.
- **Checks, in order:**
  1. Signed in.
  2. `voided` present and not a JSON boolean ⇒ error (before any database
     access).
  3. Load the prop from `v_props`; absent or invisible ⇒ 404.
  4. The permission rule.
  5. Shape:
     - `voided` and (`resolution` or `outcomes` supplied) ⇒ error
     - not voided, binary, and (`resolution` not supplied or `outcomes`
       supplied) ⇒ error
     - not voided, choice, and (`outcomes` not supplied or `resolution`
       supplied) ⇒ error
  6. Choice and not voided: `validateChoiceOutcomes` (ops.md §3.2), messages
     joined with `"; "`: "Unknown option {id}" / "Option {id} appears more
     than once" / "Missing outcome for option {id}", then for `one_of` with
     no errors so far, "A pick-one prop must resolve with exactly one option
     true". `any_of` may have any number true, including none.
  7. A resolution row already exists (an answer **or** a void) and
     `overwrite` is not true ⇒ error.
- **Write:** header value = `null` for a choice prop or a void, else
  `resolution`.
  - **No existing row:** insert with `user_id = caller`, `notes` (null when
    absent).
  - **Existing row (overwrite):** let *switched* = the old row's `voided`
    differs from the new one. Update `resolution` and `voided`. If
    *switched*: `notes` becomes the supplied notes or NULL, and `user_id`
    becomes the caller. If not: `user_id` keeps the original resolver, and
    `notes` is left alone when the `notes` member is **absent**, set to NULL
    when it is `null`, and set when it is a string.
  - For a choice prop: delete the resolution's option rows, and if not voided
    insert one per outcome.
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to resolve propositions"
  - 400 `VALIDATION_ERROR` — "voided must be true or false"
  - 404 `NOT_FOUND` — "Proposition not found"
  - 403 `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a
    site admin can resolve it"
  - 400 `VALIDATION_ERROR` — "A void carries no resolution or outcomes"
  - 400 `VALIDATION_ERROR` — "Yes/no propositions resolve with a single
    true/false"
  - 400 `VALIDATION_ERROR` — "Choice propositions resolve with an outcome per
    option"
  - 400 `VALIDATION_ERROR` — the joined outcome messages (no `fields`)
  - 400 `VALIDATION_ERROR` — "Proposition {prop_id} already has a resolution"
    (the number is the id, e.g. "Proposition 12 already has a resolution")
  - 500 `DATABASE_ERROR` — "Failed to resolve prop"
- Before any of these, §1.4's 400 `VALIDATION_ERROR` — "Invalid request
  body" — answers an item of `outcomes` that leaves out `option_id` or
  `outcome`, gives either as `null`, or is itself `null`. (Until 2026-12 an
  item without `outcome` resolved that option as `false`.) A `null`
  `outcomes` list is still "not supplied".
- **Not checked** (TRAP): deadlines — a prop may be settled while still open.
- **Invalidates:** E14, E15, E20, E24, E25, E26, E46, E47.

#### E28 `DELETE /props/{prop_id}/resolution` — unresolve a prop

- **Implements:** `A/unresolveProp`, `C/resolveRefusal`.
- **Who:** signed in, then the rule above. **RLS:** caller; one transaction.
  Works identically for answers and voids; option rows cascade. **View:**
  §1.5 — a prop hidden from a bearer caller is "Proposition not found".
- **Success:** 204.
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You must be logged in to unresolve propositions"
  - 404 `NOT_FOUND` — "Proposition not found" — absent or not visible
  - 403 `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a
    site admin can unresolve it"
  - 404 `NOT_FOUND` — "Proposition {prop_id} has no resolution" — zero rows
    deleted
  - 500 `DATABASE_ERROR` — "Failed to unresolve prop"
- **Invalidates:** as E27.

#### E29 `DELETE /resolutions/{resolution_id}` — delete a resolution by its own id

- **Implements:** `A/deleteResolution`, `C/resolveRefusal`. (No caller in the
  old web UI; the frontend uses E28.)
- **Who:** signed in, then the rule above. **RLS:** caller; one transaction.
  The prop is found through the base tables (`resolutions JOIN props`), not
  the view. **View:** §1.5 — a resolution of a prop hidden from a bearer
  caller is "Resolution not found".
- **Success:** 204.
- **Errors, in order:**
  - 401 `UNAUTHORIZED` — "You must be logged in to delete resolutions"
  - 404 `NOT_FOUND` — "Resolution not found" — absent or not visible
  - 403 `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a
    site admin can unresolve it" (TRAP: the verb is "unresolve" here too)
  - 404 `NOT_FOUND` — "Resolution not found" — zero rows deleted
  - 500 `DATABASE_ERROR` — "Failed to delete resolution"
- **Invalidates:** as E27.

### 4.7 Categories (ops.md §2.7)

#### E30 `GET /categories`

- **Implements:** `A/getCategories`, `C/listCategories`.
- **Who:** signed in. **RLS:** none (bare connection).
- **Success:** 200 `Category[]`, **order unspecified**. (There are no category
  writes anywhere.)
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to view categories"
  - 500 `DATABASE_ERROR` — "Failed to fetch categories"

### 4.8 Users and site administration (ops.md §2.8)

`users` has no row-level security: the checks below are the only gate.
Remember that an impersonating admin is not an admin (§1.3).

#### E31 `GET /users` — the user directory

- **Implements:** `A/getUsers`.
- **Who:** site admin. **RLS:** none.
- **Query:** `sort`, `order` (§1.6); absent ⇒ **order unspecified**.
- **Success:** 200 `VUser[]`, no limit, deactivated users included.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can view users"
  - 500 `DATABASE_ERROR` — "Failed to fetch users"

#### E32 `GET /users/{user_id}` — one user

- **Implements:** `A/getUserById`.
- **Who:** site admin — TRAP: even a non-admin asking for their own row is
  refused (they use E51). **RLS:** none.
- **Success:** 200 `VUser`, or **200 with the body `null`** when there is no
  such user (the old "success with undefined"; no 404).
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can view user details"
  - 500 `DATABASE_ERROR` — "Failed to fetch user details"

#### E33 `PUT /users/{user_id}/active` — deactivate or reactivate

- **Implements:** `A/setUserActive`.
- **Who:** site admin (who may deactivate themself). **RLS:** none.
- **Body:** `UserActiveUpdate`.
- **Behaviour:** `UPDATE users SET deactivated_at = (active ? NULL : now)`;
  row count not checked; then re-read the user as E32 does.
- **Success:** 200 `VUser`, or **200 `null`** for a user id that does not
  exist (TRAP, SURPRISE S8).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to modify user status"
  - 403 `UNAUTHORIZED` — "Only admins can modify user status"
  - 500 `DATABASE_ERROR` — "Failed to update user status"
  - 500 `DATABASE_ERROR` — "Failed to fetch user details" — the re-read failed
- **Invalidates:** E31, E32, E10, E35, E48.

#### E57 `PUT /users/{user_id}/test` — mark or unmark a test account

- **Implements:** nothing in the old app (DECISIONS.md, 88).
- **Who:** site admin (who may mark themself). **RLS:** none.
- **Body:** `UserTestUpdate`.
- **Behaviour:** `UPDATE users SET is_test = …`, then re-read the user as E32
  does. A test account keeps everything it could do and see. It is left out
  of E35's figures, E48's count and E49's audience; E31 lists it, and the
  forecast progress page leaves it out itself.
- **Success:** 200 `VUser`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to modify user status"
  - 403 `UNAUTHORIZED` — "Only admins can modify user status"
  - 404 `NOT_FOUND` — "User not found"
  - 500 `DATABASE_ERROR` — "Failed to update user status"
  - 500 `DATABASE_ERROR` — "Failed to fetch user details" — the re-read failed
- **Invalidates:** E31, E32, E35, E48.

#### E34 `PATCH /users/{user_id}` — edit one's own profile

- **Implements:** `A/updateUser`. (No caller in the old web UI.)
- **Who:** the caller must **be** `user_id`. TRAP (SURPRISE S9): site admins
  get no exception. **RLS:** none.
- **Body:** `UserUpdate`. TRAP: every member name must be exactly `name`;
  otherwise the **whole** update is refused, naming the offending members in
  JavaScript's key order (array-index names first, ascending, then the order
  they appear in the body), joined with `", "`. (The handler must read the
  raw member names in document order.) A member that is `name` only when
  case is ignored (`Name`), and any member given twice, never get this far:
  they are §1.4's "Invalid request body".
- **`email` cannot be changed here** (a security fix; the old code allowed
  it). It is where notification mail goes, and it is otherwise set only from
  the identity provider's verified claims at sign-in, so it is refused like
  any other member: `{"email": "…"}` is "You cannot update the following
  fields: email", and so is any other spelling of it (`Email`), named as
  sent. Nothing is lost: the old web UI never called this endpoint.
- **Success:** 204.
- **Errors, in order:**
  - 401/403 `UNAUTHORIZED` — "You can only update your own profile" —
    anonymous, or `user_id` is someone else
  - 400 `VALIDATION_ERROR` — "You cannot update the following fields: a, b" —
    e.g. "You cannot update the following fields: email, is_admin"
  - 500 `DATABASE_ERROR` — "Failed to update user" — including an **empty
    object** (TRAP, SURPRISE S10: not a no-op) and a `null` name (the column
    is NOT NULL)
- (The old "A user with this email already exists", for a unique violation
  on `users.email`, can no longer happen: `name` has no unique constraint.)
- Note: sign-in overwrites `name` when identity supplies one, so an edit made
  here may not last.
- **Invalidates:** E51, E31, E32.

#### E35 `GET /stats` — the admin stats page

- **Implements:** `A/getAdminStats` (`loadAdminStats`, ops.md §3.9).
- **Who:** site admin. **RLS:** caller.
- **Success:** 200 `AdminStats`. Test accounts (E57), with their forecasts,
  active days, memberships and personal props, are in none of the figures;
  competition props and suggestions are counted whoever wrote them.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to see stats"
  - 403 `UNAUTHORIZED` — "Only admins can see stats"
  - 500 `DATABASE_ERROR` — "Failed to load stats"

### 4.9 Suggested props (ops.md §2.9)

Non-admins can never read suggestions back, not even their own.

#### E36 `GET /suggested-props` — every suggestion

- **Implements:** `A/getSuggestedProps`, `C/listSuggestedProps`.
- **Who:** site admin. **RLS:** caller.
- **Success:** 200 `VSuggestedProp[]`, **order unspecified**, no filter
  (pending and decided together).
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can view suggested props"
  - 500 `DATABASE_ERROR` — "Failed to retrieve suggested props"

#### E37 `GET /suggested-props/{suggested_prop_id}` — one suggestion

- **Implements:** `A/getSuggestedPropById`. (Seeds the new-prop form.)
- **Who:** site admin. **RLS:** caller.
- **Success:** 200 `VSuggestedProp`, or **200 `null`** when there is none.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can view suggested props"
  - 500 `DATABASE_ERROR` — "Failed to retrieve the suggestion"

#### E38 `POST /suggested-props` — suggest a prop

- **Implements:** `A/createSuggestedProp`.
- **Who:** signed in. **RLS:** caller.
- **Body:** `SuggestedPropCreate`. Stored trimmed, with
  `suggester_user_id = caller`. The insert must have **no `RETURNING`**: the
  suggester cannot select the row (ops.md §6.4 item 46).
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 400 `VALIDATION_ERROR` — the first failing rule's message is the
    `message`, and `fields` is `{ "<prop|notes>": ["<the same message>"] }`:
    "Say a little more — at least 8 characters" (`prop`); "Keep the claim
    under 500 characters" (`prop`); "Keep the notes under 500 characters"
    (`notes`). The dash in the first is U+2014
  - 500 `DATABASE_ERROR` — "Failed to create suggested prop"
- **Invalidates:** E36, E35.

#### E39 `PUT /suggested-props/{suggested_prop_id}/status` — accept, reject or reopen

- **Implements:** `A/setSuggestedPropStatus`.
- **Who:** site admin. **RLS:** caller.
- **Body:** `SuggestedPropStatusUpdate`.
- **Behaviour:** set `status`; `decided_by` = caller and `decided_at` = now,
  or both NULL when `status` is `null`. Any transition is allowed. TRAP: the
  row count is not checked (an unknown id is a 204). Accepting does **not**
  create a prop.
- **Success:** 204.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can review suggested props"
  - 500 `DATABASE_ERROR` — "Failed to update the suggestion" — including a
    `status` outside the enum
- **Invalidates:** E36, E37, E35.

### 4.10 Feature flags (ops.md §2.10)

The only flag name the code knows is `personal-props`.

#### E40 `GET /me/feature-flags/{feature_name}` — is this flag on for me?

- **Implements:** `A/hasFeatureEnabled`, `C/featureEnabled`, and the old
  `GET /api/feature-flags/{featureName}`.
- **Who:** signed in. **RLS:** none. The old `userId` argument is gone: the
  flag is always evaluated for the caller.
- **Success:** 200 `EnabledResponse`. The caller's own row beats the default
  (`user_id IS NULL`) row; no row ⇒ `false`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "Unauthorized"
  - 500 `DATABASE_ERROR` — "Failed to check feature flag"
- The old route never returned an error status; the frontend's
  `useFeatureFlag` hook keeps that behaviour by treating any non-2xx as
  "off" (§7).

#### E41 `GET /feature-flags` — every flag row

- **Implements:** `A/getFeatureFlags`.
- **Who:** site admin. **RLS:** none.
- **Success:** 200 `VFeatureFlag[]`, **order unspecified**.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can get all feature flags"
  - 500 `DATABASE_ERROR` — "Failed to retrieve feature flags"

#### E42 `POST /feature-flags` — create a flag row

- **Implements:** `A/createFeatureFlag`.
- **Who:** site admin. **RLS:** none.
- **Body:** `FeatureFlagCreate`, inserted as given.
- **Success:** 200 `IdResponse`.
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can create feature flags"
  - 500 `DATABASE_ERROR` — "Failed to create feature flag" — including a
    second row for the same `(name, user_id)`
- **Invalidates:** E41, E40.

#### E43 `PATCH /feature-flags/{feature_flag_id}` — turn a flag row on or off

- **Implements:** `A/updateFeatureFlag`.
- **Who:** site admin. **RLS:** none.
- **Body:** `FeatureFlagUpdate`.
- **Success:** 204. TRAP: also for an id that does not exist. (There is no
  delete and no rename.)
- **Errors:**
  - 401/403 `UNAUTHORIZED` — "Only admins can update feature flags"
  - 500 `DATABASE_ERROR` — "Failed to update feature flag"
- **Invalidates:** E41, E40.

### 4.11 Notification preferences (ops.md §2.11)

#### E44 `GET /me/notification-preferences`

- **Implements:** `A/getNotificationPreferences`.
- **Who:** signed in. **RLS:** caller.
- **Success:** 200 `NotificationPreferences`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be signed in to read your notification
    settings"
  - 500 `DATABASE_ERROR` — "Failed to read your notification settings"

#### E45 `PUT /me/notification-preferences/{notification_type}`

- **Implements:** `A/setNotificationPreference`.
- **Who:** signed in. **RLS:** caller.
- **Path:** `notification_type` is the type string itself, dots included
  (`/me/notification-preferences/competition.prop_added`).
- **Body:** `NotificationPreferenceUpdate`.
- **Behaviour:** upsert on `(user_id, notification_type)`, setting `enabled`
  and `updated_at = now()`; written even when it equals the default.
- **Success:** 204.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be signed in to change your notification
    settings"
  - 400 `VALIDATION_ERROR` — "That notification cannot be turned off" — the
    type is not an `OptionalNotificationType` (unknown types and
    `admin.manual_email` alike)
  - 500 `DATABASE_ERROR` — "Failed to save your notification setting"
- **Invalidates:** E44, E35, E48.

### 4.12 Scores (ops.md §2.12)

#### E46 `GET /competitions/{competition_id}/scores` — the leaderboard feed

- **Implements:** `A/getCompetitionScores`.
- **Who:** signed in. **RLS:** caller.
- **Query:** `exclude_incomplete` (`true`/`false`, optional, default
  `false`).
- **Success:** 200 `CompetitionScore`. `score` is the mean of a user's
  non-null per-prop scores (lower is better). A user is *complete* when their
  count of distinct non-voided props forecasted is ≥ the competition's count
  of non-voided props; `incomplete_user_ids` = users with an overall score
  who are not complete. With `exclude_incomplete=true` both score arrays keep
  complete users only; `incomplete_user_ids` is returned unfiltered either
  way. Arrays are **unsorted**; ranking is the frontend's (§7). TRAP: an
  unknown competition, or a private one the caller is not in, is **200 with
  three empty arrays**, not an error.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to view competition scores"
  - 500 `DATABASE_ERROR` — "Failed to retrieve competition scores"

#### E47 `GET /competitions/{competition_id}/scores/users/{user_id}` — one user's breakdown

- **Implements:** `A/getUserScoreBreakdown`.
- **Who:** signed in; any `user_id`. **RLS:** caller.
- **Success:** 200 `UserScoreBreakdown`. Only scored forecasts (resolved, not
  voided) appear in `forecast_scores`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to view user scores"
  - 404 `NOT_FOUND` — "User not found or has no scores for this competition"
    — no scored forecast visible to the caller (so also: a private
    competition the caller is not in)
  - 500 `DATABASE_ERROR` — "Failed to retrieve user score breakdown"

### 4.13 Announcements and manual email (ops.md §2.13)

Neither writes to the database; both publish events for the comms service.
"Queued" means handed to Pub/Sub, not delivered. Limits: subject 200, body
10 000, button label 60, button link 2 000 — measured **after trimming**, in
UTF-16 code units. Subjects and bodies are never logged.

#### E48 `GET /announcements/audience-size` — how many would receive an announcement

- **Implements:** `A/getAnnouncementAudienceSize`.
- **Who:** site admin. **RLS:** caller.
- **Success:** 200 `CountResponse`: users with `deactivated_at IS NULL`, not
  test accounts (E57), with a non-empty email and `admin.announcement`
  enabled (default on). The sender is counted.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to send announcements"
  - 403 `UNAUTHORIZED` — "Only admins can send announcements"
  - 500 `DATABASE_ERROR` — "Failed to count recipients"

#### E49 `POST /announcements` — send an announcement (or a test copy)

- **Implements:** `A/sendAnnouncement`.
- **Who:** site admin. **RLS:** caller (for the audience query).
- **Body:** `AnnouncementSend`.
- **Validation** (`validateAnnouncement`; all four strings trimmed first;
  first failure wins, in this order):
  1. subject or body empty ⇒ "Subject and body are both required"
  2. subject > 200 ⇒ "Subject must be 200 characters or fewer"
  3. body > 10000 ⇒ "Body must be 10000 characters or fewer"
  4. label and link both empty ⇒ no button; exactly one of them ⇒ "A button
     needs both a label and a link, or neither"
  5. label > 60 ⇒ "Button label must be 60 characters or fewer"
  6. link > 2000 ⇒ "Button link must be 2000 characters or fewer"
  7. link not resolvable ⇒ "Button link must be a path like /props/suggest or
     an https:// URL". Resolution: a link starting with `/` but not `//` ⇒
     `APP_BASE_URL` (trailing slashes stripped) + link; otherwise it must
     parse as a URL whose scheme is `https` and is used in normalised form;
     anything else is invalid.
- **Recipients:** `test: true` ⇒ the caller alone, whatever their own
  preference; otherwise the audience of E48.
- **Publish:** one `admin.announcement` event per recipient, all sharing one
  `correlation_id`, each with its own `event_id`; a failed publish is
  counted, not fatal. Once started, publishing is not cancelled by the
  request ending (a disconnect or a deadline); the response waits for it
  and carries the final counts (DECISIONS.md, 82).
- **Success:** 200 `AnnouncementResult`. An empty audience is a success with
  `{ "queued": 0, "failed": 0 }`.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to send announcements"
  - 403 `UNAUTHORIZED` — "Only admins can send announcements"
  - 400 `VALIDATION_ERROR` — one of the seven messages above (no `fields`)
  - 400 `VALIDATION_ERROR` — "You have no email address on file to send a
    test to" — `test` and the caller's email is blank
  - 500 `UNKNOWN_ERROR` — "Failed to queue the announcement" — at least one
    recipient and none queued
  - 500 `UNKNOWN_ERROR` — "Failed to send the announcement" — any other
    failure

#### E50 `POST /users/{user_id}/email` — email one user

- **Implements:** `A/sendManualEmail`.
- **Who:** site admin. **RLS:** none.
- **Body:** `ManualEmailSend`.
- **Behaviour, in order:** trim both; validate; load the user from `v_users`
  (TRAP: deactivated users are **not** excluded); publish one
  `admin.manual_email` event and wait for it.
- **Success:** 200 `ManualEmailResult` (the address it was queued for).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in to send email"
  - 403 `UNAUTHORIZED` — "Only admins can send email"
  - 400 `VALIDATION_ERROR` — "Subject and body are both required"
  - 400 `VALIDATION_ERROR` — "Subject must be 200 characters or fewer"
  - 400 `VALIDATION_ERROR` — "Body must be 10000 characters or fewer"
  - 404 `NOT_FOUND` — "User not found"
  - 400 `VALIDATION_ERROR` — "That user has no email address on file"
  - 500 `UNKNOWN_ERROR` — "Failed to send email" — the publish failed, or any
    other exception

### 4.14 Session and shell (ops.md §2.14; platform.md §2.4, §2.7, §4)

These are not in `lib/db_actions` or `lib/core`. E51–E54 belong to the `auth`
package; E55 and E56 are new and have no old operation (§8).

#### E51 `GET /me` — who am I

- **Implements:** the old `GET /api/me`, plus `getImpersonatingAdmin`.
- **Who:** anyone. Never an error for a missing or bad session.
- **Success:** 200 `Me`. Anonymous ⇒ `{ "user": null, "impersonating":
  false }`. While impersonating, `user` is the **target** (with
  `is_admin: false`) and `impersonating` is true. TRAP: `impersonating` is
  computed from the real user and the cookie alone, so if the target has
  since been deactivated or deleted it is still true while `user` is the
  admin themself; the banner then reads "Viewing as {the admin's own name}",
  as it did before.

#### E52 `POST /impersonation` — start viewing as another user

- **Implements:** `startImpersonation` (platform.md §4).
- **Who:** the **real** user (ignoring any current impersonation) must be a
  site admin, so an admin already impersonating can switch targets directly.
  Cookie session only.
- **Body:** `ImpersonationStart`.
- **Behaviour:** on success sets the `impersonate` cookie (`HttpOnly`,
  `SameSite=Lax`, `Path=/`, `Max-Age=3600`; value and verification exactly as
  platform.md §4).
- **Success:** 204.
- **Errors, in order.** The old function returned bare strings with no code;
  the codes are assigned here:
  - 401 `UNAUTHORIZED` — "Not authenticated"
  - 403 `UNAUTHORIZED` — "Not authorized" — the real user is not a site admin
  - 404 `NOT_FOUND` — "User not found"
  - 400 `VALIDATION_ERROR` — "Cannot impersonate yourself"
  - 400 `VALIDATION_ERROR` — "Cannot impersonate another admin"
  - 400 `VALIDATION_ERROR` — "User is deactivated"
- **Invalidates:** everything (the frontend clears its query cache and goes
  to `/`).

#### E53 `DELETE /impersonation` — stop impersonating

- **Implements:** `stopImpersonation`.
- **Who:** anyone with or without a session; it performs no authorization
  check. Cookie session only.
- **Behaviour:** deletes the `impersonate` cookie.
- **Success:** 204, always.
- **Invalidates:** everything (the frontend clears its cache and goes to
  `/admin/users`).

#### E54 `POST /logout` — sign out

- **Implements:** `logout` (platform.md §2.4).
- **Who:** anyone. Cookie session only.
- **Behaviour:** expires the `token`, `refresh_token`, `impersonate` and
  `refresh_backoff` cookies (empty value, `Max-Age=0`, the attributes they
  were set with). It does not contact identity, so identity's own session
  survives. The old app cleared only `token` (platform.md trap T5); that was
  fixed on 2026-12-01 (`DECISIONS.md`, 36).
- **Success:** 204, always.
- **Invalidates:** everything (the frontend clears its cache and re-reads
  E51).

#### E55 `GET /config` — values the shell needs

- **Implements:** nothing in ops.md. Three pages read environment variables
  while rendering on the server: the environment banner (`ENV`), the account
  page (`IDP_PUBLIC_URL`) and the help page (`helpLinks()`).
- **Who:** anyone.
- **Success:** 200 `AppConfig`. No errors of its own.

#### E56 `GET /unsubscribe-preview` — what does this unsubscribe link do?

- **Implements:** nothing in ops.md: the token check that `/unsubscribe` did
  while rendering (integrations.md §5.1–5.2). It **never writes**.
- **Who:** anyone; no session is read.
- **Query:** `t` (string, required) — the unsubscribe token exactly as it
  appears in the link (`{user_id}:{type}:{hmac}`, URL-encoded).
- **Success:** 200 `UnsubscribePreview` — the token verifies
  (`verifyUnsubscribeToken`) and its type is optional.
- **Errors:** 400 `VALIDATION_ERROR` — "This unsubscribe link is not valid."
  — `t` missing, malformed, wrongly signed, or for a type that cannot be
  turned off. (This one replaces §1.4's generic message for a missing `t`.)
- The page then shows the label and description from its own copy of the
  registry (§7) and posts its plain HTML form to **`POST /api/unsubscribe`**,
  which is unchanged and answers a browser with a 303 back to
  `/unsubscribe?t=…&done=on|off`.

---

## 5. Operation → endpoint map

Every exported operation of `lib/db_actions` (53) and `lib/core` (10), in the
order of ops.md §2, then the §2.14 operations. "—" means not exposed; the
reason is in §6.

| ops.md | Operation | Endpoint(s) |
|---|---|---|
| §2.1 | `C/listCompetitions` | E1 |
| | `A/getCompetitions` | E1 |
| | `C/listWritableCompetitions` | E2 |
| | `A/getWritableCompetitions` | E2 |
| | `A/getCompetitionById` | E3 |
| | `A/createCompetition` | E4 |
| | `A/updateCompetition` | E5 |
| | `A/deleteCompetition` | E6 |
| §2.2 | `A/getCompetitionMembers` | E7 |
| | `A/getCurrentUserRole` | E8 |
| | `A/getMemberCount` | E9 |
| | `A/getEligibleMembers` | E10 |
| | `A/addCompetitionMemberById` | E11 |
| | `A/removeCompetitionMember` | E12 |
| | `A/updateMemberRole` | E13 |
| §2.3 | `C/listProps` | E14 |
| | `A/getProps` | E14 |
| | `C/getProp` | E15 |
| | `A/getPropById` | E15 |
| | `C/createProp` | E16 |
| | `A/createProp` | E16 |
| | `A/updateProp` | E17 |
| | `A/deleteProp` | E18 |
| §2.4 | `A/updatePropOptions` | E19 |
| §2.5 | `A/getForecasts` | E20 |
| | `A/createForecast` | E21 |
| | `A/updateForecast` | E22 |
| | `A/saveChoiceForecast` | E23 |
| | `A/getUnforecastedProps` | E24 |
| | `A/getPropsWithUserForecasts` | E25 |
| | `A/getRecentlyResolvedForecasts` | E26 |
| §2.6 | `C/resolveRefusal` | E27, E28, E29 (a helper, not an endpoint of its own) |
| | `C/resolveProp` | E27 |
| | `A/resolveProp` | E27 |
| | `A/unresolveProp` | E28 |
| | `A/deleteResolution` | E29 |
| §2.7 | `C/listCategories` | E30 |
| | `A/getCategories` | E30 |
| §2.8 | `A/getUsers` | E31 |
| | `A/getUserById` | E32 |
| | `A/setUserActive` | E33 |
| | `A/updateUser` | E34 |
| | `A/getUserByIdpUserId` | — |
| | `A/createUserFromIdp` | — |
| | `A/syncUserFromIdp` | — |
| | `A/getAdminStats` | E35 |
| §2.9 | `C/listSuggestedProps` | E36 |
| | `A/getSuggestedProps` | E36 |
| | `A/getSuggestedPropById` | E37 |
| | `A/createSuggestedProp` | E38 |
| | `A/setSuggestedPropStatus` | E39 |
| §2.10 | `C/featureEnabled` | E40 (and inside E16) |
| | `A/hasFeatureEnabled` | E40 |
| | `A/getFeatureFlags` | E41 |
| | `A/createFeatureFlag` | E42 |
| | `A/updateFeatureFlag` | E43 |
| §2.11 | `A/getNotificationPreferences` | E44 |
| | `A/setNotificationPreference` | E45 |
| §2.12 | `A/getCompetitionScores` | E46 |
| | `A/getUserScoreBreakdown` | E47 |
| §2.13 | `A/getAnnouncementAudienceSize` | E48 |
| | `A/sendAnnouncement` | E49 |
| | `A/sendManualEmail` | E50 |
| §2.14 | Who am I (`GET /api/me`) | E51 |
| | `getImpersonatingAdmin` (banner) | E51 (`impersonating`) |
| | `startImpersonation` | E52 |
| | `stopImpersonation` | E53 |
| | `logout` | E54 |
| | `GET /api/feature-flags/{name}` | E40 |
| | Record active day | — (internal, on every authenticated request) |
| | Unsubscribe (act) | — (`POST /api/unsubscribe`, outside `/api/v1`, unchanged) |
| | First login / sync | — (`/oauth/callback`, outside `/api/v1`) |

Count: 63 operations = 60 mapped onto E1–E50 + 3 not exposed. E51–E56 serve
the §2.14 operations and two page needs with no old operation.

## 6. Old operations deliberately not exposed

| Operation | Why |
|---|---|
| `A/getUserByIdpUserId` | No authorization of any kind; exists only for the OAuth callback. An internal function of `auth`/`store`, never an endpoint (ops.md §6.2 item 1) |
| `A/createUserFromIdp` | Same: creates users with no check |
| `A/syncUserFromIdp` | Same: overwrites any user's email, name, username |
| Record active day (`recordActiveDay`) | Not callable; a side effect of authenticating (§1.3) |
| `POST /api/unsubscribe` | Kept at its old path with its old plain-text contract, for mail clients (RFC 8058); not JSON, not under `/api/v1` |
| `/oauth/login`, `/oauth/callback` | Browser redirects, not API calls |
| `C/getProp`'s `withUserForecast` option | Used only by the MCP tools, which call `ops` directly |
| `safeServerAction`, `settleAction`, `handleServerActionResult` | Next server-action plumbing (ops.md §6.4 items 48–49) |
| The MCP tool layer (ops.md §5.3) | Served at `/mcp`, not here |

## 7. What the frontend must do itself now

Things the server did while rendering a page, or that Next did for free.

**Rules that stay in the browser** (port the old TypeScript; the API returns
the raw material only):

1. **Prop status** (`getPropStatusFromProp`, `isOpenInCompetition`, labels;
   ops.md §3.1) from a `VProp`, against the browser's clock.
2. **Competition status and season state** (`getCompetitionStatus`,
   `newPropAudience`; ops.md §3.6) from a `Competition`. The navbar and the
   dashboard hide `upcoming` competitions from non-admins; the competition
   pages refuse them ("Competition Not Available" / "This competition is not
   currently visible to users."). **The API does not hide upcoming
   competitions**; that was and remains a display rule.
3. **Leaderboard ranking** (`rankForecasters`, ops.md §3.4) from E46's
   unsorted arrays, including the show/hide-incomplete toggle.
4. **Calibration** (`computeCalibration`, ops.md §3.5) from E20.
5. **`canCreateProps` / `canResolveProp` / can-edit** for showing controls
   (ops.md §3.8), from E51, E8 and the prop. The server re-checks every write.
6. **Form schemas** (Zod) that the server never enforced: competition name
   8–1000 and "public needs all three dates, open < close < end"; the new-prop
   form's maximum lengths and required dates; the email and announcement
   forms' messages. Their wording is in the old components.
7. **The notification registry's labels and descriptions** (ops.md §2.11) for
   the account page and the unsubscribe page; E44 and E56 return type keys
   only. (E35 does carry them, as the old stats did.)
8. **The markdown preview** of the two admin emails (`lib/email-markdown.ts`).
9. **Access screens.** Any 401 ⇒ go to `/login?redirect=<path>` (single
   encoding; the double encoding was Next's). 403/404/`null` ⇒ the old refusal
   or error screens, using `error.message` where the old page showed
   `result.error`.
10. **Query invalidation** after each mutation (the "Invalidates" lines),
    replacing `revalidatePath` and `router.refresh()`.
11. **`useFeatureFlag`**: any non-2xx from E40 (including the 401 a signed-out
    visitor gets) means "off". Do not call it when E51 says there is no user.
12. **Bug reports** go from the browser straight to Sentry
    (integrations.md §7); there is no endpoint.
13. Send `Content-Type: application/json` on every non-GET, even with no body
    (§1.4). Send a private competition's three dates as explicit `null` (E4).

**Page loads that are several calls.** No aggregate endpoints were invented;
each old page's server-side reads become these calls (E51 and E55 are loaded
once by the shell; the navbar also loads E1 and E40 `personal-props`).

| Page | Calls |
|---|---|
| `/` (signed in) | E1; then E46 for each non-upcoming competition; E26 (`user_id` = me, `limit=4`) |
| `/competitions` | E1 |
| `/competitions/{id}` | E3; E8 if private (non-member ⇒ "Private Competition" / "You are not a member of this competition."); then E46, E25 (`user_id` = me), E9 if private, E8 |
| `/competitions/{id}/props/open` | E3 (+E8), E25, E8 |
| `/competitions/{id}/props/awaiting`, `/resolved` | E3 (+E8), E25 |
| `/competitions/{id}/props/{prop_id}` | E3 (+E8), E15, E20 (`prop_id`), E8 |
| `/competitions/{id}/props/new` | E3, E8, E30, and E37 when `?from=<id>` is present (a failure just leaves the form empty) |
| `/competitions/{id}/standings` | E3 (+E8), E46, E30 |
| `/competitions/{id}/forecast-stats` | E3 (+E8), E20 (`competition_id`) |
| `/competitions/{id}/members` | E3 (+E8), E7; the invite dialog: E10 then E11; row actions: E12, E13 |
| `/competitions/{id}/scores/user/{user_id}` | E3, E47 |
| `/props` | E40 `personal-props`, then E25 (`user_id` = me, `competition_id=null`) |
| `/props/new` | E40 `personal-props`, E30 |
| `/props/{prop_id}` | E15, E20 (`prop_id`), and E8 when the prop has a competition |
| `/props/suggest` | E38 on submit |
| `/standalone/calibration` | E20 (`user_id` = me) |
| `/account` | E44 (and E55 for the identity link); E45 per switch |
| `/unsubscribe` | E56; the form posts to `/api/unsubscribe` |
| `/help`, `/login` | E55 (help) |
| `/admin/*` (all) | E51 first: not a site admin ⇒ "No access" / "Only admins can see this page." |
| `/admin/users` | E31; row actions E33, E52 |
| `/admin/users/{id}` | E32 (`null` ⇒ back to `/admin/users`); E33, E52 |
| `/admin/users/{id}/email` | E32; E50 on submit |
| `/admin/competitions` | E1, E14 (no filters); E4, E5, E6 |
| `/admin/announcements` | E49 (`test: true`); E48 then E49 |
| `/admin/feature-flags` | E41; E31 for the user picker; E42, E43 |
| `/admin/suggested-props` | E36, E2; E39 |
| `/admin/stats` | E35 |
| `/admin/forecast-progress` | E1, E31, then **per user** E24 and E20 (`user_id`, `competition_id`) — 2 × users calls, as the old page made |
| Prop sheet / cards (anywhere) | E21 or E22 (binary), E23 (choice), E17 then E19 (edit), E27 / E28 (resolve) |
| Impersonation banner | E51 (`impersonating`), E53 |

## 8. Deliberate differences from the old behaviour

Each of these should be copied into `DECISIONS.md` by the coordinator.

**Owner fields now come from the session** (DESIGN "The rule for behaviour",
item 3):

| Endpoint | Removed | Effect |
|---|---|---|
| E21 | `forecast.user_id` | A site admin can no longer create a forecast in someone else's name. (E22 is unchanged: row-level security still lets a site admin update any forecast.) |
| E16 | `prop.user_id` → `personal: boolean` | "A personal prop written in someone else's name" can no longer be expressed; its refusal now only fires for the flag |
| E16 | `prop.created_by_user_id` | Always the caller (the old web form sent the caller; the server never checked) |
| E17 | `user_id`, `created_by_user_id` | A prop's owner and author can no longer be rewritten through an edit |
| E40 | `userId` | Evaluated for the caller only; the "someone else's id" refusal is gone |
| E4 | `created_by_user_id` | Already overwritten by the old code |

**Things that only existed because of server actions or TypeScript:**

- Extra insertable columns the old actions passed straight to SQL (`id`,
  `created_at`, `updated_at`, …) are not accepted; unknown members are
  ignored.
- The undefined-versus-null distinctions of the old TypeScript survive only
  where §1.8 lists them. One is dropped: `createProp`'s "Category is
  required" check used strict `=== null`, so an *omitted* `user_id` /
  `competition_id` skipped it; here absent and null are the same and the
  check always runs. No caller relied on it.
- E18, E21, E22 require a session and answer anonymous callers with the old
  proxy's 401 text. The old functions themselves returned success (E18) or a
  database error (E21, E22) to an anonymous caller, but no browser could
  reach them signed out.
- Wrong JSON types are refused by the decoder (§1.4) instead of reaching the
  database. E27's `voided` keeps its own message.
- Scalars are wrapped in objects (§3.2); `undefined` results are `null`.
- `GET /api/me` and `GET /api/feature-flags/{name}` move to E51 and E40; E51
  gains `impersonating`; E40 answers 401/500 where the old route always said
  `false`.
- Impersonation errors gain codes (E52).

**Renamed members** (camelCase in the old TypeScript → snake_case on the
wire). Components reading these need the rename; everything that was already
a view or table column keeps its name.

| Where | Old → new |
|---|---|
| E46, E47 | `overallScores`, `categoryScores`, `incompleteUserIds`, `userId`, `userName`, `categoryId`, `overallScore`, `forecastScores`, `forecastId`, `propId`, `propText`, `categoryName`, `userForecast` → `overall_scores`, `category_scores`, `incomplete_user_ids`, `user_id`, `user_name`, `category_id`, `overall_score`, `forecast_scores`, `forecast_id`, `prop_id`, `prop_text`, `category_name`, `user_forecast` |
| E46 query | `excludeIncomplete` → `exclude_incomplete` |
| E35 | `asOf`, `newThisMonth`, `newLastMonth`, `last7Days`, `inCompetitions`, `takingForecasts`, `activeUsers`, `last30Days`, `last30DaysStillActive`, `signupsByMonth`, `forecastersByWeek` → `as_of`, `new_this_month`, `new_last_month`, `last_7_days`, `in_competitions`, `taking_forecasts`, `active_users`, `last_30_days`, `last_30_days_still_active`, `signups_by_month`, `forecasters_by_week` |
| E11–E13 | `competitionId` (now in the path), `userId` → `user_id`, `newRole` → `role` |
| E16 | `{prop: {...}, options, notifyMembers}` → flat body with `options`, `notify_members`; `propId` → `prop_id` in the result |
| E19, E23, E27 | `propId` (now in the path); `optionId` → `option_id` |
| E22, E39, E43 | `id` (now in the path); E22's `{forecast: {forecast}}` → `{forecast}` |
| E49 | `buttonLabel`, `buttonLink` → `button_label`, `button_link` |
| E50 | `userId` → path |
| E20, E24–E26 | `userId`, `competitionId`, `propId` → `user_id`, `competition_id`, `prop_id` query parameters |

**New, with no old equivalent** (wording is this document's): the generic
errors of §1.4; the bearer-token rules of §1.3, including which endpoints a
bearer token may call and the 503 mapping; the cross-site exemption for
bearer requests; the sort allow-lists of §1.6; E55; E56.


## Competition benchmarks

Under `/api/v1/competitions/{competition_id}/benchmarks`, scripts may use the
same admin operations as the portal. GET uses the `haruspex:read` bearer scope.
POST, PATCH, and PUT use `haruspex:write`. Public competitions require a site
admin for management. Private competitions require the admin membership role
in that competition. See §1.3 for authentication.

**POST** creates a benchmark. Send its name, optional description, and as
many per-prop forecasts as needed within the 1 MiB JSON request limit. The
response is HTTP 200 with `{"id":17}`. For example:

```json
{
  "name": "Opus · Prompt A",
  "description": "First 2027 prompt, without web access.",
  "forecasts": [
    {"prop_id": 101, "forecast": 0.65, "notes": "Midpoint of the stated range."},
    {"prop_id": 102, "probabilities": [
      {"option_id": 301, "probability": 0.7},
      {"option_id": 302, "probability": 0.3}
    ]}
  ]
}
```

Save the creation payload as `benchmark.json` and send it with a write-scoped
admin token. Set `COMPETITION_ID` to the competition’s database ID.

```sh
curl --fail-with-body --json @benchmark.json \
  -H "Authorization: Bearer ${HARUSPEX_TOKEN}" \
  "https://haruspex.fyi/api/v1/competitions/${COMPETITION_ID}/benchmarks"
```

**PATCH** `/{benchmark_id}` accepts a `BenchmarkUpdate` with a new `name`,
`description`, or both. An empty description clears the setup text. A name
must be nonblank and unique in the competition. The response is HTTP 204.
Omitted fields and all forecasts keep their current values.

**PUT** `/{benchmark_id}/forecasts` accepts `{"forecasts":[...]}` with the same
row format and returns 204. Each submitted row replaces that prop's complete
prediction and notes. Omitting notes clears them. Omitted props retain their
forecasts. Retrying the same PUT is safe. A bad row rolls back the entire
request, including the benchmark record when creating one. Names are unique
within each competition. Admins may correct forecasts after resolution.

**GET** returns benchmark IDs, names, descriptions, released forecasts with
notes and per-option values, mean Brier score, and scored-prop count.
`?manage=true` includes open-prop entries and requires management permission.
To find prop IDs, GET `/api/v1/props?competition_id={competition_id}`; GET
`/api/v1/props/{prop_id}` supplies the option IDs. JSON probabilities use
the inclusive range 0 to 1.

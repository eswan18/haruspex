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
  `Cache-Control: no-store` on every `/api/v1` response.
- JSON member names are **snake_case** everywhere, in requests, responses and
  query parameters. Path parameters are written `{like_this}`.
- **Success** is `200` with the bare result (an object, an array, or the JSON
  literal `null` where an endpoint says so), or **`204`** with no body where the
  old operation returned nothing. There is no `{success, data}` wrapper and no
  `201`.
- **Ids are JSON integers** (Postgres `integer`/`serial`). A path id that is
  not a base-10 integer is a `400` (§1.4, generic errors).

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

- No cookie, an invalid or expired token that cannot be refreshed, an unknown
  user, or a deactivated user ⇒ **anonymous**. An invalid cookie is never an
  error by itself; the endpoint then answers as it does for an anonymous
  caller.
- Token refresh is the auth layer's business (platform.md §2.5). A response
  may carry `Set-Cookie` for `token` / `refresh_token`; clients do nothing.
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
- Bearer tokens may call every endpoint **except** E52, E53 and E54 (session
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
| body is not valid JSON, is not an object, or a member has the wrong JSON type (e.g. a string where a number is required) | 400 | `VALIDATION_ERROR` | `Invalid request body` |
| a path id, or a query parameter, is not of the stated type; or a required query parameter is missing | 400 | `VALIDATION_ERROR` | `Invalid request parameters` |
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

Three core reads take a view (ops.md §5.1): `listCompetitions`, `listProps`
and `getProp`. The API chooses it from how the caller authenticated:

| Caller | View |
|---|---|
| session cookie (or anonymous) | **`rls`** — whatever row-level security shows; for a site admin, everything |
| bearer token | **`member`** — `rls` further narrowed to the caller's own personal props and to private competitions the caller is a member of, **even for a site admin** |

The view applies to exactly these endpoints: **E1, E14, E15**, and **E27**
(which, for a bearer caller, first reads the prop in the member view and
answers `NOT_FOUND` — "Proposition not found" if it is not visible there,
mirroring the MCP tool's read-before-write). No other endpoint has a view;
they are bounded by row-level security and their own checks alone, for both
kinds of caller.

### 1.6 Pagination and sorting

**There is no pagination** anywhere: no old operation has it. Lists are
returned whole. The single limit is E26's `limit`.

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
| `community_average` | number \| null | mean probability over the forecasts **the caller can see** under row-level security |

**`PropWithOptions`** (E15) = `VProp` + `options: PropOptionSummary[]` (`[]` for a binary prop).

**`PropWithUserForecast`** (E25) = `VProp` +

| Member | Type | Notes |
|---|---|---|
| `user_forecast` | number \| null | binary props only; null for choice props and when not forecasted |
| `user_forecast_id` | int \| null | set for both kinds; **the** "has this user forecasted" test |
| `community_average` | number \| null | binary props only: mean of `forecast` over forecasts the caller can see, including the user's own; null for choice props and for props with no forecasts |
| `options` | `PropOptionSummary[]` | `[]` for binary props |

**`PropCreate`** (request, E16)

| Member | Type | Req | Rules |
|---|---|---|---|
| `text` | string | req | `trim` length ≥ 8, else field error; no maximum; stored **untrimmed** |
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

**`PropOptionLabel`** `{ id: int, text: string }` — both req.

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
| `forecast` | number | req | no range check in the handler; the database decides (out of range ⇒ `DATABASE_ERROR`) |

No `user_id`: the forecast is always the caller's.

**`ForecastUpdate`** (request, E22) `{ forecast: number }` — the body must have **exactly** this one member, see E22.

**`ChoiceForecastSave`** (request, E23) `{ probabilities: OptionProbability[] }` (req)

**`OptionProbability`** `{ option_id: int, probability: number }` — both req (old name `optionId`).

### 3.6 Resolutions

**`ResolveRequest`** (request, E27)

| Member | Type | Req | Rules |
|---|---|---|---|
| `resolution` | boolean | opt | binary props. `null` = absent |
| `outcomes` | `OptionOutcome[]` | opt | choice props. `null` = absent (an empty array is *present*) |
| `voided` | boolean | opt | absent = `false`; present with any non-boolean JSON value (including `null`) ⇒ error — this one member is decoded by hand |
| `notes` | string \| null | opt | absent ≠ null, see E27 |
| `overwrite` | boolean | opt | default `false` |

**`OptionOutcome`** `{ option_id: int, outcome: boolean }` — both req.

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
| `created_at` | datetime |
| `updated_at` | datetime |

**`UserActiveUpdate`** (request, E33) `{ active: boolean }` — req.

**`UserUpdate`** (request, E34) `{ name?: string, email?: string }` — both opt; **any other member is an error**, see E34. No format or emptiness validation.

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
- **Who:** signed in. **RLS:** caller.
- **Success:** 200 `Competition[]` (plain rows, no `role`), **order
  unspecified**: private competitions where the caller's role is `admin`, plus
  every public competition if the caller is a site admin.
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 500 `DATABASE_ERROR` — "Failed to retrieve competitions"

#### E3 `GET /competitions/{competition_id}` — one competition

- **Implements:** `A/getCompetitionById`.
- **Who:** anyone. **RLS:** caller (or nobody). No view (§1.5).
- **Success:** 200 `Competition`.
- **Errors:**
  - 404 `NOT_FOUND` — "Competition not found" — no such row, **or** hidden by
    row-level security (private, and the caller is neither a member nor a site
    admin, or is anonymous)
  - 500 `DATABASE_ERROR` — "Failed to retrieve competition"

#### E4 `POST /competitions` — create a competition

- **Implements:** `A/createCompetition`.
- **Who:** site admin. **RLS:** caller; one transaction.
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
    refusal. TRAP (SURPRISE S2–S4): a public competition missing a date, and a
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
    public competition's date), **and a body with no recognised member** (the
    old empty `SET`; e.g. a body of only `is_private`)
- **Invalidates:** E1, E2, E3, E35.

#### E6 `DELETE /competitions/{competition_id}` — delete a competition

- **Implements:** `A/deleteCompetition`.
- **Who:** site admin (a private competition's own admin is refused).
  **RLS:** caller. The count and the delete are two separate transactions, as
  before.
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
  competition and site admins get rows.
- **Success:** 200 `VCompetitionMember[]`, ordered `role ASC, user_name ASC`
  (admins first). A non-member, an anonymous caller, an unknown id and a
  public competition all get **`[]`**, not an error.
  `user_email` is nulled on every row unless the caller is a site admin or
  their own row in the result has role `admin`.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve competition members".

#### E8 `GET /competitions/{competition_id}/role` — the caller's role

- **Implements:** `A/getCurrentUserRole`.
- **Who:** anyone. **RLS:** caller. Anonymous ⇒ `{ "role": null }` with no
  query.
- **Success:** 200 `RoleResponse`. `null` for non-members — including a site
  admin who is not a member, and everyone in a public competition.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to retrieve user role".

#### E9 `GET /competitions/{competition_id}/member-count`

- **Implements:** `A/getMemberCount`.
- **Who:** anyone. **RLS:** caller (or nobody).
- **Success:** 200 `CountResponse`. `0` for anyone who cannot see the roster,
  and for public competitions.
- **Errors:** 500 `DATABASE_ERROR` — "Failed to get member count".

#### E10 `GET /competitions/{competition_id}/eligible-members` — who could be added

- **Implements:** `A/getEligibleMembers`.
- **Who:** signed in, and a site admin or a member of this competition with
  role `admin`. **RLS:** caller.
- **Success:** 200 `EligibleMember[]`, ordered `name ASC`: every user with
  `deactivated_at IS NULL` who is not already a member. No limit (the whole
  active directory).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You must be logged in"
  - 403 `UNAUTHORIZED` — "Only competition admins can view eligible members"
  - 500 `DATABASE_ERROR` — "Failed to fetch eligible users"

#### E11 `POST /competitions/{competition_id}/members` — add a member

- **Implements:** `A/addCompetitionMemberById`.
- **Who:** signed in, and a site admin or a member-admin of this competition.
  **RLS:** caller; one transaction.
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
  **RLS:** caller; one transaction.
- **Behaviour:** if `user_id` is the caller, count the competition's admins;
  one or fewer ⇒ refuse. TRAP (SURPRISE S7): the last-admin guard applies only
  to self-removal; an admin may remove any other admin. Then delete; zero rows
  ⇒ 404. The removed member's forecasts are untouched.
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
  **RLS:** caller; one transaction.
- **Body:** `MemberRoleUpdate`.
- **Behaviour:** load the target's current role (404 if not a member). If the
  target is `admin` and the new role is not `admin`: count admins; one or
  fewer ⇒ refuse. Then set `role` and `updated_at = now`.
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
     load the competition (not found or hidden ⇒ 404); public and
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
    the database error's message contains "duplicate"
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
  admin). **RLS:** caller.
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
    refusal, **and a body with no recognised member** (the old empty `SET`)
- **Invalidates:** E14, E15, E20, E25, E26 for that prop.

#### E18 `DELETE /props/{prop_id}` — delete a prop

- **Implements:** `A/deleteProp`. (No caller in the old web UI.)
- **Who:** signed in; then row-level security alone. **RLS:** caller.
- **Success:** 204. TRAP: also when nothing was deleted (unknown id, or not
  allowed).
- **Errors:**
  - 401 `UNAUTHORIZED` — "You've been signed out. Sign in again to send
    this." (the old function had no check; see the top of §4 and §8)
  - 500 `DATABASE_ERROR` — "Failed to delete prop"
- **Invalidates:** E14, E15, E20, E24, E25, E35.

### 4.4 Prop options (ops.md §2.4)

#### E19 `PUT /props/{prop_id}/options` — rename a choice prop's options

- **Implements:** `A/updatePropOptions`.
- **Who:** signed in; then row-level security (owner of the personal prop,
  admin of its competition, site admin). **RLS:** caller; one transaction.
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
    constraint `prop_options_prop_text_unique` (match on the constraint name)
  - 500 `DATABASE_ERROR` — "Failed to update options"
- **Invalidates:** E15, E25, E26, E47 for that prop.

<!-- STAGE-3B -->

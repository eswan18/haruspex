# Operations inventory — every business operation the server performs

Scope: every exported function in `lib/db_actions/*` (53) and `lib/core/*` (10), the pure-rule
modules they call, the MCP tool layer that wraps the core (7 tools), and the handful of
operations that live outside those folders. Written from the code and its tests on branch
`go-rewrite`. Nothing here is a proposal; it is what the code does today, quirks included.

Path shorthand used throughout: `A/` = `lib/db_actions/`, `C/` = `lib/core/`, `T/` = `tests/integration/`,
`M/` = `migrations/`. Line numbers are for the non-test file unless a test file is named.

---

## 1. Summary (read this first)

1. Two layers. `lib/core/*` (5 modules, `import "server-only"`, never `"use server"`) holds the rules that the web and the MCP agent must share: it takes the caller (`VUser | null`) as its first argument. `lib/db_actions/*` (15 modules, all `"use server"`) are Next.js server actions: each reads the session itself with `getUserFromCookies()` (`lib/get-user.ts:73`) and either wraps a core function or talks to the database directly. Every export of a `"use server"` file is a browser-callable RPC endpoint taking arbitrary JSON.
2. There is no service/repository split, no DTO layer and almost no input schema: action arguments are TypeScript types only, erased at runtime. Kysely `Insertable`/`Updateable` objects from the client are frequently passed straight into `.values()` / `.set()`. The database (RLS policies, CHECKs, triggers, FKs, unique constraints) is the real validator for much of it.
3. Session identity = the `token` cookie (identity IdP JWT, audience-checked) resolved to a `v_users` row; deactivated users resolve to `null`. A site admin with a valid `impersonate` cookie is *replaced* by the impersonated user for every operation (so RLS runs as the impersonated, non-admin user) (`lib/get-user.ts:92-113`).
4. RLS: `withRLS(userId, fn)` / `withRLSAction(userId, fn)` (`lib/db-helpers.ts:21,68`) open a transaction and run `SELECT set_config('app.current_user_id', <id>, true)`. Policies read it through `current_user_id()` and `is_current_user_admin()` (`M/1742987477096…:7-21`); an undefined id means "nobody". `withRLSAction` rolls the transaction back whenever the callback *returns* a failed result. Operations on `users`, `feature_flags`, `categories` use the bare `db` handle (no RLS on those tables).
5. Result convention (`lib/server-action-result.ts:8-49`): `{ success: true, data: T } | { success: false, error: string, code?: string }`; the validation variant adds `validationErrors?: Record<field, string[]>`. Operations never throw to the caller; every body is wrapped in `try/catch` that logs and returns a generic `DATABASE_ERROR`.
6. Error codes — exactly five: `UNAUTHORIZED`, `NOT_FOUND`, `VALIDATION_ERROR`, `DATABASE_ERROR`, `UNKNOWN_ERROR` (`lib/server-action-result.ts:43-49`).
7. `UNAUTHORIZED` covers both "not signed in" and "signed in but not allowed" (there is no FORBIDDEN). In server components `handleServerActionResult` turns *any* `UNAUTHORIZED` into a redirect to `/login` and any other failure into a thrown `Error(result.error)` for the error boundary (`lib/server-action-helpers.ts:8-33`); `…WithFallback` returns a fallback instead of throwing (`:41-61`).
8. Message conventions: not signed in → "You must be logged in …" (a few say "signed in", two say just "Unauthorized"); role refusals → "Only admins can …" / "Only competition admins can …"; catch-all → "Failed to <verb> <noun>". Messages are shown verbatim to users (toasts/inline), so they are part of the contract. Exact strings are listed per operation below.
9. `UNKNOWN_ERROR` is returned only by `sendAnnouncement`, `sendManualEmail` (publish failures) and by the client-side `settleAction` wrapper (`lib/thrown-error.ts:75-83`).
10. Thrown-error translation on the client (`lib/thrown-error.ts`): stale deploy → `STALE_PAGE_MESSAGE`; proxy's 401 for a signed-out server-action POST → `SIGNED_OUT_MESSAGE` ("You've been signed out. Sign in again to send this."); network `TypeError`s → `NETWORK_MESSAGE`. `proxy.ts:103-105` answers a server-action POST without a session with HTTP 401 and that text, *before* any action runs — so many "anonymous" branches below are reachable only from server-rendered pages, the MCP layer or tests.
11. Side effects are of four kinds: (a) `revalidatePath(...)` — Next cache invalidation, listed per operation; (b) Pub/Sub events to the comms service (`competition.member_added`, `competition.prop_added`, `admin.announcement`, `admin.manual_email`), one event per recipient; (c) structured logs (`logger.debug/info/warn/error` with `operation`, `table`, `duration`); (d) `recordActiveDay` on every authenticated request (`lib/get-user.ts:90`).
12. MCP (`lib/mcp/tools.ts`, `lib/mcp/server.ts`) exposes 7 tools over the core with real Zod input schemas. Tools always pass `view: "member"`; web actions always use the default `view: "rls"` (§5).
13. TRAP — silent no-ops. Under RLS an UPDATE/DELETE the caller may not perform matches zero rows and "succeeds". `updateProp`, `deleteProp`, `updateForecast`, `updateFeatureFlag`, `setSuggestedPropStatus`, `setUserActive` return success without checking the row count. `updateCompetition`, `deleteCompetition`, `updatePropOptions`, `unresolveProp`, `deleteResolution`, `removeCompetitionMember` do check.
14. TRAP — a refused INSERT under RLS is a database exception → generic `DATABASE_ERROR` ("Failed to …"), not `UNAUTHORIZED`. `createForecast` relies on this entirely (it has no auth check of its own).
15. TRAP — `competition_forecasts_close_date` on `v_props`/`v_forecasts` is `COALESCE(props.forecasts_due_date, competitions.forecasts_close_date)` (`M/1795721754183_add-voided-resolutions.ts:159,196`). Despite its name it is "the effective forecast deadline": the prop's own date wins wherever one exists, including personal props.
16. TRAP — "resolved" means `resolution_id IS NOT NULL`, never `resolution IS NOT NULL`: choice props and voids carry a null `resolution`. A void is `resolution_voided = true`; its score is NULL for everyone.
17. TRAP — public competitions have no members at all (a trigger rejects `competition_members` rows for them) and must have all three dates; private competitions must have *no* dates (CHECKs `public_competitions_require_dates`, `private_competitions_no_dates`). Most date/shape mistakes are caught by those constraints, not by app validation, and surface as `DATABASE_ERROR`.
18. TRAP — site-admin power is inconsistent by design and by accident: a site admin may resolve any prop and add members to any private competition, may *not* add props to a private competition they do not administer, may *not* remove members or change roles unless they are themselves a member-admin, and may *not* edit another user's profile.
19. TRAP — several reads take a `userId` parameter and return that user's data with no check that it is the caller (`getForecasts`, `getPropsWithUserForecasts`, `getUnforecastedProps`, `getRecentlyResolvedForecasts`, `getUserScoreBreakdown`). Visibility is whatever RLS allows: every forecast on a prop you can see is readable.
20. TRAP — `getForecasts({sort})` and `getUsers({sort})` accept a Kysely order-by expression from the caller. A reimplementation needs an explicit allow-list of sort keys (callers in use are listed under each).
21. TRAP — client-supplied ownership fields: `createForecast` takes `forecast.user_id` from the request (RLS pins it to the caller, *except* for site admins, who may write forecasts for anyone); `createProp` takes `prop.created_by_user_id` from the request unchanged; `createCompetition` overwrites `created_by_user_id` with the caller (pinned by a SURPRISE test).
22. TRAP — deadlines compare with `<=`: a forecast at exactly the deadline is refused; status at exactly the deadline is `unresolved`.
23. TRAP — forecasting is gated only on the effective close date. Nothing checks `forecasts_open_date`, nor whether the prop is already resolved/voided.
24. TRAP — scoring is not in application code: `v_forecasts.score` is a SQL expression; `lib/choice-forecast.ts` holds the TypeScript reference that container tests pin to it (§3.3).
25. TRAP — `resolveProp`, `unresolveProp`, `deleteResolution`, `updateProp`, `deleteProp`, `updateUser`, `setNotificationPreference` invalidate no cache path; the UI refreshes itself.
26. `A/index.ts` re-exports 11 of the 15 action modules; `admin-announcement`, `admin-email`, `admin-stats`, `identity-login-flag` are imported by path only.
27. Three exported actions have no caller in the web UI: `deleteProp`, `deleteResolution`, `updateUser`. `C/listWritableCompetitions` and `C/featureEnabled`/`resolveRefusal` are reached only through actions.
28. `A/identity-login-flag.ts` is a `"use server"` file whose three exports (create user, sync user, look up by IdP subject) perform no authorization at all; they are meant only for the OAuth callback route (§6 item 1).
29. Numeric columns come back from Postgres as strings in places; the code wraps with `Number(...)` for `AVG`, `COUNT`, `forecast`, `probability`, `score`. Averages over zero rows do not appear (grouped queries), except where noted.
30. Tests are the specification: `*.container.test.ts` and `tests/integration/*` run against real Postgres with RLS enforced through a non-owner role; tests named "SURPRISE: …" pin known quirks on purpose (all eleven are listed in §6).

---

## 2. Operations

Format of each entry: **R/W**, input, authorization, RLS context, queries, errors (code — exact message — when), side effects, returns, tests.
"Caller" always means the user returned by `getUserFromCookies()` (impersonation applied) for `A/` functions, or the `caller` argument for `C/` functions.

### 2.1 Competitions

Tables: `competitions(id, name, forecasts_open_date, forecasts_close_date, end_date, is_private default false, created_by_user_id, created_at, updated_at)`.
RLS (`M/1769364811701…:24-62`): SELECT = `is_private = FALSE OR is_competition_member(id) OR is_current_user_admin()`; INSERT = any session user; UPDATE and DELETE = `(is_private AND is_competition_admin(id)) OR site admin`.

#### C/listCompetitions — `lib/core/competitions.ts:28`

| | |
|---|---|
| R/W | Read |
| Input | `caller: VUser \| null`; `opts.view?: "rls" \| "member"` (default `"rls"`) |
| Auth | None; anonymous allowed |
| RLS | `withRLS(caller?.id)` |
| Queries | (1) `competitions` `SELECT *` `ORDER BY name DESC`; in `"member"` view add `WHERE is_private = false OR EXISTS(competition_members for this competition and caller)` (anonymous: `is_private = false` only). (2) if caller: `competition_members` `SELECT competition_id, role WHERE user_id = caller.id`. Both in one transaction, in parallel |
| Derivation | For each competition: `role` = caller's membership role or `null`; `can_add_props = canCreateProps({isPrivate, role, isSiteAdmin: caller?.is_admin ?? false})` (§3.8) |
| Errors | `DATABASE_ERROR` — "Failed to retrieve competitions" — any exception |
| Side effects | Logs only |
| Returns | `CompetitionWithRole[]` = competition row + `role: "admin"\|"forecaster"\|null` + `can_add_props: boolean` |
| Tests | `A/competitions.container.test.ts:218-345` (role, can_add_props, private hidden from non-member and signed-out, "orders competitions by name, descending"); `T/core-reads…:99-160` ("member view omits a private competition a site admin is not in; rls view keeps it") |

#### A/getCompetitions — `A/competitions.ts:115`

Read. No input. Calls `listCompetitions(currentUser)` with the default `"rls"` view. Declared return type is `Competition[]` but the objects carry `role` and `can_add_props` too. Anonymous callers get the public competitions. Web callers: admin competitions page, admin forecast-progress, `/competitions`, navbar, dashboard.

#### C/listWritableCompetitions — `lib/core/competitions.ts:117`

| | |
|---|---|
| R/W | Read |
| Input | `caller: VUser` (non-null) |
| RLS | `withRLS(caller.id)` |
| Queries | `competitions SELECT *` (no ordering) and `competition_members SELECT competition_id, role WHERE user_id = caller.id` |
| Derivation | Keep competitions where `canCreateProps(...)` is true: private ones where caller's role is `admin`; public ones iff caller is a site admin |
| Errors | `DATABASE_ERROR` — "Failed to retrieve competitions" |
| Returns | `Competition[]` (plain rows, unordered) |
| Tests | `A/competitions.container.test.ts:347-404` |

#### A/getWritableCompetitions — `A/competitions.ts:105`

Read. Requires a session: `UNAUTHORIZED` — "You must be logged in". Then `listWritableCompetitions(currentUser)`. Web caller: admin suggested-props review (destination picker).

#### A/getCompetitionById — `A/competitions.ts:56`

| | |
|---|---|
| R/W | Read |
| Input | `id: number` (positional) |
| Auth | None |
| RLS | `withRLS(currentUser?.id)` |
| Query | `competitions SELECT * WHERE id = $id` |
| Errors | `NOT_FOUND` — "Competition not found" — no row *or* row hidden by RLS (private + non-member + not site admin, or anonymous); `DATABASE_ERROR` — "Failed to retrieve competition" |
| Returns | `Competition` |
| Tests | `A/competitions.container.test.ts:131-216` (public to signed-out; private NOT_FOUND to non-member and signed-out) |

#### A/createCompetition — `A/competitions.ts:254`

| | |
|---|---|
| R/W | Write |
| Input | `{ competition: NewCompetition }` — `name: string` (required by type; no server validation), `is_private?: boolean` (DB default false), `forecasts_open_date?`, `forecasts_close_date?`, `end_date?: Date\|null`, `created_by_user_id?` (ignored), plus any other insertable column the client sends (`id`, `created_at`, `updated_at` are not stripped) |
| Client-side form schema (not enforced on server) | `components/forms/competition-form-schema.ts:3-71`: `name` string min 8, max 1000; `is_private` boolean; three optional dates; if public: all three required ("Open date is required for public competitions", "Close date is required …", "End date is required …") and `open < close < end` |
| Auth | Site admin only: `!currentUser?.is_admin` → refuse (:267) |
| Validation | `validateCompetitionDates` (:23-54): if any of the three dates is null/undefined → skip; else `open >= close` → "Open date must be before close date"; `close >= end` → "Close date must be before end date" |
| RLS | `withRLS(currentUser.id)`, one transaction |
| Queries | `INSERT competitions ({...competition, created_by_user_id: currentUser.id}) RETURNING id`; if `competition.is_private` truthy: `INSERT competition_members (competition_id, user_id = caller, role = 'admin')` |
| Errors | `UNAUTHORIZED` — "Only admins can create competitions" — anonymous or non-admin; `VALIDATION_ERROR` — the two date messages; `DATABASE_ERROR` — "Failed to create competition" — any DB refusal, notably: public with missing dates, private with dates, private with dates omitted rather than null (see SURPRISE tests) |
| Side effects | `revalidatePath("/competitions")`, `revalidatePath("/admin/competitions")` |
| Returns | `void` (the new id is not returned) |
| Tests | `A/competitions.container.test.ts:406-683`; SURPRISE :478 (created_by overwritten), :619, :639, :659; "refuses a close date equal to the open date" :568; `T/user-actions-rls…:621` |

#### A/updateCompetition — `A/competitions.ts:122`

| | |
|---|---|
| R/W | Write |
| Input | `{ id: number, competition: CompetitionUpdate }` — any subset of competition columns. `is_private` is deleted from the object before use (:143-145) |
| Auth | Must be signed in. Site admin: any competition. Otherwise: competition must be private **and** caller's `competition_members.role = 'admin'` (:150-174). Checked inside the transaction by reading `competition_members` then `competitions.is_private` |
| RLS | `withRLSAction(currentUser.id)` |
| Validation | Only if the payload has a key `forecasts_open_date`, `forecasts_close_date` or `end_date`: load existing dates (`NOT_FOUND` if no row); overlay each new value when the key is present and `!== undefined` (an explicit `undefined` means "unchanged"; an explicit `null` is used as null); run `validateCompetitionDates` on the result (skipped when any of the three is null) |
| Queries | `UPDATE competitions SET <payload> WHERE id = $id`; zero rows → NOT_FOUND |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `UNAUTHORIZED` — "Only admins can update competitions" — non-admin who is not member-admin of a private competition (also returned for a non-existent id, and for any public competition); `NOT_FOUND` — "Competition not found" — no row (site admin) ; `VALIDATION_ERROR` — "Open date must be before close date" / "Close date must be before end date"; `DATABASE_ERROR` — "Failed to update competition" — DB refusal (e.g. giving a private competition a date; nulling a public competition's date; an empty SET after `is_private` was stripped — inferred, see §6) |
| Side effects | `revalidatePath("/competitions")`, `revalidatePath("/admin/competitions")` |
| Returns | `void` |
| Tests | `A/competitions.container.test.ts:685-988`; SURPRISE :837 (is_private silently ignored, rest applied), SURPRISE :969; "treats an explicit undefined date as 'unchanged'" :910; NOT_FOUND cases :931, :950 |

#### A/deleteCompetition — `A/competitions.ts:350`

| | |
|---|---|
| R/W | Write |
| Input | `{ id: number }` |
| Auth | Site admin only (a private competition's own admin is refused even though the RLS policy would permit it) |
| RLS | Two *separate* `withRLS(currentUser.id)` transactions (count, then delete) — not atomic |
| Queries | `SELECT count(*) FROM props WHERE competition_id = $id`; if 0: `DELETE FROM competitions WHERE id = $id` (memberships cascade) |
| Errors | `UNAUTHORIZED` — "Only admins can delete competitions"; `VALIDATION_ERROR` — "This competition still has {n} prop. Delete or move them first." (n = 1) / "This competition still has {n} props. Delete or move them first." (n ≠ 1); `NOT_FOUND` — "Competition not found" — zero rows deleted; `DATABASE_ERROR` — "Failed to delete competition" |
| Side effects | `revalidatePath("/competitions")`, `revalidatePath("/admin/competitions")` |
| Returns | `void` |
| Tests | `A/competitions.container.test.ts:990-1153` (singular/plural messages :1039, :1068; private competition admin refused :1101) |

### 2.2 Competition members

Table `competition_members(id, competition_id, user_id, role 'admin'|'forecaster', created_at, updated_at)`; view `v_competition_members` adds competition name/privacy and user name/email/username/picture.
RLS (`M/1769364811701…:76-95`): SELECT = member of that competition or site admin; ALL (write) = competition admin or site admin. Trigger `enforce_private_competition_members` rejects rows for public competitions.
`CompetitionRole = "admin" | "forecaster"` (`A/competition-members.ts:25`).

#### A/getCompetitionMembers — `A/competition-members.ts:41`

| | |
|---|---|
| R/W | Read |
| Input | `competitionId: number` (positional) |
| Auth | None explicit; RLS returns rows only to members and site admins |
| RLS | `withRLS(currentUser?.id)` |
| Query | `v_competition_members SELECT * WHERE competition_id = $1 ORDER BY role ASC, user_name ASC` ("admin" sorts before "forecaster") |
| Post-processing | `canSeeEmails` = caller is site admin, or caller's own row in the result has role `admin`. Otherwise every `user_email` is replaced with `null` (:64-70) |
| Errors | `DATABASE_ERROR` — "Failed to retrieve competition members" |
| Returns | `CompetitionMemberRow[]`: `membership_id, competition_id, user_id, role, membership_created_at, membership_updated_at, competition_name, competition_is_private, user_name, user_email (string\|null), user_username, user_picture_url` |
| Tests | `A/competition-members.container.test.ts:216-325` (admins first with emails; forecaster gets every email withheld; non-member site admin gets emails; non-member / signed-out get an empty roster — success, not an error); `T/user-actions-rls…:579-617` |

#### A/getCurrentUserRole — `A/competition-members.ts:100`

Read. Input `competitionId: number`. Anonymous → `success(null)` with no query. Else `withRLS(caller)`: `competition_members SELECT role WHERE competition_id AND user_id = caller`. Returns `"admin" | "forecaster" | null` (null for non-members, including site admins who are not members, and for every public competition). Error: `DATABASE_ERROR` — "Failed to retrieve user role". Tests `A/competition-members.container.test.ts:327-377`.

#### A/getMemberCount — `A/competition-members.ts:375`

Read. Input `competitionId: number`. No auth. `withRLS(currentUser?.id)`: `SELECT count(id) FROM competition_members WHERE competition_id`. Returns a number (0 for anyone who cannot see the roster, and for public competitions). Error: `DATABASE_ERROR` — "Failed to get member count". Tests :696-740 ("is zero for an empty competition, even when signed out").

#### A/getEligibleMembers — `A/competition-members.ts:422`

| | |
|---|---|
| R/W | Read |
| Input | `competitionId: number` |
| Auth | Signed in; site admin, or `competition_members.role = 'admin'` for this competition |
| RLS | `withRLSAction(currentUser.id)` |
| Query | `users SELECT id, name, username WHERE deactivated_at IS NULL AND id NOT IN (SELECT user_id FROM competition_members WHERE competition_id = $1) ORDER BY name ASC` (no limit; `users` has no RLS, so this is the whole active directory) |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `UNAUTHORIZED` — "Only competition admins can view eligible members"; `DATABASE_ERROR` — "Failed to fetch eligible users" |
| Returns | `{id, name, username}[]` |
| Tests | :742-819 |

#### A/addCompetitionMemberById — `A/competition-members.ts:499`

| | |
|---|---|
| R/W | Write |
| Input | `{ competitionId: number, userId: number, role: "admin"\|"forecaster" }` (role not validated at runtime; the column constraint is the only check) |
| Auth | Signed in; site admin, or member-admin of this competition (:524-538) |
| RLS | `withRLSAction(currentUser.id)` |
| Queries, in order | (1) `users SELECT id, name, email, <wants_email> WHERE id = $userId AND deactivated_at IS NULL`, where `wants_email` = `notificationEnabled("competition.member_added")` (coalesce of the user's `notification_preferences.enabled`, default true); (2) `competition_members SELECT id WHERE competition_id AND user_id`; (3) `INSERT competition_members (competition_id, user_id, role) RETURNING *`; (4) `competitions SELECT name, is_private WHERE id` |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `UNAUTHORIZED` — "Only competition admins can add members"; `NOT_FOUND` — "No active user found with that ID" — unknown or deactivated target; `VALIDATION_ERROR` — "User is already a member of this competition"; `DATABASE_ERROR` — "Failed to add member" — any DB refusal, including a public competition (trigger) or a non-existent competition (FK) |
| Side effects | `revalidatePath("/competitions/{competitionId}")`. If the competition is private **and** the target wants the mail: publish `competition.member_added` (fire-and-forget; failure only logged): `{event_type, source: "haruspex", timestamp: ISO now, notify: [{email, name, unsubscribe_url, unsubscribe_post_url}], notify_link: "{APP_BASE_URL}/competitions/{id}", manage_link: "{APP_BASE_URL}/account", data: {competition_name, competition_id}}`. No `correlation_id` is set here |
| Returns | The inserted `CompetitionMember` row (`id, competition_id, user_id, role, created_at, updated_at`) |
| Tests | :41-164 ("emails a new member who has never chosen"; "still adds a member who turned this mail off, and sends nothing"), :821-997 (refusals; site admin non-member allowed; public competition → generic DATABASE_ERROR and no event) |

#### A/removeCompetitionMember — `A/competition-members.ts:154`

| | |
|---|---|
| R/W | Write |
| Input | `{ competitionId: number, userId: number }` |
| Auth | Signed in **and** caller's own membership role in this competition is `admin`. Being a site admin does not count (contrast with add) |
| RLS | `withRLSAction(currentUser.id)` |
| Logic | If `userId === caller.id`: count admins of the competition; `<= 1` → refuse. (The last-admin guard applies **only** to self-removal.) Then `DELETE FROM competition_members WHERE competition_id AND user_id`; zero rows → NOT_FOUND |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `UNAUTHORIZED` — "Only competition admins can remove members"; `VALIDATION_ERROR` — "Cannot remove the last admin from a competition"; `NOT_FOUND` — "Member not found in this competition"; `DATABASE_ERROR` — "Failed to remove member" |
| Side effects | `revalidatePath("/competitions/{competitionId}")`. The removed member's forecasts are untouched. No notification |
| Returns | `void` |
| Tests | :379-555; **SURPRISE :514** "an admin can remove another admin, even the only other one, leaving themselves as sole admin" |

#### A/updateMemberRole — `A/competition-members.ts:259`

| | |
|---|---|
| R/W | Write |
| Input | `{ competitionId, userId, newRole: "admin"\|"forecaster" }` (not validated at runtime) |
| Auth | Same as remove: caller's own membership role must be `admin`; site-admin status irrelevant |
| RLS | `withRLSAction(currentUser.id)` |
| Logic | Load target's role (NOT_FOUND if absent). If target is `admin` and `newRole !== "admin"`: count admins; `<= 1` → refuse. `UPDATE competition_members SET role = $newRole, updated_at = now(app clock) WHERE competition_id AND user_id` |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `UNAUTHORIZED` — "Only competition admins can update roles"; `NOT_FOUND` — "Member not found in this competition"; `VALIDATION_ERROR` — "Cannot demote the last admin"; `DATABASE_ERROR` — "Failed to update role" |
| Side effects | `revalidatePath("/competitions/{competitionId}")` |
| Returns | `void` |
| Tests | :557-694 |

### 2.3 Props

Tables: `props(id, text, kind default 'binary', category_id, notes, user_id, competition_id, forecasts_due_date, resolution_due_date, created_by_user_id, …)`. A prop with `user_id` set is a **personal** prop and can never have a `competition_id` (CHECK `never_both_competition_id_and_user_id_set`). `kind` is immutable (trigger).
View `v_props` (`M/1795721754183_add-voided-resolutions.ts:141-168`): `prop_id, prop_text, prop_notes, prop_kind, prop_user_id, competition_id, prop_forecasts_due_date, prop_resolution_due_date, prop_created_by_user_id, category_id, category_name, competition_name, competition_is_private, competition_forecasts_close_date = COALESCE(prop due, competition close), competition_forecasts_open_date = COALESCE(prop due, competition open), resolution_id, resolution, resolution_notes, resolution_user_id, resolution_voided`. `security_invoker`, so table policies apply.
RLS on `props` (`M/1788307200000…:55-104`, `M/1769364811701…:163-185`): SELECT = own personal prop; or ownerless prop with no competition or in a public competition; or member of its competition; or site admin. INSERT = own personal; or site admin; or competition admin of its competition. UPDATE/DELETE = owner of a personal prop; competition admin; site admin.

#### C/listProps — `lib/core/props.ts:92`

| | |
|---|---|
| R/W | Read |
| Input | `caller: VUser\|null`; `filters.competitionId?`, `filters.userId?`: each a number, `null`, or an array of numbers/nulls, or omitted; `filters.view?` default `"rls"` |
| Filter semantics | `normalizeIds` (:41): number → `[n]`; `null` → `[null]`; array → as is; undefined → `[]` (= no filter). A non-empty list becomes `col IN (non-null ids) OR col IS NULL (if null is in the list)`. `competitionId` filters `competition_id`; `userId` filters `prop_user_id`. Both filters are ANDed |
| Member view | Adds `memberVisible` (:52-83): `(prop_user_id IS NULL OR prop_user_id = caller.id)` AND `(competition_id IS NULL OR competition_is_private = false OR EXISTS membership row for caller)`. For anonymous: `prop_user_id IS NULL` AND `(competition_id IS NULL OR competition_is_private = false)` |
| RLS | `withRLS(caller?.id)` |
| Query | `v_props SELECT * … ORDER BY prop_id ASC` (no limit) |
| Errors | `DATABASE_ERROR` — "Failed to fetch props" |
| Returns | `VProp[]` (no options attached) |
| Tests | `T/core-reads…:161-183`; `T/mcp-tools…:163-295` |

#### A/getProps — `A/props.ts:36`

Read. Input `{ competitionId?, userId? }` as above. `listProps(currentUser, {competitionId, userId})`, `"rls"` view: a site admin gets every prop including every user's personal props. Web caller: admin competitions page.

#### C/getProp — `lib/core/props.ts:196`

| | |
|---|---|
| R/W | Read |
| Input | `caller`, `propId: number`, `opts.view?` (default `"rls"`), `opts.withUserForecast?: boolean` |
| RLS | `withRLS(caller?.id)` |
| Queries | `v_props SELECT * WHERE prop_id = $1` (+ `memberVisible` in member view); if found, `attachOptions(trx, [prop], caller?.id ?? null)` (§2.5); if `withUserForecast` and a caller: `forecasts SELECT forecast WHERE prop_id AND user_id = caller.id` |
| Returns | `null` when not found or not visible (success, not an error). Else `VProp & { options: PropOptionSummary[] }` (`options` is `[]` for binary props); with `withUserForecast`: `+ user_forecast: number\|null` (null for a choice prop or no forecast; coerced with `Number`) |
| Errors | `DATABASE_ERROR` — "Failed to fetch prop" |
| Tests | `T/core-reads…:184-265`; `A/props.test.ts:57-122` |

#### A/getPropById — `A/props.ts:27`

Read. Input `propId: number`. `getProp(currentUser, propId)` — `"rls"` view, no `user_forecast`. Web callers: `/props/[propId]`, `/competitions/[id]/props/[propId]`.

#### C/createProp — `lib/core/props.ts:556`

| | |
|---|---|
| R/W | Write |
| Input | `currentUser: VUser`; `{ prop: NewProp, options?: string[], notifyMembers?: boolean = false }`. `NewProp` = `text: string`, `kind?: "binary"\|"one_of"\|"any_of"`, `category_id: number\|null`, `notes: string\|null`, `user_id: number\|null`, `competition_id: number\|null`, `forecasts_due_date: Date\|null`, `resolution_due_date: Date\|null`, `created_by_user_id: number\|null` (+ any other insertable column; nothing is stripped) |
| Validation step 1 (collects all field errors, :583-650) | `text`: missing or `trim().length < 8` → `text: ["Proposition text must be at least 8 characters long"]` (no maximum; text is stored **untrimmed**). `category_id`: required only when `category_id == null && user_id === null && competition_id === null` (strict `=== null`; an *omitted* user/competition skips this) → `category_id: ["Category is required"]`. Dates: only when **both** `forecasts_due_date` and `resolution_due_date` are truthy: `forecasts_due_date <= now` → `forecasts_due_date: ["Forecast deadline must be in the future"]`; `resolution_due_date <= now` → `resolution_due_date: ["Resolution deadline must be in the future"]`; `resolution_due_date <= forecasts_due_date` → append `"Resolution deadline must be after forecast deadline"` to `resolution_due_date`. Kind/options: `kind = prop.kind ?? "binary"`; options are trimmed; if `prop.kind` is defined and not one of the three → `kind: ["Unknown proposition type"]` (options not examined); else if choice kind → `options: validateOptionLabels(trimmed)` errors (§3.2); else (binary) any option present → `options: ["Yes/no propositions do not have options"]` |
| Step 1 failure | `VALIDATION_ERROR` — "Please fix the validation errors" — with `validationErrors` as above |
| Step 2: personal prop (:653-666) | If `prop.user_id != null`: must equal `currentUser.id` **and** `featureEnabled(currentUser.id, "personal-props")` must be true, else `UNAUTHORIZED` — "You cannot create personal propositions" |
| Step 3: in `withRLSAction(currentUser.id)` | If `prop.competition_id` truthy: load `competitions (name, is_private, forecasts_open_date, forecasts_close_date, end_date)`; none (or hidden by RLS) → `NOT_FOUND` — "Competition not found". If the competition is public and `category_id == null` → `VALIDATION_ERROR` — "Please fix the validation errors" with `category_id: ["Category is required for public competition props"]`. Load caller's membership role; `!canCreateProps({isPrivate, role, isSiteAdmin})` → `UNAUTHORIZED` — "Only competition admins can create props" (same text when the real rule is "site admin only" for a public season). Then `INSERT props (<prop as given>) RETURNING id`; if choice kind: `INSERT prop_options (prop_id, text, position)` with `position` = 0-based index in the given order |
| Errors from the catch | Exception message contains "duplicate" → `VALIDATION_ERROR` — "A proposition with this text already exists"; otherwise `DATABASE_ERROR` — "Failed to create proposition" (e.g. personal prop that also names a competition; a private-competition prop the DB rejects) |
| Side effects | Only for competition props: `revalidatePath("/competitions/{competition_id}")`. If `notifyMembers` and `newPropAudience(competition)` is `"members"` (private competition with no season dates, §3.6): `announcePropAdded(...)` fire-and-forget after commit (`lib/notifications/prop-added.ts:72`): as the author under RLS, select every member of the competition joined to `users` where `deactivated_at IS NULL`, `users.id != author`, and `competition.prop_added` is enabled for them (default true), ordered by user id; publish one `competition.prop_added` event per recipient, all sharing one random `correlation_id`: `notify_link = "{APP_BASE_URL}/competitions/{cid}/props/{pid}"`, `manage_link = "{APP_BASE_URL}/account"`, `data = {competition_id, competition_name, prop_id, prop_text, forecasts_due_date: ISO\|null}`, each `notify` entry carrying `unsubscribe_url` and `unsubscribe_post_url`. Never throws; failures logged |
| Returns | `{ propId: number }` |
| Tests | `A/props.test.ts:124-919`; `A/props.container.test.ts:31-149`; `T/user-actions-rls…:768-880` ("refuses a personal prop to a user without the personal-props flag", "…written in someone else's name", "refuses a plain reader adding a prop to a public season", "refuses a forecaster adding a prop to their private competition"); `lib/notifications/prop-added*.test.ts` |

#### A/createProp — `A/props.ts:207`

Write. Same input. Not signed in → `UNAUTHORIZED` — "You must be logged in to create propositions". Delegates to the core and returns `void` on success (drops `propId`). Web caller: `components/forms/new-prop-form.tsx`, which sends `user_id = caller` for a personal prop and `created_by_user_id = caller` (:183-186); the server does not overwrite `created_by_user_id`.
Client form schema (not enforced on server; `components/forms/new-prop-form.tsx:37-63`): text min 8 ("Say a little more — at least 8 characters"), max `CLAIM_MAX`; notes max `NOTES_MAX`; `category_id` nullable number; both dates required ("A forecast deadline is required", "A resolution date is required"), both in the future, resolution after forecast ("It has to resolve after forecasting closes"); `notify_members` boolean; `refineKindOptions` (`components/forms/prop-form-schema.ts:38`).

#### A/updateProp — `A/props.ts:135`

| | |
|---|---|
| R/W | Write |
| Input | `{ id: number, prop: PropUpdate }` — any subset of prop columns (text, notes, category_id, dates, and also `user_id`, `competition_id`, `created_by_user_id` — nothing is stripped except that `kind` is refused) |
| Auth | Signed in. No ownership check in code; the `update_props` policy decides which rows the UPDATE can touch |
| Validation | `prop.kind !== undefined` → refuse (an explicitly `undefined` key is allowed). `prop.text` truthy and `trim().length < 8` → refuse (an empty string `""` is *not* caught) |
| RLS | `withRLS(currentUser.id)` |
| Query | `UPDATE props SET <prop> WHERE id = $id`. Row count is **not** checked |
| Errors | `UNAUTHORIZED` — "You must be logged in to update propositions"; `VALIDATION_ERROR` — "The kind of a proposition cannot be changed"; `VALIDATION_ERROR` — "Proposition text must be at least 8 characters long" with `validationErrors: { text: ["Text is too short"] }`; `DATABASE_ERROR` — "Failed to update proposition" (includes an empty SET, and a WITH CHECK violation) |
| Side effects | None (no revalidation) |
| Returns | `void` — also when nothing was updated (unknown id, or caller not allowed) |
| Tests | `A/props.test.ts:921-1014`; `T/user-actions-rls…:344, :462` |

#### A/deleteProp — `A/props.ts:299`

Write. Input `{ id }`. **No login check at all**: `withRLS(currentUser?.id)` → `DELETE FROM props WHERE id = $id`; row count not checked. Returns `void` success whenever the statement does not raise (including nothing deleted, anonymous caller). `DATABASE_ERROR` — "Failed to delete prop" on exception (e.g. FK from forecasts/resolutions if those do not cascade — see the schema inventory). No side effects. No web caller. Tests: `A/props.test.ts:1423-1460`, `T/user-actions-rls…:344, :462`.

### 2.4 Prop options

Table `prop_options(id, prop_id, text, position)`; unique `(prop_id, position)`, unique `(prop_id, text)` **deferred to commit**. View `v_prop_options(option_id, prop_id, option_text, position, outcome)`.
RLS: SELECT follows prop visibility; ALL (write) = owner of the personal prop, competition admin, site admin (`M/1788220800000…:180-203`).

#### A/updatePropOptions — `A/prop-options.ts:24`

| | |
|---|---|
| R/W | Write (rename only) |
| Input | `{ propId: number, options: { id: number, text: string }[] }` |
| Auth | Signed in; then RLS |
| Validation | `validateOptionLabels(texts)` (§3.2) before any query |
| RLS | `withRLSAction(currentUser.id)` |
| Logic | Load `prop_options.id WHERE prop_id`; none → NOT_FOUND. Sorted existing ids must equal sorted given ids exactly (no add, no remove, no duplicates). For each option: `UPDATE prop_options SET text = trim(text) WHERE id AND prop_id`; if zero rows updated → NOT_FOUND (visible but not writable). Because uniqueness is deferred, swapping/rotating labels in one call works |
| Errors | `UNAUTHORIZED` — "You must be logged in to edit propositions"; `VALIDATION_ERROR` — "Please fix the validation errors" with `validationErrors: { options: [...] }`; `NOT_FOUND` — "Proposition not found or has no options"; `VALIDATION_ERROR` — "Options cannot be added or removed; only their labels can change"; `NOT_FOUND` — "Proposition not found or you cannot edit it"; `VALIDATION_ERROR` — "Options must be unique" — commit-time violation of `prop_options_prop_text_unique` (matched by constraint name in the exception message); `DATABASE_ERROR` — "Failed to update options" |
| Side effects | `revalidatePath("/competitions")` |
| Returns | `void` |
| Tests | `A/prop-options.test.ts` ("renames the labels in place, trimmed, leaving ids and positions alone", "swaps two labels in one call", "rotates three labels in one call", "refuses to remove an option…", "refuses to add an option that does not belong to the prop", "defers (prop_id, text) uniqueness to commit"); `T/choice-props-rls…:188` |

#### lib/attach-options.ts `attachOptions` — `:12` (helper used by 5 operations)

Input: transaction, rows with `prop_id` and `prop_kind`, `userId: number|null`. For the distinct choice-kind prop ids (none → empty map, no queries), three queries in parallel: (1) `v_prop_options SELECT * WHERE prop_id IN (…) ORDER BY prop_id, position`; (2) `forecast_options SELECT option_id, AVG(probability) WHERE prop_id IN (…) GROUP BY option_id` — the community average over **forecasts visible under RLS**; (3) if `userId`: `forecast_options JOIN forecasts … WHERE prop_id IN (…) AND forecasts.user_id = userId`. Output `Map<prop_id, PropOptionSummary[]>` with `{option_id, text, position, outcome (bool\|null), user_forecast (number\|null), community_average (number\|null)}`, in position order. Binary props get no entry. Tests `lib/attach-options.test.ts`.

### 2.5 Forecasts

Tables: `forecasts(id, prop_id, user_id, forecast double|null, …)` unique `(prop_id, user_id)`; `forecast_options(forecast_id, prop_id, option_id, probability CHECK 0..1)`. Trigger `enforce_forecast_kind`: binary props need a non-null `forecast`, choice props a null one.
RLS (`M/1788307200000…:139-205`, `M/1769364811701…:337-347`): SELECT = own forecast, or forecast on a prop you can see (own personal / ownerless-public / member), or site admin. INSERT = `user_id = current user` AND prop is own personal / ownerless-public / member's competition. UPDATE = own only. Plus `admin_all_access` (FOR ALL) for site admins — a site admin can insert/update/delete any forecast row for any user. `forecast_options`: write = owner of the header forecast or site admin.
View `v_forecasts`: one row per forecast with user, prop, category, competition, resolution columns and `score` (§3.3).

#### A/getForecasts — `A/forecasts.ts:40`

| | |
|---|---|
| R/W | Read |
| Input | `{ userId?: number, competitionId?: number\|null, propId?: number, resolution?: (boolean\|null)[], sort?: { expr, modifiers? } }` |
| Auth | None; RLS decides |
| RLS | `withRLS(currentUser?.id)` |
| Query | `v_forecasts SELECT *` with optional filters: `user_id = `; `competition_id = n` or `competition_id IS NULL` when `null` (undefined = no filter); `prop_id = `; `resolution`: `resolution IN (non-null values) OR resolution IS NULL (if the array contains null)` — an empty array matches nothing; optional `ORDER BY sort.expr sort.modifiers` (arbitrary column expression from the caller; no default order) |
| Note | The `resolution` filter is on the boolean header column, so resolved **choice** props and **voided** props count as `null` ("unresolved") here |
| Errors | `DATABASE_ERROR` — "Failed to retrieve forecasts" |
| Returns | `VForecast[]` (all columns of the view, incl. `score`) |
| Web callers | calibration page, both prop pages, admin forecast-progress, competition forecast-stats |

#### A/createForecast — `A/forecasts.ts:122`

| | |
|---|---|
| R/W | Write (binary props only) |
| Input | `{ forecast: NewForecast }` = `{ prop_id: number, user_id: number, forecast: number\|null }` (+ any insertable column). `user_id` comes from the **client**. No range check on `forecast` in code |
| Auth | No explicit check. `create_forecasts` policy requires `user_id =` session user and a forecastable prop; site admins bypass via `admin_all_access` |
| RLS | `withRLSAction(currentUser?.id)` |
| Logic | `v_props SELECT prop_kind, competition_forecasts_close_date WHERE prop_id`. If a close date exists and `closeDate <= now` → refuse. If prop found and kind is a choice kind → refuse. If the prop is not found/visible, both checks are skipped and the insert proceeds (and fails in the DB). `INSERT forecasts (<forecast>) RETURNING id` |
| Errors | `VALIDATION_ERROR` — "Cannot create forecasts past the due date"; `VALIDATION_ERROR` — "Use the per-option form for this proposition"; `DATABASE_ERROR` — "Failed to create forecast" — everything else: anonymous, someone else's `user_id`, prop the caller may not forecast, duplicate `(prop_id, user_id)`, null/out-of-range value, unknown prop |
| Not checked | `forecasts_open_date`; whether the prop is already resolved or voided |
| Side effects | `revalidatePath("/competitions")` |
| Returns | new forecast `id: number` |
| Tests | `A/forecasts.unit.test.ts:42-173`; `A/forecasts.test.ts:514, :538`; `T/user-actions-rls…:154, :208, :266, :323` |

#### A/updateForecast — `A/forecasts.ts:207`

| | |
|---|---|
| R/W | Write (binary props only) |
| Input | `{ id: number, forecast: ForecastUpdate }` — the object must have **exactly one key, `forecast`** |
| Auth | No explicit login check; `update_own_forecasts` policy (or site admin) |
| RLS | `withRLSAction(currentUser?.id)` |
| Logic | Shape check first (before any DB access). `v_forecasts SELECT prop_kind, competition_forecasts_close_date WHERE forecast_id = $id` — not visible/absent → refuse. `closeDate <= now` → refuse. Choice kind → refuse. `UPDATE forecasts SET forecast = $v WHERE id = $id`; row count **not** checked |
| Errors | `UNAUTHORIZED` — "Unauthorized" — payload keys ≠ exactly `["forecast"]` (including `{}`); `VALIDATION_ERROR` — "Forecast not found" (note the code, not NOT_FOUND); `VALIDATION_ERROR` — "Cannot update forecasts past the due date"; `VALIDATION_ERROR` — "Use the per-option form for this proposition"; `DATABASE_ERROR` — "Failed to update forecast" |
| Quirk | A caller who can *see* someone else's forecast (any forecast on a visible prop) gets `success` and nothing changes |
| Side effects | `revalidatePath("/competitions")` |
| Returns | `void` |
| Tests | `A/forecasts.unit.test.ts:175-344` |

#### A/saveChoiceForecast — `A/forecasts.ts:319`

| | |
|---|---|
| R/W | Write (choice props only; upsert) |
| Input | `{ propId: number, probabilities: { optionId: number, probability: number }[] }` |
| Auth | Signed in; always forecasts as the caller |
| RLS | `withRLSAction(currentUser.id)` |
| Logic | `v_props SELECT prop_kind, competition_forecasts_close_date WHERE prop_id` → not found/visible → NOT_FOUND. Binary kind → refuse. `closeDate <= now` → refuse. Load `prop_options.id`; `validateChoiceForecast(kind, optionIds, probabilities)` (§3.2) → errors joined with `"; "`. Then: `INSERT forecasts (prop_id, user_id = caller, forecast = NULL) ON CONFLICT (prop_id, user_id) DO UPDATE SET forecast = NULL RETURNING id` (the no-op update bumps `updated_at` via trigger); `DELETE FROM forecast_options WHERE forecast_id = id`; `INSERT forecast_options (forecast_id, prop_id, option_id, probability)` one per option. All in one transaction — a failed save leaves the previous forecast intact |
| Errors | `UNAUTHORIZED` — "You must be logged in to forecast"; `NOT_FOUND` — "Proposition not found"; `VALIDATION_ERROR` — "This is a yes/no proposition; submit a single probability instead"; `VALIDATION_ERROR` — "Cannot save forecasts past the due date"; `VALIDATION_ERROR` — validator messages joined by "; " (e.g. "Probabilities for a pick-one prop must sum to 100%", "Missing probability for option 12"); `DATABASE_ERROR` — "Failed to save forecast" |
| Side effects | `revalidatePath("/competitions")` |
| Returns | forecast header `id: number` |
| Tests | `A/forecasts.unit.test.ts:346-615`; `A/forecasts.test.ts:305-557` ("writes one row per option, then replaces them on a re-save", "does not hold any_of probabilities to a sum of 1", "rejects a forecast that misses one of the prop's options, writing nothing", "rejects a save once the competition's close date has passed"); `T/choice-props-rls…:256, :364` |

#### A/getUnforecastedProps — `A/forecasts.ts:444`

Read. Input `{ competitionId: number, userId: number }` (any user id). No auth. `withRLS(currentUser?.id)`: `v_props SELECT * WHERE competition_id = $c AND resolution_voided IS NOT TRUE AND NOT EXISTS (SELECT id FROM forecasts WHERE user_id = $u AND forecasts.prop_id = v_props.prop_id)`. No ordering. A header row counts as "forecasted" for choice props. Voided props are owed by nobody. Error: `DATABASE_ERROR` — "Failed to retrieve unforecasted props". Returns `VProp[]`. Tests `A/forecasts.test.ts:559-599` ("does not count a voided prop as owed"). Web caller: admin forecast-progress (once per user).

#### A/getPropsWithUserForecasts — `A/forecasts.ts:507`

| | |
|---|---|
| R/W | Read |
| Input | `{ userId: number, competitionId: number\|null }` (any user id) |
| Auth | None; RLS |
| RLS | `withRLS(currentUser?.id)` |
| Query | `v_props LEFT JOIN forecasts ON forecasts.prop_id = v_props.prop_id AND forecasts.user_id = $userId LEFT JOIN (SELECT prop_id, AVG(forecast) AS avg_forecast FROM forecasts GROUP BY prop_id) community_stats ON …`, selecting all `v_props` columns + `forecasts.forecast AS user_forecast`, `forecasts.id AS user_forecast_id`, `community_stats.avg_forecast AS community_average`. If `competitionId === null`: `WHERE v_props.competition_id IS NULL AND v_props.prop_user_id = $userId` (the user's personal props only — explicitly not left to RLS, see comment :548-550). Else `WHERE v_props.competition_id = $competitionId`. No ordering. Then `attachOptions(trx, rows, userId)` |
| Notes | `community_average` is the mean over every forecast row the caller may see under RLS, including the user's own; it is null for choice props (their header `forecast` is null) and for props with no forecasts. `user_forecast_id` non-null is the "has forecasted" test for both kinds |
| Errors | `DATABASE_ERROR` — "Failed to retrieve props with user forecasts" |
| Returns | `PropWithUserForecast[]` = `VProp & { user_forecast, user_forecast_id, community_average, options }` |
| Tests | `A/forecasts.test.ts:230-303` |
| Web callers | `/props`, competition prop lists, competition overview, open-props page, prop sheet |

#### A/getRecentlyResolvedForecasts — `A/forecasts.ts:592`

Read. Input `{ userId: number, limit?: number = 3 }` (no upper bound). No auth; `withRLS(currentUser?.id)`: `v_forecasts SELECT * WHERE user_id = $u AND resolution_id IS NOT NULL AND resolution_voided = false ORDER BY resolution_updated_at DESC LIMIT $limit`; then `attachOptions(trx, rows, userId)`. Returns `(VForecast & { options })[]`. Error: `DATABASE_ERROR` — "Failed to retrieve recently resolved forecasts". Tests `A/forecasts.test.ts:30-228` ("should return resolved choice props with their options, newest first", "leaves out voided props"). Web caller: dashboard.

### 2.6 Resolutions and voids

Tables: `resolutions(id, prop_id UNIQUE, resolution bool|null, voided bool default false, notes, user_id, …)`, `resolution_options(resolution_id, prop_id, option_id, outcome)` (cascade-deleted with the header). CHECK `resolutions_voided_has_no_value`: `NOT voided OR resolution IS NULL`. Kind trigger: when not voided, binary ⇔ `resolution IS NOT NULL`. Deferred constraint trigger: a voided resolution has no option rows at commit.
RLS (`M/1795095727135…:30-99`): write = owner of the personal prop (`props.user_id`), admin of the prop's competition, or site admin. SELECT = own resolution rows; resolutions of ownerless-public props; members of the prop's competition; site admin.

#### C/resolveRefusal — `lib/core/props.ts:282`

Helper (exported, not a server action). Input: transaction, `user`, `{prop_id?, prop_user_id, competition_id}`, `verb: "resolve" | "unresolve"`. Loads the caller's membership role in the prop's competition (skipped when `competition_id` is null) and returns `null` if `canResolveProp` (§3.8) allows, else `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a site admin can {verb} it" (also logs a warning). Exists because a refused insert would otherwise surface as a database error and a refused delete as a silent success.

#### C/resolveProp — `lib/core/props.ts:335`

| | |
|---|---|
| R/W | Write |
| Input | `currentUser: VUser`; `{ propId: number, resolution?: boolean, outcomes?: { optionId: number, outcome: boolean }[], voided?: boolean = false, notes?: string, overwrite?: boolean = false }` |
| Order of checks | (0) `typeof voided !== "boolean"` → `VALIDATION_ERROR` — "voided must be true or false" (before any DB access). Then inside `withRLSAction(currentUser.id)`: (1) `v_props SELECT prop_id, prop_kind, prop_user_id, competition_id WHERE prop_id` — absent or invisible → `NOT_FOUND` — "Proposition not found". (2) `resolveRefusal(..., "resolve")`. (3) Shape: `voided && (resolution !== undefined \|\| outcomes !== undefined)` → `VALIDATION_ERROR` — "A void carries no resolution or outcomes"; not voided, binary, and (`resolution === undefined` or `outcomes !== undefined`) → `VALIDATION_ERROR` — "Yes/no propositions resolve with a single true/false"; not voided, choice, and (`outcomes === undefined` or `resolution !== undefined`) → `VALIDATION_ERROR` — "Choice propositions resolve with an outcome per option". (4) Choice and not voided: load `prop_options.id`; `validateChoiceOutcomes(kind, ids, outcomes)` (§3.2) → `VALIDATION_ERROR` — messages joined with "; ". (5) Existing resolution row and `!overwrite` → `VALIDATION_ERROR` — "Proposition {propId} already has a resolution" (a void counts as existing) |
| Write | `headerValue` = `null` for choice or void, else `resolution`. **Existing row** (overwrite): `switched = existing.voided !== voided`; `UPDATE resolutions SET resolution = headerValue, voided = $voided, notes = (switched ? (notes ?? null) : notes), [user_id = caller if switched] WHERE prop_id RETURNING id`. So: when *not* switching between void and answer, omitted `notes` keeps the old notes and `user_id` keeps the original resolver; when switching, old notes are dropped unless new ones are supplied and `user_id` becomes the caller. **No row**: `INSERT resolutions (prop_id, resolution = headerValue, voided, user_id = caller, notes)`. Then, for a choice prop: `DELETE FROM resolution_options WHERE resolution_id` (always), and if not voided `INSERT resolution_options (resolution_id, prop_id, option_id, outcome)` one per outcome |
| Errors (other) | `DATABASE_ERROR` — "Failed to resolve prop" |
| Not checked | Deadlines — a prop may be resolved or voided while still open for forecasts |
| Side effects | None beyond logs (no revalidation, no notification) |
| Returns | `void` |
| Tests | `A/props.test.ts:1016-1403`; `A/props.container.test.ts:151-706` ("overwrites a binary resolution in place rather than adding a second one", "replaces the outcome rows when overwriting with a different winner", "accepts an any_of prop resolved with every option false", "voids a resolved one_of prop and clears its outcomes", "un-voids …", "refuses voided together with a resolution or outcomes", "refuses to void an already-resolved prop without overwrite", "a void made over an answer drops the answer's notes and names who voided it", "an answer made over a void drops the void's reason", "refuses a voided flag that is not a boolean and leaves the outcomes"); `T/user-actions-rls…:882-1090`; `T/choice-props-rls…:431, :882`; `T/voided-props-schema…` |

#### A/resolveProp — `A/props.ts:47`

Write. Same input object. Not signed in → `UNAUTHORIZED` — "You must be logged in to resolve propositions". Delegates to the core. Web caller: `components/dialogs/resolution-dialog.tsx`.

#### A/unresolveProp — `A/props.ts:68`

| | |
|---|---|
| R/W | Write |
| Input | `{ propId: number }` |
| Auth | Signed in + `resolveRefusal(..., "unresolve")` |
| RLS | `withRLSAction(currentUser.id)` |
| Logic | `v_props SELECT prop_id, prop_user_id, competition_id WHERE prop_id`; then `DELETE FROM resolutions WHERE prop_id` (option rows cascade); zero rows → NOT_FOUND |
| Errors | `UNAUTHORIZED` — "You must be logged in to unresolve propositions"; `NOT_FOUND` — "Proposition not found"; `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a site admin can unresolve it"; `NOT_FOUND` — "Proposition {propId} has no resolution"; `DATABASE_ERROR` — "Failed to unresolve prop" |
| Side effects | None |
| Returns | `void`. Works identically for answers and voids |
| Tests | `A/props.container.test.ts:420`; `T/user-actions-rls…:1005, :1038` |

#### A/deleteResolution — `A/props.ts:230`

Write. Input `{ id: number }` (resolution id). Signed in; `withRLSAction`: `resolutions JOIN props SELECT props.id, props.user_id, props.competition_id WHERE resolutions.id` (base tables, not the view); absent/invisible → `NOT_FOUND` — "Resolution not found"; `resolveRefusal(..., "unresolve")`; `DELETE FROM resolutions WHERE id`; zero rows → `NOT_FOUND` — "Resolution not found". Other errors: `UNAUTHORIZED` — "You must be logged in to delete resolutions"; `UNAUTHORIZED` — "Only the prop's owner, a competition admin or a site admin can unresolve it" (verb is "unresolve" here too); `DATABASE_ERROR` — "Failed to delete resolution". No side effects. No web caller. Tests `A/props.test.ts:1462`, `T/user-actions-rls…:1020`.

### 2.7 Categories

#### C/listCategories — `lib/core/categories.ts:17`

Read. Input `caller` (only logged). **No RLS, bare `db`**: `categories SELECT *` (no ordering). Returns `Category[]` (`id, name, created_at, updated_at`). Error `DATABASE_ERROR` — "Failed to fetch categories". There are no category write operations anywhere in the app. Tests `T/core-reads…:267`.

#### A/getCategories — `A/categories.ts:12`

Read. Not signed in → `UNAUTHORIZED` — "You must be logged in to view categories". Else `listCategories`. Tests `A/categories.test.ts`.

### 2.8 Users and site administration

`users(id, name, email, is_admin, deactivated_at, idp_user_id UNIQUE, username, picture_url, created_at, updated_at)`; `v_users` exposes the same columns. **No RLS on `users`**; every query here uses the bare `db` handle, so the in-code checks are the only gate.

#### A/getUsers — `A/users.ts:21`

Read. Input `{ sort?: { expr, modifiers? } } = {}` (arbitrary order-by expression on `v_users`). Site admin only: `UNAUTHORIZED` — "Only admins can view users" (anonymous too). `v_users SELECT *` with optional order, no limit. Returns `VUser[]` including `email`, `idp_user_id`, `is_admin`, `deactivated_at`. Error `DATABASE_ERROR` — "Failed to fetch users". Tests `A/users.container.test.ts:63-153`.

#### A/getUserById — `A/users.ts:70`

Read. Input `id: number`. Site admin only: `UNAUTHORIZED` — "Only admins can view user details" — even when a non-admin asks about themselves. `v_users SELECT * WHERE id`. Returns `VUser | undefined` — a missing user is `success` with `data: undefined`. Error `DATABASE_ERROR` — "Failed to fetch user details". Tests :155-215.

#### A/setUserActive — `A/users.ts:130`

| | |
|---|---|
| R/W | Write |
| Input | `{ userId: number, active: boolean }` |
| Auth | Signed in, then site admin (two distinct messages) |
| Logic | `UPDATE users SET deactivated_at = (active ? NULL : now(app clock)) WHERE id` (no RLS, row count not checked); `revalidatePath("/admin/users")`; then re-read through `getUserById(userId)` and return its data |
| Errors | `UNAUTHORIZED` — "You must be logged in to modify user status"; `UNAUTHORIZED` — "Only admins can modify user status"; `DATABASE_ERROR` — "Failed to update user status"; plus whatever `getUserById` returns |
| Effects of deactivation elsewhere | Deactivated users cannot authenticate (`lib/get-user.ts:174`), cannot be impersonated, are excluded from eligible members, announcements and new-prop mail; memberships and forecasts are kept |
| Returns | `VUser` (or `undefined` for an unknown id — SURPRISE :328). An admin may deactivate themselves (:250) |
| Tests | :217-343 |

#### A/updateUser — `A/users.ts:203`

| | |
|---|---|
| R/W | Write |
| Input | `{ id: number, user: UserUpdate }` |
| Auth | Caller must be the user: `currentUser.id === id`. Site admins get no exception |
| Validation | Every key must be `name` or `email`; otherwise the whole update is refused. No format/emptiness validation |
| Query | `UPDATE users SET <user> WHERE id` (bare `db`) |
| Errors | `UNAUTHORIZED` — "You can only update your own profile" (also for anonymous); `VALIDATION_ERROR` — "You cannot update the following fields: a, b" (keys joined with ", " in payload order); `VALIDATION_ERROR` — "A user with this email already exists" — exception message contains "duplicate"; `DATABASE_ERROR` — "Failed to update user" — including an empty object (SURPRISE :518) |
| Side effects | None. Note `syncUserFromIdp` overwrites `email` (always) and `name` (when the IdP supplies one) on every login |
| Returns | `void` |
| Tests | :345-537; SURPRISE :411, :518; "refuses a mixed update as a whole" :472 (message "You cannot update the following fields: idp_user_id, is_admin") |
| Web callers | none found |

#### A/getUserByIdpUserId — `A/identity-login-flag.ts:11`

Read. Input `idpUserId: string`. **No auth.** `v_users SELECT * WHERE idp_user_id`. Returns `VUser | null` directly (not a `ServerActionResult`); `null` on error. Caller: `app/oauth/callback/route.ts`.

#### A/createUserFromIdp — `A/identity-login-flag.ts:47`

Write. Input `{ idpUserId: string, email: string, name: string, username: string|null, pictureUrl: string|null }`. **No auth.** `INSERT users (name, email, is_admin = false, idp_user_id, username, picture_url) RETURNING id`, then re-read from `v_users`. Returns `VUser | null` (null on any error, e.g. duplicate `idp_user_id`). Logs the email at info level. Caller: OAuth callback on first login.

#### A/syncUserFromIdp — `A/identity-login-flag.ts:110`

Write. Input `userId: number`, `{ email: string, username: string|null, name: string|null, pictureUrl: string|null }`. **No auth.** `UPDATE users SET email, username, picture_url [, name if truthy] WHERE id`. Returns `boolean` (false on error). Caller: OAuth callback on every login. Tests `A/identity-login-flag.test.ts` ("should include name in update when provided", "should exclude name from update when null").

#### A/getAdminStats — `A/admin-stats.ts:15`

Read. Signed in → else `UNAUTHORIZED` — "You must be logged in to see stats"; site admin → else `UNAUTHORIZED` — "Only admins can see stats". `withRLS(admin.id, trx => loadAdminStats(trx))`. Error `DATABASE_ERROR` — "Failed to load stats". Returns `AdminStats` (§3.9). Tests `lib/admin-stats.container.test.ts`.

### 2.9 Suggested props

Table `suggested_props(id, suggester_user_id, prop, notes, status 'accepted'|'rejected'|null, decided_by, decided_at, …)`; CHECK `suggested_props_decision_check` keeps `status` and `decided_at` null together (`decided_by` is outside the invariant). View `v_suggested_props(id, prop_text, notes, created_at, user_id, user_name, user_email, status, decided_at, decided_by_name)`.
RLS: `admin_all_access` (site admin: everything); `users_insert_own`: INSERT only with `suggester_user_id = current user AND status IS NULL AND decided_by IS NULL AND decided_at IS NULL`. Non-admins cannot SELECT anything, not even their own suggestions.

#### C/listSuggestedProps — `lib/core/suggested-props.ts:19`

Read. Site admin only: `UNAUTHORIZED` — "Only admins can view suggested props". `withRLS(caller.id)`: `v_suggested_props SELECT *` (no ordering, no filter — queue and history together). Error `DATABASE_ERROR` — "Failed to retrieve suggested props". Tests `T/core-reads…:275-310`, `A/suggested-props.test.ts:44-101`.

#### A/getSuggestedProps — `A/suggested-props.ts:19`

Read. `listSuggestedProps(await getUserFromCookies())`.

#### A/getSuggestedPropById — `A/suggested-props.ts:31`

Read. Input `{ id: number }`. Site admin only: `UNAUTHORIZED` — "Only admins can view suggested props". `v_suggested_props SELECT * WHERE id`. Returns the row or `null`. Error `DATABASE_ERROR` — "Failed to retrieve the suggestion". Used to seed the new-prop form from an accepted suggestion.

#### A/createSuggestedProp — `A/suggested-props.ts:81`

| | |
|---|---|
| R/W | Write |
| Input | `{ prop: string, notes: string\|null }` |
| Auth | Signed in |
| Validation | `checkSuggestion` (`lib/suggested-prop.ts:21`): `claim = prop.trim()`; `notes = notes?.trim() \|\| null`; `claim.length < 8` → field `prop`, "Say a little more — at least 8 characters"; `claim.length > 500` → field `prop`, "Keep the claim under 500 characters"; `notes.length > 500` → field `notes`, "Keep the notes under 500 characters". First failure only. Exactly 500 is accepted |
| RLS | `withRLS(currentUser.id)` |
| Query | `INSERT suggested_props (prop = trimmed, notes = trimmed\|null, suggester_user_id = caller)` — **no RETURNING** (a RETURNING would need SELECT rights the reader lacks; issue #227) |
| Errors | `UNAUTHORIZED` — "You must be logged in"; `VALIDATION_ERROR` — the check's message as `error`, and `validationErrors: { [field]: [message] }`; `DATABASE_ERROR` — "Failed to create suggested prop" |
| Side effects | `revalidatePath("/admin/suggested-props")` |
| Returns | `void` |
| Tests | `A/suggested-props.test.ts:103-185`; `T/suggested-props-schema…:263-362`; `T/user-actions-rls…:721` |

#### A/setSuggestedPropStatus — `A/suggested-props.ts:142`

| | |
|---|---|
| R/W | Write |
| Input | `{ id: number, status: "accepted"\|"rejected"\|null }` (not validated at runtime; the CHECK rejects anything else → DATABASE_ERROR) |
| Auth | Site admin |
| RLS | `withRLS(currentUser.id)` |
| Query | `UPDATE suggested_props SET status, decided_by = (status === null ? NULL : caller.id), decided_at = (status === null ? NULL : now(app clock)) WHERE id`. Row count not checked; any transition is allowed (accepted→rejected, re-accept, reopen), each stamping the latest decider |
| Errors | `UNAUTHORIZED` — "Only admins can review suggested props"; `DATABASE_ERROR` — "Failed to update the suggestion" |
| Side effects | `revalidatePath("/admin/suggested-props")`. Accepting does **not** create a prop; the UI then offers the new-prop form seeded via `getSuggestedPropById` |
| Returns | `void` |
| Tests | `A/suggested-props.test.ts:187-283` ("should take the decider from the session, not the request", "should clear the whole decision when reopening"); `T/suggested-props-review…` |

### 2.10 Feature flags

Table `feature_flags(id, name, user_id|null, enabled)`; `user_id IS NULL` is the blanket row. View `v_feature_flags` adds `user_name, user_email, user_is_admin`. No RLS. Known flag name in code: `"personal-props"`.

#### C/featureEnabled — `lib/core/feature-flags.ts:11`

Read. Input `userId: number, featureName: string`. Bare `db`: `feature_flags SELECT enabled WHERE name = $n AND (user_id = $u OR user_id IS NULL) ORDER BY user_id NULLS LAST` take first. User-specific row beats the blanket row; no row → `false`. Returns `boolean`; **throws** on DB error. Tests `T/core-reads…:79-97`.

#### A/hasFeatureEnabled — `A/feature_flags.ts:16`

Read. Input `{ featureName: string, userId: number }`. Caller must be that user (`currentUser.id === userId`; no admin exception): `UNAUTHORIZED` — "Unauthorized". Returns `boolean`. Error `DATABASE_ERROR` — "Failed to check feature flag". Also served by `GET /api/feature-flags/[featureName]` which returns bare JSON `true|false` (false for anonymous or on any failure).

#### A/getFeatureFlags — `A/feature_flags.ts:53`

Read. Site admin only: `UNAUTHORIZED` — "Only admins can get all feature flags". `v_feature_flags SELECT *` (no order). Error `DATABASE_ERROR` — "Failed to retrieve feature flags".

#### A/createFeatureFlag — `A/feature_flags.ts:101`

Write. Input `{ featureFlag: NewFeatureFlag }` = `{ name: string, user_id: number|null, enabled: boolean }` (unvalidated, inserted as given). Site admin only: `UNAUTHORIZED` — "Only admins can create feature flags". `INSERT … RETURNING id`. Returns the id. Error `DATABASE_ERROR` — "Failed to create feature flag" (including any uniqueness violation). Side effect `revalidatePath("/admin/feature-flags")`.

#### A/updateFeatureFlag — `A/feature_flags.ts:153`

Write. Input `{ id: number, enabled: boolean }`. Site admin only: `UNAUTHORIZED` — "Only admins can update feature flags". `UPDATE feature_flags SET enabled WHERE id` (row count unchecked: unknown id → success). Error `DATABASE_ERROR` — "Failed to update feature flag". Side effect `revalidatePath("/admin/feature-flags")`. There is no delete operation for flags.

### 2.11 Notification preferences

Registry `lib/notifications/types.ts:32-60`:

| type (= Pub/Sub `event_type`) | optional | default | label | description |
|---|---|---|---|---|
| `competition.member_added` | yes | on | "Added to a competition" | "When someone adds you to a private competition." |
| `competition.prop_added` | yes | on | "New props" | "When a prop is added to an open competition of yours." |
| `admin.announcement` | yes | on | "Announcements" | "Occasional messages to everyone on Haruspex, like the yearly call for prop ideas." |
| `admin.manual_email` | no | — | — | — |

Table `notification_preferences(user_id, notification_type, enabled)` PK `(user_id, notification_type)`; a row exists only where the reader has chosen. RLS: SELECT all rows for everyone (`USING (true)`, so an author's send can respect other readers' choices); write only own rows.
`notificationEnabled(type)` (`lib/notifications/preferences.ts:30`) is the SQL fragment `coalesce((select enabled from notification_preferences where user_id = users.id and notification_type = $type), $default)` used in every recipient query.

#### A/getNotificationPreferences — `A/notification-preferences.ts:23`

Read. Signed in: else `UNAUTHORIZED` — "You must be signed in to read your notification settings". `withRLS(caller)`: `notification_preferences SELECT notification_type, enabled WHERE user_id = caller`; merge over registry defaults. Returns `Record<OptionalNotificationType, boolean>` — exactly the three optional keys. Error `DATABASE_ERROR` — "Failed to read your notification settings".

#### A/setNotificationPreference — `A/notification-preferences.ts:57`

Write. Input `{ type: string, enabled: boolean }`. Signed in: else `UNAUTHORIZED` — "You must be signed in to change your notification settings". `type` must be an optional registry type: else `VALIDATION_ERROR` — "That notification cannot be turned off" (unknown types and `admin.manual_email` alike). `withRLS(caller)`: `INSERT notification_preferences (user_id, notification_type, enabled) ON CONFLICT (user_id, notification_type) DO UPDATE SET enabled, updated_at = now()`. The row is written even when it equals the default. Error `DATABASE_ERROR` — "Failed to save your notification setting". No revalidation. Returns `void`. Tests `A/notification-preferences.test.ts`, `lib/notifications/preferences.container.test.ts`.

### 2.12 Scores (the leaderboard feed)

#### A/getCompetitionScores — `A/competition-scores.ts:58`

| | |
|---|---|
| R/W | Read |
| Input | `{ competitionId: number, excludeIncomplete?: boolean = false }` |
| Auth | Signed in: else `UNAUTHORIZED` — "You must be logged in to view competition scores" |
| RLS | `withRLS(currentUser.id)` — a non-member of a private competition simply gets empty results |
| Queries | (1) overall: `v_forecasts SELECT user_id, user_name, AVG(score) WHERE competition_id = $c AND score IS NOT NULL GROUP BY user_id, user_name`. (2) per category: same plus `category_id IS NOT NULL`, grouped by `user_id, user_name, category_id`. (3) `totalProps = COUNT(*) FROM v_props WHERE competition_id = $c AND resolution_voided IS NOT TRUE` (all non-voided props, resolved or not). (4) per user `COUNT(DISTINCT prop_id) FROM v_forecasts WHERE competition_id = $c AND resolution_voided IS NOT TRUE GROUP BY user_id` |
| Derivation | `completeUserIds` = users whose count `>= totalProps`. `incompleteUserIds` = users present in (1) that are not complete (users with forecasts but no scored forecast never appear). If `excludeIncomplete`, both score arrays are filtered to complete users; `incompleteUserIds` is returned unfiltered either way |
| Errors | `DATABASE_ERROR` — "Failed to retrieve competition scores" |
| Returns | `{ overallScores: {userId, userName, score}[], categoryScores: {userId, userName, categoryId, score}[], incompleteUserIds: number[] }`. Arrays are in database group order (unsorted); `score` is the mean per-prop score (lower is better). An unknown competition id is a success with three empty arrays |
| Tests | `A/competition-scores.test.ts` ("should calculate Brier scores correctly", "should exclude users who haven't forecasted all props when excludeIncomplete is true", "scores a choice prop once per prop…", "counts a forecaster who skipped only the voided prop as complete", "does not let a forecast on the voided prop cover a real gap", "leaves the voided prop out of the average", and :470 — named "should return error for non-existent competition" but asserts success with empty arrays) |

#### A/getUserScoreBreakdown — `A/competition-scores.ts:208`

| | |
|---|---|
| R/W | Read |
| Input | `{ competitionId: number, userId: number }` (any user) |
| Auth | Signed in: else `UNAUTHORIZED` — "You must be logged in to view user scores" |
| RLS | `withRLS(currentUser.id)` |
| Queries | Overall `AVG(score)` for that user (as above, plus `user_id = $u`); none → NOT_FOUND. Category averages (as above). Per-forecast rows: `v_forecasts SELECT forecast_id, prop_id, prop_text, prop_kind, category_id, category_name, forecast, resolution, score WHERE competition_id AND user_id AND score IS NOT NULL ORDER BY category_id ASC, prop_id ASC`. `attachOptions(trx, rows, userId)` |
| Errors | `NOT_FOUND` — "User not found or has no scores for this competition"; `DATABASE_ERROR` — "Failed to retrieve user score breakdown" |
| Returns | `{ userId, userName, overallScore, categoryScores: […], forecastScores: { forecastId, propId, propText, categoryId, categoryName, kind, forecast (number\|null), resolution (bool\|null), score, options: { text, userForecast (default 0), outcome (default false) }[] }[] }` — only scored (resolved, non-voided) forecasts appear |
| Tests | `A/competition-scores.test.ts:374` |

### 2.13 Announcements and manual email

Limits (`lib/manual-email.ts`, `lib/announcement.ts`): `SUBJECT_MAX_LENGTH = 200`, `BODY_MAX_LENGTH = 10_000`, `BUTTON_LABEL_MAX_LENGTH = 60`, `BUTTON_LINK_MAX_LENGTH = 2_000`. Bodies are markdown rendered by comms.

#### A/getAnnouncementAudienceSize — `A/admin-announcement.ts:55`

Read. Gate `requireAdmin` (:22): not signed in → `UNAUTHORIZED` — "You must be logged in to send announcements"; not site admin → `UNAUTHORIZED` — "Only admins can send announcements". `withRLS(admin.id)`: `resolveAnnouncementAudience` (`lib/notifications/announcement.ts:22`): `users SELECT id, email, name WHERE deactivated_at IS NULL AND email != '' AND <admin.announcement enabled, default true> ORDER BY id`. Returns the count. Error `DATABASE_ERROR` — "Failed to count recipients".

#### A/sendAnnouncement — `A/admin-announcement.ts:90`

| | |
|---|---|
| R/W | Write (publishes mail events; no DB write) |
| Input | `{ subject: string, body: string, buttonLabel?: string, buttonLink?: string, test: boolean }` |
| Auth | Same gate as above |
| Validation | `validateAnnouncement(input, APP_BASE_URL ?? "")` (`lib/announcement.ts:60`), all values trimmed first: empty subject or body → "Subject and body are both required"; subject > 200 → "Subject must be 200 characters or fewer"; body > 10000 → "Body must be 10000 characters or fewer"; neither label nor link → no button; exactly one of them → "A button needs both a label and a link, or neither"; label > 60 → "Button label must be 60 characters or fewer"; link > 2000 → "Button link must be 2000 characters or fewer"; link not resolvable → "Button link must be a path like /props/suggest or an https:// URL". Link resolution (`resolveButtonLink`, :38): starts with `/` but not `//` → `{base without trailing slashes}{link}`; else must parse as a URL with protocol `https:` (normalised by `URL.toString()`); anything else → invalid. All → `VALIDATION_ERROR` |
| Recipients | `test: true` → the admin alone, regardless of their own preference (blank admin email → `VALIDATION_ERROR` — "You have no email address on file to send a test to"). Else the audience query above (sender included) |
| Publish | One `admin.announcement` event per recipient via `publishAnnouncement` (`lib/notifications/announcement.ts:46`), `Promise.allSettled`: `{source: "haruspex", timestamp, correlation_id: <one UUID for the whole send>, notify: [{email, name, unsubscribe_url, unsubscribe_post_url}], notify_link: button url\|undefined, manage_link: "{APP_BASE_URL}/account", data: {subject, body, button_label}}`. A failed publish is counted and logged, not fatal |
| Errors | The two gate errors; the validation messages; `UNKNOWN_ERROR` — "Failed to queue the announcement" — at least one recipient and zero queued; `UNKNOWN_ERROR` — "Failed to send the announcement" — exception |
| Returns | `{ queued: number, failed: number }` ("queued", not delivered; zero recipients is a success with 0/0) |
| Tests | `A/admin-announcement.test.ts`; `lib/announcement.test.ts`; `lib/notifications/announcement.container.test.ts` |

#### A/sendManualEmail — `A/admin-email.ts:33`

| | |
|---|---|
| R/W | Write (publishes one mail event; no DB write) |
| Input | `{ userId: number, subject: string, body: string }` |
| Auth | Signed in → else `UNAUTHORIZED` — "You must be logged in to send email"; site admin → else `UNAUTHORIZED` — "Only admins can send email" |
| Validation (after trim) | either empty → `VALIDATION_ERROR` — "Subject and body are both required"; subject > 200 → "Subject must be 200 characters or fewer"; body > 10000 → "Body must be 10000 characters or fewer" |
| Query | bare `db`: `v_users SELECT name, email WHERE id` (deactivated users are **not** excluded) |
| Errors (more) | `NOT_FOUND` — "User not found"; `VALIDATION_ERROR` — "That user has no email address on file" (blank email); `UNKNOWN_ERROR` — "Failed to send email" — publish threw |
| Publish | Awaited: `{event_type: "admin.manual_email", source: "haruspex", timestamp, correlation_id: UUID, notify: [{email, name}], data: {subject, body}}` — no unsubscribe links, no manage link (cannot be turned off) |
| Returns | `{ email: string }` (the address it was queued for). Subject/body are never logged |
| Tests | `A/admin-email.test.ts` |

### 2.14 Operations outside `lib/db_actions` and `lib/core` (for completeness)

| Operation | Where | What |
|---|---|---|
| Record active day | `lib/active-days.ts:33`, called from `getUserFromCookies` via `after()` | For the **real** user (not the impersonated one): once per user per UTC day per process, `INSERT user_active_days (user_id, day 'YYYY-MM-DD') ON CONFLICT DO NOTHING` under `withRLS(userId)`. Never rejects; on failure forgets the in-memory mark so a later request retries |
| Unsubscribe (act) | `app/api/unsubscribe/route.ts:23` | `POST ?t=<token>`: token = `userId:type:hmacSHA256hex` (no expiry; type must be optional). Invalid → 400 text "This unsubscribe link is not valid.". `enabled` = query `enabled === "true"`, else form field, else `false`. `setPreference` under `withRLS(userId)`. `Accept: text/html` → 303 to `{APP_BASE_URL}/unsubscribe?t=…&done=on\|off`; else 200 text "Unsubscribed. You will not get these again." / "Turned back on."; failure → 500 "Something went wrong. Please try again." |
| Impersonation | `lib/auth/impersonation.ts:38,111` | `startImpersonation(targetUserId)`: real user must be site admin; errors (shape `{success:false,error}`, no code): "Not authenticated", "Not authorized", "User not found", "Cannot impersonate yourself", "Cannot impersonate another admin", "User is deactivated". Sets a 1-hour signed cookie `impersonate` = `userId:adminId:timestamp:hmac`; `revalidatePath("/")`. `stopImpersonation()` deletes it |
| Who am I | `GET /api/me` | Returns the full `VUser` JSON (or `null`) |
| Logout | `lib/auth/logout.ts:6` | Expires the `token` cookie |
| First login / sync | `app/oauth/callback/route.ts` | Uses `getUserByIdpUserId`, `createUserFromIdp`, `syncUserFromIdp` (§2.8) |

---

## 3. The pure rules

### 3.1 Prop status — `lib/prop-status.ts`

`PropStatus = "open" | "unresolved" | "resolved-yes" | "resolved-no" | "resolved" | "voided"`.

`getPropStatus(closeDate: Date|null, resolution: boolean|null, {currentDate = now, isResolved?, isVoided?})` (`:47`), first match wins:

1. `isVoided` → `"voided"`
2. `resolution !== null` → `"resolved-yes"` / `"resolved-no"`
3. `isResolved` → `"resolved"` (choice props: settled with a null boolean)
4. `closeDate === null` → `"open"`
5. `closeDate - currentDate <= 0` → `"unresolved"` (exactly at the deadline counts as past)
6. else `"open"`

`getPropStatusFromProp(prop)` (`:88`) picks the close date then calls the above with `isResolved = (resolution_id != null)`, `isVoided = (resolution_voided === true)`:

- `competition_is_private` truthy → `prop_forecasts_due_date ?? null`
- otherwise (public competition, or no competition: `competition_is_private` is false/null) → `competition_forecasts_close_date ?? prop_forecasts_due_date ?? null`

Remember `competition_forecasts_close_date` from the view is already `COALESCE(prop date, competition date)`. For a **personal** prop every `competition_*` field except that coalesced date is null, so its own deadline applies either way (without the fallback a personal prop would read "open" forever; `:99-104`).

`isOpenInCompetition(prop, isPrivate, now)` (`:124`): `false` if `resolution_id !== null` (answer or void, even before the deadline); else `due = isPrivate ? prop_forecasts_due_date : competition_forecasts_close_date`; open iff `due === null || due > now` (strict).

Labels (`:143`): open → "Open", unresolved → "Unresolved", resolved-yes → "Yes", resolved-no → "No", resolved → "Resolved", voided → "Voided".

MCP collapses the status (`lib/mcp/tools.ts:117`): `open` → "open"; `voided` → "voided"; `unresolved` → "closed"; `resolved-yes`/`resolved-no`/`resolved` → "resolved".

Test vectors (now = 2024-06-15T12:00:00Z, `lib/prop-status.test.ts`):

| closeDate | resolution | options | result |
|---|---|---|---|
| null | null | — | open |
| 2024-06-20T12:00Z | null | — | open |
| 2024-06-16T10:00Z | null | — | open |
| 2024-06-14T12:00Z | null | — | unresolved |
| = now | null | — | unresolved |
| 2024-06-10T12:00Z | true | — | resolved-yes |
| 2024-06-10T12:00Z | false | — | resolved-no |
| future | true | — | resolved-yes (resolution beats dates) |
| null | null | isResolved | resolved |
| null | true | isResolved | resolved-yes (boolean wins) |
| future | null | isVoided | voided |
| past | null | isVoided, isResolved | voided |
| private comp, prop due past, competition close future | null | — | unresolved (prop date used) |
| public comp, competition close future, prop due past | null | — | open (competition date used) |
| no competition, prop due past | null | — | unresolved |

### 3.2 Prop kinds and validation — `lib/prop-kind.ts`, `lib/choice-forecast.ts`

Kinds: `binary` ("Yes / No"), `one_of` ("Pick one"), `any_of` ("Any that apply"). `isChoiceKind` = one_of or any_of. Constants: `MIN_OPTIONS = 2`, `MAX_OPTIONS = 20`, `MAX_OPTION_LENGTH = 200`, `PROBABILITY_SUM_TOLERANCE = 1e-6`.

| | binary | one_of | any_of |
|---|---|---|---|
| Options | none (any option → "Yes/no propositions do not have options") | 2–20 | 2–20 |
| Forecast storage | `forecasts.forecast` number | header `forecast = NULL` + one `forecast_options` row per option | same |
| Forecast rule | no app check (DB) | every option exactly once; each p finite in [0,1]; \|Σp − 1\| ≤ 1e-6 | every option exactly once; each p finite in [0,1]; no sum rule |
| Forecast operation | `createForecast` / `updateForecast` | `saveChoiceForecast` | `saveChoiceForecast` |
| Resolution storage | `resolutions.resolution` bool | header `resolution = NULL` + one `resolution_options` row per option | same |
| Resolution rule | `resolution` required, `outcomes` forbidden | every option exactly once; exactly one `true` | every option exactly once; any number true, including none |
| Void | `voided: true`, no resolution, no outcomes — identical for all kinds |

`validateOptionLabels(labels)` (`:26`) — labels trimmed first; returns **all** applicable messages, in this order: "At least 2 options are required"; "At most 20 options are allowed"; "Options cannot be blank"; "Options must be at most 200 characters"; "Options must be unique" (exact, case-sensitive comparison after trimming).

Coverage check shared by forecasts and outcomes (`:48`), messages in order of discovery: for each given item: "Unknown option {id}" if not one of the prop's options; "Option {id} appears more than once" on repeats; then for each expected id not seen: "Missing probability for option {id}" / "Missing outcome for option {id}".

`validateChoiceForecast(kind, optionIds, probabilities)` (`:73`): coverage errors; then one "Probabilities must be between 0 and 1" if any value is non-finite, < 0 or > 1; then, only for `one_of` and only if no errors so far: "Probabilities for a pick-one prop must sum to 100%".

`validateChoiceOutcomes(kind, optionIds, outcomes)` (`:94`): coverage errors; then, only for `one_of` with no errors so far: "A pick-one prop must resolve with exactly one option true".

Vectors (`lib/choice-forecast.test.ts`): labels `["Knicks", " Spurs "]` → ok; `["Only"]` → error; 21 labels → error; `["A", "   "]` → error; `["A", "A "]` → error (duplicate after trim); `["A", "x"×201]` → error. one_of uniform 0.25×4 → ok; a sum off by floating-point drift → ok; a sum of 0.9 → error; any_of with any sum → ok; missing/unknown/duplicated option → error; p = −0.1, 1.1, NaN, Infinity → error. Outcomes: one_of with 0 or 2 trues → error; any_of with 0, some or all true → ok.

### 3.3 Scoring as the application sees it

Per-forecast score = `v_forecasts.score` (SQL, `M/1795721754183_add-voided-resolutions.ts:176-190`); lower is better, range 0–1 for every kind:

- voided resolution → `NULL`
- unresolved → `NULL`
- binary → `(outcome − p)²` with outcome 1 for true, 0 for false
- one_of → `0.5 × Σ_options (outcome_i − p_i)²`
- any_of → `(1 / k) × Σ_options (outcome_i − p_i)²`, k = number of joined option rows (`NULLIF(COUNT(*),0)` so an unresolved any_of yields NULL rather than dividing by zero)

`scoreWeight(kind, optionCount)` (`lib/prop-kind.ts:43`): binary 1, one_of 0.5, any_of 1/optionCount. TypeScript reference: `scoreBinaryForecast(p, resolution)`, `scoreChoiceForecast(kind, probabilities, outcomes)` (`lib/choice-forecast.ts:109-129`; matches options by id, throws "No outcome for option {id}" if one is missing). `T/choice-props-scoring…` pins SQL and TypeScript together.

Vectors: binary p = 0.7 → 0.09 if true, 0.49 if false. one_of uniform over 2 / 4 / 10 options with one winner → 0.25 / 0.375 / 0.45. one_of perfect → 0; all mass on a loser → 1. one_of two options (0.7, 0.3), first wins → 0.09 (equals binary). any_of 0.5 on every option → 0.25 for any count. any_of (0.9, 0.2), both true → (0.01 + 0.64) / 2 = 0.325.

Aggregates (`getCompetitionScores`): a user's competition score = arithmetic mean of their non-null scores across the competition's props (each prop counts once, whatever its kind); category score = the same restricted to one category (props with no category are in the overall mean only). Unforecasted props contribute nothing (no penalty) — that is why "incomplete" exists.

### 3.4 Leaderboard construction — `lib/leaderboard.ts:44` (+ `getCompetitionScores`)

Inputs: `overallScores: {userId, userName, score}[]`, `incompleteUserIds: number[]`, `currentUserId: number|null`, `showIncomplete: boolean`.

1. Copy and sort ascending by `score` (stable sort; the input is not mutated).
2. If `!showIncomplete`, drop users whose id is in `incompleteUserIds`.
3. Assign `rank = index + 1` over what remains — always 1..N with no gaps.
4. Add `isCurrentUser = (userId === currentUserId)` and `isIncomplete`.

Consequences: **ties are not shared** — equal scores get consecutive distinct ranks in input order (which is database group order, i.e. effectively arbitrary). The current user is hidden like anyone else when incomplete and `showIncomplete` is false. Ids in `incompleteUserIds` without a score row are ignored. "Field size" is not computed here; it is the length of the returned list (visible set).

"Incomplete" (from `getCompetitionScores`): a user who has at least one scored forecast in the competition and whose count of distinct non-voided props forecasted is less than the competition's count of non-voided props (resolved or not). A forecast on a voided prop neither helps nor hurts; skipping only a voided prop leaves you complete.

Vector (`lib/leaderboard.test.ts:3-8`): scores Avery 0.12, Jordan 0.31, Sam 0.2, Taylor 0.05 (ids 1–4, in that input order) → ranks Taylor 1, Avery 2, Sam 3, Jordan 4. With `incompleteUserIds = [4]`, `showIncomplete = false` → Avery 1, Sam 2, Jordan 3. With `[4, 2]` hidden → Avery, Sam. With `showIncomplete = true` all four listed, the incomplete ones flagged.

### 3.5 Calibration — `lib/calibration.ts`, `lib/binary-forecast.ts`

Input set (built by the calibration page from `getForecasts`): rows of `v_forecasts` that pass `isBinaryForecast` (`prop_kind === "binary" && forecast !== null`), then `toResolvedForecasts` keeps those with `resolution !== null` (so unresolved and **voided** props, and all choice props, are excluded) and maps to `{forecast, resolvedYes: resolution === true}`.

`computeCalibration(forecasts, binCount = 10)` (`:70`):

- empty → `{buckets: [], total: 0, brierScore: null}`
- for each forecast: `p = clamp(forecast, 0, 1)`; `outcome = resolvedYes ? 1 : 0`; `brierSum += (p − outcome)²`; `index = min(floor(p × binCount), binCount − 1)` (so p = 1 goes in the last bin; bins are `[i/n, (i+1)/n)`); accumulate `count`, `predictedSum`, `yesCount`
- buckets: for each non-empty bin, low → high: `{binStart: i/n, binEnd: (i+1)/n, count, meanPredicted: predictedSum/count, observedFrequency: yesCount/count}`
- `brierScore = brierSum / total`

Vectors: `[0.05 no, 0.95 yes]` → 2 buckets with `binStart` 0 and 0.9. `[0.7 yes, 0.72 yes, 0.74 yes, 0.76 no]` → one bucket, count 4, meanPredicted 0.73, observedFrequency 0.75. `[1 yes]` → bucket 0.9–1. `[1 yes, 0 no]` → brier 0. `[0.5 yes]` → brier 0.25. `[0.2 no, 0.8 yes]` with `binCount = 2` → two buckets.

### 3.6 Competition status — `lib/competition-status.ts`

`getCompetitionStatus(open, close, end, now = new Date())` (`:21`):

- any of the three dates null → `"private"`
- `now < open` → `"upcoming"`
- `now < close` → `"forecasts-open"`
- `now < end` → `"forecasts-closed"`
- else → `"ended"`

All comparisons strict `<`, so at exactly `open` the status is already `forecasts-open`, at exactly `close` it is `forecasts-closed`, at exactly `end` it is `ended`.

`schedulesByProp(c)` = any of the three dates null. `newPropAudience(c)` (`:96`) = `"members"` iff `schedulesByProp(c) && c.is_private`, else `null` (public competitions never announce a prop; the FUTURE PLAN comment at :83-95 explains why).

Season state used by admin stats and the UI stamp (`components/competition-stamp/competition-stamp.tsx:20`): upcoming → `upcoming`; forecasts-open → `open`; private → `open`; forecasts-closed → `scoring`; ended → `final`.

### 3.7 Suggested-prop lifecycle

States by `status`: `null` = pending/undecided (the initial and only state a reader can create), `"accepted"`, `"rejected"`.

- Create: any signed-in reader, text trimmed 8–500 chars, optional notes ≤ 500 (blank → null); `suggester_user_id` from the session.
- Decide: site admin sets `accepted` or `rejected`; `decided_by` = that admin, `decided_at` = now.
- Reopen: site admin sets `null`; `decided_by` and `decided_at` are cleared.
- Any state → any state is allowed; each decision overwrites the previous decider and time. There is no delete, no edit of the text, and no link from a suggestion to the prop made from it. Accepting does not create a prop.
- Readers can never read suggestions back (not even their own). Only site admins list them; MCP exposes the list as `undecided | accepted | rejected` (§5).

### 3.8 Write-access rules for props — `lib/prop-write-access.ts`

`canCreateProps({isPrivate, role, isSiteAdmin})` (`:18`) = `isPrivate ? role === "admin" : isSiteAdmin`.

| Competition | competition admin | forecaster | non-member | site admin (not a member-admin) |
|---|---|---|---|---|
| private | yes | no | no | **no** |
| public (no memberships exist; role is always null) | n/a | n/a | no | yes |

Personal props are outside this function: the owner only (`prop.user_id === caller.id`) and only with the `personal-props` flag on.

`canResolveProp({userId, ownerId, role, isSiteAdmin})` (`:40`) = `isSiteAdmin || role === "admin" || (ownerId !== null && ownerId === userId)`. Applies to resolve, void, overwrite, unresolve and delete-resolution alike. A site admin may resolve anything — deliberately different from `canCreateProps` (`:35-38`).

Editing (text, notes, category, dates, option labels) and deleting props has no helper: the `update_props` / `delete_props` / `manage_prop_options` policies decide — owner of a personal prop, admin of its competition, or site admin (so a site admin *can* edit or delete a private competition's prop but cannot create one through `createProp`).

Tests: `lib/prop-write-access.test.ts` ("keeps out a site admin who is not a member", "ignores the membership role entirely" for public, "lets a site admin resolve anything").

### 3.9 Admin stats — `lib/admin-stats.ts:132`

`loadAdminStats(db, now = new Date())`, twelve queries in parallel; all month/week/day boundaries are UTC; weeks start Monday. Constants: `CHART_PERIODS = 12`, `ACTIVE_PERIODS = {day: 30, week: 26, month: 12}`.

| Field | Definition |
|---|---|
| `asOf` | `now` |
| `users.active` / `deactivated` | count of `users` with `deactivated_at` null / not null |
| `users.newThisMonth` / `newLastMonth` | `created_at` in the current / previous UTC calendar month |
| `forecasts.total` / `last7Days` | all `forecasts` rows / `created_at >= now − 7 days` |
| `props.inCompetitions` / `personal` | `competition_id` not null / null (ownerless props with no competition count as "personal") |
| `competitions.rows[]` | per competition, ordered `created_at DESC, id DESC`: `id, name, state` (§3.6 from status at `now`), `members` (count for private, `null` for public), `forecasters` (distinct users with a forecast on any of its props), `props`, `forecasts` (header rows), `complete = forecasts / (props × (members ?? forecasters))`, `null` when the denominator is 0 |
| `competitions.total` / `takingForecasts` | number of rows / rows whose state is `open` (includes every private competition) |
| `suggestions` | counts with status null / accepted / rejected |
| `notifications[]` | for each optional type: `{type, label, description, off}` where `off` = active users for whom the type is not enabled (explicit off, or default off) |
| `activeUsers.today / last7Days / last30Days` | distinct users in `user_active_days` with `day = today`, `day > today − 7`, `today − 30 < day <= today` |
| `activeUsers.last30DaysStillActive` | of the 30-day set, those not deactivated |
| `activeUsers.daily / weekly / monthly` | distinct active users per UTC period for the last 30 / 26 / 12 periods ending with the current one; oldest first; `start` = first instant of the period |
| `signupsByMonth` | 12 UTC months, oldest first: users created in each |
| `forecastersByWeek` | 12 UTC weeks, oldest first: distinct users with a forecast created **or last updated** in that week |

Tests: `lib/admin-stats.container.test.ts` ("counts sign-ups by UTC month, this month and last" :64; "counts distinct forecasters by UTC week, by creation or last change" :101; "reports each competition's members, forecasters and completeness" :147; "counts opt-outs among active users, and pending suggestions" :206; "counts distinct active users by UTC day, week and month" :280), `lib/active-days.container.test.ts`.

---

## 4. Matrix: operation × caller kind

Caller kinds: **A** anonymous; **S** signed-in, not a member of the competition in question (for non-competition operations: any ordinary user); **M** member with role `forecaster`; **CA** competition admin (member with role `admin`, not a site admin); **SA** site admin (not a member unless stated).
Legend: ✓ allowed; U(n) = `UNAUTHORIZED` with message n below; NF = `NOT_FOUND`; VE = `VALIDATION_ERROR`; DB = generic `DATABASE_ERROR`; ∅ = success with empty/filtered data; noop = success, zero rows changed. "A" cells describe the function itself; in the browser the proxy answers a signed-out server-action POST with 401 first (§1 item 10).

Messages: (1) "You must be logged in" · (2) "Only admins can create competitions" · (3) "Only admins can update competitions" · (4) "Only admins can delete competitions" · (5) "Only competition admins can view eligible members" · (6) "Only competition admins can add members" · (7) "Only competition admins can remove members" · (8) "Only competition admins can update roles" · (9) "You must be logged in to create propositions" · (10) "Only competition admins can create props" · (11) "You cannot create personal propositions" · (12) "You must be logged in to update propositions" · (13) "You must be logged in to edit propositions" · (14) "You must be logged in to resolve propositions" / "…unresolve propositions" / "…delete resolutions" · (15) "Only the prop's owner, a competition admin or a site admin can resolve it" / "…unresolve it" · (16) "You must be logged in to forecast" · (17) "You must be logged in to view competition scores" / "…view user scores" · (18) "You must be logged in to view categories" · (19) "Only admins can view users" / "Only admins can view user details" · (20) "You must be logged in to modify user status" / "Only admins can modify user status" · (21) "You can only update your own profile" · (22) "Only admins can view suggested props" · (23) "Only admins can review suggested props" · (24) "Unauthorized" · (25) "Only admins can get all feature flags" / "…create feature flags" / "…update feature flags" · (26) "You must be signed in to read/change your notification settings" · (27) "You must be logged in to send announcements" / "Only admins can send announcements" · (28) "You must be logged in to send email" / "Only admins can send email" · (29) "You must be logged in to see stats" / "Only admins can see stats".

### 4.1 Competitions and members

| Operation | A | S | M | CA | SA |
|---|---|---|---|---|---|
| getCompetitions | ✓ public only; role null, can_add false | ✓ public only | ✓ + their private ones | ✓ + theirs, can_add true there | ✓ all; can_add true on public only |
| getCompetitionById (public) | ✓ | ✓ | n/a | n/a | ✓ |
| getCompetitionById (private) | NF | NF | ✓ | ✓ | ✓ |
| getWritableCompetitions | U(1) | ∅ | ∅ | ✓ their private ones | ✓ all public ones |
| createCompetition | U(2) | U(2) | U(2) | U(2) | ✓ |
| updateCompetition (public) | U(1) | U(3) | n/a | n/a | ✓ |
| updateCompetition (private) | U(1) | U(3) | U(3) | ✓ | ✓ |
| deleteCompetition | U(4) | U(4) | U(4) | U(4) | ✓ (VE while it has props) |
| getCompetitionMembers | ∅ | ∅ | ✓ emails nulled | ✓ with emails | ✓ with emails |
| getCurrentUserRole | ✓ null | ✓ null | ✓ "forecaster" | ✓ "admin" | ✓ null |
| getMemberCount | ✓ 0 | ✓ 0 | ✓ | ✓ | ✓ |
| getEligibleMembers | U(1) | U(5) | U(5) | ✓ | ✓ |
| addCompetitionMemberById (private) | U(1) | U(6) | U(6) | ✓ | ✓ |
| addCompetitionMemberById (public) | U(1) | U(6) | n/a | n/a | DB (trigger) |
| removeCompetitionMember | U(1) | U(7) | U(7) | ✓ (VE if removing self as last admin) | **U(7)** unless also member-admin |
| updateMemberRole | U(1) | U(8) | U(8) | ✓ (VE if demoting last admin) | **U(8)** unless also member-admin |

### 4.2 Props, options, resolutions

"Own personal" = a prop whose `user_id` is the caller.

| Operation | A | S | M | CA | SA |
|---|---|---|---|---|---|
| getPropById / getProps — public-competition or ownerless prop | ✓ | ✓ | ✓ | ✓ | ✓ |
| … private-competition prop | null / omitted | null / omitted | ✓ | ✓ | ✓ |
| … someone else's personal prop | null / omitted | null / omitted | — | — | ✓ (web "rls" view); hidden in MCP "member" view |
| createProp — personal | U(9) | ✓ with `personal-props` flag and `user_id = self`; else U(11) | same | same | same (flag still required) |
| createProp — public competition | U(9) | U(10) | n/a | n/a | ✓ (category required) |
| createProp — private competition | U(9) | NF "Competition not found" | U(10) | ✓ | U(10) (unless member-admin) |
| updateProp — own personal | U(12) | ✓ | ✓ | ✓ | ✓ |
| updateProp — competition prop | U(12) | noop | noop | ✓ | ✓ |
| updateProp — other's personal | U(12) | noop | noop | noop | ✓ |
| deleteProp — own personal | — | ✓ | ✓ | ✓ | ✓ |
| deleteProp — competition prop | noop | noop | noop | ✓ | ✓ |
| updatePropOptions — competition prop | U(13) | public: NF "…or you cannot edit it"; private: NF "…or has no options" | NF "…or you cannot edit it" | ✓ | ✓ |
| updatePropOptions — own personal | U(13) | ✓ | ✓ | ✓ | ✓ |
| resolveProp / unresolveProp / deleteResolution — own personal | U(14) | ✓ | ✓ | ✓ | ✓ |
| … public-competition prop | U(14) | U(15) | n/a | n/a | ✓ |
| … private-competition prop | U(14) | NF "Proposition not found" / "Resolution not found" | U(15) | ✓ | ✓ |
| … other's personal prop | U(14) | NF | NF | NF | ✓ on the web; refused by the MCP tool ("No prop {id} (or not one you can see)") |

### 4.3 Forecasts and scores

| Operation | A | S | M | CA | SA |
|---|---|---|---|---|---|
| getForecasts / getPropsWithUserForecasts / getUnforecastedProps / getRecentlyResolvedForecasts (any `userId`) | ✓ rows on public/ownerless props only | ✓ + own forecasts and own personal props | ✓ + the private competition's | ✓ same | ✓ everything |
| createForecast — public / ownerless prop, `user_id = self` | DB | ✓ | n/a | n/a | ✓ |
| createForecast — private-competition prop | DB | DB | ✓ | ✓ | ✓ |
| createForecast — own personal prop | — | ✓ | ✓ | ✓ | ✓ |
| createForecast — `user_id ≠ self` | DB | DB | DB | DB | **✓** (admin_all_access) |
| updateForecast — own | — | ✓ | ✓ | ✓ | ✓ |
| updateForecast — someone else's, visible | noop | noop | noop | noop | **✓ really updates** |
| updateForecast — not visible | VE "Forecast not found" | VE "Forecast not found" | — | — | — |
| saveChoiceForecast — public prop | U(16) | ✓ | n/a | n/a | ✓ |
| saveChoiceForecast — private-competition prop | U(16) | NF "Proposition not found" | ✓ | ✓ | ✓ |
| getCompetitionScores | U(17) | public: ✓; private: ∅ | ✓ | ✓ | ✓ |
| getUserScoreBreakdown | U(17) | public: ✓; private: NF | ✓ | ✓ | ✓ |

All forecast writes additionally fail with VE past the effective deadline, for every caller kind including site admins.

### 4.4 Everything else (no competition dimension: S = M = CA = "ordinary user")

| Operation | A | ordinary user | SA |
|---|---|---|---|
| getCategories | U(18) | ✓ | ✓ |
| getUsers / getUserById | U(19) | U(19) (even for self) | ✓ |
| setUserActive | U(20a) | U(20b) (even for self) | ✓ (may deactivate self) |
| updateUser | U(21) | ✓ own row only; else U(21) | ✓ own row only; else U(21) |
| getSuggestedProps / getSuggestedPropById | U(22) | U(22) | ✓ |
| createSuggestedProp | U(1) | ✓ | ✓ |
| setSuggestedPropStatus | U(23) | U(23) | ✓ |
| hasFeatureEnabled | U(24) | ✓ for own id; else U(24) | ✓ for own id only; else U(24) |
| getFeatureFlags / createFeatureFlag / updateFeatureFlag | U(25) | U(25) | ✓ |
| getNotificationPreferences / setNotificationPreference | U(26) | ✓ (own) | ✓ (own) |
| getAnnouncementAudienceSize / sendAnnouncement | U(27a) | U(27b) | ✓ |
| sendManualEmail | U(28a) | U(28b) | ✓ |
| getAdminStats | U(29a) | U(29b) | ✓ |
| getUserByIdpUserId / createUserFromIdp / syncUserFromIdp | no check | no check | no check |

---

## 5. Web UI vs MCP

### 5.1 The view distinction — `lib/core/views.ts:10`

`CoreView = "rls" | "member"`.

- `"rls"` (default; every web action): whatever row-level security lets the caller see. For a site admin that is **everything**, including other users' personal props and private competitions they are not in. Admin pages depend on this.
- `"member"` (every MCP tool): `"rls"` narrowed to what the caller is part of — drops personal props the caller does not own, and private competitions (and their props) where the caller has no membership row. For ordinary users the two views are identical (RLS already hides those rows); the difference exists only for site admins.

Implemented in `listCompetitions` (`C/competitions.ts:44-63`), `listProps` and `getProp` via `memberVisible` (`C/props.ts:52-83`). Pinned by `T/core-reads…:101, :163, :184` and `T/mcp-tools…:191` ("omits another user's personal prop even for a site admin").

Writes have no view parameter; the MCP tools impose the member view themselves by reading before writing (`resolvePropTool` reads the prop in member view first, `lib/mcp/tools.ts:376-379`; `createPropTool` resolves the competition from the member-view list).

### 5.2 Who uses what

| Core function | Web action wrapping it | MCP tool wrapping it |
|---|---|---|
| `listCompetitions` | `getCompetitions` (rls) | `list_competitions`; also name resolution for `list_props` / `create_prop` (member) |
| `listWritableCompetitions` | `getWritableCompetitions` | — (tools read `can_add_props` instead) |
| `listCategories` | `getCategories` (login required) | `list_categories`; category name resolution |
| `listProps` | `getProps` (rls) | `list_props` (member) |
| `getProp` | `getPropById` (rls, no user forecast) | `get_prop` and the read-back after create/resolve (member, with user forecast) |
| `createProp` | `createProp` (returns void) | `create_prop` (returns the created prop) |
| `resolveProp` | `resolveProp` | `resolve_prop` |
| `resolveRefusal` | `unresolveProp`, `deleteResolution` | — (via `resolveProp` only) |
| `listSuggestedProps` | `getSuggestedProps` | `list_suggested_props` (site admins only) |
| `featureEnabled` | `hasFeatureEnabled` | — (indirectly through `createProp`) |

**Both web and MCP:** list competitions, list categories, list props, get prop, create prop, resolve/void prop (with overwrite), list suggested props.
**Web only (no MCP tool):** every other operation in §2 — all forecasting (`createForecast`, `updateForecast`, `saveChoiceForecast` and the forecast reads), `unresolveProp`, `updateProp`, `updatePropOptions`, all competition and membership management, scores, users, feature flags, notification preferences, suggestion create/review, announcements, manual email, stats.
**Exported but used by neither UI:** `deleteProp`, `deleteResolution`, `updateUser`.
**MCP only:** nothing at the core level; the tool layer adds name resolution, status collapsing, sorting, limits and truncation.

### 5.3 MCP tools — `lib/mcp/server.ts:168`, `lib/mcp/tools.ts`

Auth gate (`lib/mcp/auth.ts`, another inventory covers it): bearer token from identity; scopes `haruspex:read` / `haruspex:write`. Read tools challenge for the read scope; write tools challenge for the write scope and also check it themselves, answering "This needs the haruspex:write scope. Reconnect and grant it." (`server.ts:155-166`). Tool failures are `{isError: true, content: [{type: "text", text: <message>}]}`; successes return `structuredContent` plus two text parts (summary, JSON).

Shared schemas (`server.ts:46-116`): `idOrName = number.int() | string.min(1)`; `deadline = ISO-8601 datetime **with offset**`; `propStatus = "open"|"closed"|"resolved"|"voided"`.

Output shapes: `CompetitionResult {id, name, is_private, status (5 competition statuses), forecasts_open_date, forecasts_close_date, end_date (ISO strings|null), your_role, can_add_props}`; `PropResult {id, text, kind, options: {id, text, outcome, your_probability}[], competition: {id, name}|null, personal: boolean (prop_user_id != null), category: {id, name}|null, forecasts_due_date, resolution_due_date (the prop's own dates, ISO|null), status, resolution: boolean|null}`; `PropDetail = PropResult + {notes, resolution_notes, your_forecast}`; `SuggestionResult {id, text, notes, suggested_by: {id, name, email}, suggested_at, status: "undecided"|"accepted"|"rejected", decided_at, decided_by: name|null}`.

| Tool | Scope | Input schema | Behaviour |
|---|---|---|---|
| `list_competitions` | read | `{}` | `listCompetitions(member)`, in name-descending order. Summary "{n} competition(s)" |
| `list_categories` | read | `{}` | `{categories: {id, name}[]}`. Summary "{n} category" / "{n} categories" |
| `list_props` | read | `competition?: idOrName`, `personal?: boolean`, `status?: propStatus`, `limit?: int 1..200` | Both `competition` and `personal: true` → "Pass either competition or personal: true, not both. Personal props belong to no competition." `limit` default 50, floored and clamped to 1..200. Filters: competition → `competitionId = id`; personal → `competitionId = null` and `userId = caller.id`; neither → everything visible. Status filter applied **after** fetching all rows; sorted by id descending ("newest first"); `truncated = matching.length > limit`. Summary "{n} prop(s)" or "{n} props (newest first); more exist, narrow the filter or raise limit" |
| `get_prop` | read | `prop_id: int` | Member view with user forecast; not visible → "No prop {id} (or not one you can see)". Summary "Prop {id} ({status})" |
| `create_prop` | write | `text: string.min(1)`, `kind?: enum`, `options?: string.min(1)[]`, `competition?: idOrName`, `personal?: boolean`, `category?: idOrName`, `forecasts_due_date?: deadline`, `resolution_due_date?: deadline`, `notes?: string`, `notify_members?: boolean` | Exactly one of `competition` / `personal: true`, else "Say where the prop goes: pass either competition (an id or name) or personal: true, not both and not neither." Competition must be visible in member view and have `can_add_props`, else `You are not allowed to add props to "{name}": {only its admins can \| only site admins can add to a public season}. Use list_competitions to see where can_add_props is true, or pass personal: true.` Category resolved by id/name. Dates re-parsed (`{field}: "{value}" is not a date. Use ISO 8601, e.g. 2027-01-31T23:59:00-05:00.`). Builds `NewProp` with `kind ?? "binary"`, `user_id = caller if personal else null`, `created_by_user_id = caller`, `notes ?? null`; calls `createProp` with `notifyMembers = (notify_members === true)`. Core validation failures are flattened to `"field: message; field: message"`, other failures pass the core message. Returns the new prop's detail; summary "Created prop {id}" |
| `resolve_prop` | write | `prop_id: int`, `resolution?: boolean`, `outcomes?: {option_id: int, outcome: boolean}[]`, `voided?: boolean`, `notes?: string`, `overwrite?: boolean` | Reads the prop in member view first (invisible → "No prop …"). Calls `resolveProp`. If the error contains "already has a resolution" appends ". Pass overwrite: true to replace it." Summary "Resolved prop {id}" / "Voided prop {id}" |
| `list_suggested_props` | read; **registered only when the caller is a site admin** | `status?: "undecided"|"accepted"|"rejected"|"all"` (default undecided), `limit?: int 1..200` (default 50) | `listSuggestedProps`; map null status → "undecided"; filter; sort by `suggested_at` descending then id descending; slice. Summary e.g. "3 undecided suggestion(s)" plus " of {total}" when truncated |

Name resolution (`lib/mcp/names.ts:20`): a number matches by id; a string is trimmed and lower-cased and matched against names exactly (case-insensitive); exactly one match wins; several → `"{ref}" matches several {noun}s: {name (id n), …} — pass an id.`; none and the string is all digits → try as an id; otherwise `No {noun} "{ref}". Did you mean: {up to 10 candidates}?` or `No {noun} "{ref}", and none exist.`

Tests: `T/mcp-tools…`, `T/mcp-server…` ("is not offered to anyone but a site admin"), `lib/mcp/server.test.ts`.

---

## 6. Surprises, quirks, inconsistencies and apparent bugs

### 6.1 Every test named "SURPRISE"

| # | Test (file:line) | Pinned behaviour | Code |
|---|---|---|---|
| S1 | `A/competitions.container.test.ts:478` | `created_by_user_id` in the input is overwritten with the caller's id | `A/competitions.ts:291-294` |
| S2 | `A/competitions.container.test.ts:619` | A public competition with no dates skips date validation and is refused by the database: `DATABASE_ERROR` "Failed to create competition" | `A/competitions.ts:33-39` |
| S3 | `A/competitions.container.test.ts:639` | A private competition that omits its dates (rather than passing null) is refused by the database, same generic error | same |
| S4 | `A/competitions.container.test.ts:659` | A private competition given dates is refused by the database, not by validation; no member row is added | `A/competitions.ts:287-314` |
| S5 | `A/competitions.container.test.ts:837` | `updateCompetition` silently ignores `is_private`; the rest of the update is applied and the flag stays | `A/competitions.ts:143-145` |
| S6 | `A/competitions.container.test.ts:969` | Giving a private competition a date passes validation and is refused by the database ("Failed to update competition"), row unchanged | `A/competitions.ts:178-213` |
| S7 | `A/competition-members.container.test.ts:514` | An admin can remove another admin, even the only other one, leaving themselves as sole admin (the last-admin guard only covers self-removal) | `A/competition-members.ts:196-210` |
| S8 | `A/users.container.test.ts:328` | `setUserActive` on a user id that does not exist returns `success` with `data: undefined` although the type promises a `VUser` | `A/users.ts:169-190` |
| S9 | `A/users.container.test.ts:411` | A site admin cannot update another user's profile either | `A/users.ts:220` |
| S10 | `A/users.container.test.ts:518` | An empty update is not a no-op; it returns `DATABASE_ERROR` "Failed to update user" | `A/users.ts:250` |
| S11 | `e2e/signed-out.e2e.ts:48` | A token with the wrong audience is treated as signed out, not redirected (outside this area; listed for completeness) | `proxy.ts` |

### 6.2 Authorization gaps and inconsistencies

1. `A/identity-login-flag.ts:1` is `"use server"`; `getUserByIdpUserId` (:11), `createUserFromIdp` (:47) and `syncUserFromIdp` (:110) check nothing. As server actions they would let any caller read a user's full row by IdP subject, create users, or overwrite any user's email/name/username. They are imported only by the OAuth callback route; whether Next exposes them depends on bundling, not on any check in the code. In a reimplementation these must be internal functions, never endpoints.
2. `createForecast` (`A/forecasts.ts:122`) has no session check and takes `user_id` from the request. Protection is RLS only; because of the `admin_all_access` policy on `forecasts` (`M/1769364811701…:345-347`) a site admin can create a forecast in any user's name and `updateForecast` lets them change anyone's.
3. `updateForecast` (`A/forecasts.ts:271-277`) does not check the affected row count: updating a forecast you can see but do not own returns success and changes nothing.
4. `updateProp` (`A/props.ts:182-184`) — same silent success for a prop the caller may not edit or that does not exist. It also passes the whole client object to `SET`, so `user_id`, `competition_id`, `category_id`, `created_by_user_id` and both dates can be changed by anyone the policy lets update the row; only `kind` is refused. No date validation on update.
5. `deleteProp` (`A/props.ts:299-335`) has no login check and no not-found result.
6. `createProp` stores `created_by_user_id` exactly as the client sent it (`C/props.ts:735-739`); only the MCP tool sets it from the caller (`lib/mcp/tools.ts:346`).
7. `removeCompetitionMember` and `updateMemberRole` require the caller's own membership to be `admin` and ignore site-admin status (`A/competition-members.ts:183, :291`), while `addCompetitionMemberById` and `getEligibleMembers` accept a site admin (`:439, :524`). A site admin can add members to a competition but not remove them or change roles.
8. `deleteCompetition` is site-admin-only (`A/competitions.ts:363`) though the `delete_competitions` policy would let a private competition's admin delete it; `updateCompetition` does allow that admin.
9. A site admin cannot add a prop to a private competition they do not administer (`canCreateProps`), but RLS lets them edit, delete and resolve its props, and `createProp`'s refusal message for a public season is "Only competition admins can create props" although the real rule is "site admins only" (`C/props.ts:728-731`).
10. `updateCompetition` returns `UNAUTHORIZED` "Only admins can update competitions" to a non-admin for a competition that does not exist or is public (`A/competitions.ts:164-173`), where a site admin gets `NOT_FOUND`.
11. `hasFeatureEnabled` and `updateUser` are self-only with no admin exception; `getUserById` is admin-only even for one's own row. Three different conventions for "my own record".
12. Reads that accept an arbitrary `userId` (`getForecasts`, `getPropsWithUserForecasts`, `getUnforecastedProps`, `getRecentlyResolvedForecasts`, `getUserScoreBreakdown`) expose other users' individual forecasts to anyone who can see the prop — including anonymous callers for public competitions (the first four have no login check). This appears intended (forecast stats pages) but is nowhere stated as a rule.
13. `getPropsWithUserForecasts({competitionId: null, userId})` filters by the *requested* user (`A/forecasts.ts:551-553`); for a site admin, RLS does not hide other users' personal props, so an admin can read anyone's personal props and forecasts by passing their id.
14. `getEligibleMembers` returns the entire active user directory (id, name, username) to any competition admin (`A/competition-members.ts:461-467`).
15. `sendManualEmail` does not exclude deactivated users (`A/admin-email.ts:91-95`); announcements and automatic mail do.
16. The roster email rule is applied in application code after the query (`A/competition-members.ts:64-70`); the view itself returns emails to every member.

### 6.3 Validation that lives only in the database or only in the browser

17. Competition `name` has no server-side validation; min 8 / max 1000 exists only in the form schema (`components/forms/competition-form-schema.ts:5`).
18. `createProp` validates dates only when both are present (`C/props.ts:601`); a private-competition prop with one or no dates passes the application checks. The form requires both; the MCP description says a private competition's prop "needs both" but nothing in the core enforces it.
19. `createProp`'s "Category is required" check uses strict `=== null` on `user_id` and `competition_id` (`C/props.ts:592-596`), so omitted (undefined) fields skip it.
20. Prop text has a minimum (8 after trimming) but no maximum on the server, and is stored untrimmed (`C/props.ts:585, :737`); the form trims and caps it. `updateProp` skips the length check for an empty string (`A/props.ts:170`).
21. Binary forecast values are never range-checked in application code (`A/forecasts.ts:171-175, :271-275`); `updateForecast` accepts any value for the single allowed key, including `null`.
22. `role` / `newRole` in the membership actions, `status` in `setSuggestedPropStatus`, and `featureFlag` in `createFeatureFlag` are unchecked at runtime; bad values become `DATABASE_ERROR`.
23. `updateUser` accepts any `name`/`email` values (empty strings included).
24. The MCP `create_prop` schema accepts `text` of 1+ characters; the core then requires 8 (`lib/mcp/server.ts:247` vs `C/props.ts:585`).
25. `validateCompetitionDates` treats an explicit `null` overlay as "skip validation" (`A/competitions.ts:33-39, :191-204`), so nulling one date of a public competition reaches the database constraint.

### 6.4 Behavioural quirks

26. `competition_forecasts_close_date` is the effective per-prop deadline, not the competition's (§1 item 15); every forecast deadline check uses it (`A/forecasts.ts:143, :246, :358`).
27. Forecast deadline checks ignore `forecasts_open_date` and the resolved/voided state: a forecast can be created or changed on an already-resolved prop until its close date, and before a season opens.
28. `updateForecast` reports a missing forecast as `VALIDATION_ERROR` "Forecast not found" (`A/forecasts.ts:243`) and a malformed payload as `UNAUTHORIZED` "Unauthorized" (`:230`).
29. `resolveProp` on overwrite keeps the original resolver's `user_id` and, when `notes` is omitted, the old notes — unless the overwrite switches between void and answer, in which case notes are replaced (or cleared) and `user_id` becomes the caller (`C/props.ts:469-477`).
30. `resolveProp` requires `voided` to be a real boolean ("voided must be true or false", `C/props.ts:367`) — the one runtime type check in the layer; `overwrite`, `resolution`, `outcomes` get none.
31. "Proposition {id} already has a resolution" is `VALIDATION_ERROR`, and a void counts as a resolution (`C/props.ts:448-458`). The MCP tool detects this case by substring match on the message (`lib/mcp/tools.ts:394`).
32. `deleteResolution` reports the refusal with the verb "unresolve" (`A/props.ts:264`).
33. No cache invalidation after `resolveProp`, `unresolveProp`, `deleteResolution`, `updateProp`, `deleteProp`; `createProp` invalidates only for competition props; forecast writes invalidate `/competitions` even for personal props.
34. `getCompetitionScores`: an unknown or invisible competition is a success with empty arrays (test at `A/competition-scores.test.ts:470` is named "should return error for non-existent competition" but asserts success). When a competition has zero non-voided props every scorer is "complete".
35. `incompleteUserIds` lists only users who already have a scored forecast; a user with forecasts but no resolved props appears nowhere.
36. Score arrays come back unsorted; ordering and ranking happen in `rankForecasters`. Ties get distinct consecutive ranks in arbitrary order (§3.4).
37. `getForecasts`'s `resolution` filter cannot distinguish "unresolved" from "resolved choice prop" or "voided" (all have a null boolean) (`A/forecasts.ts:79-92`).
38. `community_average` in `getPropsWithUserForecasts` and `attachOptions` is computed over rows visible to the caller under RLS, includes the asked-for user's own forecast, and the prop-level average is null for choice props, whose averages are per option (`A/forecasts.ts:525-529`, `lib/attach-options.ts:35-43`).
39. `getUserScoreBreakdown` defaults a missing per-option forecast to `0` and a missing outcome to `false` (`A/competition-scores.ts:335-339`) rather than null.
40. `listCompetitions` orders by `name DESC` (`C/competitions.ts:42`); `listWritableCompetitions`, `listCategories`, `listSuggestedProps`, `getFeatureFlags`, `getUnforecastedProps`, `getPropsWithUserForecasts` have no ordering at all.
41. `getCompetitions` is typed `Competition[]` but returns `CompetitionWithRole[]` (`A/competitions.ts:115-120`).
42. `deleteCompetition` counts props and deletes in two separate transactions (`A/competitions.ts:374-402`).
43. `addCompetitionMemberById` publishes `competition.member_added` without a `correlation_id`, fire-and-forget; every other event carries one (`A/competition-members.ts:618-635`).
44. `createProp` maps any exception whose message contains "duplicate" to "A proposition with this text already exists" (`C/props.ts:803-809`); `updateUser` does the same for "A user with this email already exists" (`A/users.ts:271`). Both are substring matches on the driver's message, not on a constraint name; `updatePropOptions` matches the constraint name `prop_options_prop_text_unique` (`A/prop-options.ts:129`).
45. `setSuggestedPropStatus`, `updateFeatureFlag`, `setUserActive` succeed for ids that do not exist.
46. `createSuggestedProp` deliberately has no `RETURNING` (readers cannot select the table); this was a shipped bug, issue #227 (`T/user-actions-rls…:19`). `decided_by` may be null on a decided suggestion — issue #201's rule that the actor comes from the session, which can be absent (`M/1788566400000…:12`, `T/suggested-props-review…:149`).
47. Unique `idp_user_id` and the admin-only user directory reference issues #202 and #203 (`M/1788393600000…:17`).
48. `settleAction` exists because server-action calls outside forms surfaced as unhandled rejections (Sentry HARUSPEX-APP-B6 and B9, `lib/thrown-error.ts:69`).
49. `safeServerAction` (`lib/server-action-result.ts:55`) is exported and tested but used by no operation; it maps any thrown message containing "Unauthorized" to `UNAUTHORIZED` "You are not authorized to perform this action" and everything else to `UNKNOWN_ERROR` with the raw message.
50. Admin stats count ownerless props with no competition under `props.personal`, and count every private competition as "taking forecasts" (`lib/admin-stats.ts:182, :332`).
51. `recordActiveDay` runs for the real user even while impersonating, while every operation's RLS context is the impersonated user (`lib/get-user.ts:86-113`). An impersonating admin therefore loses admin powers for the duration.
52. Logged `operation` names do not always match the function (`listProps` logs "getProps", `getProp` logs "getPropById", `listSuggestedProps` logs "getSuggestedProps") — relevant only if log-based dashboards are carried over.
53. Inferred, not pinned by a test: `updateCompetition` with a payload that is empty once `is_private` is removed would issue an empty `SET` and return "Failed to update competition", by the same mechanism as S10.

### 6.5 Open GitHub issues referenced in comments

Issue numbers that appear in comments within this area: #109 (browser-timezone decision, CLAUDE.md), #201 (actor comes from the session), #202 and #203 (IdP subject planting; admin-only directory), #227 (suggestion insert with RETURNING). Only their numbers and the one-line context above appear in the code; the issue tracker itself was not reachable while writing this (the GitHub connector failed to authenticate), so their titles and open/closed state are not recorded here.

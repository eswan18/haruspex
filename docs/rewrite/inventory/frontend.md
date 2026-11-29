# Haruspex frontend inventory (for the SPA rewrite)

Source: branch `go-rewrite`, Next.js 16 App Router (`next ^16.4.6`, `react ^19.3.1`, TypeScript 6). Everything below was read from code; nothing was run. Citations are `path:line` relative to the repo root.

Sections: 1 Summary · 2 Route table · 3 Navigation · 4 Component inventory · 5 Forms and server actions · 6 Dates and time zones · 7 Design system · 8 Client state and data fetching · 9 Storybook · 10 What an SPA must replace · 11 Surprises.

---

## 1. Summary

1. The UI is 31 pages under `app/` plus 9 non-page endpoints (OAuth, three `/api/*`, MCP, Sentry tunnel). There are only two layouts: the root (`app/layout.tsx`) and the admin gate (`app/admin/layout.tsx`).
2. Every page is wrapped by the root layout: status banner stack, navbar, page, toaster, inside `next-themes` (`app/layout.tsx:48-55`).
3. Authentication is enforced in `proxy.ts` (Next middleware), not in pages: any non-public path without a `token` cookie is redirected to `/login?redirect=<encoded path+query>` (`proxy.ts:96-123`). Only `/` and `/help` render for anonymous visitors (`proxy.ts:69-73`).
4. Because of that, most pages assume a user and use `user!` (`app/competitions/page.tsx:11`, `app/props/[propId]/page.tsx:39`, `app/competitions/[competitionId]/access.ts:59,69,78`). An SPA must reproduce the guard or these become crashes.
5. Authorisation beyond "signed in" is done per page on the server: the admin layout, `competitionAccess()` for every competition route, and inline checks for personal props and prop writing.
6. Refusals are never redirects (except the proxy's login redirect and three `redirect()` calls in admin user pages). They are full-page "stop sheets": `InaccessiblePage` (code `Locked`), `ErrorPage` (code `Error`), `not-found` (code `404`), the route error boundary and `global-error`.
7. **Server-rendered today:** every `page.tsx` is a server component that calls `"use server"` functions in `lib/db_actions/*` directly and passes plain data to a view component. Data shaping (`build-view-data`, `build-standing`, `build-stats`, `build-sections`, `build-prop-views`) runs on the server.
8. **Already client components:** the navbar and everything in it, all forms and dialogs, the open-props list, prop sheet entry, members panel, suggested-props review, admin tables' action cells, feature-flag widgets, pickers and filters that write the URL, `LocalDate`, the theme toggles, the toaster.
9. Three surfaces already fetch on the client: the navbar (`/api/me`, `/api/feature-flags/personal-props` via SWR, and `getCompetitions` as a server action), the members roster, and the suggested-props review queue.
10. Mutations are server actions returning `ServerActionResult<T>`; forms call them through `useServerAction` (toast on success and on error by default) or directly through `settleAction`. See §5.
11. After a mutation the UI almost always calls `router.refresh()` to re-run the server page (20 call sites). No component owns fetched data, so an SPA needs a cache/invalidations layer where today there is none.
12. Server actions also call `revalidatePath` (22 call sites); with every page dynamic this mostly matters as "refresh after mutate".
13. Query parameters carry view state on seven pages (`show`, `tab`, `view`, `showIncomplete`, `by`, `reviewed`, `competition`, plus `from`, `redirect`, `error`, `t`, `done`). Some are read on the server and decide what data is computed.
14. Dates: the server renders UTC, the browser re-renders in its own zone via `LocalDate` with `suppressHydrationWarning`. The date-time picker deliberately shows UTC. There is no user timezone setting. See §6.
15. Styling is Tailwind v4 (CSS-first, no `tailwind.config`) plus hand-written CSS strings ("sheets") injected per surface with `<style dangerouslySetInnerHTML>`, plus unlayered `.riso-*` classes in `app/globals.css` for anything Radix portals. See §7.
16. Fonts come from `next/font/google` (Geist, Geist Mono, Archivo, Roboto Mono) as CSS variables on `<html>`; the landing page instantiates Archivo and Roboto Mono a second time (`components/signed-out-landing.tsx:1`).
17. Charts are hand-drawn (SVG/CSS); CLAUDE.md says Recharts but see §7.9 for what the code actually uses.
18. Page metadata exists once: title `Haruspex`, description `Put a number on it.` (`app/layout.tsx:32-35`). No page sets its own title.
19. One feature flag hides UI: `personal-props` (navbar link, `/props`, `/props/new`).
20. Sentry runs in the browser with session replay and a user-feedback dialog (the bug button), tunnelled through `/monitoring`.
21. Storybook 10 (`@storybook/react-vite`) renders leaf components with `next/*` and `@/lib/db_actions*` aliased to mocks. See §9.
22. Component totals (§4): 137 files documented; 77 portable as-is, 28 portable after swapping a Next import, 32 need rewriting.

**Traps for a port**

23. Server actions are imported straight into client components. Every such import is an RPC that must become an API call; `import type` ones are harmless.
24. `Date` objects cross the server→client boundary as real `Date`s (React serialises them). A JSON API returns strings; components call `Date` methods on fetched rows (for example `app/admin/competitions/competition-row.tsx:85`).
25. "Now" is computed once on the server and passed down (`app/competitions/[competitionId]/page.tsx:50`, `components/dashboard/riso-dashboard.tsx:54`); status (`upcoming`/open/closed) is derived from it on the server.
26. Visibility filtering happens in page code, not only in the data layer: non-admins have upcoming competitions filtered out in the page (`app/competitions/page.tsx:18-22`), the navbar (`components/navbar/navbar.tsx:66-71`) and the dashboard (`components/dashboard/riso-dashboard.tsx:22-24`, which filters them for admins too).
27. The proxy answers a signed-out server-action POST with `401 text/plain` so forms can show "You've been signed out…" (`proxy.ts:103-108`, `lib/thrown-error.ts:24-25`). An API client needs an equivalent.
28. A stale-deploy server action throws; the UI translates it to a fixed message (`lib/thrown-error.ts:16-17,54-56`). The SPA equivalent is a stale bundle.
29. Radix portals content to `document.body`: sheet-scoped CSS cannot reach dialogs, menus, popovers or toasts.
30. A backtick inside an injected CSS string ends the string; a sheet must inject every `*Css` it imports (CLAUDE.md "Three traps").

---

## 2. The route table

### 2.0 How access is decided (applies to every row)

**Layer 1: `proxy.ts` (middleware), every request except static assets** (`proxy.ts:220-231` matcher excludes `_next/static`, `_next/image`, `favicon.ico`, and `*.svg|png|jpg|jpeg|gif|webp|ico`).

| Case | Result | Cite |
|---|---|---|
| Path is public: `/login`, `/oauth/*`, `/api/health`, `/api/me`, `/unsubscribe`, `/api/unsubscribe`, `/monitoring`, `/mcp`, `/.well-known/oauth-protected-resource` (exact or prefix + `/`) | passes, no token check, no refresh | `proxy.ts:13-34,56-60,129-131` |
| No `token` cookie, path is `/` or `/help` | passes (page renders its signed-out form) | `proxy.ts:69-73,137-140` |
| No `token` cookie, any other path | 302 to `/login`, with `?redirect=<encodeURIComponent(pathname+search)>` unless path is `/` | `proxy.ts:96-123` |
| Same, but the request is a server-action POST (`next-action` header) | `401`, `content-type: text/plain`, body `You've been signed out. Sign in again to send this.` | `proxy.ts:103-108` |
| Token valid for more than 60 s | passes | `proxy.ts:36,143-145` |
| Token near expiry, no `refresh_token` | as "no token" | `proxy.ts:148-151` |
| Token near expiry, `refresh_backoff` cookie present | pass if token not actually expired; else login redirect **without clearing cookies** (or pass on `/`, `/help`) | `proxy.ts:80-94,154-156` |
| Refresh succeeds | new `token` cookie (httpOnly, lax, secure in production, maxAge = `expires_in`), rotated `refresh_token` (30 days), request continues with the new token | `proxy.ts:159-180` |
| Refresh fails, not `invalid_grant` | session kept, `refresh_backoff=1` for 30 s | `proxy.ts:187-198` |
| Refresh rejected (`RefreshTokenRejectedError`) | cookies cleared, login redirect (or pass on `/`, `/help`) | `proxy.ts:200-217` |

The base URL for redirects is `APP_BASE_URL` or the request origin (`proxy.ts:110`).

**Layer 2: who the user is.** `getUserFromCookies()` (`lib/get-user.ts:73-116`) validates the IdP JWT, loads the `v_users` row by `idp_user_id`, returns `null` for a missing/invalid token, unknown user or deactivated user, and substitutes the impersonated user when a valid `impersonate` cookie is present and the real user is an admin. It also records an active day for the real user (`lib/get-user.ts:90`). `VUser` fields the UI uses: `id`, `name`, `email`, `is_admin`, `picture_url`, `deactivated_at`.

**Layer 3: per-area gates.**

| Gate | Rule | Refusal | Cite |
|---|---|---|---|
| Admin layout | `user?.is_admin` | `InaccessiblePage` title `No access`, message `Only admins can see this page.` (not a redirect, HTTP 200) | `app/admin/layout.tsx:9-18` |
| `competitionAccess(idString)` | see below | `AccessDenied` → `ErrorPage` or `InaccessiblePage` | `app/competitions/[competitionId]/access.ts:21-79`, `access-denied.tsx:6-15` |
| Personal props | signed in, then `hasFeatureEnabled({featureName:"personal-props", userId})` | `Not signed in` / `Not available` stop sheets | `app/props/page.tsx:17-41`, `app/props/new/page.tsx:9-33` |
| Prop writing in a competition | `canCreateProps({isPrivate, role, isSiteAdmin})` | `Unauthorized` stop sheet | `app/competitions/[competitionId]/props/new/page.tsx:52-69` |

`competitionAccess` in order (`access.ts`):

| Step | Outcome |
|---|---|
| `parseInt(id, 10)` is NaN | error, title `Invalid competition ID '<raw>'` (`:24-31`) |
| `Promise.all([getUserFromCookies(), getCompetitionById(id)])`; competition result fails | error, title = the action's error string (`:33-40`) |
| Competition is private: `getCurrentUserRole(id)` fails | error, title = error string (`:43-47`) |
| Private and role is `null` | forbidden, title `Private Competition`, message `You are not a member of this competition.` (`:48-55`) |
| Private and role present | ok; `isAdmin = role === "admin"` (competition role, **not** site admin) (`:56-62`) |
| Public, status `upcoming` (`getCompetitionStatus(forecasts_open_date, forecasts_close_date, end_date)`), user not site admin | forbidden, title `Competition Not Available`, message `This competition is not currently visible to users.` (`:64-76`) |
| Otherwise | ok; `isAdmin = user.is_admin` (`:78`) |

Roles used below: **public** (no session), **signed-in**, **member** (has a row in `competition_members` for a private competition; role `admin` or `forecaster`), **competition admin** (member role `admin`), **site admin** (`users.is_admin`).

**Refusal and failure screens** (all are `StopSheet`, `components/stop-sheet/stop-sheet.tsx:166-225`: a plated code word, an `h1` title, optional message, optional mono detail, action links; default action `← Return home` to `/`).

| Screen | Code | Title | Message | Actions | Cite |
|---|---|---|---|---|---|
| `InaccessiblePage` | `Locked` | caller's | caller's | `← Return home` | `components/inaccessible-page.tsx:4-12` |
| `ErrorPage` | `Error` | caller's (usually the server action's error text) | none (optional children) | `← Return home` | `components/pages/error-page.tsx:10-22` |
| Not found | `404` | `Page not found` | `We couldn't find the page you were looking for. It may have been resolved, renamed, or never existed.` | `← Return home` | `app/not-found.tsx:3-11` |
| Route error boundary | `Error` | `Something went wrong` | `This page didn't load. The failure has been reported.`; detail `Reference <digest>` when present | `↻ Try again` (calls `reset`, primary), `← Return home` | `app/error.tsx:15-38` |
| Global error (replaces the root layout, renders its own `<html lang="en"><body>`) | `Error` | `The app failed to load` | `Something went wrong before the page could be built. The failure has been reported.`; detail `Reference <digest>` | `← Return home` | `app/global-error.tsx:14-36` |

Both error boundaries call `Sentry.captureException(error)` in an effect (`app/error.tsx:22-24`, `app/global-error.tsx:19-21`).

**Metadata.** Every route has the same document title `Haruspex` and description `Put a number on it.` (`app/layout.tsx:32-35`). No page exports `metadata` or `generateMetadata`. Favicon: `app/favicon.ico`.

**Layout chain.** `RootLayout` for every page; `RootLayout → AdminLayout` for `/admin/**`. There is no competitions or standalone layout (CLAUDE.md mentions them; they do not exist).

**Loading files** (Next `loading.tsx`, shown while the server page streams). All are `LoadingSheet` (`components/stop-sheet/loading-sheet.tsx:91-117`: `role="status"`, `aria-label=<label>`, a two-block head, a rule, and N skeleton rows, N ≤ 6).

| File | Covers | Rows | Label |
|---|---|---|---|
| `app/login/loading.tsx` | `/login` | n/a: renders `<LoginSheet pending />` (button disabled) | n/a |
| `app/account/loading.tsx` | `/account` | 3 | `Loading your account` |
| `app/competitions/loading.tsx` | `/competitions` (and subtree until overridden) | 6 (via `PageLoading`) | `Loading competition...` |
| `app/competitions/[competitionId]/loading.tsx` | every `/competitions/[id]/**` page | 5 | `Loading competition` |
| `app/props/loading.tsx` | `/props`, `/props/new`, `/props/suggest`, `/props/[propId]` | 5 | `Loading your props` |
| `app/props/[propId]/page.tsx:22` (inline `Suspense`) | `/props/[propId]` | 4 | `Loading prop` |
| `app/standalone/calibration/loading.tsx` | `/standalone/calibration` | 4 | `Loading your calibration` |
| `app/admin/users/loading.tsx` | `/admin/users/**` | 6 | `Loading users` |
| `app/admin/competitions/loading.tsx` | `/admin/competitions` | 5 | `Loading competitions` |
| `app/admin/feature-flags/loading.tsx` | `/admin/feature-flags` | 3 | `Loading feature flags` |
| `app/admin/suggested-props/loading.tsx` | `/admin/suggested-props` | 4 | `Loading suggestions` |
| `app/admin/forecast-progress/loading.tsx` | `/admin/forecast-progress` | 6 | `Loading forecast progress` |

No loading file: `/`, `/help`, `/unsubscribe`, `/admin`, `/admin/announcements`, `/admin/stats`.

### 2.1 Pages, at a glance

| # | URL pattern | Who | Refused visitor gets | Layout | h1 | Query params |
|---|---|---|---|---|---|---|
| 1 | `/` | public (landing) / signed-in (dashboard) | n/a | Root | landing headline / dashboard | `show=all` |
| 2 | `/login` | public | n/a | Root | `Sign in` | `redirect`, `error` |
| 3 | `/help` | public | n/a | Root | `Help` | none |
| 4 | `/unsubscribe` | public (token in URL) | "invalid" state of the same sheet | Root | e.g. `Stop sending new props?` | `t`, `done` |
| 5 | `/account` | signed-in | login redirect | Root | `Account` | none |
| 6 | `/competitions` | signed-in | login redirect | Root | `Competitions` | none |
| 7 | `/competitions/[competitionId]` | signed-in; private → member; upcoming public → site admin | stop sheet (§2.0) | Root | competition name | none |
| 8 | `/competitions/[competitionId]/standings` | as 7 | as 7 | Root | competition name | `showIncomplete=1` |
| 9 | `/competitions/[competitionId]/forecast-stats` | as 7 | as 7 | Root | competition name | `view` |
| 10 | `/competitions/[competitionId]/members` | member of a private competition | as 7; public competition → `No membership list` | Root | competition name (link) | none |
| 11 | `/competitions/[competitionId]/props/open` | as 7 | as 7 | Root | competition name (link) | `tab` |
| 12 | `/competitions/[competitionId]/props/awaiting` | as 7 | as 7 | Root | competition name | none |
| 13 | `/competitions/[competitionId]/props/resolved` | as 7 | as 7 | Root | competition name | none |
| 14 | `/competitions/[competitionId]/props/new` | private → competition admin; public → site admin | `Unauthorized` stop sheet | Root | competition name | `from` |
| 15 | `/competitions/[competitionId]/props/[propId]` | as 7 | as 7; wrong competition → 404 | Root | the prop's claim | none |
| 16 | `/competitions/[competitionId]/scores/user/[userId]` | signed-in (**no `competitionAccess`**; see §11) | error stop sheet | Root | competition name | `by` |
| 17 | `/props` | signed-in with `personal-props` | stop sheet | Root | `Your props` | `tab` |
| 18 | `/props/new` | signed-in with `personal-props` | stop sheet | Root | `Your props` | none |
| 19 | `/props/suggest` | signed-in | login redirect | Root | `Suggest a prop` | none |
| 20 | `/props/[propId]` | signed-in (row visibility from the data layer) | error stop sheet | Root | the prop's claim | none |
| 21 | `/standalone/calibration` | signed-in | `Not signed in` stop sheet | Root | `Calibration` | none |
| 22 | `/admin` | site admin | `No access` stop sheet | Root → Admin | `Admin` | none |
| 23 | `/admin/users` | site admin | as 22 | Root → Admin | `Users` | none |
| 24 | `/admin/users/[userId]` | site admin | as 22 | Root → Admin | user's name | none |
| 25 | `/admin/users/[userId]/email` | site admin | as 22 | Root → Admin | `Email <name>` | none |
| 26 | `/admin/competitions` | site admin | as 22 | Root → Admin | `Competitions` | none |
| 27 | `/admin/announcements` | site admin | as 22 | Root → Admin | `Send an announcement` | none |
| 28 | `/admin/feature-flags` | site admin | as 22 | Root → Admin | `Feature flags` | none |
| 29 | `/admin/suggested-props` | site admin | as 22 | Root → Admin | `Suggested props` | `reviewed` |
| 30 | `/admin/stats` | site admin | as 22 | Root → Admin | `Stats` | none |
| 31 | `/admin/forecast-progress` | site admin | as 22 | Root → Admin | `Forecast progress` | `competition` |

The h1 expectations are also pinned by `e2e/routes.e2e.ts:53-204`, which fails when a `page.tsx` exists that it does not list (`e2e/routes.e2e.ts:245-264`).

### 2.2 Pages, in detail

For every form and button named below, the exact action, arguments, toast text and error handling are in §5.2 (master table) and §5.3; the view component's copy and state are in §4.

#### 1. `/` (`app/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Public. `getUserFromCookies()`; `null` → `<SignedOutLanding />`, else `<RisoDashboard user showAll />` (`app/page.tsx:11-19`). |
| Server data (dashboard) | `components/dashboard/riso-dashboard.tsx`. One `now = new Date()` (`:54`). In parallel: `loadStandings(user.id, now)` and `getRecentlyResolvedForecasts({ userId, limit: 4 })` (`:55-58`). |
| `loadStandings` | `getCompetitions()`; failure → `[]` (silently). Keeps competitions whose `getCompetitionStatusFromObject(c, now) !== "upcoming"` (for admins too). For each: `getCompetitionScores({ competitionId })`; a failed one is dropped silently; else `buildStanding({ competition, scores, currentUserId, now })` (`:18-43`). |
| Recently resolved | On failure `[]`. Only binary forecasts are kept (`isBinaryForecast`), mapped to `{forecastId, propId, propText, forecast, resolution}` (`:61-69`). |
| Query | `?show=all` exactly (`wantsAll`, `components/dashboard/visible-seasons.ts:12-17`): list finished seasons too. Default hides standings with `phase === "final"`; `hiddenCount` is passed so the filter can say how many (`riso-dashboard.tsx:71-79`). Written by `SeasonFilter` with `router.replace(..., {scroll:false})` (`components/dashboard/season-filter.tsx:24-45`). |
| Links out | each standing → `/competitions/<id>`; recent forecasts → `/props/<propId>`; `Personal calibrations` → `/standalone/calibration` (`components/dashboard/dashboard-view.tsx:354,391,508,523`). |
| Actions | None on the dashboard. Landing: sign-in links to `/oauth/login`, theme switch (`LandingThemeToggle`). |
| Loading / empty | No loading file. Empty states are in `DashboardView` (§4.1). |
| Flags | none |

#### 2. `/login` (`app/login/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Public; shown to signed-in users too (no redirect away). |
| Query | `redirect`: `decodeURIComponent`-ed, default `/` (`:8-11`). `error`: shown verbatim in an alert block labelled `Authentication failed` (`app/login/login-sheet.tsx:176-181`). |
| Server data | none |
| UI | `LoginSheet` (`"use client"`): brand mark, `h1` `Sign in`, one button. Click sets a leaving state and does `router.push("/oauth/login?returnUrl=" + encodeURIComponent(redirectUrl))` (`login-sheet.tsx:164-167`). |
| Errors arriving here | From `/oauth/callback`: the IdP's `error_description` or `error`; `Missing authorization code`; `Invalid state`; `Missing code verifier`; `Failed to create user`; `Account is deactivated`; `Authentication failed` (`app/oauth/callback/route.ts:34,43,64,71,111,137,179`). From `/oauth/login`: `Failed to start login` (`app/oauth/login/route.ts:69`). |
| Loading | `<LoginSheet pending />` (`app/login/loading.tsx`). |

#### 3. `/help` (`app/help/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Public (anonymous-serving, `proxy.ts:72`). `export const dynamic = "force-dynamic"` (`:6`). |
| Server data | `helpLinks().mcpUrl`: `MCP_RESOURCE_URL` trimmed, else `APP_BASE_URL` (trailing slashes stripped) + `/mcp`, else `null` (`app/help/links.ts:10-16`). When null the sheet says assistant setup is unavailable. |
| UI | `HelpSheet` (`app/help/help-sheet.tsx`, h1 `Help`): see §4.2. No actions. |

#### 4. `/unsubscribe` (`app/unsubscribe/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Public; reads no session. |
| Query | `t`: HMAC-signed token `<userId>:<type>:<hex sig>`; `verifyUnsubscribeToken(t)`. Missing/invalid, or the type is not optional → `<UnsubscribeSheet state="invalid" />` (`:23-33`). `done`: `off` → state `off`, `on` → state `on`, anything else → `ask` (`:35`). `done` is cosmetic. |
| Server data | `NOTIFICATIONS[verified.type]` → `label`, `description` (`:28,39-40`). |
| Actions | A plain HTML `<form method="post">` to `/api/unsubscribe?t=<token>` with an `enabled` field; the handler writes the preference and answers `303` to `/unsubscribe?t=…&done=on|off` when `Accept` contains `text/html` (`app/api/unsubscribe/route.ts:62-70`). Invalid token → `400` text `This unsubscribe link is not valid.`; write failure → `500` text `Something went wrong. Please try again.` (`:33-36,50-53`). See §5. |
| Rule | A GET must never change a setting (`app/unsubscribe/page.tsx:9-11`). |

#### 5. `/account` (`app/account/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Signed-in (proxy). |
| Server data | `getNotificationPreferences()`; on failure the notifications section is not printed (`notifications={null}`) (`:9,18`). `idpPublicUrl = process.env.IDP_PUBLIC_URL` is passed for the link to the identity provider (`:17`). |
| Client data | `AccountDetails` reads the user itself (via `useCurrentUser`, see §4.2). |
| Actions | Notification toggles (`setNotificationPreference`, §5). Profile, password and avatar are managed at the IdP via an outbound link. |
| Loading | 3 rows, `Loading your account`. |

#### 6. `/competitions` (`app/competitions/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | Signed-in. `(await getUserFromCookies())!` (`:11`). |
| Server data | `getCompetitions()`; failure → `ErrorPage` with the error text (`:13-14`). Non-admins have `upcoming` competitions filtered out (`:18-22`). `toSeasonRows(visible, getCompetitionStatusFromObject)` → `CompetitionsList` (`:25-27`). |
| Actions | none (rows link to `/competitions/<id>`). |
| Loading | `PageLoading` label `Loading competition...`. Empty state in `CompetitionsList` (§4.1). |

#### 7. `/competitions/[competitionId]` (`app/competitions/[competitionId]/page.tsx`)

| Aspect | Detail |
|---|---|
| Access | `competitionAccess` (§2.0). |
| Server data | In parallel (`:27-38`): `getCompetitionScores({ competitionId })`; `getPropsWithUserForecasts({ userId, competitionId })`; `getMemberCount(competitionId)` only when private; `getCurrentUserRole(competitionId)`. Scores or props failure → `ErrorPage` (`:40-41`). |
| Derived | `fieldSize` = member count when available, else `scores.overallScores.length` (`:43-46`). `now = new Date()` once (`:50`). `buildViewData({ competition, props, scores, fieldSize, currentUserId, now })` (`:51-58`). `canWriteProps = canCreateProps({ isPrivate, role (null if the role call failed), isSiteAdmin })` (`:63-67`). |
| View | `CompetitionOverview` with `data`, `currentUserId`, `now`, `showMembers = is_private`, `newPropHref = /competitions/<id>/props/new` only when `canWriteProps` (`:69-80`). |
| Links out | `Members` (private only) → `/members`; forecast stats → `/forecast-stats`; standings → `/standings`; new prop → `/props/new`; open props → `/props/open`; each prop → `/props/<propId>` (`components/competition-view/competition-overview.tsx:154-273`). |
| Actions | none directly on the overview (see §4.1 for the component). |
| Loading | 5 rows, `Loading competition`. |

#### 8. `/competitions/[competitionId]/standings`

| Aspect | Detail |
|---|---|
| Access | `competitionAccess`. |
| Server data | In parallel: `getCompetitionScores({ competitionId })`, `getCategories()`; either failing → `ErrorPage` (`standings/page.tsx:19-27`). |
| Query | `showIncomplete=1` (exactly `"1"`) → `showIncomplete` true. The page computes `toggleHref`: the same URL with or without `?showIncomplete=1` (`:30-45`). The toggle is a link, so the server re-renders. |
| View | `Standings` (`components/standings/standings.tsx`), props `scores, categories, competitionId, competitionName, currentUserId, showIncomplete, toggleHref`. |

#### 9. `/competitions/[competitionId]/forecast-stats`

| Aspect | Detail |
|---|---|
| Access | `competitionAccess`. |
| Query | `view` ∈ `divisive` \| `boldest` \| `certainty` (`components/forecast-stats/types.ts:5`); anything else → `divisive` (`forecast-stats/page.tsx:19`). |
| Server data | `getForecasts({ competitionId })`; failure → `ErrorPage`. Only binary forecasts are used (`:24-35`). `buildForecastStats({ forecasts, competitionId, competitionName, currentUserId })`. |
| View | `ForecastStats tab data` (h1 competition name, kicker begins `Forecast stats`). |

#### 10. `/competitions/[competitionId]/members`

| Aspect | Detail |
|---|---|
| Access | `competitionAccess`, then: public competition → `InaccessiblePage` title `No membership list`, message `This competition is public, so it has no members list.` (`members/page.tsx:19-26`). |
| Server data | None beyond the gate. Passes `competitionId, competitionName, currentUserId, canManage = isAdmin (competition admin), backHref`. |
| Client data | `MembersPanel` calls `getCompetitionMembers(competitionId)` in an effect inside a transition, through `settleAction` (`members/members-panel.tsx:43-56`). While loading or before the first result: `Loading the roster…`; on failure the error text in red (`.failed`) (`:81-84`). |
| UI | h1 = competition name linking to the overview; kicker `Members · <count>` and `← Overview`; header `Forecaster`; `+ Add member` button only when `canManage` (`:66-98`). |
| Actions | Invite dialog, role change, remove (all §5); each calls `load` again on change (`:104,115`). |

#### 11. `/competitions/[competitionId]/props/open`

| Aspect | Detail |
|---|---|
| Access | `competitionAccess`. |
| Server data | In parallel: `getPropsWithUserForecasts({ userId, competitionId })`, `getCurrentUserRole(competitionId)`; props failure → `ErrorPage` (`props/open/page.tsx:20-29`). Filter: `isOpenInCompetition(p, competition.is_private, now)` (`:33-36`). |
| Passed down | `isAdmin = user.is_admin || role === "admin"`; `canWriteProps = canCreateProps(...)` (`:44-53`). |
| View | `OpenPropsPage` (client) → `OpenProps` with `title = competition name`, `backHref`, `newHref` only if `canWriteProps`, `onSaved = () => router.refresh()` (`props/open/open-props-page.tsx:29-41`). |
| Query | `tab` (`components/open-props/tabs.ts:45`): for this list the "progress" tab set `todo` / `done` / `all` (`tabs.ts:24-26`); written with `router.replace` (`components/open-props/open-props.tsx:404-420`). |
| Actions | Forecast entry per row, prop edit and resolve for admins (§5). |

#### 12 and 13. `/competitions/[competitionId]/props/awaiting` and `/props/resolved`

| Aspect | Detail |
|---|---|
| Shared | Both render `PropListPage` with `bucket` `awaiting` or `resolved` (`props/prop-list-page.tsx:16-55`). |
| Access | `competitionAccess`. |
| Server data | `getPropsWithUserForecasts({ userId, competitionId })`; failure → `ErrorPage`. `resolved = resolvedProps(data)`; `awaiting = awaitingResult(data, isPrivate, new Date())`. |
| View | `LayoutAxis` with `props = buildPropViews({ props: source, isPrivate })`, `resolved` flag, `competitionName`, `backHref`, `buckets = { current, counts: { awaiting, resolved } }`, `competitionId`. e2e expects an h2 starting `Awaiting result` on the awaiting page (`e2e/routes.e2e.ts:85`). |
| Navigation | The bucket picker does `router.push("/competitions/<id>/props/<bucket>")` (`components/prop-list/bucket-picker.tsx:63`). |

#### 14. `/competitions/[competitionId]/props/new`

| Aspect | Detail |
|---|---|
| Access (in order) | NaN id → `ErrorPage` `Invalid competition ID '<raw>'`. No user → `InaccessiblePage` `Not Logged In` / `You must be logged in to create propositions.`. `getCompetitionById` failure → `ErrorPage`. `getCurrentUserRole` failure → `ErrorPage`. `!canCreateProps(...)` → `InaccessiblePage` `Unauthorized` with `Only competition admins can create propositions.` (private) or `Only site admins can create propositions in a public competition.` (public) (`props/new/page.tsx:22-69`). **Does not call `competitionAccess`.** |
| Server data | `getCategories()` (failure → empty list, `:71-72`). |
| Query | `from=<suggestion id>`: when `Number(from)` is an integer, `getSuggestedPropById({ id })`; success seeds `initialText = prop_text`, `initialNotes = notes`; any failure yields an empty form (`:78-83,95-96`). |
| View | `NewPropForm target={{ kind:"competition", id, name, audience: newPropAudience(competition) }} categories userId initialText initialNotes`. h1 competition name, h2 `New prop`. |
| Actions | Create prop (§5.3). |

#### 15. `/competitions/[competitionId]/props/[propId]`

| Aspect | Detail |
|---|---|
| Access | NaN prop id → `ErrorPage` `Invalid prop ID '<raw>'`; then `competitionAccess`. |
| Server data | `getPropById(propId)`; failure → `ErrorPage`; missing row **or `competition_id` differs from the URL's** → `notFound()` (`props/[propId]/page.tsx:31-36`). Then in parallel `getForecasts({ propId })` and `getCurrentUserRole(competition.id)`; forecasts failure → `ErrorPage`. |
| Derived | `isAdmin = user.is_admin || role === "admin"`; `prop = toPropWithUserForecast(propRow, forecasts, user.id)`; `field = buildField(forecasts, user.id)`; `forecasterCount` = distinct `user_id`s; `canForecast = getPropStatusFromProp(prop) === "open"`; `canEdit = isAdmin || prop.prop_user_id === user.id`; `canResolve = canResolveProp({ userId, ownerId: prop.prop_user_id, role, isSiteAdmin })`; `back = { href: /competitions/<id>, label: competition.name }` (`:48-69`). |
| View | `PropSheet`. Actions: forecast entry, edit dialog, resolution dialog (§5). |

#### 16. `/competitions/[competitionId]/scores/user/[userId]`

| Aspect | Detail |
|---|---|
| Access | Signed-in only. No `competitionAccess` call; whatever `getCompetitionById` / `getUserScoreBreakdown` allow (`scores/user/[userId]/page.tsx:24-28`). |
| Server data | NaN ids → `ErrorPage` `Invalid competition or user ID`. In parallel: `getUserFromCookies()`, `getCompetitionById(competitionId)`, `getUserScoreBreakdown({ competitionId, userId })`; either failing → `ErrorPage`. |
| View | `UserScores` with `competitionId, competitionName, userName, isSelf = viewer?.id === userId, overallScore, forecastCount = breakdown.forecastScores.length, sections = buildSections(breakdown), flat = buildFlat(breakdown)`. e2e expects h2 `Your forecasts · 1 resolved` for self (`e2e/routes.e2e.ts:104`). |
| Query | `by` (`components/user-scores/user-scores.tsx:133`): default groups by category; `by=all` shows the flat list (`:152-159`). Client-side only. |

#### 17. `/props`

| Aspect | Detail |
|---|---|
| Access | No user → `InaccessiblePage` `Not signed in` / `You must be signed in to see your props.`. `hasFeatureEnabled({ featureName: "personal-props", userId })` failure → `ErrorPage`; false → `InaccessiblePage` `Not available` / `Personal props are not turned on for your account.` (`app/props/page.tsx:17-41`). |
| Server data | `getPropsWithUserForecasts({ userId, competitionId: null })`; failure → `ErrorPage`. All of the reader's personal props, settled ones included. |
| View | `PersonalPropsPage` → `OpenProps` with `title="Your props"`, `kicker="Personal props"`, `tabs="stage"`, `newHref="/props/new"`, `isAdmin` (always true: every row is editable/resolvable), `onSaved = router.refresh` (`app/props/personal-props-page.tsx:24-36`). |
| Query | `tab` with the "stage" set: `open` / `scoring` / `final` / `all` (`components/open-props/tabs.ts:31-34`). |
| Flag | `personal-props`. |

#### 18. `/props/new`

| Aspect | Detail |
|---|---|
| Access | Same two gates as `/props`, with message `You must be signed in to write a prop.` (`app/props/new/page.tsx:9-33`). |
| Server data | `getCategories()` (failure → `[]`). |
| View | `NewPropForm target={{ kind: "personal" }} categories userId`. h1 `Your props`, h2 `New prop`. |
| Flag | `personal-props`. |

#### 19. `/props/suggest`

| Aspect | Detail |
|---|---|
| Access | Signed-in. No server data. |
| View | `SuggestPropForm` (h1 `Suggest a prop`); action in §5.3. |

#### 20. `/props/[propId]`

| Aspect | Detail |
|---|---|
| Access | Signed-in; `(await getUserFromCookies())!` (`app/props/[propId]/page.tsx:39`). Works for competition props as well as personal ones. |
| Server data | Inside `<Suspense fallback={<LoadingSheet rows={4} label="Loading prop" />}>`. NaN → `ErrorPage` `Invalid prop ID '<raw>'`. `getPropById(propId)` failure → `ErrorPage`; null → `ErrorPage` `Prop not found` (not `notFound()`). `getForecasts({ propId })` failure → `ErrorPage`. If the prop has a competition: `getCurrentUserRole(competition_id)` → `isCompetitionAdmin` (`:41-58`). |
| Derived | `canForecast` as in 15; `canEdit = user.is_admin || isCompetitionAdmin || prop.prop_user_id === user.id`; `canResolve = canResolveProp({ userId, ownerId, role: isCompetitionAdmin ? "admin" : null, isSiteAdmin })`; `back` = the competition (`/competitions/<id>`, its name) when the prop has one, else `{ href: "/props", label: "Your props" }` when the viewer owns it, else undefined (`:60-88`). |
| View | `PropSheet`. e2e expects h2 `Your forecast` (`e2e/routes.e2e.ts:131`). |

#### 21. `/standalone/calibration`

| Aspect | Detail |
|---|---|
| Access | No user → `InaccessiblePage` `Not signed in` / `You must be signed in to see your calibration.` (`app/standalone/calibration/page.tsx:11-19`). |
| Server data | `getForecasts({ userId })`; **failure is swallowed into an empty list** (`:21-35`). Kept: binary forecasts with `resolution !== null`, mapped to `{ forecast, resolvedYes, createdAt (ms), competitionId, competitionName }`. |
| View | `CalibrationSheet forecasts` (client; filters are local state, see §4.2). |

#### 22. `/admin` (`app/admin/page.tsx`)

Static index. h1 `Admin`, kicker `Sections · 7`, seven links with descriptions (`:9-45`):

| Title | href | Description |
|---|---|---|
| Users | `/admin/users` | Browse accounts, manage access, and impersonate users. |
| Competitions | `/admin/competitions` | Create competitions and review their props and resolutions. |
| Announcements | `/admin/announcements` | Email every active user at once. |
| Feature Flags | `/admin/feature-flags` | Toggle features globally or for individual users. |
| Suggested Props | `/admin/suggested-props` | Review propositions submitted by forecasters. |
| Stats | `/admin/stats` | Users, sign-ups, forecasting activity and competitions at a glance. |
| Forecast Progress | `/admin/forecast-progress` | See how far along each forecaster is in a competition. |

#### 23. `/admin/users`

| Aspect | Detail |
|---|---|
| Server data | `handleServerActionResult(await getUsers())`: an `UNAUTHORIZED` code → `redirect("/login")`, any other failure throws to the error boundary (`lib/server-action-helpers.ts:18-27`). `getUserFromCookies()` again for `currentUserId` (marks the viewer's own row) (`app/admin/users/page.tsx:7-14`). |
| View | `UsersTable data currentUserId`. Row actions (impersonate, deactivate/reactivate, etc.) in §5.2. |

#### 24. `/admin/users/[userId]`

| Aspect | Detail |
|---|---|
| Server data | NaN id → `redirect("/admin/users")`. `handleServerActionResult(await getUserById(id))`; falsy user → `redirect("/admin/users")` (`app/admin/users/[userId]/page.tsx:14-23`). |
| View | `UserDetailCard user` (h1 = name). Actions in §5.2. |

#### 25. `/admin/users/[userId]/email`

| Aspect | Detail |
|---|---|
| Server data | As 24, plus: no `user.email` → `redirect("/admin/users/<id>")` (`email/page.tsx:16-30`). |
| View | `SendEmailForm user` (h1 `Email <name>`), markdown body with preview (§5.3, §7.10). |

#### 26. `/admin/competitions`

| Aspect | Detail |
|---|---|
| Server data | `getCompetitions()` then `getProps({})`, sequential; either failure **throws** (error boundary) (`app/admin/competitions/page.tsx:20-30`). Per-competition prop count and resolved count (`resolution_id !== null`) are computed in the page (`:33-63`). |
| UI | h1 `Competitions`; kicker `All competitions · <n>`, `← Admin`, `CreateCompetitionButton`. Empty: `No competitions yet.`. Column heads: `Competition`, `Forecasts due`, `Ends`, `Props`, `Resolved`, (menu) (`:71-110`). |
| Actions | Create, edit, delete competition (§5.2, §5.3). |

#### 27. `/admin/announcements`

Renders `AnnouncementForm` (client) with no server data (`app/admin/announcements/page.tsx:7-9`). h1 `Send an announcement`. The form loads its own recipient count/preview through actions; see §5.3.

#### 28. `/admin/feature-flags`

| Aspect | Detail |
|---|---|
| Server data | `getFeatureFlags()`; failure is **not** thrown: `flags=[]`, `error=<message>` passed to the sheet (`app/admin/feature-flags/page.tsx:6-11`). |
| View | `FeatureFlagsSheet flags error` (h1 `Feature flags`). Actions: set global default, add/remove per-user override (§5.2). |

#### 29. `/admin/suggested-props`

| Aspect | Detail |
|---|---|
| Server data | None; the page is `<Suspense><SuggestedPropsReview /></Suspense>` because the client component uses `useSearchParams` (`app/admin/suggested-props/page.tsx:10-16`). |
| Query | `reviewed` (`app/admin/suggested-props/review-queue.ts:13-15`): `accepted` / `rejected` / `all` filter for the reviewed list; removed from the URL for the default; `router.replace(..., {scroll:false})` (`suggested-props-review.tsx:201-210`). |
| Actions | Accept / reject / reopen a suggestion; after accepting, an offer to create the prop navigates to `/competitions/<id>/props/new?from=<suggestionId>` (`suggested-props-review.tsx:429`). See §5.2. |

#### 30. `/admin/stats`

| Aspect | Detail |
|---|---|
| Server data | `handleServerActionResult(await getAdminStats())` (unauthorised → `/login`, other failure throws) (`app/admin/stats/page.tsx:8`). |
| View | Injects the shared `sheetCss` itself, then `StatsSheet stats` (h1 `Stats`). Charts in §7.9. |

#### 31. `/admin/forecast-progress`

| Aspect | Detail |
|---|---|
| Server data | `getCompetitions()`: failure → `InaccessiblePage` `Competitions unavailable` + the error; empty → `InaccessiblePage` `No competitions` / `There is nothing to report progress on yet.` (`page.tsx:145-162`). `handleServerActionResult(await getUsers())`. Then **two actions per user**: `getUnforecastedProps({ userId, competitionId })` and `getForecasts({ userId, competitionId })` (`:179-199`). Per-user failures are logged, the row is marked `no data`, and `hasErrors` is set (`:202-248`). |
| Query | `competition=<id>`; unknown/missing falls back to the first competition returned (the latest by name, descending) (`:167-173`). The picker does `router.push` (a history entry, on purpose) (`competition-picker.tsx:38-42`). |
| UI | h1 `Forecast progress`; kicker = competition name (link to `/competitions/<id>`) `· <n> forecaster(s) · <m> prop(s)`, `← Admin`; picker; big overall `%`; `<x> of <y> forecasts made · <a> of <b> finished`; columns `Forecaster`, a 0%/50%/100% axis, `Made`, `Left`. Rows sorted: loaded first, then lowest completion, then name (`:268-273`). Empty: `There are no forecasters to report on.` (`:313-314`). |
| Errors | Inline: `<n> forecaster(s) could not be loaded — marked no data below. Check the server logs.` (`:326-331`), and a destructive toast title `Partial Data Loaded`, description `Some user data could not be loaded. Affected users are marked 'no data' below. Check server logs for details.` (`error-toast.tsx:15-24`). |
| Progress rule | `forecasted` excludes forecasts on voided props; `percentComplete = forecasted / (forecasted + unforecasted)`, 0 when the total is 0 (`progress.ts:6-22`). |

### 2.3 Non-page endpoints the browser touches

| Path | Method | Purpose | Auth | Response | Cite |
|---|---|---|---|---|---|
| `/oauth/login` | GET | Starts PKCE: sets `oauth_state`, `oauth_code_verifier`, `oauth_return_url` cookies (httpOnly, 10 min), redirects to the IdP. `?returnUrl=` is kept only if same-site (`safeReturnPath`). Failure → `/login?error=Failed+to+start+login`. | public | 302 | `app/oauth/login/route.ts:11-72` |
| `/oauth/callback` | GET | Exchanges the code, creates/loads the user, sets `token` / `refresh_token` cookies, redirects to the stored return URL. Errors redirect to `/login?error=…` (list under route 2). | public | 302 | `app/oauth/callback/route.ts` |
| `/api/me` | GET | The current `VUser` as JSON, or `null`. `force-dynamic`. | public path | 200 JSON | `app/api/me/route.ts:7-10` |
| `/api/feature-flags/[featureName]` | GET | `true`/`false` for the current user; `false` when signed out or on any error. | behind the proxy (signed-out callers get the login redirect, which the hook reads as `false`) | 200 JSON | `app/api/feature-flags/[featureName]/route.ts:8-37` |
| `/api/unsubscribe` | POST | Acts on an unsubscribe token (`?t=`); `enabled` from query or form, default false. | token in URL | 303 / 200 text / 400 / 500 | `app/api/unsubscribe/route.ts:23-101` |
| `/api/health` | GET | Health probe. | public | n/a | `app/api/health/route.ts` |
| `/monitoring` | POST | Sentry tunnel (`tunnelRoute`). | public | n/a | `next.config.mjs` (`tunnelRoute: "/monitoring"`), `proxy.ts:23-28` |
| `/mcp`, `/.well-known/oauth-protected-resource/mcp` | n/a | MCP server and its metadata; not used by the web UI except that `/help` prints the URL. | bearer token | n/a | `app/mcp/route.ts` |

---

## 3. Navigation and chrome

Order on every page, top to bottom (`app/layout.tsx:49-54`): `StatusIndicatorStack` → `NavBar` → page → `Toaster`.

### 3.1 Status banners (`components/status-indicators/`)

Rendered by `StatusIndicatorStack` (`status-indicator-stack.tsx:16-24`) as full-width strips above the navbar, in this order. Each strip is `StatusIndicator` (`status-indicator.tsx:34-50`): classes `w-full py-1.5 text-center text-sm font-medium` + `riso-banner` (variants `info`, `accent`, `success`) or `riso-banner alarm` (variants `warning`, `danger`).

| Banner | Shown when | Text | Variant | Server or client | Cite |
|---|---|---|---|---|---|
| Environment | `process.env.ENV` (default `local`) is not `prod`, and `VERCEL !== "1"` | `<ENV uppercased> ENVIRONMENT`, e.g. `LOCAL ENVIRONMENT`, `STAGING ENVIRONMENT` | `warning` (alarm) for every non-prod environment | server component reading env | `environment-indicator.tsx:4-20`, `lib/environment.ts:50-52` |
| Impersonation | `getImpersonatingAdmin()` and `getUserFromCookies()` both non-null | `Viewing as **<impersonated name>**` and a button `Stop impersonating` (`Stopping…` while pending, disabled) | `warning` | server wrapper + client inner | `impersonation-indicator-wrapper.tsx:4-15`, `impersonation-indicator.tsx:13-54` |
| Admin panel | viewer is a site admin and `pathname.startsWith("/admin")` | `Admin Panel` | `accent` | server wrapper (role) + client inner (`usePathname`) | `admin-panel-indicator-wrapper.tsx:4-12`, `admin-panel-indicator.tsx:6-14` |

Note: CLAUDE.md says "blue banner" for local and "yellow" for dev/staging; the code prints all non-prod environments in the same alarm style (`environment-indicator.tsx:12-18`).

Stop impersonating: calls `stopImpersonation()` (`lib/auth/impersonation.ts`), then `router.push("/admin/users")` and `router.refresh()`. On a throw: toast title `Error`, description `Failed to stop impersonation. Please try again.`, destructive (`impersonation-indicator.tsx:19-35`). Starting impersonation is on the admin users pages (§5.2). The impersonation cookie is `impersonate`, signed, valid one hour (`lib/get-user.ts:12-13`).

### 3.2 Navbar (`components/navbar/navbar.tsx`, `"use client"`)

Data it loads in the browser:

| Data | How | Cite |
|---|---|---|
| Current user | `useCurrentUser()` → SWR key `/api/me` | `navbar.tsx:48`, `hooks/useCurrentUser.ts:12-18` |
| `personal-props` flag | `useFeatureFlag("personal-props")` → SWR key `/api/feature-flags/personal-props` | `navbar.tsx:49`, `hooks/useFeatureFlag.ts:11-17` |
| Competitions | once the user request settles: `settleAction(getCompetitions)` (a server action called from an effect; deps `[isLoading, user?.is_admin]`). Failure → `console.warn`, list unchanged. Non-admins: `upcoming` competitions removed. | `navbar.tsx:54-76` |

Structure: `<nav class="riso-nav">`, a 64px-high row (`h-16`), left group and right group (`navbar.tsx:174-273`).

Left group:

| Element | Who sees it | Detail | Cite |
|---|---|---|---|
| Hamburger (`Menu` icon, sr-only `Toggle menu`) | signed-in, below `md` | opens a left `Sheet` drawer (300px, 400px from `sm`), containing the wordmark linking `/` and the same links as the desktop bar; groups expand/collapse in place with a chevron; choosing a link closes the drawer | `navbar.tsx:179-232`, `mobile-dropdown-item.tsx` |
| Wordmark (brand mark + `Haruspex`) | everyone | link to `/`, `aria-label="Haruspex home"` | `navbar.tsx:234-240`, `wordmark.tsx` |
| Link bar | signed-in, `md` and up | Radix `NavigationMenu`; plain links are `NavigationMenuLink href` (a bare anchor), groups are dropdown panels | `navbar.tsx:242-263`, `dropdown-navbar-item.tsx` |

Items, in display order:

| # | Item | Who | Contents |
|---|---|---|---|
| 1 | `Admin` (dropdown, 2-column panel) | site admin (`user.is_admin`; `unshift`ed so it is first) | `Users` `/admin/users`; `Competitions` `/admin/competitions`; `Announcements` `/admin/announcements`; `Feature Flags` `/admin/feature-flags`; `Suggested Props` `/admin/suggested-props`; `Stats` `/admin/stats`; `Forecast Progress` `/admin/forecast-progress` (icons Users, Medal, Megaphone, Flag, MessageCircle, Activity, BarChartHorizontal) (`navbar.tsx:131-167`) |
| 2 | `Competitions` (dropdown with sections) | signed-in, only when at least one competition loaded | section `Private` (competitions with `is_private`), section `Public`; a section is omitted when empty; each entry links `/competitions/<id>` with a Medal icon (`navbar.tsx:90-111`) |
| 3 | `Your props` → `/props` | signed-in with `personal-props` | (`navbar.tsx:115-121`) |
| 4 | `Calibration` → `/standalone/calibration` | signed-in | (`navbar.tsx:123-129`) |

There is no navbar link to `/competitions`, `/props/suggest`, `/admin` (index), `/account` or `/help`; the last two are in the user menu, the others are reached from page content.

Right group (`navbar.tsx:267-271`), left to right:

| Element | Who | Behaviour | Cite |
|---|---|---|---|
| `UserStatus` | everyone | Loading: a pulsing 36px placeholder (`role="status"`, sr-only `Loading…`). Signed out: `<a class="riso-btn" href="/oauth/login">Sign in</a>` (a plain anchor on purpose, so nothing prefetches the PKCE route). Signed in: an icon button (avatar image 36×36 via `next/image` if `picture_url`, else `UserRoundPen` for admins or `User2`), sr-only `User menu`, opening a dropdown. | `user-status.tsx:23-103` |
| User menu | signed-in | Label: the user's name and `Administrator` or `User`. Items: `Account Settings` → `/account`; `Help` → `/help`; `Log out`. | `user-status.tsx:61-86` |
| Bug button | signed-in | `Bug` icon, title/sr-only `Report a problem`; opens `BugReportDialog` | `components/bug-report/bug-report-button.tsx:25-61` |
| Theme toggle | everyone | Icon button, sr-only `Toggle theme`; sets `dark` if `resolvedTheme` is not dark, else `light`. Both icons are always rendered; CSS shows one (`dark:hidden` / `hidden dark:block`). | `theme-toggle.tsx:19-34` |

Sign-out (`hooks/useLogout.ts:5-19`): calls the `logout()` server action (clears the `token` cookie only and `revalidatePath("/")`, `lib/auth/logout.ts:6-17`), logs `Logged out` to the console, `mutate()`s `/api/me`, then `router.push("/login")`. No toast.

Bug report dialog (`components/bug-report/bug-report-dialog.tsx`): title `Report a problem`; description `Something broken, wrong or confusing? Say what you were doing and what happened. The page you’re on and your account are attached.`; one textarea labelled `What went wrong?`, placeholder `I opened a prop and the chart was empty…`, 7 rows, counter against 5,000 characters; buttons `Cancel` and `Send →` (`Sending…` while pending; disabled when empty after trim, over the limit, or sending). On success the description becomes `Thanks — your report is in.` with a single `Close →` button, and the text is cleared on close. On failure the field error is `That didn’t send. Your text is still here; try again in a moment.` and the text is kept. The dialog cannot be closed while sending (`:46-66,74-98,122-128`). Sending is `Sentry.sendFeedback({ message, name, email, url: window.location.href, source: "navbar-bug-button", tags: { user_id } }, { includeReplay: true })` (`bug-report-button.tsx:32-44`).

### 3.3 Theme

`<ThemeProvider attribute="class">` from `next-themes` with no other props (`app/layout.tsx:49`), `suppressHydrationWarning` on `<html>` (`:45`). A second toggle lives in the landing page colophon: a text button showing `Print it on black` (light) / `Print it on white` (dark), both rendered and switched by CSS (`components/landing-theme-toggle.tsx:18-31`). Details in §7.4.

### 3.4 In-page navigation conventions

| Pattern | Where | Cite |
|---|---|---|
| The h1 is a link back to the parent (competition overview or list) | members, open props, form sheets | `members-panel.tsx:66-68`, `components/open-props/open-props.tsx:460`, `components/form-sheet/form-sheet.tsx:107` |
| A kicker-row "aside" link: `← Overview`, `← Admin` | members, admin competitions, forecast progress | `members-panel.tsx:76-78`, `app/admin/competitions/page.tsx:81-83`, `app/admin/forecast-progress/page.tsx:298-300` |
| Filters write the query string with `router.replace(..., { scroll: false })`; a control that loads a different data set uses `router.push` | season filter, open-props tabs, suggested-props filter vs. competition picker, bucket picker | `season-filter.tsx:41`, `open-props.tsx:418`, `suggested-props-review.tsx:208`, `competition-picker.tsx:41`, `bucket-picker.tsx:63` |

---

## 4. Component inventory

Totals across the three inventories below:

| Group | Files | Portable as-is | Portable after a Next import swap | Needs rewriting |
|---|---|---|---|---|
| 4.1 `components/` (excluding `ui`) | 77 (50 component files, 27 helpers) | 42 | 18 | 17 |
| 4.2 Beside pages in `app/` | 38 | 14 | 10 | 14 |
| 4.3 `components/ui` | 16 | 16 | 0 | 0 |
| 4.4 `hooks/` | 6 | 5 | 0 | 1 |
| **Total** | **137** | **77** | **28** | **32** |

The 31 `page.tsx` files, 2 layouts, 12 `loading.tsx`, `error.tsx`, `global-error.tsx` and `not-found.tsx` are documented in §2 and are all "needs rewriting" (server components, or Next file conventions).

### 4.1 components/ (excluding components/ui)

All paths below are relative to the repo root. Line numbers refer to the files as they stand in the `factory-ci` worktree. `*.test.*` and `*.stories.*` files are not rows; the "Story?" column records whether a sibling story exists.

Conventions used in the table:

- **Directive**: `"use client"` = file starts with that directive. `server (async)` = no directive and the export is an `async` function component (can only render on the server). `server` = no directive and it only works on the server for another reason (stated). `shared` = no directive, pure, renders on either side. `helper` = not a component (types, pure functions, fixtures, hook, barrel).
- **Server/Next imports**: only imports from `@/lib/db_actions*`, `@/lib/core*`, `@/lib/database`, `@/lib/auth*`, `@/lib/get-user`, other `"use server"` modules, `next/*`, `@sentry/nextjs`. "type" = `import type` (erased at build); "runtime" = a real import. `@/lib/db_actions` is a barrel (`lib/db_actions/index.ts:1-5`) that re-exports modules which each start with `"use server"` (`lib/db_actions/props.ts:1`, `competitions.ts:1`, `competition-members.ts:1`), so every runtime symbol imported from it is a server action. `@/lib/get-user` (`lib/get-user.ts:1`), `@/lib/auth/impersonation` (`:1`) and `@/lib/auth/logout` (`:1`) are also `"use server"` modules.
- No file in scope imports `@/lib/core*`, `@/lib/database`, `next/headers`, `next/cache` or `next/server` directly.
- **`useServerAction`** (`hooks/use-server-action.ts:24-121`) is the wrapper nearly every mutating component uses. Its behaviour is the same everywhere and is not repeated per component: on `result.success` it shows a toast `{ title: "Success", description: <successMessage> }` (`:53-58`, default message "Operation completed successfully" `:40`) then calls `onSuccess(result.data)` (`:60-62`); on a returned failure it sets `error` to `result.error`, shows a destructive toast `{ title: "Error", description: result.error }` (`:66-78`) and calls `onError`; on a thrown error it does the same with `describeThrownError(err, "An unexpected error occurred")` (`:86-102`). It exposes `{ execute, isLoading, error, validationErrors }`. Most forms additionally print `error` inline through `Refusal` ("That didn't save" + message, `components/form-sheet/form-sheet.tsx:73-80`), so a failure is shown twice (toast and inline).

#### (a) File table

##### components/ (top-level files)

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/inaccessible-page.tsx` (12) | `InaccessiblePage` | server (async) — `export async function` with no `await` (`:4`) | `title: string`<br>`message: string` | none directly (renders `StopSheet`, which imports `next/link`) | no | needs rewriting (trivial: it is declared `async`, which a client-rendered component cannot be; drop `async`. Body is just `<StopSheet code="Locked" title message />`, `:11`) |
| `components/landing-theme-toggle.tsx` (31) | `LandingThemeToggle` | `"use client"` | none | none (`next-themes` `useTheme`, runtime — a plain React library, not a Next API) | no | portable as-is |
| `components/local-date.tsx` (20) | `LocalDate` | `"use client"` | `date: Date`<br>`includeTime?: boolean` (default `false`) | none (`@/lib/time-utils`, `@/hooks/getBrowserTimezone`, both pure) | no | portable as-is |
| `components/markdown.tsx` (49) | `MarkdownRenderer` | shared | `children: string`<br>`className?: string` | none (`markdown-to-jsx`) | no | portable as-is |
| `components/signed-out-landing.tsx` (779) | `SignedOutLanding` (internal: `Gauge`, `dialPoint`, `valueToRotation`, `needlePath`, `PENALTIES`, `css`) | shared (in practice server: `next/font/google` runs at build) | none | `next/font/google` runtime: `Archivo`, `Roboto_Mono` (`:1`, used `:24-33`) | no | portable after swapping `next/font/google` (load Archivo + Roboto Mono yourself and set the CSS variables `--hx3-sans` / `--hx3-mono` on the `.hx3` root, which is all `archivo.variable` / `robotoMono.variable` do, `:678`) |

##### components/brand

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/brand/haruspecs.tsx` (71) | `Haruspecs` | shared | `width?: number` (default `52`)<br>`className?: string`<br>`title?: string` | none | no (shown inside `navbar/wordmark.stories.tsx`) | portable as-is |

##### components/bug-report

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/bug-report/bug-report-button.tsx` (61) | `BugReportButton` | `"use client"` | `user: { id: number; name: string; email: string }` | `@sentry/nextjs` runtime: `* as Sentry` (uses `Sentry.sendFeedback`, `:33`) | no | portable after swapping `@sentry/nextjs` → `@sentry/react` (same `sendFeedback(params, { includeReplay: true })` call; needs the browser SDK initialised with feedback + replay) |
| `components/bug-report/bug-report-dialog.tsx` (139) | `BugReportDialog`, `BUG_REPORT_MAX_LENGTH` (= `5_000`) | `"use client"` | `open: boolean`<br>`onOpenChange: (open: boolean) => void`<br>`send: (message: string) => Promise<void>`<br>`initialMessage?: string` (default `""`) | none | yes, `bug-report-dialog.stories.tsx` | portable as-is |

##### components/competition-stamp

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/competition-stamp/competition-stamp.tsx` (42) | `CompetitionStamp`, `seasonStateOf(status: CompetitionStatus): SeasonState`, type `SeasonState = "upcoming" \| "open" \| "scoring" \| "final"` | shared | `state: SeasonState` | none (`import type { CompetitionStatus }` from `@/lib/competition-status`, pure) | yes, `competition-stamp.stories.tsx` | portable as-is |

##### components/competition-view

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/competition-view/build-view-data.ts` (136) | `buildViewData({ competition, props, scores, fieldSize, currentUserId, now }): CompetitionViewData` | helper | n/a (args: `competition: Competition`, `props: PropWithUserForecast[]`, `scores: CompetitionScore`, `fieldSize: number`, `currentUserId: number`, `now: Date`) | `@/lib/db_actions` type: `CompetitionScore` (`:7`) | n/a (has test) | portable as-is |
| `components/competition-view/competition-overview.tsx` (287) | `CompetitionOverview` | shared | `data: CompetitionViewData`<br>`currentUserId: number`<br>`now: Date`<br>`showMembers?: boolean` (default `false`)<br>`newPropHref?: string` | `next/link` runtime: `Link` | yes, `competition-view.stories.tsx` (`title: "Competition/Overview"`) | portable after swapping `next/link` → router `Link` |
| `components/competition-view/fixtures.ts` (141) | `NOW`, `CURRENT_USER_ID` (= 9), `midSeason`, `preSeason`, `scoringSeason`, `finalSeason`, `privateSeason`, `emptyPrivateSeason` (all `CompetitionViewData`) | helper (story fixtures) | n/a | none | n/a | portable as-is |
| `components/competition-view/sheet.tsx` (550) | `sheetCss` (the `.hxc` sheet), `ordinal`, `BigRank`, `daysUntil`, `DueLabel`, `rankStandings`, `Board`, `Routes`, `ScoreLine` (internal: `Row`) | shared | `BigRank`: `n: number`<br>`DueLabel`: `deadline: Date \| null`, `now: Date`<br>`Board`: `standings: Standing[]`, `currentUserId: number`, `limit?: number`, `showIncomplete?: boolean` (default `false`), `moreHref?: string`<br>`Routes`: `competitionId: number`, `counts: { open: number; unresolved: number; resolved: number }`<br>`ScoreLine`: `score: number`, `field: number`, `nextDue?: number \| null`<br>`Row` (internal): `s: Standing & { rank: number }`, `isMine: boolean` | `next/link` runtime: `Link` | via `competition-view.stories.tsx` only | portable after swapping `next/link` → router `Link` |
| `components/competition-view/types.ts` (70) | types `Standing`, `OpenProp`, `YourStanding`, `CompetitionViewData`; re-exports `SeasonPhase`, `SeasonState` | helper | n/a | none | n/a | portable as-is |

##### components/competitions-list

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/competitions-list/competitions-list.tsx` (252) | `CompetitionsList`, `toSeasonRows(competitions, statusOf): SeasonRow[]`, interface `SeasonRow { id: number; name: string; status: CompetitionStatus; isPrivate: boolean; forecastsClose: Date \| null; end: Date \| null }` | shared (renders the client `LocalDate`) | `seasons: SeasonRow[]`<br>`now?: Date` (default `new Date()`) | `next/link` runtime: `Link` | yes, `competitions-list.stories.tsx` | portable after swapping `next/link` → router `Link` |

##### components/dashboard

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/dashboard/build-standing.ts` (67) | `buildStanding({ competition, scores, currentUserId, now }): Standing` | helper | n/a | `@/lib/db_actions` type: `CompetitionScore` | n/a (has test) | portable as-is |
| `components/dashboard/dashboard-view.fixtures.ts` (88) | `standingsFixture: Standing[]`, `resolvedFixture: ResolvedItem[]` | helper (story fixtures) | n/a | none | n/a | portable as-is |
| `components/dashboard/dashboard-view.tsx` (533) | `DashboardView`, `ordinal`, type `SeasonPhase = "live" \| "scoring" \| "final"`, interfaces `Standing { id; name; phase: SeasonPhase; isPrivate: boolean; leaders: { userId: number; userName: string; score: number }[]; you: { rank: number; score: number } \| null; fieldSize: number }`, `ResolvedItem { forecastId: number; propId: number; propText: string; forecast: number; resolution: boolean }` (internal: `Rank`, `FeaturedSeason`, `CompactSeason`, `Half`) | shared (renders the client `SeasonFilter`) | `standings: Standing[]`<br>`resolved: ResolvedItem[]`<br>`showAll?: boolean` (default `false`)<br>`hiddenCount?: number` (default `0`) | `next/link` runtime: `Link` | yes, `dashboard-view.stories.tsx` | portable after swapping `next/link` → router `Link` (and its child `SeasonFilter`, next row) |
| `components/dashboard/riso-dashboard.tsx` (81) | `RisoDashboard` | server (async) | `user: VUser`<br>`showAll?: boolean` (default `false`) | `@/lib/db_actions` runtime: `getCompetitions`, `getCompetitionScores`, `getRecentlyResolvedForecasts` (`:1-2`) | no | needs rewriting (async server component that awaits `getCompetitions()`, then `getCompetitionScores({ competitionId })` once per non-upcoming competition, and `getRecentlyResolvedForecasts({ userId, limit: 4 })`) |
| `components/dashboard/season-filter.tsx` (51) | `SeasonFilter` | `"use client"` | `showAll: boolean` | `next/navigation` runtime: `usePathname`, `useRouter`, `useSearchParams` | no | portable after swapping `next/navigation` → router equivalents (`useLocation`/`useNavigate({ replace: true })`/`useSearchParams`) |
| `components/dashboard/visible-seasons.ts` (33) | `SHOW_PARAM` (= `"show"`), `wantsAll(params): boolean`, `visibleSeasons(standings, showAll): Standing[]` | helper | n/a | none | n/a (has test) | portable as-is |

##### components/dialogs

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/dialogs/prop-edit-dialog.tsx` (211) | `PropEditDialog` | `"use client"` | `prop: VProp & { options?: PropOptionSummary[] }`<br>`isOpen: boolean`<br>`onClose: () => void` | `@/lib/db_actions/props` runtime: `updateProp` (`:14`)<br>`@/lib/db_actions` runtime: `updatePropOptions` (`:15`)<br>`next/navigation` runtime: `useRouter` (`:17`) | yes, `prop-edit-dialog.stories.tsx` | needs rewriting (calls server actions `updateProp` and `updatePropOptions` directly; `router.refresh()` to re-read) |
| `components/dialogs/resolution-dialog.tsx` (335) | `ResolutionDialog` | `"use client"` | `prop: VProp & { options?: PropOptionSummary[] }`<br>`isOpen: boolean`<br>`onClose: () => void` | `@/lib/db_actions/props` runtime: `resolveProp`, `unresolveProp` (`:14`)<br>`next/navigation` runtime: `useRouter` (`:16`) | yes, `resolution-dialog.stories.tsx` | needs rewriting (calls server actions `resolveProp` and `unresolveProp` directly; `router.refresh()`) |
| `components/dialogs/resolution-request.ts` (90) | types `BinaryChoice = "true" \| "false" \| "void" \| "unresolved"`, `ChoiceMode = "resolved" \| "void" \| "unresolved"`, `ResolutionRequest`; `initialBinaryChoice(prop)`, `initialChoiceMode(prop)`, `resolutionRequest({ propId, notes, binaryChoice \| choice })` | helper | n/a | none (`import type { OptionOutcome }` from `@/lib/choice-forecast`, pure) | n/a (has test) | portable as-is |

##### components/email-body-field

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/email-body-field/email-body-field.tsx` (148) | `EmailBodyField`, `emailBodyFieldCss` | `"use client"` | `id: string`<br>`value: string`<br>`limit: number`<br>`error?: string`<br>`registration: UseFormRegisterReturn`<br>`placeholder?: string`<br>`initiallyPreviewing?: boolean` (default `false`) | none (`@/lib/email-markdown` `renderEmailMarkdown`, runtime, pure `marked` wrapper) | yes, `email-body-field.stories.tsx` | portable as-is |

##### components/forecast-card

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/forecast-card/choice-entry.ts` (86) | type `ChoiceEntryValues = Record<number, number \| null>`; `valuesFromOptions`, `entryTotalPercent`, `isEntryComplete`, `entriesEqual`, `toProbabilities` | helper | n/a | none (type-only from `@/lib/prop-kind`, `@/types/db_types`) | n/a (has test) | portable as-is |
| `components/forecast-card/use-choice-forecast-entry.ts` (113) | hook `useChoiceForecastEntry(prop: PropWithUserForecast, { onSaved }?: { onSaved?: () => void })` → `{ kind, optionIds, values, setValue, hasChanges, canSave, isSaving, save, cancel }` | `"use client"` (helper: hook) | n/a | `@/lib/db_actions` runtime: `saveChoiceForecast` (`:6`) | n/a | needs rewriting (calls server action `saveChoiceForecast` directly via `useServerAction`) |

##### components/forecast-stats

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/forecast-stats/build-stats.ts` (140) | `mean`, `quantile`, `MIN_FOR_BOX` (= 4), `MIN_FOR_BOLD` (= 3), `buildForecastStats({ forecasts, competitionId, competitionName, currentUserId }): ForecastStatsData` (internal `BOLDEST_SHOWN` = 8) | helper | n/a | none (`import type { BinaryForecast }` from `@/lib/binary-forecast`) | n/a | portable as-is |
| `components/forecast-stats/forecast-stats.fixtures.ts` (53) | `CURRENT_USER_ID` (= 9), `forecastsFixture`, `emptyForecastsFixture` | helper (story fixtures) | n/a | none | n/a | portable as-is |
| `components/forecast-stats/forecast-stats.tsx` (658) | `ForecastStats` (internal: `Head`, `Tip`, `Axis`) | `"use client"` | `data: ForecastStatsData`<br>`tab?: Tab` (default `"divisive"`) | `next/link` runtime: `Link` (also uses its `replace` and `scroll={false}` props, `:426-427`) | yes, `forecast-stats.stories.tsx` | portable after swapping `next/link` → router `Link` (`replace`; router must not scroll to top on the tab change) |
| `components/forecast-stats/types.ts` (52) | type `Tab = "divisive" \| "boldest" \| "certainty"`, `TAB_IDS`, interfaces `PropSpread`, `BoldTake`, `Certainty`, `ForecastStatsData` | helper | n/a | none | n/a | portable as-is |

##### components/form-sheet

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/form-sheet/form-sheet.tsx` (122) | `Field`, `Refusal`, `FormSheet` | shared | `Field`: `label: string`, `htmlFor?: string`, `labelId?: string`, `optional?: boolean` (default `false`), `hint?: string`, `count?: [number, number]`, `error?: string`, `children: React.ReactNode`<br>`Refusal`: `message: string`<br>`FormSheet`: `title: string`, `kicker: string`, `back?: { href: string; label: string }`, `lede?: string`, `extraCss?: string` (default `""`), `children: React.ReactNode` | `next/link` runtime: `Link` (only `FormSheet` uses it) | yes, `form-sheet.stories.tsx` (`title: "Chrome/FormSheet"`) | portable after swapping `next/link` → router `Link` |

##### components/forms

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/forms/competition-form-schema.ts` (71) | `competitionFormSchema` (zod) | helper | n/a | none | n/a (tested by `create-edit-competition-form.test.ts`) | portable as-is |
| `components/forms/create-edit-competition-form.tsx` (236) | `CreateEditCompetitionForm` | `"use client"` | `initialCompetition?: EditableCompetition` (= `Pick<Competition, "id" \| "name" \| "is_private" \| "forecasts_open_date" \| "forecasts_close_date" \| "end_date">`)<br>`onSubmit?: () => void` | `@/lib/db_actions` runtime: `createCompetition`, `updateCompetition` (`:11`) | yes, `create-edit-competition-form.stories.tsx` | needs rewriting (calls server actions `createCompetition` / `updateCompetition` directly) |
| `components/forms/new-prop-form.tsx` (384) | `NewPropForm`, type `PropTarget = { kind: "competition"; id: number; name: string; audience: NewPropAudience \| null } \| { kind: "personal" }` | `"use client"` | `target: PropTarget`<br>`categories: Category[]`<br>`userId: number`<br>`initialText?: string` (default `""`)<br>`initialNotes?: string \| null` (default `null`) | `@/lib/db_actions` runtime: `createProp` (`:21`)<br>`next/link` runtime: `Link` (`:4`)<br>`next/navigation` runtime: `useRouter` (`:6`) | no | needs rewriting (calls server action `createProp` directly; `router.push` on success) |
| `components/forms/options-editor.tsx` (99) | `OptionsEditor` | `"use client"` | `value: string[]`<br>`onChange: (value: string[]) => void`<br>`disabled?: boolean` (default `false`)<br>`errors?: string[]` (default `[]`)<br>`ariaLabelledBy?: string` | none (`@/lib/prop-kind` constants, pure) | yes, `options-editor.stories.tsx` | portable as-is |
| `components/forms/prop-form-schema.ts` (55) | `propKindSchema`, `propOptionsSchema`, type `PropOptionField`, `defaultOptionFields()`, `refineKindOptions(data, ctx)` | helper | n/a | none (`@/lib/choice-forecast`, `@/lib/prop-kind`, pure) | n/a (has test) | portable as-is |

##### components/members

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/members/index.ts` (2) | re-exports `MembersSheet`, `membersCss`, `InviteMemberDialog` | helper (barrel) | n/a | none directly | n/a | portable as-is |
| `components/members/invite-member-dialog.tsx` (275) | `InviteMemberDialog` | `"use client"` | `competitionId: number`<br>`isOpen: boolean`<br>`onClose: () => void`<br>`onMemberChange?: () => void` | `@/lib/db_actions/competition-members` runtime: `addCompetitionMemberById`, `getEligibleMembers`; type: `CompetitionRole` (`:31-35`)<br>`next/navigation` runtime: `useRouter` (`:4`) | yes, `invite-member-dialog.stories.tsx` | needs rewriting (calls server actions `getEligibleMembers` on open and `addCompetitionMemberById` on submit; `router.refresh()`) |
| `components/members/members-sheet.tsx` (305) | `MembersSheet`, `membersCss` (internal: `MemberRow`) | `"use client"` | `MembersSheet`: `members: CompetitionMemberRow[]`, `competitionId: number`, `currentUserId: number`, `canManage: boolean`, `onChange?: () => void`<br>`MemberRow` (internal): `member: CompetitionMemberRow`, `competitionId: number`, `currentUserId: number`, `canManage: boolean`, `isOnlyAdmin: boolean`, `onChange?: () => void` | `@/lib/db_actions/competition-members` runtime: `removeCompetitionMember`, `updateMemberRole`; type: `CompetitionMemberRow`, `CompetitionRole` (`:24-29`)<br>`next/navigation` runtime: `useRouter` (`:4`) | yes, `members-sheet.stories.tsx` | needs rewriting (calls server actions `removeCompetitionMember` and `updateMemberRole` directly; `router.refresh()`) |

##### components/navbar

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/navbar/dropdown-navbar-item.tsx` (68) | `DropdownNavbarItem` (internal: `LinkItem`) | `"use client"` | `group: NavLinkGroup`<br>`LinkItem` (internal): `NavLink` spread (`href`, `label`, `icon`) | `next/link` runtime: `Link` | no | portable after swapping `next/link` → router `Link` |
| `components/navbar/index.ts` (1) | `NavBar` (re-export of the default) | helper (barrel) | n/a | none directly | n/a | portable as-is |
| `components/navbar/mobile-dropdown-item.tsx` (70) | `MobileDropdownItem` (internal: `MobileLinkItem`) | `"use client"` | `group: NavLinkGroup`<br>`isExpanded: boolean`<br>`onToggle: () => void` | `next/link` runtime: `Link` | no | portable after swapping `next/link` → router `Link` |
| `components/navbar/nav-types.ts` (18) | types `NavLink { href: string; label: string; icon?: ReactElement }`, `NavLinkSection { heading: string; links: NavLink[] }`, `NavLinkGroup { label: string; links?: NavLink[]; sections?: NavLinkSection[] }` | helper | n/a | none | n/a | portable as-is |
| `components/navbar/navbar.tsx` (275) | default `NavBar` | `"use client"` | none | `@/lib/db_actions/competitions` runtime: `getCompetitions` (`:38`)<br>`next/link` runtime: `Link` (`:14`)<br>(also `@/hooks/useCurrentUser` → `GET /api/me`, `@/hooks/useFeatureFlag` → `GET /api/feature-flags/personal-props`, both plain `fetch` via SWR) | no | needs rewriting (calls server action `getCompetitions` from a client effect, `:59`) |
| `components/navbar/theme-toggle.tsx` (34) | default `ThemeToggle` | `"use client"` | none | none (`next-themes`) | no | portable as-is |
| `components/navbar/user-status.tsx` (103) | `UserStatus` | `"use client"` | none | `next/link` runtime: `Link` (`:18`)<br>`next/image` runtime: `Image` (`:19`)<br>indirect: `@/hooks/useLogout` calls the server action `logout` from `@/lib/auth` (`hooks/useLogout.ts:3,10`) | no | portable after swapping `next/link` → router `Link` and `next/image` → `<img>` — but only once the `useLogout` hook it calls is reimplemented (that hook, outside this scope, invokes the `logout` server action) |
| `components/navbar/wordmark.tsx` (32) | `Wordmark` | shared | `className?: string` | none | yes, `wordmark.stories.tsx` | portable as-is |

##### components/open-props

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/open-props/open-props.tsx` (547) | `OpenProps`, re-export `pct` (`:547`) (internal: `EntryRow`, `STATUS_WORD`) | `"use client"` | `OpenProps`: `props: PropWithUserForecast[]`, `title: string`, `kicker?: string` (default `"Open props"`), `tabs?: Tabs` (default `"forecast"`), `backHref?: string`, `newHref?: string`, `currentUserId: number`, `isAdmin?: boolean` (default `false`), `onSaved: () => void`<br>`EntryRow` (internal): `prop: PropWithUserForecast`, `currentUserId: number`, `isAdmin: boolean`, `onSaved: () => void` | `@/lib/db_actions` runtime: `createForecast`, `updateForecast` (`:29`)<br>`next/link` runtime: `Link` (`:3`)<br>`next/navigation` runtime: `usePathname`, `useRouter`, `useSearchParams` (`:5`)<br>indirect: `saveChoiceForecast` via `useChoiceForecastEntry`; `updateProp`/`updatePropOptions` via `PropEditDialog` | yes, `open-props.stories.tsx` | needs rewriting (calls server actions `createForecast` / `updateForecast` directly, plus `saveChoiceForecast` through the hook) |
| `components/open-props/tabs.ts` (93) | types `Tabs = "forecast" \| "stage"`, `Choice = "todo" \| "done" \| "open" \| "scoring" \| "final" \| "all"`; `CHOICES`, `TAB_PARAM` (= `"tab"`), `DEFAULT_CHOICE` (`forecast: "todo"`, `stage: "all"`), `resolveChoice`, `forecastProgress`, `matches` | helper | n/a | none (`@/lib/prop-status` runtime, pure) | n/a (has test) | portable as-is |

##### components/pages

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/pages/error-page.tsx` (22) | default `ErrorPage` | shared | `title: string`<br>`children?: React.ReactNode` | none directly (renders `StopSheet`) | no | portable as-is |

##### components/prop-list

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/prop-list/bucket-picker.tsx` (73) | `BucketPicker`, type `Bucket = "awaiting" \| "resolved"` | `"use client"` | `competitionId: number`<br>`current: Bucket`<br>`counts: Record<Bucket, number>` | `next/navigation` runtime: `useRouter` (`:3`) | no | portable after swapping `next/navigation` `useRouter().push` → router `navigate` |
| `components/prop-list/build-prop-views.ts` (64) | `buildPropViews({ props, isPrivate }): PropView[]`, `awaitingResult(props, isPrivate, now)`, `resolvedProps(props)` | helper | n/a | none (type-only `@/types/db_types`) | n/a | portable as-is |
| `components/prop-list/fixtures.ts` (275) | `unresolvedFixture: PropView[]`, `resolvedFixture: PropView[]` | helper (story fixtures) | n/a | none | n/a | portable as-is |
| `components/prop-list/layout-axis.tsx` (468) | `LayoutAxis`, `axisCss` (internal: `ClaimLink`) | shared (renders the client `BucketPicker`) | `props: PropView[]`<br>`resolved: boolean`<br>`competitionName?: string`<br>`backHref?: string`<br>`buckets?: { current: Bucket; counts: Record<Bucket, number> }`<br>`competitionId?: number`<br>`ClaimLink` (internal): `href: string \| null`, `children: React.ReactNode` | `next/link` runtime: `Link` (`:3`) | yes, `prop-list.stories.tsx` (`title: "Props/PropList"`) | portable after swapping `next/link` → router `Link` |
| `components/prop-list/sheet.tsx` (195) | `sheetCss` (the shared `.hxp` sheet), `Penalty` | shared | `Penalty`: `value: number \| null`, `voided?: boolean` (default `false`) | none | via `prop-list.stories.tsx` | portable as-is |
| `components/prop-list/types.ts` (103) | types `PropKind = "binary" \| "one_of" \| "any_of"`, `OptionView`, `PropView`, `Line`; `penaltyOf(prop)`, `KIND_LABEL`, `linesOf(prop)`, `pct(n)` | helper | n/a | none | n/a (tested by `voided.test.ts`) | portable as-is |

##### components/prop-sheet

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/prop-sheet/build.ts` (113) | interfaces `FieldEntry`, `FieldSummary`; `buildField(forecasts, currentUserId)`, `summariseField(field)`, `toPropWithUserForecast(prop, forecasts, currentUserId)`, `closedNote(prop)` | helper | n/a | none (`@/lib/binary-forecast` runtime, pure; type-only `@/types/db_types`) | n/a (has test) | portable as-is |
| `components/prop-sheet/entry.tsx` (305) | `at`, `snap`, `entryCss`, `Ticks`, `Scale`, `Gauge`, `PercentField` | `"use client"` | `Ticks`, `Scale`: none<br>`Gauge`: `value: number \| null`, `onChange: (v: number) => void`, `disabled?: boolean` (default `false`), `crowd?: number \| null` (default `null`), `hint?: string`, `label?: string` (default `"Your forecast"`)<br>`PercentField`: `value: number \| null`, `onChange: (v: number) => void`, `disabled?: boolean` (default `false`), `label: string` | none | via `prop-sheet.stories.tsx` / `open-props.stories.tsx` | portable as-is |
| `components/prop-sheet/fixtures.ts` (152) | `CURRENT_USER_ID` (= 4), `openProp`, `closedProp`, `resolvedProp`, `untouchedProp`, `choiceProp`, `field` | helper (story fixtures) | n/a | none | n/a | portable as-is |
| `components/prop-sheet/prop-sheet.tsx` (682) | `PropSheet`, interface `PropSheetProps` | `"use client"` | `prop: PropWithUserForecast`<br>`field: FieldEntry[]`<br>`forecasterCount: number`<br>`currentUserId: number`<br>`canForecast: boolean`<br>`canEdit: boolean`<br>`canResolve: boolean`<br>`back?: { href: string; label: string }` | `@/lib/db_actions` runtime: `createForecast`, `updateForecast` (`:17`)<br>`next/link` runtime: `Link` (`:4`)<br>`next/navigation` runtime: `useRouter` (`:5`)<br>indirect: `saveChoiceForecast` (hook), `updateProp`/`updatePropOptions` (`PropEditDialog`), `resolveProp`/`unresolveProp` (`ResolutionDialog`) | yes, `prop-sheet.stories.tsx` | needs rewriting (calls server actions `createForecast` / `updateForecast` directly; re-reads with `router.refresh()`) |

##### components/setting-toggle

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/setting-toggle/setting-toggle.tsx` (99) | `SettingToggle`, `toggleCss`, hook `useSettingSave(actual: boolean \| null)` → `{ value, busy, set(next, save) }` | `"use client"` | `label: string`<br>`value: boolean \| null`<br>`onSet?: (enabled: boolean) => void`<br>`busy?: boolean` (default `false`) | none | yes, `setting-toggle.stories.tsx` | portable as-is |

##### components/standings

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/standings/standings.fixtures.ts` (60) | `categoriesFixture`, `CURRENT_USER_ID` (= 9), `scoresFixture`, `emptyScoresFixture`, `smallScoresFixture` | helper (story fixtures) | n/a | `@/lib/db_actions` type: `CompetitionScore` | n/a | portable as-is |
| `components/standings/standings.tsx` (676) | `Standings`, interface `StandingsProps` | `"use client"` | `scores: CompetitionScore`<br>`categories: Category[]`<br>`competitionId: number`<br>`competitionName: string`<br>`currentUserId: number \| null`<br>`showIncomplete?: boolean` (default `false`)<br>`toggleHref?: string` | `next/link` runtime: `Link` (`:4`)<br>`@/lib/db_actions` type: `CompetitionScore`, `UserCategoryScore` (`:8`) | yes, `standings.stories.tsx` | portable after swapping `next/link` → router `Link` |

##### components/status-indicators

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/status-indicators/admin-panel-indicator-wrapper.tsx` (12) | `AdminPanelIndicatorWrapper` | server (async) | none | `@/lib/get-user` runtime: `getUserFromCookies` (`:1`) | no | needs rewriting (async server component that reads the session cookie via `getUserFromCookies()`; in an SPA read `is_admin` from the current-user query) |
| `components/status-indicators/admin-panel-indicator.tsx` (14) | `AdminPanelIndicator` | `"use client"` | none | `next/navigation` runtime: `usePathname` (`:3`) | no | portable after swapping `next/navigation` `usePathname` → router `useLocation().pathname` |
| `components/status-indicators/environment-indicator.tsx` (20) | `EnvironmentIndicator` | server (sync, but server-only: reads `process.env` and imports `@/lib/environment`, which imports `dotenv` and `path`) | none | none from the listed set (`@/lib/environment` runtime: `getCurrentEnvironment`) | no | needs rewriting (reads the server process's environment name; an SPA needs it from a build-time variable or the API) |
| `components/status-indicators/impersonation-indicator-wrapper.tsx` (15) | `ImpersonationIndicatorWrapper` | server (async) | none | `@/lib/get-user` runtime: `getImpersonatingAdmin`, `getUserFromCookies` (`:1`) | no | needs rewriting (async server component that reads cookies via `getImpersonatingAdmin()` and `getUserFromCookies()`) |
| `components/status-indicators/impersonation-indicator.tsx` (54) | `ImpersonationIndicator` | `"use client"` | `impersonatedName: string` | `@/lib/auth/impersonation` runtime: `stopImpersonation` (`:5`)<br>`next/navigation` runtime: `useRouter` (`:3`) | no | needs rewriting (calls server action `stopImpersonation` directly, then `router.push` + `router.refresh`) |
| `components/status-indicators/index.ts` (8) | re-exports `StatusIndicator`, type `StatusIndicatorVariant`, `EnvironmentIndicator`, `ImpersonationIndicator`, `ImpersonationIndicatorWrapper`, `AdminPanelIndicator`, `AdminPanelIndicatorWrapper`, `StatusIndicatorStack` | helper (barrel) | n/a | none directly | n/a | portable as-is |
| `components/status-indicators/status-indicator-stack.tsx` (24) | `StatusIndicatorStack` | server (no directive; renders two async server components and the server-only `EnvironmentIndicator`) | none | none directly | no | needs rewriting (composes the three server-only children above; mounted once in `app/layout.tsx:8`) |
| `components/status-indicators/status-indicator.tsx` (50) | `StatusIndicator`, type `StatusIndicatorVariant = "info" \| "warning" \| "danger" \| "accent" \| "success"` | shared | `children: ReactNode`<br>`variant: StatusIndicatorVariant`<br>`className?: string` | none | no | portable as-is |

##### components/stop-sheet

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/stop-sheet/loading-sheet.tsx` (117) | `LoadingSheet` | shared | `rows?: number` (default `6`)<br>`label?: string` (default `"Loading"`) | none | no (`stop-sheet.stories.tsx` stories `StopSheet` only) | portable as-is |
| `components/stop-sheet/stop-sheet.tsx` (225) | `StopSheet`, interfaces `StopAction { label: string; href?: string; onClick?: () => void; primary?: boolean }`, `StopSheetProps` | shared | `code: string`<br>`title: string`<br>`message?: string`<br>`detail?: string`<br>`actions?: StopAction[]` (default `[{ label: "Return home", href: "/", primary: true }]`)<br>`children?: React.ReactNode` | `next/link` runtime: `Link` (`:1`) | yes, `stop-sheet.stories.tsx` (`title: "Chrome/StopSheet"`) | portable after swapping `next/link` → router `Link` |

##### components/user-scores

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `components/user-scores/build-sections.ts` (100) | `buildSections({ forecastScores, categoryScores }): ScoreSection[]`, `buildFlat({ forecastScores }): ScoreSection` | helper | n/a | `@/lib/db_actions` type: `UserCategoryScore`, `UserForecastScore` (`:1`) | n/a | portable as-is |
| `components/user-scores/user-scores.fixtures.ts` (96) | `breakdownFixture`, `emptyBreakdownFixture` | helper (story fixtures) | n/a | `@/lib/db_actions` type: `UserForecastScore`, `UserCategoryScore` | n/a | portable as-is |
| `components/user-scores/user-scores.tsx` (358) | `UserScores`, interfaces `ScoreSection { key: string; label: string; score: number \| null; props: PropView[]; penalties: Record<number, number \| null> }`, `UserScoresProps` | `"use client"` | `competitionId: number`<br>`competitionName: string`<br>`userName: string`<br>`isSelf: boolean`<br>`overallScore: number`<br>`forecastCount: number`<br>`sections: ScoreSection[]`<br>`flat: ScoreSection` | `next/link` runtime: `Link` (`:3`)<br>`next/navigation` runtime: `usePathname`, `useRouter`, `useSearchParams` (`:4`) | yes, `user-scores.stories.tsx` | portable after swapping `next/link` → router `Link` and `next/navigation` → router location/navigate/search-params hooks |

#### (b) Behaviour notes per component

Internal routes these components link to (collected here because the SPA router has to serve every one): `/`, `/account`, `/help`, `/props`, `/props/{propId}`, `/standalone/calibration`, `/competitions/{id}`, `/competitions/{id}/members`, `/competitions/{id}/forecast-stats?view={divisive|boldest|certainty}`, `/competitions/{id}/standings` (page adds `?showIncomplete=1`), `/competitions/{id}/props/open`, `/competitions/{id}/props/awaiting`, `/competitions/{id}/props/resolved`, `/competitions/{id}/props/{propId}`, `/competitions/{id}/scores/user/{userId}`, `/admin/users`, `/admin/competitions`, `/admin/announcements`, `/admin/feature-flags`, `/admin/suggested-props`, `/admin/stats`, `/admin/forecast-progress`, `/login` (logout redirect), and the non-SPA sign-in endpoint `/oauth/login` (plain `<a>`).

URL query parameters owned by components in this directory:

| Param | Values | Read at | Written at | Default (param absent) |
|---|---|---|---|---|
| `show` | `all` | server page via `wantsAll` (`components/dashboard/visible-seasons.ts:12-17`), passed down as `showAll` | `SeasonFilter` `router.replace(..., { scroll: false })` (`components/dashboard/season-filter.tsx:33-44`) | "Active" (param is deleted, not set to `active`) |
| `tab` | `forecast` tabs: `todo`/`done`/`all`; `stage` tabs: `open`/`scoring`/`final`/`all` | `OpenProps` `searchParams.get("tab")` → `resolveChoice` (`components/open-props/open-props.tsx:406`, `tabs.ts:62-64`); an unknown value falls back to the default | `OpenProps.choose` `router.replace(..., { scroll: false })` (`open-props.tsx:408-421`) | `todo` for `forecast`, `all` for `stage` (`tabs.ts:48-53`); choosing the default deletes the param |
| `by` | `all` | `UserScores` `searchParams.get("by") !== "all"` (`components/user-scores/user-scores.tsx:152`) | `UserScores.group` `router.replace(..., { scroll: false })` (`:154-166`) | by category |
| `view` | `divisive`/`boldest`/`certainty` | server page; arrives as the `tab` prop | `ForecastStats` tab `<Link href="…/forecast-stats?view={id}" replace scroll={false}>` (`components/forecast-stats/forecast-stats.tsx:419-428`) | `divisive` (`:340`) |
| `showIncomplete` | `1` | server page; arrives as `showIncomplete` + `toggleHref` props | `Standings` toggle `<Link href={toggleHref}>` (`components/standings/standings.tsx:495-501`) | off |

All three `router.replace` writers copy the existing query string first (`new URLSearchParams(searchParams.toString())`), so unrelated params survive.

##### Top-level

**`LandingThemeToggle`** (`components/landing-theme-toggle.tsx`)
- A `<button type="button" class="stock-link">` containing both labels, `"Print it on black"` (`span.ink-light`) and `"Print it on white"` (`span.ink-dark`); CSS shows the right one, so nothing depends on JS-known theme at first paint (`:22-29`).
- Click: `setTheme(resolvedTheme === "dark" ? "light" : "dark")` from `next-themes` (`:25`).

**`LocalDate`** (`components/local-date.tsx`)
- Renders `<span suppressHydrationWarning>` with `formatDateTime(date, tz)` when `includeTime`, else `formatDate(date, tz)` (`:13-18`). `tz` comes from `getBrowserTimezone()`, which returns `"UTC"` when `window` is undefined (`hooks/getBrowserTimezone.ts:5-11`). In an SPA there is no server pass, so the hydration suppression is moot.

**`MarkdownRenderer`** (`components/markdown.tsx`)
- `markdown-to-jsx` with three overrides: `a` → `<a class="riso-md-link" target="_blank" rel="noopener noreferrer">`; `strong` → `class="font-semibold"`; `em` → `class="italic"` (`:20-43`). `className` goes on the wrapper.

**`SignedOutLanding`** (`components/signed-out-landing.tsx`)
- Pure presentational, no state. Root `<div class="hx3 {archivo.variable} {robotoMono.variable}">` with its own injected `css` (`:678-679`). A fixed background `Gauge` SVG plus an inline cropped copy (`viewBox="0 130 1000 570"`, `:719`); needle rests at 0.56 (`:614`).
- Copy, in order: brand `Haruspex` with the mark (`:684-687`); header link **"Sign in"** → `<a class="btn small" href="/oauth/login">` (`:688-690`); kicker "Fig. 1 — a perfect score"; big number "0.000" (printed twice, ghost + ink); "The Brier score of a forecaster who is never wrong."; "Nobody gets there. **But you can try.** Forecast against friends and strangers on sports, world politics, and even your personal life." (`:694-710`); figcaption "Fig. 2 — 56%, give or take" (`:715`); section "How scoring works" with a table headed "Your forecast" / "Did it happen?" / "Penalty" and four fixed rows (100%/Yes/0.000 `(1.00 − 1)²`; 50%/Yes/0.250 `(0.50 − 1)²`; 90%/No/0.810 `(0.90 − 0)²`; 100%/No/1.000 `(1.00 − 0)²`), row class = `good`/`flat`/`bad` (`:36-65`, `:723-744`); formula "Penalty = (forecast − outcome)² · yes = 1, no = 0" (`:745-749`); CTA "You called it?" / "Not unless you recorded it on Haruspex." / button **"Sign in to forecast"** → `/oauth/login` (`:752-757`); colophon "Printed in two colours · Warm Black + Bright Red on Warm White" (light) or "Warm White + Bright Red on Warm Black" (dark) " · " + `LandingThemeToggle` (`:760-774`).
- Both sign-in controls are plain `<a>` (full navigation to the OAuth start route), not router links.

##### bug-report

**`BugReportButton`** (`components/bug-report/bug-report-button.tsx`)
- Outline icon `Button` (`class="riso-icon-btn"`, `title="Report a problem"`, sr-only "Report a problem", lucide `Bug`) that opens `BugReportDialog` (`:48-58`). State: `open` (`:30`).
- `send(message)` awaits `Sentry.sendFeedback({ message, name: user.name, email: user.email, url: window.location.href, source: "navbar-bug-button", tags: { user_id: user.id } }, { includeReplay: true })` (`:32-44`). No server action; nothing is stored in haruspex.

**`BugReportDialog`** (`components/bug-report/bug-report-dialog.tsx`)
- State: `message` (seeded from `initialMessage`), `status: "idle" | "sending" | "sent" | "failed"` (`:39-42`).
- Title "Report a problem". Description: "Something broken, wrong or confusing? Say what you were doing and what happened. The page you’re on and your account are attached."; once sent: "Thanks — your report is in." (`:72-77`).
- Form: `Field` label "What went wrong?", counter `message.length/5000`, textarea `rows={7}`, placeholder "I opened a prop and the chart was empty…", disabled while sending (`:91-109`). Buttons "Cancel" (`.quit`) and "Send →" / "Sending…" (`.submit`); submit disabled while sending, when the trimmed text is empty, or when it exceeds 5000 (`:111-132`).
- Submit: trims, sets `sending`, awaits `send(trimmed)`; resolve → `sent`, reject → `failed` (`:56-66`). Failure is inline only (Field error): "That didn’t send. Your text is still here; try again in a moment." (`:95-99`). No toast.
- After `sent`, the form is replaced by a single "Close →" button (`:80-88`).
- `close(next)`: ignored while sending; on closing, clears the message only if it was sent, and resets status to `idle` — so a failed or unsent draft survives a close/reopen (`:46-54`).

##### competition-view

**`CompetitionOverview`** (`components/competition-view/competition-overview.tsx`) — no state; everything is derived from `data`.
- Masthead: `CompetitionStamp state={data.state}`, `<h1>{data.name}</h1>`, meta "Private"/"Public", "{fieldSize} forecasters", "{resolved} of {total} resolved" (the last two carry `wide-only`) (`:140-149`).
- Nav links: "Members" → `/competitions/{id}/members` only when `showMembers`; "Forecast stats" → `/competitions/{id}/forecast-stats` always (`:152-159`).
- Standings section: kicker "Standings" with aside "Full →" → `/competitions/{id}/standings` only when more than `BOARD_SHOWN` (6) are ranked (`:164-174`). Figure: when `scored` (`counts.resolved > 0 && ranked.length > 0`) **and** the viewer is ranked → `BigRank` + `ScoreLine score field={ranked.length}`; otherwise "Nothing has been scored yet. Scores appear with the first result." (`:131`, `:177-187`). Below, when `scored`, `Board` limited to 6 with `moreHref` to the standings page (`:190-198`).
- Outstanding section: kicker "Outstanding"; asides "Write a prop →" → `newPropHref` when that prop is given (role-gated by the caller), and "All {counts.open} open →" → `/competitions/{id}/props/open` when `counts.open > 0` (`:203-224`). Tally figure = `counts.toForecast` (class `fig clear` when 0) with caption: 0 owed and 0 open → "Nothing open to forecast."; 0 owed → "You're caught up on every open prop."; 1 → "prop still needs your forecast"; else "props still need your forecast"; when something is owed and the first has a deadline, " · next due today" or " · next in {n}d" (class `due soon` when ≤ 7 days) (`:227-247`).
- Docket: first `OWED_SHOWN` (6) owed props as an `<ol>`, each "01"-style index, the prop text linked to `/competitions/{id}/props/{propId}`, and a `DueLabel`; then "⋯ {n} more" → `/competitions/{id}/props/open` when more are owed (`:250-277`).
- Footer: kicker "All props" + `Routes` (`:282-283`).

**`sheet.tsx` parts** (`components/competition-view/sheet.tsx`)
- `ordinal(n)`: "1st"/"2nd"/"3rd", else suffix by last digit with 11/12/13 special-cased (`:333-337`). `BigRank` prints it twice (`span.ghost` aria-hidden + `span.top-ink`) (`:340-350`).
- `daysUntil(deadline, now)` = `floor((deadline − now) / 86 400 000)`, `null` without a deadline (`:357-362`). `DueLabel`: null → "no deadline"; ≤ 0 → "due today" (`due soon`); 1 → "1 day"; else "{n} days"; `soon` class when ≤ 7 (`:364-379`).
- `rankStandings(standings, showIncomplete=false)`: drops incomplete forecasters unless asked, then ranks by array position (input is assumed pre-sorted) (`:387-395`).
- `Board`: empty → "Nothing scored yet." (`:430-432`). Otherwise a table: legend row "Brier · lower is better"; rows `pos` (2-digit rank), name (+ `partial` flag when incomplete), score to 3 dp; row class `mine` for the viewer. With `limit`, a "⋯ {hidden} more" row (a link when `moreHref` is given), and the viewer's own row is appended if the cut removed it (`:416-458`). If the viewer exists in `standings` but is incomplete: note "You've scored {score}, but haven't forecasted every prop — a partial set isn't comparable, so you're not ranked yet." (`:426-428`, `:460-466`).
- `Routes`: links "Open props" → `props/open`, "Awaiting result" → `props/awaiting`, "Resolved" → `props/resolved`, each with its count; zero-count routes are omitted and the whole nav disappears when all are zero (`:507-513`).
- `ScoreLine`: "of {field} ranked · {score}" and, only if `nextDue` is passed, " · next due today" / " · next due in {n}d" (`:542-549`).

**`buildViewData`** (`components/competition-view/build-view-data.ts`)
- Open = `isOpenInCompetition(p, isPrivate, now)`; resolved = `resolution_id !== null`; unresolved = neither (`:63-69`). Owed = open props with `user_forecast_id === null`, sorted by deadline ascending with no-deadline last; deadline is the prop's own for private competitions, the competition's close date otherwise (`:30-37`, `:73-85`).
- Standings sorted by score ascending; `incomplete` from `scores.incompleteUserIds` (`:87-96`). `you` is the viewer's rank among complete forecasters only (`:100-132`).

##### competitions-list

**`CompetitionsList`** (`components/competitions-list/competitions-list.tsx`) — no state.
- `<h1>Competitions</h1>`; kicker "All seasons · {seasons.length}" (`:167-175`). Empty: "There are no competitions to show yet." (`:178`).
- Table header "Season" / "Forecasts due" / "Ends" (`:181-185`). Rows grouped in fixed order open (`forecasts-open` + `private`) → scoring (`forecasts-closed`) → final (`ended`) → upcoming, each group headed by a `CompetitionStamp` and its count; empty groups are dropped (`:110-116`, `:157-160`).
- Row: name → `/competitions/{id}`, plus a `private` tag when private (`:200-207`). "Forecasts due" cell: "Per-prop" for private; else `LocalDate` + optional `timeLeft` badge; else "—" (`:208-219`). `timeLeft`: `ceil` days; hidden when past or > 30 days; "Due today" / "1 day left" / "{n} days left" (`:131-138`). "Ends" cell: `LocalDate` or "—" (`:220-226`).

##### dashboard

**`RisoDashboard`** (`components/dashboard/riso-dashboard.tsx`) — async server component; the data contract the SPA must replace.
- `now = new Date()` (`:54`). In parallel: `loadStandings(user.id, now)` and `getRecentlyResolvedForecasts({ userId: user.id, limit: 4 })` (`:55-58`).
- `loadStandings`: `getCompetitions()`; failure → `[]` (silently) (`:19-20`); drops `upcoming` competitions (`:22-24`); then one `getCompetitionScores({ competitionId })` per competition in parallel, dropping any that fail (`:26-42`); each becomes a `Standing` via `buildStanding`.
- Recently resolved: failure → `[]`; only binary forecasts are kept (`filter(isBinaryForecast)`), so choice props never appear (`:61-69`).
- `shown = visibleSeasons(standings, showAll)` (drops `phase === "final"` unless `showAll`); passes `hiddenCount = standings.length − shown.length` (`:71-79`).
- No error UI: every failure degrades to an empty list.

**`buildStanding`** (`components/dashboard/build-standing.ts`): ranks with `rankForecasters({ showIncomplete: false })`; `leaders` = top 3; `you` = viewer's rank/score or `null`; `fieldSize` = number ranked; phase map `forecasts-open`/`private` → `live`, `forecasts-closed` → `scoring`, `ended` → `final`, `upcoming` → `final` (`:17-24`, `:50-66`).

**`DashboardView`** (`components/dashboard/dashboard-view.tsx`) — no state.
- `SeasonFilter` is shown when there is at least one standing or something is hidden (`:474-478`).
- Empty text when `standings` is empty: "Every season you are in has finished." if `hiddenCount > 0`, else "You're not in a competition yet." (`:480-486`).
- Two halves: "Public competitions" and "Private competitions" (kicker; the first rendered gets class `first`) (`:488-498`). Within a half: seasons where the viewer is ranked render as `FeaturedSeason`, the rest as `CompactSeason`; in each list non-final seasons sort before final (`:431-449`).
- `FeaturedSeason`: name → `/competitions/{id}`, `CompetitionStamp`, big ordinal rank, "of {fieldSize} · {score}", and when there are leaders a "Leading" strip of up to three "01 name 0.123" entries (`:350-378`).
- `CompactSeason`: name link, then "**{ordinal}** · {score}" or "not scored", and the stamp (`:389-406`).
- Foot, left: kicker "Recently resolved"; empty "Nothing resolved yet."; else each item links to `/props/{propId}` with meta "You said {round(forecast×100)}% · Yes|No" (`:502-517`). Foot, right: kicker "News" with one hardcoded item, "Personal calibrations" → `/standalone/calibration`, "See how well your probabilities match outcomes" (`:521-527`).

**`SeasonFilter`** (`components/dashboard/season-filter.tsx`)
- `<span class="riso-seg">` with two buttons "Active" and "All"; `aria-pressed` reflects `showAll` (`:27-32`). Click writes/deletes `?show=all` with `router.replace(path, { scroll: false })` (`:33-44`). No local state: the pressed state only changes when the server re-renders with the new `showAll`.

##### dialogs

**`PropEditDialog`** (`components/dialogs/prop-edit-dialog.tsx`)
- State: `text` (from `prop.prop_text`), `notes` (from `prop.prop_notes || ""`), `labels: Record<optionId, string>` (from `prop.options`) (`:31-39`). Options are only used when `isChoiceKind(prop.prop_kind)` (`:45`).
- Title "Edit proposition"; description "The claim, the notes, and what each option is called." (choice) or "The claim and the notes." (`:104-109`).
- Fields: "The claim" (textarea rows 3, hint "Markdown works.", counter `/300`, inline error "Say a little more — at least 8 characters" once non-empty but < 8 trimmed chars) (`:113-131`); "Notes · optional" (rows 3, hint "How it should be settled. Markdown works.", counter `/1000`) (`:133-147`); for choice props "Options" (hint "Labels only — options can't be added or removed after creation."), one text input per option numbered "01", `maxLength={MAX_OPTION_LENGTH}` (200), `aria-label="Option {n}"` (`:149-182`).
- Buttons "Cancel" and "Update →" / "Saving…"; submit disabled while loading, when text < 8 chars, or when any option label is blank (`:188-205`).
- Submit (`:65-91`): (1) `updateProp({ id: prop.prop_id, prop: { text: text.trim(), notes: notes.trim() || null } })`, toast "Prop updated!"; stop on failure. (2) Only if any label changed, `updatePropOptions({ propId, options: [{ id, text: trimmed }] })`, toast "Option labels updated!"; stop on failure. (3) `router.refresh()` then `onClose()`.
- Errors: toast "Error" + inline `Refusal` showing whichever action's error is set (`:55`, `:184`). The dialog stays open.
- Closing (overlay, Esc, Cancel) is ignored while loading (`:93-97`).

**`ResolutionDialog`** (`components/dialogs/resolution-dialog.tsx`)
- State seeded from the prop's current settlement: `resolution: BinaryChoice` (`initialBinaryChoice`: voided → `void`; `resolution === null` → `unresolved`; else `true`/`false`), `choiceMode: ChoiceMode` (`initialChoiceMode`: voided → `void`; `resolution_id === null` → `unresolved`; else `resolved`), `winnerId` (first option with `outcome === true`), `checked: Set<optionId>` (options with `outcome === true`), `notes` (`prop.resolution_notes || ""`) (`:44-61`; `resolution-request.ts:20-33`).
- Title "Resolve proposition"; description is the prop text (`:149-150`).
- "Resolution" radio group: binary props get "True" / "False" / "Void" / "Unresolved" (`:201-221`); choice props get "Resolved" / "Void" / "Unresolved" (`:161-193`).
- Choice + "Resolved" only: a second field, "Winning option" (radios, `one_of`; hint "Pick the option that happened." until one is picked) or "Options that happened" (checkboxes, `any_of`; hint "Nothing selected — resolves as none of these happened." while empty) (`:226-279`).
- "Notes" textarea: marked "· optional" unless unresolving; hint "Removed when the prop is unresolved." / "Why it was voided. Markdown works." / "How it was settled. Markdown works."; disabled when unresolving (`:281-300`).
- Submit label: "Saving…" / "Unresolve" / "Void" / "Resolve"; disabled while loading or when a `one_of` prop is being resolved with no winner chosen (`:73-74`, `:314-325`).
- Submit builds a request with `resolutionRequest` (`resolution-request.ts:53-90`): unresolved → `unresolveProp({ propId })`; void → `resolveProp({ propId, notes: trimmed || undefined, overwrite: true, voided: true })`; choice → `resolveProp({ propId, notes, overwrite: true, outcomes: [{ optionId, outcome }] })` (one entry per option; for `one_of`, `outcome = optionId === winnerId`); binary → `resolveProp({ propId, notes, overwrite: true, resolution: boolean })` (`:107-131`). `overwrite: true` is always sent.
- Success: toast "Resolution updated!" (resolve) or "Prop unresolved!" (unresolve), then `router.refresh()` and `onClose()` (`:76-89`). Errors: toast + inline `Refusal`; dialog stays open. Close ignored while loading (`:133-137`).

##### email-body-field

**`EmailBodyField`** (`components/email-body-field/email-body-field.tsx`)
- State: `previewing` (`:98`). Injects its own `emailBodyFieldCss` (`:102`).
- `Field` label "Message", counter `value.length/limit`, hint "Markdown: \*\*bold\*\*, \*italic\*, ## Section, - list, [words](https://…). Line breaks are kept. No greeting is added; write your own." (`:70-71`, `:103-109`).
- Segmented control `role="group" aria-label="Message view"` with "Write" and "Preview" (`aria-pressed`) (`:110-125`). The textarea (`rows={14}`, spread `registration`) stays mounted and is `hidden` while previewing, so react-hook-form keeps its ref (`:126-132`).
- Preview: `dangerouslySetInnerHTML={{ __html: renderEmailMarkdown(value) }}`, or "Nothing to preview yet." when the trimmed value is empty (`:133-144`).

##### forecast-card

**`useChoiceForecastEntry`** (`components/forecast-card/use-choice-forecast-entry.ts`)
- `kind` falls back to `"one_of"` for a binary prop so the hook can be called unconditionally (`:56-58`).
- State `values: Record<optionId, number | null>` seeded from each option's `user_forecast`; re-seeded during render whenever the `prop.options` array identity changes (i.e. after a refresh delivers new data), which discards unsaved edits (`:66-75`).
- `hasChanges` = differs from the saved values; `canSave` = every option has a value and, for `one_of`, they total exactly 100% after rounding (`choice-entry.ts:28-34`, `:52-60`).
- `save()`: no-op unless `canSave`; calls `saveChoiceForecast({ propId, probabilities: [{ optionId, probability }] })`; success toast "Forecast saved!" then `onSaved()` (`:77-98`). `cancel()` restores the saved values (`:100`). No optimistic update.

##### forecast-stats

**`ForecastStats`** (`components/forecast-stats/forecast-stats.tsx`)
- State: `open: string | null` (which row's tooltip is showing), and three sort directions `spreadDesc`, `gapDesc`, `certaintyDesc`, all initially `true` (`:350`, `:363-365`). Sort direction is local state, not in the URL.
- Masthead: `<h1>` competition name → `/competitions/{id}`; "Forecast stats · {forecastCount} forecasts from {forecasterCount}"; "← Overview" → same href (`:394-408`).
- Empty (`forecastCount === 0`): "Nobody has forecasted a binary prop in this competition yet." — tabs are not rendered (`:411-414`).
- Tabs (`<nav role="tablist">` of `Link role="tab"`): "Most divisive", "Boldest takes", "Certainty" → `?view={id}` with `replace` and `scroll={false}`; `aria-selected` from the `tab` prop (`:319-323`, `:417-432`).
- Every table uses `Head` (left label, 0% / 50% / 100% ticks, and a sort button whose `aria-label` is "Sort by {right}, largest|smallest first" with ↓/↑) (`:251-277`).
- **divisive**: legend "25th to 75th percentile", "You". Head "Prop" / "Spread". Rows sorted by interquartile spread, with props that have fewer than `MIN_FOR_BOX` (4) forecasts always last regardless of direction (`:371-376`). Row: prop text → `/props/{propId}`; box from p25 to p75 (omitted when thin); a mark at the viewer's forecast; right cell = spread as a percentage or "—" when thin, plus "n={n}" (`:452-506`). Tooltip rows: "25th", "75th", "You" (value or "—") (`:471-479`).
- **boldest**: empty → "No prop has enough forecasts yet to say who strayed from the crowd." (`:510-515`). Legend "Crowd average", "Their forecast", "The gap". Head "Prop" / "Gap". Rows sorted by |forecast − crowd mean|; a row whose prop equals the previous row's shows only the forecaster's name (class `same`), otherwise the prop link plus the name; class `mine` when `isYou`; right cell = the gap %; inline CSS var `--mid` at the gap's midpoint (`:538-600`). Tooltip: "Crowd average", "{userName}" (`:568-571`).
- **certainty**: legend "Average distance from 50%". Head "Forecaster" / "Certainty". Row: name, a box centred on 50% of half-width `certainty`, right cell "±{pct}"; class `mine` when `isYou` (`:605-651`). Tooltip: "Certainty ±{pct}".
- Tooltip interaction: mouse/pen enter opens, leave closes; a touch `pointerdown` toggles (`:351-361`).
- Data rules (`build-stats.ts`): `boldest` only considers props with ≥ `MIN_FOR_BOLD` (3) forecasts and keeps the top `BOLDEST_SHOWN` (8) (`:97-112`); `certainty` = mean |forecast − 0.5| per user (`:121-129`). Only binary forecasts are passed in.

##### form-sheet

- `Field`: `<label htmlFor>` when `htmlFor` is given, else `<span class="lbl" id={labelId}>`; " · optional" suffix; under-row with hint and `count[0]/count[1]` (class `count over` when exceeded); error paragraph `.bad-msg` and root class `field bad` (`components/form-sheet/form-sheet.tsx:41-69`).
- `Refusal`: `<div class="failed" role="alert">` with the fixed label "That didn't save" and the message (`:73-80`).
- `FormSheet`: `.hxp` page with `<h1>` title (a link when `back` is given), kicker + "← {back.label}", optional lede, and children inside `<div class="hxf form">` (`:102-121`).

##### forms

**`CreateEditCompetitionForm`** (`components/forms/create-edit-competition-form.tsx`)
- react-hook-form + `zodResolver(competitionFormSchema)`. Defaults from `initialCompetition` (name `""`, `is_private` `false`, dates `undefined`) (`:49-60`).
- Fields: "Name" (text, placeholder "2027 Open", hint "What forecasters will see it called.") (`:106-120`). "Who can see it" radios — **create mode only** — "Public — anyone can forecast, on season-wide deadlines" / "Private — invited members only, with a deadline per prop" (`:122-165`). Public only: "Forecasts open" (hint "When the season starts taking forecasts."), "Forecasts due" (hint "After this, no more forecasts and scoring begins."), "Season ends" (hint "When every prop should be settled and the result stands."), each a `DatePicker` with `timeZone="UTC"` (`:167-215`).
- Validation (`competition-form-schema.ts`): `name` 8–1000 chars with zod's default messages (`:5`); for public competitions "Open date is required for public competitions", "Close date is required for public competitions", "End date is required for public competitions", and ordering errors "Open date must be before close date" / "Close date must be after open date" / "Close date must be before end date" / "End date must be after close date" (`:21-69`). Private skips all date checks (`:16-18`).
- Submit: private competitions send all three dates as `null` (`:81-91`). Edit → `updateCompetition({ id, competition })`, toast "Competition Updated!"; create → `createCompetition({ competition })`, toast "Competition Created!"; both then call the `onSubmit` prop (`:65-73`, `:93-100`). No navigation here; the parent decides.
- Button: "Create competition →" / "Creating…" or "Save changes →" / "Saving…" (`:220-227`). Errors: toast + inline `Refusal` (`:217`).

**`NewPropForm`** (`components/forms/new-prop-form.tsx`)
- Wrapped in `FormSheet`: title = competition name or "Your props"; kicker "New prop"; back link → `home` labelled "Overview" (competition) or "Your props" (personal), where `home` = `/competitions/{id}` or `/props` (`:141-142`, `:198-205`).
- Defaults: `text: initialText`, `kind: "binary"`, `options: []`, `notes: initialNotes`, `category_id: null`, both dates undefined, `notify_members: true` (`:126-138`).
- Fields: "The claim" (textarea rows 3, placeholder "Bitcoin closes the year above $150,000.", hint "A statement that will turn out true or false. Markdown works.", counter `/300`) (`:208-221`). "Kind" native `<select class="pick">` with options "Yes / No", "Pick one", "Any that apply" (`PROP_KIND_LABELS`, `lib/prop-kind.ts:17-21`), hint "A yes/no claim, one option of several, or any that apply." (`:223-240`). For choice kinds "Options" with `OptionsEditor`, hint "Forecasters see these in the order listed here." (`:242-260`). "Notes · optional" (rows 3, placeholder "Settled on the closing price reported by Coinbase at 00:00 UTC on 1 January.", hint "How it should be settled, and anything a reader needs to judge it.", counter `/1000`) (`:262-276`). "Category · optional" native select with "None" (value `"null"`) + categories (`:278-297`). A two-up `.pair`: "Forecasts due" (`DateTimePicker`, `timeZone="UTC"`, placeholder "When forecasts close", hint "After this, nobody can change their number.") and "Resolves" (placeholder "When it settles", hint "When the answer should be known.") (`:299-332`).
- "Announce it" checkbox — only when `target.kind === "competition"` and `target.audience` is non-null (today that means a private competition, `lib/competition-status.ts:96-102`): "Email the members — each gets a link to forecast on it. Untick when adding several at once." (`:122`, `:334-354`).
- Changing kind: to a choice kind seeds two blank options if there are none; to binary clears the options; either way clears option errors (`:160-171`).
- Validation messages (`:33-63`): "Say a little more — at least 8 characters"; "Keep the claim under 300 characters"; "Keep the notes under 1000 characters"; "A forecast deadline is required"; "A resolution date is required"; "The forecast deadline must be in the future"; "The resolution date must be in the future"; "It has to resolve after forecasting closes"; plus option-label messages from `validateOptionLabels` and "Yes/no propositions do not have options" (`prop-form-schema.ts:38-55`). An empty notes string becomes `null` (`:45`).
- Submit: `createProp({ prop: { text, kind, notes, category_id, competition_id: id | null, user_id: userId (personal) | null, forecasts_due_date, resolution_due_date, created_by_user_id: userId }, options: string[] | undefined, notifyMembers: audience !== null && notify_members })` (`:173-195`).
- Success: toast "Prop created", then `router.push(home)` (`:143-146`). Errors: toast + inline `Refusal`; stays on the form (`:356`).
- Buttons: "Create prop →" / "Creating…" and a "Cancel" link → `home` (`:358-368`). Below, a static tips block headed "What makes a good prop" with four bullets: "It can only turn out one way, and you will know which." / "Name the date, the number, or the source that settles it." / "Put the resolution criteria in the notes, not in your head." / "Close forecasting before the answer starts becoming obvious." (`:370-380`).

**`OptionsEditor`** (`components/forms/options-editor.tsx`)
- Controlled list of text inputs numbered "01"…, placeholder and `aria-label` "Option {n}", `maxLength` 200 (`:43-56`). Remove button "×" per row, disabled at `MIN_OPTIONS` (2) with `title` "At least 2 options are required", otherwise "Remove option {n}" (`:57-70`). Footer "+ Add option" (disabled at `MAX_OPTIONS` = 20) and a "{n}/20" count (`:74-86`). Errors render as `.bad-msg` paragraphs inside `role="alert"` (`:88-96`). Rows are keyed by index.

##### members

**`InviteMemberDialog`** (`components/members/invite-member-dialog.tsx`)
- State: `selectedUserId`, `role` (default `"forecaster"`), `popoverOpen`, `eligibleUsers: EligibleUser[] | null`, `eligibleUsersError`, plus a `useTransition` pending flag (`:61-70`).
- On every open (`isOpen` true, or `competitionId` changes): clears the error and calls the server action `getEligibleMembers(competitionId)` through `settleAction` (which converts a throw into an error result); success stores the list, failure stores `result.error` (`:74-89`).
- Title "Add Member"; description "Search for a user to add to this competition." (`:132-135`).
- "Who": a `.picker` button showing the selected user as "Name (username)" (or just the name) or "Nobody chosen yet", opening a `Popover` + `Command` list. Search placeholder "Search by name or username..."; list states: the error text, a spinner while loading, "No users found." when empty; selecting the already-selected user deselects; selecting closes the popover (`:139-203`).
- "Role" radios: "Forecaster — can forecast, and read the field" / "Admin — all of that, plus props and the roster" (`:205-248`).
- Buttons "Cancel" and "Add member →" / "Adding…"; submit disabled while loading or with nobody selected (`:252-269`).
- Submit: `addCompetitionMemberById({ competitionId, userId, role })`; success toast "Member added successfully", then `router.refresh()`, reset selection/role/list, `onMemberChange?.()`, `onClose()` (`:91-114`). Errors: toast only — this dialog has no inline `Refusal`.
- Closing (ignored while adding) resets selection and role and closes the popover (`:116-123`).

**`MembersSheet` / `MemberRow`** (`components/members/members-sheet.tsx`)
- Empty roster: "Nobody has been added to this competition yet." (`:284-288`). Otherwise rows sorted admins first, then by name (`localeCompare`) (`:279-282`).
- Row: name, email when `user_email` is present, and a role cell that prints "Admin" for admins and nothing for forecasters; row class `roster mine` for the viewer (`:165-170`).
- Role/ownership gating: the "⋯" menu (`aria-label="Manage {name}"`, shows "·" while busy) appears only when `canManage && !isYou` — nobody can manage their own row (`:147`, `:171-181`). Menu: for an admin, "Demote to forecaster" (disabled when `isOnlyAdmin`, i.e. the roster has ≤ 1 admin, `:278`); for a forecaster, "Promote to admin"; then "Remove from competition" (class `danger`, disabled for the last admin) (`:184-217`).
- Role change: `updateMemberRole({ competitionId, userId, newRole })` immediately, no confirmation; toast "Role updated"; then `router.refresh()` and `onChange?.()` (`:149-160`, `:186-205`).
- Remove: opens an `AlertDialog` titled "Remove member" with "Remove {name} from this competition? They will lose access to its props, forecasts and scores.", buttons "Cancel" / "Remove" (`:225-252`). Confirm calls `removeCompetitionMember({ competitionId, userId })`; toast "Member removed"; `router.refresh()` + `onChange?.()`; the dialog is closed afterwards whether or not it succeeded (`:241-247`). Errors are toast-only.

##### navbar

**`NavBar`** (`components/navbar/navbar.tsx`)
- Data: `useCurrentUser()` (SWR `GET /api/me`, `hooks/useCurrentUser.ts`), `useFeatureFlag("personal-props")` (SWR `GET /api/feature-flags/personal-props`), and the server action `getCompetitions` called in an effect once the user query settles (`:48-76`). Failure → `console.warn("Failed to load competitions:", …)` and no Competitions menu. Non-admins have `upcoming` competitions filtered out client-side; site admins see all (`:66-71`).
- State: `isMobileMenuOpen`, `expandedGroups: Set<string>`, `competitions` (`:50-52`).
- Link model, in order (`:88-167`): (site admins only, unshifted to the front) group "Admin" with links Users `/admin/users`, Competitions `/admin/competitions`, Announcements `/admin/announcements`, Feature Flags `/admin/feature-flags`, Suggested Props `/admin/suggested-props`, Stats `/admin/stats`, Forecast Progress `/admin/forecast-progress`; group "Competitions" (only when there is at least one) with sections "Private" then "Public", each listing competitions → `/competitions/{id}`; "Your props" → `/props` (signed in **and** the `personal-props` flag); "Calibration" → `/standalone/calibration` (signed in).
- Layout: `<nav class="riso-nav">`. Signed in: a hamburger (`md:hidden`, sr-only "Toggle menu") opening a left `Sheet` (title sr-only "Navigation Menu") with the wordmark → `/` and the same links (groups via `MobileDropdownItem`, expand state per group label) (`:179-232`). Always: wordmark link → `/` with `aria-label="Haruspex home"` (`:234-240`). Signed in, `md+`: a Radix `NavigationMenu` with plain links and `DropdownNavbarItem` groups (`:242-263`). Right side: `UserStatus`, `BugReportButton` (signed in only, passed the whole user), `ThemeToggle` (`:267-271`).
- Signed-out visitors see only the wordmark, the sign-in button and the theme toggle.

**`DropdownNavbarItem`** / **`MobileDropdownItem`**: a group renders either `sections` (heading + links; desktop: flex columns, max 600px) or a flat `links` grid (desktop: 2 columns) (`dropdown-navbar-item.tsx:43-64`, `mobile-dropdown-item.tsx:50-66`). Mobile links are wrapped in `SheetClose` so tapping one closes the drawer (`mobile-dropdown-item.tsx:17-27`).

**`ThemeToggle`**: outline icon button, sun in light / moon in dark chosen by CSS (`dark:` classes), sr-only "Toggle theme"; click flips `next-themes` between `light` and `dark` (`components/navbar/theme-toggle.tsx:23-32`).

**`UserStatus`** (`components/navbar/user-status.tsx`)
- Three states: signed in (`user && !isLoading && !error`) → avatar/menu; loading → a pulsing 36px placeholder with `role="status"` and sr-only "Loading…"; otherwise a plain `<a class="riso-btn" href="/oauth/login">Sign in</a>` (`:25`, `:49`, `:88-99`).
- Trigger icon: the user's `picture_url` via `next/image` (36×36) if set; else `UserRoundPen` for site admins, `User2` otherwise; sr-only "User menu" (`:28-45`, `:52-59`).
- Menu: label = user name + "Administrator" or "User"; "Account Settings" → `/account`; "Help" → `/help`; "Log out" → `useLogout("/login")`, which awaits the `logout` server action, revalidates the `/api/me` SWR key, then `router.push("/login")` (`:62-85`; `hooks/useLogout.ts:9-16`).

##### open-props

**`OpenProps`** (`components/open-props/open-props.tsx`)
- State: `query` (search text), `category` (default `"all"`); both local, not in the URL (`:400-401`). The tab choice lives in `?tab=` (see the table above).
- Masthead `<h1>` = `title` (a link when `backHref` is given) (`:460`). Kicker: `{kicker}` + " · {done} of {total} forecast" or " · all {total} forecast" when nothing is left; progress counts exclude voided props (`:448-449`, `:463-473`; `tabs.ts:70-79`). Asides: "Write a prop →" → `newHref` (when given) and "← Overview" → `backHref` (when given) (`:474-485`).
- Filters: text input (placeholder and `aria-label` "Search props…"/"Search props") matching prop text or notes, case-insensitive; a category `Select` ("All categories" + distinct category names, sorted) shown only when there is more than one category; and the segmented tabs — `forecast`: "To do" / "Done" / "All"; `stage`: "Open" / "Scoring" / "Final" / "All" (`:488-523`; `tabs.ts:22-36`). `matches`: `todo` = no forecast, `done` = has forecast, `open`/`scoring` = status `open`/`unresolved`, `final` = anything else (`tabs.ts:82-93`).
- Empty: "There is nothing open to forecast in this competition." when `props` itself is empty, else "No props match those filters." (`:525-530`).

**`EntryRow`** (internal, `:179-364`)
- State: `local` (binary forecast, seeded from `prop.user_forecast`), `editing` (edit dialog open) (`:192-193`). Status from `getPropStatusFromProp(prop)`; inputs are enabled only when status is `open` (`:197-198`).
- Header: prop text (markdown) inside a link to `/props/{propId}`; notes (markdown) when present; tags line = category name, " · One of"/" · Any of" for choice props, " · {status word}" when not open ("Awaiting result", "Resolved · Yes", "Resolved · No", "Resolved", "Voided"), and " · To do" when open with no forecast yet (`:169-176`, `:238-256`).
- Binary: a `Gauge` (crowd marker = `community_average`, hint "Click the rule to set your forecast", `aria-label` "Your forecast for: {text}") plus a `PercentField` labelled "Your forecast, percent" (`:292-309`).
- Choice: one row per option with ticks, the viewer's mark, and a `PercentField` labelled "Your forecast for {option}, percent"; for `one_of` a line "Must total 100% · {total}%" (class `total short` when not 100) (`:259-289`).
- Action row appears when the entry is dirty or the viewer is an admin: "Save" / "Saving…" (disabled while saving, when the binary value is null, or when the choice entry is incomplete) and "Cancel" (restores the saved value) while dirty; "Edit prop" for admins, which mounts `PropEditDialog` (closing it calls `router.refresh()`) (`:312-361`).
- Save (binary): `updateForecast({ id: prop.user_forecast_id, forecast: { forecast: local } })` when a forecast exists (toast "Forecast updated"), else `createForecast({ forecast: { prop_id, user_id: currentUserId, forecast: local } })` (toast "Forecast recorded"); success calls the `onSaved` prop — the parent refreshes (`:200-232`). Choice props save through `useChoiceForecastEntry` (toast "Forecast saved!"). No optimistic update: "dirty" clears when the refreshed prop arrives with the new value.

##### prop-list

**`BucketPicker`** (`components/prop-list/bucket-picker.tsx`): a dropdown trigger showing the current bucket ("Awaiting result" / "Resolved") + "▾"; items list both buckets with their counts and `aria-current` on the current one; selecting the other calls `router.push("/competitions/{id}/props/{bucket}")` (`:45-70`).

**`LayoutAxis`** (`components/prop-list/layout-axis.tsx`) — no state.
- Optional masthead with the competition name (a link when `backHref` is given) (`:279-289`). Kicker: `BucketPicker` when both `buckets` and `competitionId` are given, else the plain text "Resolved" / "Awaiting result"; then "· {props.length} props"; "← Overview" when `backHref` (`:291-311`).
- Legend: "Your forecast", "Field average", and for resolved lists "What happened" (`:313-325`). Column head "Claim", ticks 0% / 50% / 100%, and "Penalty" for resolved lists (`:327-339`).
- Per prop: a choice prop gets a group row (text + "One of" / "Any of") followed by one plot row per option; a binary prop is a single plot row. Claim text links to `/competitions/{competitionId}/props/{propId}` only when `competitionId` is passed (`:271-274`, `:341-355`). Plot: field-average marker, outcome marker (0 or 100%), the viewer's marker + percentage label (class `at-start` ≤ 6%, `at-end` ≥ 94%), and on resolved lists a tail between forecast and outcome; "no forecast" tag when the viewer has none (`:356-436`). Penalty cell: `Penalty` per binary row; for choice props one extra "Prop penalty" row (`:440-461`). `Penalty` prints "Void", "—" or the value to 3 dp (`sheet.tsx:192-194`).
- `penaltyOf`: binary = (outcome − forecast)²; `one_of` = half the sum of squared errors; `any_of` = mean squared error over scored options; `null` when unresolved, voided or unforecast (`types.ts:45-63`).

##### prop-sheet

**`Gauge`** (`components/prop-sheet/entry.tsx:163-256`): a `role="slider"` div (`aria-valuemin=0`, `aria-valuemax=100`, `aria-valuenow` = rounded percent, `aria-valuetext` "Not set" or "{n}%", `tabIndex` 0 unless disabled). Pointer: down captures the pointer and sets the value from x-position snapped to 1% (`snap`, `:18`); move updates while dragging; up/cancel releases (`:205-226`). Keyboard: ←/↓ −1%, →/↑ +1%, with Shift ±10%, Home = 0, End = 100%; an unset value starts from 50% (`:227-244`). Shows a crowd marker when `crowd` is given, the value mark, and the hint text only while unset and enabled (`:246-253`).

**`PercentField`** (`entry.tsx:262-305`): a text input (`inputMode="numeric"`, placeholder "––") with a "%" sign. Keeps a `draft` string while focused; on blur commits `clamp(round(n), 0, 100) / 100` unless the draft is empty or not a number; Enter blurs (commits); Escape discards the draft and blurs (`:273-300`).

**`PropSheet`** (`components/prop-sheet/prop-sheet.tsx`)
- State: `local` (binary forecast), `typing` + `typed` (the type-a-number mode), `desc` (field sort, default descending), `editOpen`, `resolveOpen` (`:253-258`).
- Masthead: the claim as markdown in `<h1 class="claimhead">` (`:327-329`). Kicker: status label ("Open", "Awaiting result", "Resolved · Yes", "Resolved · No", "Resolved", "Voided") + " · {category}" + " · One of|Any of"; back link "← {back.label}" when `back` is given (`:186-193`, `:332-347`). Notes as markdown lede when present (`:349-355`).
- Dateline: "Forecasts due {LocalDate|—}" from `prop.prop_forecasts_due_date`, and while open a " · due today" / " · 1 day left" / " · {n} days left" badge (only within 30 days; computed from `Date.now()`); "Resolves {LocalDate}" when `prop_resolution_due_date` is set (`:199-206`, `:313-372`).
- Permission-gated buttons in the dateline: "Edit prop" when `canEdit` (mounts `PropEditDialog`), "Resolve" when `canResolve` (mounts `ResolutionDialog`). Both dialogs are mounted only while open and their `onClose` also calls `router.refresh()` (`:374-391`, `:660-679`).
- "Resolution" kicker + resolution notes (markdown) when `prop.resolution_notes` is set (`:394-403`).
- "Your forecast" kicker; when `canForecast && dirty`, "Save"/"Saving…" and "Cancel" appear beside it (same disable rules as `EntryRow`) (`:405-433`).
- Binary entry: a big figure button showing "—" (class `unset`) or the percentage, caption "Not set" / "Your forecast"; clicking it (when `canForecast`, `title="Type a value"`) swaps in a text input (`aria-label` "Your forecast, percent") pre-filled and selected; Enter or blur commits if 0–100 (rounded to a whole percent), otherwise silently ignores; Escape cancels (`:280-291`, `:508-536`). Beside it a `Gauge` (hint "Click the rule to set your forecast") and `Scale` (`:539-547`).
- When `!canForecast` (binary only): a note from `closedNote` — "This prop was voided, so it takes no forecasts." / "This prop was voided, so your forecast is not scored." / "You did not forecast this one before the deadline." (class `note miss`) / "Forecasting is closed. This is the forecast you submitted." (`:551-555`; `build.ts:94-113`).
- "The field" (binary only): kicker "The field · {forecasterCount} forecaster(s) · average {pct} · {low}–{high}" (range omitted when low = high) (`:557-572`). Empty: "Nobody has forecasted this one yet." (`:575`). Otherwise legend "You", "Field average", and "What happened" when resolved; head "Forecaster" / scale / sort button "Forecast ↓|↑" (toggles `desc`) (`:578-604`); one row per forecaster with a mark at their forecast (class `mine` for the viewer), the field-average grid line, and when resolved a tail to the outcome, an outcome mark and the squared-error penalty to 3 dp beside the percentage (`:606-650`).
- Choice entry: legend "Your forecast", "Field average", "{n} forecaster(s)"; head "Option" / scale / "You"; one row per option with name (+ " · Yes" / " · No" once it has an outcome), crowd and own marks, and a `PercentField` (disabled when `!canForecast`); for `one_of` a "Must total 100%" row with the running total (class `short` when not 100) (`:435-503`). Choice props show no per-forecaster field list and no closed note.
- Save: same two actions as `EntryRow` (`updateForecast` → "Forecast updated", `createForecast` → "Forecast recorded"), each followed by `router.refresh()`; choice saves via the hook, also followed by `router.refresh()` (`:261-274`, `:293-309`). Errors are toast-only (no inline `Refusal` on this sheet).

##### setting-toggle

- `SettingToggle`: a two-button segmented control "Off" / "On" (`aria-pressed`, `aria-label` "{label} off|on"); both disabled when `onSet` is undefined or `busy`; clicking the already-selected state does nothing. `value: null` leaves neither pressed (`components/setting-toggle/setting-toggle.tsx:53-71`).
- `useSettingSave(actual)`: optimistic helper. `set(next, save)` shows `next` immediately (`wanted`), marks busy, awaits `save()`; if it returns `false` the optimistic value is dropped; once `actual` catches up with `wanted` the override is cleared during render (`:83-98`). This is the only optimistic update in this directory.

##### standings

**`Standings`** (`components/standings/standings.tsx`)
- State: `expanded: Set<userId>` (`:434`).
- Derivations: `ranked` = complete forecasters ranked by `rankForecasters`; `partials` = incomplete ones with `rank: null`; `rows` = `ranked`, or both merged and sorted by score when `showIncomplete` (`:447-464`).
- Masthead `<h1>` competition name → `/competitions/{id}`; kicker "Full standings · {ranked.length} ranked"; "← Overview" (`:507-521`).
- Empty (nobody ranked and nobody partial): "Nothing is scored yet. The standings appear once the first prop resolves." (`:523-527`).
- Viewer's lede (when the viewer appears anywhere): if ranked, `BigRank` + "of {n} · {score}" and, unless they lead, " · {gap} behind #1 {leaderName}"; if partial, "Unranked · {score}" plus the note "You've scored {score}, but haven't forecasted every prop — an average over a partial set isn't comparable, so you aren't ranked yet." (`:530-559`). Not shown when `currentUserId` is `null` or the viewer has no score.
- Legend: "Category" key (only while any row is expanded), "Brier · lower is better", and the toggle link — shown only when `toggleHref` is given and partials exist — reading "Show {n} partial forecaster(s)" or "Hide partial" (`:495-501`, `:562-570`).
- Head: "#", "Forecaster", axis ticks "0.0" / "0.25" / "0.5", "Score" (`:572-585`). The axis runs 0 to 0.5 with grid lines every 0.05 and the 0.25 line marked `coin`; scores beyond 0.5 clamp to the right edge (`:371-390`).
- No ranked rows but partials exist (and `showIncomplete` off): "Nobody has forecasted every prop yet, so nobody is ranked." (`:587-590`).
- Each row is a `<button aria-expanded>`: position ("01" or "—" for partials), name (+ `partial` flag), a dot on the axis, score to 3 dp; classes `mine` / `partial` (`:594-630`). Expanding shows that forecaster's category scores (category name or "Uncategorised", tick, score) or "No category scores yet.", and a link "Every forecast →" → `/competitions/{id}/scores/user/{userId}` (`:632-660`).
- Footer note: "A Brier score runs from 0 (perfect) to 1 (as wrong as possible)." (`:666-670`).

##### status-indicators

- `StatusIndicatorStack` renders, in order, `EnvironmentIndicator`, `ImpersonationIndicatorWrapper`, `AdminPanelIndicatorWrapper` inside `<div class="w-full">` (`status-indicator-stack.tsx:16-23`).
- `StatusIndicator`: a full-width banner; variants `warning` and `danger` → `riso-banner alarm`, the rest → `riso-banner` (`status-indicator.tsx:22-28`).
- `EnvironmentIndicator`: nothing in `prod` or when `process.env.VERCEL === "1"`; otherwise a `warning` banner "{ENV} ENVIRONMENT" (upper-cased environment name, e.g. "STAGING ENVIRONMENT") (`environment-indicator.tsx:5-19`).
- `ImpersonationIndicatorWrapper`: awaits `getImpersonatingAdmin()` and `getUserFromCookies()`; renders nothing unless both exist; passes `currentUser.name || ""` (`impersonation-indicator-wrapper.tsx:5-14`).
- `ImpersonationIndicator`: `warning` banner "Viewing as **{name}**" + button "Stop impersonating" / "Stopping…" (state `isLoading`). Click awaits the server action `stopImpersonation()` (returns `void`, throws on failure), then `router.push("/admin/users")` and `router.refresh()`. On a throw: `console.error` and a destructive toast `{ title: "Error", description: "Failed to stop impersonation. Please try again." }` (`impersonation-indicator.tsx:19-35`, `:38-52`).
- `AdminPanelIndicatorWrapper`: renders `AdminPanelIndicator` only for site admins (`user?.is_admin`) (`admin-panel-indicator-wrapper.tsx:5-11`). `AdminPanelIndicator`: an `accent` banner "Admin Panel" only when `pathname.startsWith("/admin")` (`admin-panel-indicator.tsx:7-13`).

##### stop-sheet / pages

- `StopSheet`: big `code` word (ghost + ink), `<h1>` title, optional lede (`message`, with `detail` appended in a `span.detail`; `detail` alone renders as its own paragraph), optional `children` in a `div.lede`, then actions: an action with `href` is a link "← {label}", one without is a button "↻ {label}" calling `onClick`; class `act primary` when `primary`. Default action: "← Return home" → `/` (`stop-sheet.tsx:166-224`).
- `LoadingSheet`: `role="status" aria-label={label}` skeleton — a two-bar head, a rule, and up to six rows of fixed widths 78/54/88/42/70/60% (`loading-sheet.tsx:82`, `:99-115`).
- `ErrorPage` = `<StopSheet code="Error" title>` with children (`pages/error-page.tsx:17-21`). `InaccessiblePage` = `<StopSheet code="Locked" title message />` (`inaccessible-page.tsx:11`). Both inherit the default "Return home" action.

##### user-scores

**`UserScores`** (`components/user-scores/user-scores.tsx`)
- No local state; grouping lives in `?by=` (see the table above).
- Masthead `<h1>` competition name → `/competitions/{id}`; kicker "Your forecasts" when `isSelf`, else the forecaster's name, + " · {forecastCount} resolved"; "← Standings" → `/competitions/{id}/standings` (`:177-193`).
- Empty (`forecastCount === 0`): "Nothing has resolved yet, so there is nothing to score." (`:195-198`).
- Lede: overall score to 3 dp (ghost + ink), "Brier · lower is better", and a segmented control "By category" / "All" (`:201-225`).
- Body: either `sections` (one per category: heading with the category label and its score when known) or the single `flat` section (no heading, class `flat`) (`:169`, `:227-239`). Rows are the same axis plot as `LayoutAxis` minus the field average: outcome mark, the forecaster's mark and percentage, a tail between them; binary claim text and choice group text link to `/props/{propId}`; penalty per binary row, or one "Prop penalty" row per choice prop, read from `section.penalties[propId]` (`:241-349`).
- `buildSections` (`build-sections.ts`): groups by category id (`null` → "Uncategorised"), sorts props within a section by score ascending, and sections by category score ascending with unscored last (`:44-79`). `buildFlat` is the same without grouping (`:83-99`).

#### (c) Totals

| Measure | Count |
|---|---|
| Files documented (rows in the table; tests and stories excluded) | 77 |
| … of which contain at least one React component | 50 |
| … of which are helpers (types, pure builders, schemas, fixtures, one hook file, three barrels) | 27 |
| React components defined | 73 named (59 exported, 14 file-internal: `Row`, `Rank`, `FeaturedSeason`, `CompactSeason`, `Half`, `Head`, `Tip`, `Axis`, landing `Gauge`, `MemberRow`, `LinkItem`, `MobileLinkItem`, `EntryRow`, `ClaimLink`), plus one component declared inline during render (`Axis` in `standings.tsx:481`) |
| Custom hooks defined | 2 (`useChoiceForecastEntry`, `useSettingSave`) |
| Components with a sibling story | 22 story files covering 22 component files (no story: `brand/haruspecs`, `bug-report-button`, `riso-dashboard`, `season-filter`, `new-prop-form`, all of `navbar/` except `wordmark`, `bucket-picker`, all of `status-indicators/`, `loading-sheet`, `error-page`, and every top-level file) |

| Verdict | Files | Which |
|---|---|---|
| portable as-is | 42 | `brand/haruspecs`, `bug-report/bug-report-dialog`, `competition-stamp/competition-stamp`, `competition-view/{build-view-data,fixtures,types}`, `dashboard/{build-standing,dashboard-view.fixtures,visible-seasons}`, `dialogs/resolution-request`, `email-body-field/email-body-field`, `forecast-card/choice-entry`, `forecast-stats/{build-stats,forecast-stats.fixtures,types}`, `forms/{competition-form-schema,options-editor,prop-form-schema}`, `landing-theme-toggle`, `local-date`, `markdown`, `members/index`, `navbar/{index,nav-types,theme-toggle,wordmark}`, `open-props/tabs`, `pages/error-page`, `prop-list/{build-prop-views,fixtures,sheet,types}`, `prop-sheet/{build,entry,fixtures}`, `setting-toggle/setting-toggle`, `standings/standings.fixtures`, `status-indicators/{index,status-indicator}`, `stop-sheet/loading-sheet`, `user-scores/{build-sections,user-scores.fixtures}` |
| portable after swapping a Next import | 18 | `next/link` only: `competition-view/{competition-overview,sheet}`, `competitions-list/competitions-list`, `dashboard/dashboard-view`, `forecast-stats/forecast-stats`, `form-sheet/form-sheet`, `navbar/{dropdown-navbar-item,mobile-dropdown-item}`, `prop-list/layout-axis`, `standings/standings`, `stop-sheet/stop-sheet`. `next/navigation` only: `dashboard/season-filter`, `prop-list/bucket-picker`, `status-indicators/admin-panel-indicator`. Both: `user-scores/user-scores`. `next/link` + `next/image` (and the `useLogout` hook): `navbar/user-status`. `next/font/google`: `signed-out-landing`. `@sentry/nextjs`: `bug-report/bug-report-button` |
| needs rewriting | 17 | Calls server actions: `dialogs/prop-edit-dialog` (`updateProp`, `updatePropOptions`), `dialogs/resolution-dialog` (`resolveProp`, `unresolveProp`), `forecast-card/use-choice-forecast-entry` (`saveChoiceForecast`), `forms/create-edit-competition-form` (`createCompetition`, `updateCompetition`), `forms/new-prop-form` (`createProp`), `members/invite-member-dialog` (`getEligibleMembers`, `addCompetitionMemberById`), `members/members-sheet` (`removeCompetitionMember`, `updateMemberRole`), `navbar/navbar` (`getCompetitions`), `open-props/open-props` (`createForecast`, `updateForecast`), `prop-sheet/prop-sheet` (`createForecast`, `updateForecast`), `status-indicators/impersonation-indicator` (`stopImpersonation`). Server-only: `dashboard/riso-dashboard`, `status-indicators/{admin-panel-indicator-wrapper,impersonation-indicator-wrapper,environment-indicator,status-indicator-stack}`, `inaccessible-page` (only because it is declared `async`) |

Distinct server actions called from this directory (17): `getCompetitions`, `getCompetitionScores`, `getRecentlyResolvedForecasts`, `createCompetition`, `updateCompetition`, `createProp`, `updateProp`, `updatePropOptions`, `resolveProp`, `unresolveProp`, `createForecast`, `updateForecast`, `saveChoiceForecast`, `getEligibleMembers`, `addCompetitionMemberById`, `removeCompetitionMember`, `updateMemberRole` (18 with `stopImpersonation`; `logout` is reached through `useLogout`). Server-only reads: `getUserFromCookies`, `getImpersonatingAdmin`, `getCurrentEnvironment`. Plain HTTP endpoints already used: `GET /api/me`, `GET /api/feature-flags/{name}`; plain navigation: `/oauth/login`.

Things that only work because of `router.refresh()` (every one must become a query invalidation in the SPA): `prop-edit-dialog.tsx:89`, `resolution-dialog.tsx:77`, `invite-member-dialog.tsx:92`, `members-sheet.tsx:150`, `open-props.tsx:358`, `prop-sheet.tsx:263,267,273,666,676`, `impersonation-indicator.tsx:24`.

#### Surprises in components/

Apparent bugs

- **Stale competitions in the navbar after the user changes.** The effect that loads competitions depends on `[isLoading, user?.is_admin]` only, so signing out and in as a different user with the same admin flag (or starting/stopping impersonation between two non-admins) keeps the previous user's list. It also fires for signed-out visitors, calling the `getCompetitions` server action with no session (`components/navbar/navbar.tsx:54-76`).
- **Desktop top-level nav links do a full page load.** "Your props" and "Calibration" are rendered with Radix `NavigationMenuLink href=…` (a bare `<a>`; `components/ui/navigation-menu.tsx:80`), not `next/link`, while the same links in the mobile drawer and all dropdown items use `Link` (`components/navbar/navbar.tsx:249-253` vs `:211`).
- **"Nothing has been scored yet" is shown to a viewer who simply is not ranked.** The figure falls back to that sentence whenever `scored && me` is false, including when props have resolved and others are ranked but the viewer is partial or has no forecasts; the board printed directly below then contradicts it (`components/competition-view/competition-overview.tsx:177-187`).
- **`upcoming` maps to two different phases.** `build-view-data.ts:23` maps `upcoming → "live"`; `dashboard/build-standing.ts:23` maps `upcoming → "final"`.
- **Character limits are displayed but not enforced in the edit dialog.** `PropEditDialog` shows `/300` and `/1000` counters (which turn `over`) but validates only the 8-character minimum, and the textareas have no `maxLength`; the create form enforces both limits with zod (`components/dialogs/prop-edit-dialog.tsx:57`, `:117`, `:138` vs `components/forms/new-prop-form.tsx:35-43`).
- **Prop edit is two non-atomic actions with two success toasts.** `updateProp` then `updatePropOptions`; if the second fails the text/notes are already saved and "Prop updated!" has already been shown (`components/dialogs/prop-edit-dialog.tsx:69-87`).
- **The remove-member confirmation closes on failure.** `setConfirmRemove(false)` runs after `remove.execute` regardless of the result, and the failure is toast-only (`components/members/members-sheet.tsx:241-247`).
- **Nested anchors in the open-props list.** The claim is rendered with `MarkdownRenderer` (which turns markdown links into `<a target="_blank">`) inside a `Link`, so a prop whose text contains a link produces `<a>` inside `<a>` (`components/open-props/open-props.tsx:239-241`; `components/markdown.tsx:22-29`). The same renderer is also placed inside `<p>` (`open-props.tsx:244-246`, `prop-sheet.tsx:350-354`, `:397-401`), where any block element it emits is invalid nesting.
- **Pluralisation.** "· 1 props" (`components/prop-list/layout-axis.tsx:304`) and "1 forecasters" (`components/competition-view/competition-overview.tsx:145`), while `PropSheet` pluralises "forecaster(s)" correctly (`components/prop-sheet/prop-sheet.tsx:446`, `:563`). With zero props the open-props kicker reads "all 0 forecast" (`components/open-props/open-props.tsx:469-471`).
- **`ordinal` is wrong for 111–113** ("111st", "112nd", "113rd"): only the literal values 11/12/13 are special-cased (`components/competition-view/sheet.tsx:337`, duplicated at `components/dashboard/dashboard-view.tsx:63`).
- **`LoadingSheet` silently caps `rows` at 6** (`WIDTHS.slice(0, rows)` over a six-element array), and keys rows by width (`components/stop-sheet/loading-sheet.tsx:82`, `:108-109`).
- **A `StopAction` with neither `href` nor `onClick` renders a dead "↻" button**; the glyph ("←" vs "↻") is chosen by the presence of `href`, not by meaning (`components/stop-sheet/stop-sheet.tsx:200-218`).
- **`aria-disabled` on the Cancel link does not disable it**: it stays clickable mid-submit (`components/forms/new-prop-form.tsx:365`).
- **Date-field errors probably linger after being fixed.** The date pickers write with `form.setValue(name, d)` without `shouldValidate`, so a "required"/ordering error set on submit is not re-checked until the next submit (`components/forms/create-edit-competition-form.tsx:177-178`, `:193-194`, `:209`; `components/forms/new-prop-form.tsx:309`, `:324-326`). Inferred from react-hook-form's `setValue` semantics; not exercised.

Things that only work because of server rendering / Next

- **Every refresh is `router.refresh()`.** No component holds fetched data; after a mutation they ask Next to re-run the server page (list in section (c)). `EntryRow` and `PropSheet` keep `local` seeded once from `prop.user_forecast` and rely on the refreshed prop equalling it to clear "dirty" (`components/open-props/open-props.tsx:192`, `:212`; `components/prop-sheet/prop-sheet.tsx:253`, `:270`), whereas the choice hook explicitly re-seeds when `prop.options` changes identity (`components/forecast-card/use-choice-forecast-entry.ts:70-75`) — which in an SPA will also wipe unsaved choice edits on any background refetch that returns a new array.
- **Double refresh.** The dialogs call `router.refresh()` themselves and their parents' `onClose` handlers call it again — also on a plain Cancel (`components/dialogs/prop-edit-dialog.tsx:89`, `components/dialogs/resolution-dialog.tsx:77`; `components/prop-sheet/prop-sheet.tsx:664-667`, `:674-677`; `components/open-props/open-props.tsx:356-359`).
- **`Date` objects are assumed everywhere.** `timeLeft` calls `due.getTime()` directly (`components/competitions-list/competitions-list.tsx:133`; `components/prop-sheet/prop-sheet.tsx:201`), `LocalDate` takes `date: Date`, and the zod schemas use `z.date()`. Server components pass real `Date`s; a JSON API returns strings, so the SPA must revive dates at the boundary. Some places already wrap defensively (`new Date(a.deadline)`, `build-view-data.ts:84`; `new Date(prop.prop_forecasts_due_date)`, `prop-sheet.tsx:313-315`) and some do not.
- **Three of the five URL params are read on the server** (`show`, `view`, `showIncomplete`) and arrive as props; the client controls for them (`SeasonFilter`, the `ForecastStats` tabs, the `Standings` toggle) have no local state and only change appearance once the server re-renders. `ForecastStats` is a client component that nevertheless takes its tab as a prop (`components/forecast-stats/forecast-stats.tsx:338-345`, `:419-428`).
- **`InaccessiblePage` is `async` for no reason** (no `await`), which makes it server-only (`components/inaccessible-page.tsx:4`).
- **`EnvironmentIndicator` reads `process.env.VERCEL` and a `dotenv`-backed helper at render time** (`components/status-indicators/environment-indicator.tsx:5-8`).
- **`next/image` for avatars** depends on the remote host being allowed in the Next config (`components/navbar/user-status.tsx:31-37`).
- **Sign-in is a plain `<a href="/oauth/login">`** in three places, by design, because it is a server route (`components/navbar/user-status.tsx:97`; `components/signed-out-landing.tsx:688`, `:755`).

Hydration traps (mostly moot in an SPA, but they explain odd code)

- `now = new Date()` as a default prop in a directive-less component (`components/competitions-list/competitions-list.tsx:151`); `Date.now()` during render with `suppressHydrationWarning` on the badge (`components/prop-sheet/prop-sheet.tsx:201`, `:361`); `getCompetitionStatusFromObject(comp)` with no `now` in the navbar (`components/navbar/navbar.tsx:69`).
- `LocalDate` renders UTC on the server and local time on the client, hence `suppressHydrationWarning` (`components/local-date.tsx:14`).
- Both theme toggles avoid reading the theme at first paint by rendering both states and letting CSS choose (`components/landing-theme-toggle.tsx:27-28`; `components/navbar/theme-toggle.tsx:29-30`).
- `Standings` declares its `Axis` component inside the render function, so it is a new component type on every render and its subtree remounts (`components/standings/standings.tsx:481-493`).
- State is set during render in two places, deliberately (`components/setting-toggle/setting-toggle.tsx:87`; `components/forecast-card/use-choice-forecast-entry.ts:71-75`).
- `InviteMemberDialog` uses hard-coded DOM ids `invite-user`, `invite-role`, `forecaster`, `admin` instead of `useId` (every other form uses `useId`), so two instances would collide (`components/members/invite-member-dialog.tsx:139`, `:205`, `:211-214`, `:229-232`).

Dead or vestigial code

- `OpenProp.hasUserForecast` is always `false` and never read (`components/competition-view/build-view-data.ts:79`; `types.ts:24`).
- `CompetitionViewData.phase` and `.you` are computed but no component reads them; `CompetitionOverview` recomputes the viewer's rank itself (`components/competition-view/build-view-data.ts:115`, `:125-132`; `competition-overview.tsx:129-130`).
- `ScoreLine`'s `nextDue` prop is never passed (`components/competition-view/sheet.tsx:535-547`; only call site `competition-overview.tsx:180`).
- `PropView.closedAt` is built but never rendered; `PropView.category` is unused by `LayoutAxis` (`components/prop-list/build-prop-views.ts:28`, `:44`).
- `open-props.tsx` re-exports `pct` for no visible consumer (`components/open-props/open-props.tsx:547`).
- `components/forecast-card/` contains no card — only the choice-entry helper and hook.
- `StatusIndicator` has five variants but only two looks, and only `warning` and `accent` are used here (`components/status-indicators/status-indicator.tsx:22-28`).
- `LinkItem` and `MobileLinkItem` set `key` on their own root element, where it does nothing (`components/navbar/dropdown-navbar-item.tsx:18`; `mobile-dropdown-item.tsx:17`).
- `PropSheet` computes `summary` and `ordered` for choice props and never shows them (`components/prop-sheet/prop-sheet.tsx:277-278`).
- `components/competition-view/types.ts:2` imports `SeasonPhase` from the dashboard's view file — a cross-feature dependency for a three-value union.

Inconsistent copy and behaviour

- Empty text "There is nothing open to forecast in this competition." is hard-coded in `OpenProps`, which is also used for the personal props page (`app/props/personal-props-page.tsx:5`) and for the `stage` tabs where props need not be open (`components/open-props/open-props.tsx:527-529`).
- Toast copy varies in tone and punctuation: "Prop updated!", "Option labels updated!", "Resolution updated!", "Prop unresolved!", "Forecast saved!", "Competition Created!", "Competition Updated!" (title case) versus "Prop created", "Forecast recorded", "Forecast updated", "Member removed", "Role updated", "Member added successfully". All share the toast title "Success".
- "Add Member" (dialog title) versus "Add member" (its button) (`components/members/invite-member-dialog.tsx:132`, `:265`); "Edit proposition" / "Resolve proposition" (dialog titles) versus "Edit prop" / "Resolve" (their triggers) and "prop" everywhere else.
- Errors are shown inline (`Refusal`) **and** as a toast in the competition form, new-prop form, edit dialog and resolution dialog, but toast-only in the invite dialog, the members sheet, the open-props list and the prop sheet.
- Out-of-range typed percentages: `PercentField` clamps to 0–100 (`components/prop-sheet/entry.tsx:292`); `PropSheet`'s big-figure input silently discards them (`components/prop-sheet/prop-sheet.tsx:289`).
- `PropSheet` prints "Forecasts due" from the prop's own `prop_forecasts_due_date` only, while the status on the same page comes from `getPropStatusFromProp`, which prefers the competition's close date for public competitions (`components/prop-sheet/prop-sheet.tsx:313-316`; `lib/prop-status.ts:105-109`). If the prop-level date is null or different for a public-competition prop, the dateline disagrees with the status.
- Prop links are inconsistent: the competition overview and `LayoutAxis` link to `/competitions/{id}/props/{propId}`; the dashboard, open-props list, forecast stats and user scores link to `/props/{propId}` (`components/competition-view/competition-overview.tsx:260`; `components/dashboard/dashboard-view.tsx:508`; `components/open-props/open-props.tsx:239`; `components/forecast-stats/forecast-stats.tsx:465`; `components/user-scores/user-scores.tsx:249`).
- Pickers are pinned to `timeZone="UTC"` although the documented rule is that all dates render in the browser's timezone (`components/forms/create-edit-competition-form.tsx:180`, `:196`, `:210`; `components/forms/new-prop-form.tsx:310`, `:327`).
- The competition name's validation uses zod's default English messages while every other field has hand-written copy (`components/forms/competition-form-schema.ts:5`).
- The members roster prints "Admin" for admins and a blank cell for forecasters (`components/members/members-sheet.tsx:170`).
- `UserStatus` wraps `DropdownMenuItem` in `Link` instead of using `asChild`, unlike the navbar's other menus (`components/navbar/user-status.tsx:70-81`).
- `ErrorPage` and `NavBar`/`ThemeToggle` are default exports; everything else is named.
- The dashboard's "News" column is a single hard-coded item (`components/dashboard/dashboard-view.tsx:521-527`).
- `UserScores` builds choice-option ids from the array index and hard-codes `resolved: true`, `voided: false` (`components/user-scores/build-sections.ts:17`, `:23-25`).

Duplicated logic

- `ordinal` + the ghost/ink rank mark: `components/competition-view/sheet.tsx:333-350` and `components/dashboard/dashboard-view.tsx:59-63`, `:326-336` (the dashboard file's own header comment says the two should be factored together).
- `timeLeft`: `components/competitions-list/competitions-list.tsx:131-138` and `components/prop-sheet/prop-sheet.tsx:199-206` (differing only in "Due today" vs "due today"); a third day-count, `daysUntil`, uses `floor` instead of `ceil` (`components/competition-view/sheet.tsx:357-362`), so the same deadline can read "1 day" in one place and "2 days left" in another.
- `closeDateOf`: `components/competition-view/build-view-data.ts:30-37` and `components/prop-list/build-prop-views.ts:8-15`.
- `PHASE_OF`: `components/competition-view/build-view-data.ts:16-24` and `components/dashboard/build-standing.ts:17-24` (and they disagree, see above).
- `at` (fraction → percent string): `components/prop-sheet/entry.tsx:15`, `components/forecast-stats/forecast-stats.tsx:317`, and a differently-scaled one in `components/standings/standings.tsx:386-390`.
- Status labels: `STATUS_WORD` (`components/open-props/open-props.tsx:169-176`) and `STATUS_LABEL` (`components/prop-sheet/prop-sheet.tsx:186-193`); "Awaiting result"/"Resolved" again in `components/prop-list/bucket-picker.tsx:14-17` and `components/competition-view/sheet.tsx:508-510`.
- The binary save routine (`createForecast` / `updateForecast` branch, same toasts): `components/open-props/open-props.tsx:216-232` and `components/prop-sheet/prop-sheet.tsx:293-309`.
- The axis plot row (grid lines, tail, truth, you, edge-aware label): `components/prop-list/layout-axis.tsx:356-436` and `components/user-scores/user-scores.tsx:258-326`; the 0/25/50/75/100 grid again in `components/forecast-stats/forecast-stats.tsx:304-313`.
- The query-param writer (`new URLSearchParams(searchParams.toString())` → `router.replace(..., { scroll: false })`): `components/dashboard/season-filter.tsx:33-44`, `components/open-props/open-props.tsx:408-421`, `components/user-scores/user-scores.tsx:154-166`.
- Sorting rules for forecast stats live both in the builder and in the component (`components/forecast-stats/build-stats.ts:83-88`, `:108-111`, `:129` and `components/forecast-stats/forecast-stats.tsx:371-386`).
- `CLAIM_MAX = 300` / `NOTES_MAX = 1000` are declared separately in `components/dialogs/prop-edit-dialog.tsx:21-22` and `components/forms/new-prop-form.tsx:30-31`.
- The "partial set isn't comparable" note exists in two wordings (`components/competition-view/sheet.tsx:462-464`; `components/standings/standings.tsx:553-556`).

### 4.2 Components beside pages (app/)

Scope: every `.ts`/`.tsx` under `app/` that is not a `page`/`layout`/`loading`/`error`/`global-error`/`not-found`/`route` file, a test or a story. 38 files. All paths are relative to the repo root.

Conventions used in the tables:

- **Directive**: `"use client"` = file starts with that directive; `server (async)` = async server component / server-only module; `shared` = no directive, no hooks, no server I/O (renders on either side).
- **Server/Next imports**: only imports from `@/lib/db_actions*`, `@/lib/core*`, `@/lib/database`, `@/lib/auth*`, `@/lib/get-user`, any `"use server"` module, `next/*`, `@sentry/nextjs` are listed. "rt" = runtime import, "type" = `import type` (erased). `"use server"` modules in this repo: every file in `lib/db_actions/` except the `index.ts` barrel (which re-exports them), `lib/auth/logout.ts`, `lib/auth/impersonation.ts`, `lib/get-user.ts`. `lib/auth/index.ts` is a barrel re-exporting `logout`.
- No file in this group imports `@/lib/core*`, `@/lib/database`, `next/headers`, `next/cache`, `next/server` or `@sentry/nextjs`.
- Every sheet injects its CSS with `<style dangerouslySetInnerHTML>` from a module-level template literal (`ownCss`, `sheetCss`, ...). That mechanism is plain React and ports unchanged.

#### 4.2.1 Inventory table

| File (lines) | Exports | Directive | Props | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `app/account/account-details.tsx` (286) | `AccountDetails` (internal: `AccountRecord`, `accountSettingsUrl`) | `"use client"` | `idpPublicUrl?: string`<br>`notifications: EffectivePreferences \| null` | `next/image` rt (`Image`, :3) | no | portable after swapping `next/image` (for `<img>`; two uses, 80x80 and 300x300) |
| `app/account/notification-settings.tsx` (139) | `notifyCss`, `NotificationList`, `NotificationSettings` | `"use client"` | `NotificationList`: `values: EffectivePreferences`<br>`onSet?: (type: OptionalNotificationType, enabled: boolean) => void`<br>`busy?: OptionalNotificationType \| null` (default `null`)<br>`NotificationSettings`: `initial: EffectivePreferences` | `@/lib/db_actions` rt (`setNotificationPreference`, :7) | yes: `app/account/notification-settings.stories.tsx` | needs rewriting (`NotificationSettings` calls server action `setNotificationPreference` directly; `NotificationList` itself is presentational and portable) |
| `app/admin/admin-section-list.tsx` (54) | `sectionsCss`, `AdminSection` (interface), `AdminSectionList` | shared | `sections: AdminSection[]` where `AdminSection = { href: string; title: string; description: string }` | `next/link` rt (`Link`, :1) | yes: `app/admin/admin-section-list.stories.tsx` | portable after swapping `next/link` (for router link) |
| `app/admin/announcements/announcement-form.tsx` (296) | default `AnnouncementForm` | `"use client"` | none | `next/navigation` rt (`useRouter`, :5)<br>`@/lib/db_actions/admin-announcement` rt (`getAnnouncementAudienceSize`, `sendAnnouncement`, :27-30) | no | needs rewriting (calls server actions `sendAnnouncement`, `getAnnouncementAudienceSize` directly) |
| `app/admin/competitions/competition-row.tsx` (210) | default `CompetitionRow` | `"use client"` | `competition: Competition`<br>`nProps: number`<br>`nResolvedProps: number` | `next/link` rt (`Link`, :4)<br>`next/navigation` rt (`useRouter`, :5)<br>`@/lib/db_actions` rt (`deleteCompetition`, :35) | yes: `app/admin/competitions/competition-row.stories.tsx` | needs rewriting (calls server action `deleteCompetition` via `useServerAction`; `router.refresh()` after) |
| `app/admin/competitions/competition-status-badge.tsx` (38) | `statusCss`, `CompetitionStatusBadge` | shared | `status: CompetitionStatus` | none | yes: `app/admin/competitions/competition-status-badge.stories.tsx` | portable as-is |
| `app/admin/competitions/create-competition-button.tsx` (34) | default `CreateCompetitionButton` | `"use client"` | none | none (child `CreateEditCompetitionForm` from `components/forms` is the one that calls actions) | no | portable as-is |
| `app/admin/competitions/row-css.ts` (136) | `rowCss` (CSS string) | n/a (constant) | n/a | none | no | portable as-is |
| `app/admin/feature-flags/feature-widget.tsx` (299) | `FeatureFlagsSheet` (internal: `FeatureRow`) | `"use client"` | `flags: VFeatureFlag[]`<br>`error?: string \| null` (default `null`) | `next/link` rt (`Link`, :3)<br>`next/navigation` rt (`useRouter`, :4)<br>`@/lib/db_actions` rt (`createFeatureFlag`, `updateFeatureFlag`, :9) | yes: `app/admin/feature-flags/feature-widget.stories.tsx` | needs rewriting (calls server actions `createFeatureFlag`, `updateFeatureFlag`; refetch is `router.refresh()`) |
| `app/admin/feature-flags/user-level-flags-container.tsx` (306) | `userFlagsCss`, `UserLevelFlagsContainer` (internal: `UserFlagRow`, `AddUserFlagRow`) | `"use client"` | `featureName: string`<br>`flags: VFeatureFlag[]`<br>`onChange: () => void` | `@/lib/db_actions` rt (`createFeatureFlag`, `getUsers`, `updateFeatureFlag`, :6-10) | no (rendered inside the feature-widget story) | needs rewriting (calls server actions `createFeatureFlag`, `getUsers`, `updateFeatureFlag`) |
| `app/admin/forecast-progress/competition-picker.tsx` (56) | `COMPETITION_PARAM` (`"competition"`), `CompetitionPicker` | `"use client"` | `competitions: { id: number; name: string }[]`<br>`selectedId: number` | `next/navigation` rt (`usePathname`, `useRouter`, `useSearchParams`, :3) | no | portable after swapping `next/navigation` (for router location/search-params hooks) |
| `app/admin/forecast-progress/error-toast.tsx` (27) | `ErrorToast` | `"use client"` | `hasErrors: boolean` | none | no | portable as-is |
| `app/admin/forecast-progress/forecast-progress-meter.tsx` (98) | `meterCss`, `ForecastProgressMeter` | shared | `value: number \| null` | none | yes: `app/admin/forecast-progress/forecast-progress-meter.stories.tsx` | portable as-is |
| `app/admin/forecast-progress/progress.ts` (22) | `userProgress` | pure function | args `{ forecasts: { resolution_voided: boolean \| null }[]; unforecasted: number }` → `{ forecasted: number; unforecasted: number; percentComplete: number }` | none | no (test: `progress.test.ts`) | portable as-is |
| `app/admin/stats/active-users-chart.tsx` (136) | `ActiveUsersChart` | `"use client"` | `series: Pick<AdminStats["activeUsers"], "daily" \| "weekly" \| "monthly">` | none in the listed set (`import type { AdminStats } from "@/lib/admin-stats"` :5 is type-only; that module is `server-only`) | no (rendered inside stats-sheet story) | portable as-is |
| `app/admin/stats/bar-chart.tsx` (94) | `BarChart` | shared | `points: { start: Date; count: number }[]`<br>`label: (d: Date) => string`<br>`liveLast?: boolean` (false)<br>`showValues?: boolean` (true)<br>`labelEvery?: number` (1)<br>`selected?: number`<br>`onSelect?: (index: number) => void` | none | no | portable as-is |
| `app/admin/stats/stats-sheet.tsx` (455) | `statsCss`, `StatsSheet` (internal: `Figures`, `count`) | shared | `stats: AdminStats` | `next/link` rt (`Link`, :1); `@/lib/admin-stats` type only (:5) | yes: `app/admin/stats/stats-sheet.stories.tsx` | portable after swapping `next/link` (for router link) |
| `app/admin/suggested-props/review-queue.ts` (65) | `ReviewedFilter` (type), `REVIEWED_PARAM` (`"reviewed"`), `reviewedFilterOf`, `ReviewQueue` (interface), `partitionQueue` | pure functions | see 4.2.2 | none | no (test: `review-queue.test.ts`) | portable as-is |
| `app/admin/suggested-props/suggested-props-review.tsx` (455) | `SuggestedPropsReview` | `"use client"` | none | `next/link` rt (`Link`, :3)<br>`next/navigation` rt (`usePathname`, `useRouter`, `useSearchParams`, :4)<br>`@/lib/db_actions` rt (`getSuggestedProps`, `getWritableCompetitions`, `setSuggestedPropStatus`, :22-26) | no | needs rewriting (calls server actions `getSuggestedProps`, `getWritableCompetitions`, `setSuggestedPropStatus`) |
| `app/admin/users/[userId]/email/send-email-form.tsx` (126) | default `SendEmailForm` | `"use client"` | `user: VUser` | `next/navigation` rt (`useRouter`, :5)<br>`@/lib/db_actions/admin-email` rt (`sendManualEmail`, :12) | no | needs rewriting (calls server action `sendManualEmail`) |
| `app/admin/users/[userId]/user-detail-card.tsx` (419) | default `UserDetailCard` (internal: `Line`, `Copy`, `NONE`) | `"use client"` | `user: VUser` | `next/link` rt (`Link`, :4)<br>`next/navigation` rt (`useRouter`, :5)<br>`@/lib/auth/impersonation` rt (`startImpersonation`, :18)<br>`@/lib/db_actions/users` rt (`setUserActive`, :19)<br>indirect: `@/lib/server-action-helpers` (`handleServerActionResult`, :20) itself imports `redirect` from `next/navigation` | no | needs rewriting (calls server actions `startImpersonation`, `setUserActive`) |
| `app/admin/users/ledger-css.ts` (248) | `ledgerCss` (CSS string) | n/a | n/a | none | no | portable as-is |
| `app/admin/users/user-actions-cell.tsx` (233) | `UserActionsCell` | `"use client"` | `user: VUser` | `next/navigation` rt (`useRouter`, :4)<br>`@/lib/auth/impersonation` rt (`startImpersonation`, :23)<br>`@/lib/db_actions/users` rt (`setUserActive`, :24)<br>indirect `redirect` via `handleServerActionResult` (:25) | no (rendered inside users-table story with mocks) | needs rewriting (calls server actions `startImpersonation`, `setUserActive`) |
| `app/admin/users/user-badges.tsx` (38) | `userMarksCss`, `UserRoleMark`, `UserAccessMark` | shared | `UserRoleMark`: `isAdmin: boolean`<br>`UserAccessMark`: `active: boolean` | none | yes: `app/admin/users/user-badges.stories.tsx` | portable as-is |
| `app/admin/users/user-name-cell.tsx` (54) | `UserNameCell` | shared | `user: VUser`<br>`isViewer?: boolean` (false)<br>`showAdminMark?: boolean` (false) | `next/image` rt (`Image`, :1)<br>`next/link` rt (`Link`, :2) | yes: `app/admin/users/user-name-cell.stories.tsx` | portable after swapping `next/image` and `next/link` (for `<img>` and router link) |
| `app/admin/users/users-table.tsx` (175) | default `UsersTable` | `"use client"` | `data: VUser[]`<br>`currentUserId?: number \| null` | `next/link` rt (`Link`, :4) | yes: `app/admin/users/users-table.stories.tsx` | portable after swapping `next/link` (for router link); its child `UserActionsCell` needs rewriting |
| `app/competitions/[competitionId]/access-denied.tsx` (15) | `AccessDenied` | shared | `access: Extract<CompetitionAccess, { ok: false }>` | none at runtime (`import type { CompetitionAccess } from "./access"`, :3) | no | portable as-is |
| `app/competitions/[competitionId]/access.ts` (79) | `CompetitionAccess` (type), `competitionAccess` | server (async) | `competitionAccess(competitionIdString: string): Promise<CompetitionAccess>` | `@/lib/db_actions` rt (`getCompetitionById`, :1)<br>`@/lib/db_actions/competition-members` rt (`getCurrentUserRole`, :2)<br>`@/lib/get-user` rt (`getUserFromCookies`, :3) | no | needs rewriting (server-only gate: reads the session cookie via `getUserFromCookies` and calls `getCompetitionById`, `getCurrentUserRole`; the API must enforce this and the SPA must reproduce the three outcomes) |
| `app/competitions/[competitionId]/members/members-panel.tsx` (120) | `MembersPanel` | `"use client"` | `competitionId: number`<br>`competitionName: string`<br>`currentUserId: number`<br>`canManage: boolean`<br>`backHref: string` | `next/link` rt (`Link`, :3)<br>`@/lib/db_actions/competition-members` rt (`getCompetitionMembers`) + type (`CompetitionMemberRow`) (:9-12) | no | needs rewriting (calls server action `getCompetitionMembers` on mount and on every change) |
| `app/competitions/[competitionId]/props/open/open-props-page.tsx` (43) | `OpenPropsPage` | `"use client"` | `props: PropWithUserForecast[]`<br>`competitionId: number`<br>`competitionName: string`<br>`currentUserId: number`<br>`isAdmin: boolean`<br>`canWriteProps: boolean` | `next/navigation` rt (`useRouter`, :3) | no | portable after swapping `next/navigation` (`router.refresh()` must become a data refetch) |
| `app/competitions/[competitionId]/props/prop-list-page.tsx` (55) | `PropListPage` | server (async) | `competitionIdString: string`<br>`bucket: "awaiting" \| "resolved"` | `@/lib/db_actions/forecasts` rt (`getPropsWithUserForecasts`, :1); `../access` rt (`competitionAccess`) | no | needs rewriting (async server component; awaits `competitionAccess` and `getPropsWithUserForecasts` during render) |
| `app/help/help-sheet.tsx` (243) | `HELP_SECTIONS`, `HelpSheet` (internal: `Topic`, `McpSetup`) | shared | `mcpUrl: string \| null` | `next/link` rt (`Link`, :1) | yes: `app/help/help-sheet.stories.tsx` (test: `help-sheet.test.tsx`) | portable after swapping `next/link` (for router link) |
| `app/help/links.ts` (16) | `helpLinks` | server (sync) | `helpLinks(): { mcpUrl: string \| null }` | none imported, but reads `process.env.MCP_RESOURCE_URL` and `process.env.APP_BASE_URL` (:11-12) | no (test: `links.test.ts`) | needs rewriting (reads `process.env` on the server; value must come from the API or build-time config) |
| `app/login/login-sheet.tsx` (200) | `LoginSheetProps` (interface), `LoginSheet` | `"use client"` | `redirectUrl?: string` (default `"/"`)<br>`initialError?: string`<br>`pending?: boolean` (default `false`) | `next/navigation` rt (`useRouter`, :4) | yes: `app/login/login-sheet.stories.tsx` | portable after swapping `next/navigation` (the `router.push` target is the `/oauth/login` route handler, so it must be a full-page navigation) |
| `app/props/personal-props-page.tsx` (38) | `PersonalPropsPage` | `"use client"` | `props: PropWithUserForecast[]`<br>`currentUserId: number` | `next/navigation` rt (`useRouter`, :3) | no | portable after swapping `next/navigation` (`router.refresh()` must become a data refetch) |
| `app/props/suggest/suggest-prop-form.tsx` (156) | `SuggestPropForm` | `"use client"` | none | `@/lib/db_actions` rt (`createSuggestedProp`, :10) | no | needs rewriting (calls server action `createSuggestedProp`) |
| `app/standalone/calibration/calibration-sheet.tsx` (399) | `CalibrationForecast` (interface), `CalibrationSheet` (internal: `Diagram`) | `"use client"` | `forecasts: CalibrationForecast[]` where `CalibrationForecast = { forecast: number; resolvedYes: boolean; createdAt: number; competitionId: number \| null; competitionName: string \| null }` | none (`@/lib/calibration` is pure) | yes: `app/standalone/calibration/calibration-sheet.stories.tsx` | portable as-is |
| `app/unsubscribe/unsubscribe-sheet.tsx` (176) | `unsubCss`, `UnsubscribeSheet` (internal: `Sheet`, `Press`, `lower`) | shared | `state: "ask" \| "off" \| "on" \| "invalid"`<br>`label?: string`<br>`description?: string`<br>`token?: string` | none (plain `<a href>` and a native `<form method="post">`) | yes: `app/unsubscribe/unsubscribe-sheet.stories.tsx` | portable as-is (requires `POST /api/unsubscribe?t=<token>` with form field `enabled`) |

#### 4.2.2 Behaviour, per file

##### `app/account/account-details.tsx`

- `AccountDetails` (:126) reads the signed-in user with `useCurrentUser()` (SWR, `GET /api/me`) and renders inside `.hxp` > `.col`: masthead `<h1>Account</h1>` (:144).
- No user: `<p class="lede">` reads `Reading your record…` while `isLoading`, else `You are not signed in.` (:157).
- With a user, `AccountRecord` (:171) renders, in order:
  1. Kicker `Signed in as` (:192).
  2. `.record`: if `pictureUrl`, a button (`aria-label="Enlarge your profile picture"`, :201) holding an 80x80 image `alt="Your avatar"`; clicking sets local state `avatarOpen` and opens a `Dialog` whose content is a 300x300 image, title `Profile picture` (sr-only), with the dialog's close button hidden by `[&>button]:hidden` (:211). Then a `<dl class="facts">`: `Name` (only if `name`), `Username` (only if `username`), `Email` (always) (:224-241).
  3. `{notifications && <NotificationSettings initial={notifications} />}` (:244) - skipped entirely when the server could not read preferences.
  4. Kicker `AI assistants`; lede `Connect Claude or another assistant to your account, so it can read and add props for you.` + link `How to connect one` → `/help#mcp` (plain `<a>`, :252) + `.`.
  5. Kicker `Identity provider`; lede `Your name, username, email and picture are held by the identity provider. They are changed there, not here.` (:261-264).
  6. If `idpPublicUrl` is set: external link `Manage account details ↗` to `${idpPublicUrl without trailing slashes}/oauth/account-settings` (`target="_blank" rel="noopener noreferrer"`, :166-168, :266-277) and note `Opens your identity provider in a new tab.`; otherwise note `No identity provider is configured` (:282).
- Local state: `avatarOpen` only. No server actions. No URL params.

##### `app/account/notification-settings.tsx`

- `NotificationList` (:50): for each type in `OPTIONAL_NOTIFICATION_TYPES` whose `NOTIFICATIONS[type].optional` is true, a `.line` with `spec.label`, `spec.description`, and a `SettingToggle` (two buttons `Off` / `On`, `aria-label` `"<label> off|on"`, `aria-pressed`; see `components/setting-toggle/setting-toggle.tsx:38-71`). Omitting `onSet` makes it read-only (buttons disabled).
- `NotificationSettings` (:92): kicker `Notifications`; lede `Which emails Haruspex sends you. A message written to you by an admin is not on this list: those are always delivered.` (:133-134); then the list.
- State: `values` (seeded from `initial`), `pending` (the one type being saved).
- On press (`onSet`, :101-125): **optimistic** - sets `values[type] = enabled` and `pending = type` immediately, then `settleAction(() => setNotificationPreference({ type, enabled }))`. On resolve `pending = null`. On failure the value is rolled back to `previous` and a toast fires: title `That didn't save`, description = the server's error string, `variant: "destructive"` (:119-123). No success toast. A thrown call (network, signed out, stale deploy) is converted by `settleAction` into a failed result with one of: `Couldn't reach Haruspex. Check your connection and try again.`, `Haruspex was updated while this page was open. Copy anything you want to keep, reload the page, and try again.`, or the thrown message (`lib/thrown-error.ts:16-33, 49-59, 75-83`).

##### `app/admin/admin-section-list.tsx`

- Renders one `<Link class="entry" href={section.href}>` per section with `<span class="nm">{title}</span><span class="what">{description}</span>` (:46-51). No state. The section list itself is supplied by `app/admin/page.tsx`.

##### `app/admin/announcements/announcement-form.tsx`

- `FormSheet` with title `Send an announcement`, kicker `Announcement`, back link `{ href: "/admin", label: "Admin" }`, lede `Goes to every active user who has not turned announcements off. Each email carries a link to unsubscribe.` (:176-180).
- Fields (react-hook-form + zod, :33-85):

| Field | Label / placeholder / hint | Validation message |
|---|---|---|
| `subject` | `Subject`; placeholder `Ideas for next season`; live counter `[len, 200]` | `A subject is required`; `Keep the subject under 200 characters` |
| `body` | `EmailBodyField` (shared component), placeholder `Hello fellow forecasters,`, limit 10,000 | `A message is required`; `Keep the message under 10000 characters` |
| `buttonLabel` | `Button label` (optional); placeholder `Suggest a prop`; hint `Fill in both the label and the link, or leave both empty.` | `Keep the label under 60 characters`; `A button needs a label too` |
| `buttonLink` | `Button link` (optional); placeholder `/props/suggest`; hint `A path on Haruspex, like /props/suggest, or a full https:// URL.` | `That link is too long` (max 2,000); `A button needs a link too`; `Use a path like /props/suggest, or an https:// URL` (when `resolveButtonLink(link, "https://haruspex.invalid")` is falsy) |

- State: `error` (inline `Refusal`), `busy: "test" | "count" | "send" | null`, `confirming: Values | null`, `audience: number | null`.
- Buttons: submit `Send to everyone →` (reads `Counting…` while `busy === "count"`); secondary `.quit` button `Send a test to me` (reads `Queueing…` while `busy === "test"`). Both disabled whenever `busy !== null` (:238-253).
- **Send a test** (`send(values, true)`, :120): calls `sendAnnouncement({ ...values, test: true })`. Success → toast title `Test queued`, description `A copy is on its way to you.`; stays on the page, form not reset. Failure → inline `Refusal` with `result.error`. Thrown → inline `describeThrownError(err)`.
- **Send to everyone** (form submit → `confirm`, :155): calls `getAnnouncementAudienceSize()`; on success stores the count and opens the confirm dialog; failure → inline error.
- **Confirm dialog** (:256-293): title `Send to {people}?` where `people` is `1 person` or `N people`; description is `Nobody would receive this: every active user has turned announcements off.` when `audience === 0`, else `"<subject>" will be queued for {people} at once. This cannot be undone.` (curly quotes around the subject). Buttons `Cancel` and `Send →` (`Queueing…` while sending; disabled while sending or when `audience === 0`). The dialog cannot be dismissed while `busy === "send"` (:259).
- **Send** (`send(confirming, false)`): `sendAnnouncement({ ...values, test: false })` → result `{ queued, failed }`. Toast title `Announcement queued`; description `Queued for N person|people.` or, if `failed > 0`, `Queued for N person|people; M could not be queued.` with `variant: "destructive"`. Then closes the dialog and `router.push("/admin")` (:137-146). Failure → inline error (the dialog stays open).

##### `app/admin/competitions/competition-row.tsx`

- One row of the admin competitions grid (CSS in `row-css.ts`, injected by the page). Cells (:96-155):
  - Name: `Link` to `/competitions/{id}` + `CompetitionStatusBadge`.
  - Forecasts-close cell: `LocalDate` of `forecasts_close_date`, else `Per-prop` if `is_private`, else `—`.
  - Ends cell: `LocalDate` of `end_date` or `—`.
  - Both date cells carry a `title` tooltip (`schedule`, :82-92): newline-joined `Forecasts open: …`, `Forecasts close: …`, `Ends: …` (each `formatDateTime(date, browserTimezone)`), or `Private competition with per-prop deadlines` when none are set.
  - `nProps`, `nResolvedProps` as numbers.
  - Menu button `⋯` (`aria-label="Manage {name}"`) opening a `DropdownMenu` (`align="end"`): `Edit competition` (opens edit dialog), `Forecast stats` (link to `/competitions/{id}/forecast-stats`), `Delete competition` (class `danger`, opens confirm).
- State: `open` (edit dialog), `confirmingDelete`.
- Edit dialog: title `Edit competition`; body `CreateEditCompetitionForm initialCompetition={competition} onSubmit={() => setOpen(false)}` (:157-167).
- Delete confirm (`AlertDialog`, :169-207): title `Delete {name}?`. `deletable = nProps === 0`.
  - Deletable: description `It holds no props, so nothing else goes with it except its membership list. This cannot be undone.`; buttons `Cancel` and `Hard delete` (class `danger`; `Deleting…` while loading).
  - Not deletable: description `It still holds N prop|props. Delete or move it|them first — deleting the competition would take every forecast and score with it.`; single button `Close`.
  - The action button calls `e.preventDefault()` so Radix does not auto-close, then `remove.execute({ id })` (`deleteCompetition`). The dialog refuses to close while the request is in flight (:171).
  - Success: toast title `Success`, description `Competition deleted` (from `useServerAction`), dialog closes, `router.refresh()` (:69-75). Failure: toast title `Error` + server message (destructive) **and** inline `Refusal` inside the dialog with the same message (:186).

##### `app/admin/competitions/competition-status-badge.tsx`

- Renders `<CompetitionStamp state={seasonStateOf(status)} />` and, when `status === "private"`, `<span class="lock">private</span>` (:34-35).

##### `app/admin/competitions/create-competition-button.tsx`

- Button `+ New competition` (class `make`); opens a `Dialog` titled `Create new competition` containing `CreateEditCompetitionForm onSubmit={() => setOpen(false)}`. State: `open`.

##### `app/admin/feature-flags/feature-widget.tsx` (`FeatureFlagsSheet`)

- Sheet: `<h1>Feature flags</h1>`; kicker `All features · N` (count hidden when `error`), aside link `← Admin` → `/admin`; lede `What each feature is set to for everyone, and for the forecasters who are an exception to it.` (:255-273).
- `error` prop set → `<p class="failed">{error}</p>`. No flags → `No feature flags are defined.` Otherwise a table with head `Feature` / `Default` / `Per-user` and one `FeatureRow` per distinct flag `name`, sorted alphabetically (:238-244).
- `FeatureRow` (:127): `defaultFlag` = the row with `user_id === null`; `userFlags` = the rest.
  - Default cell: `SettingToggle` labelled `"{featureName} default"`, value `null` when no default row exists, plus the text `Not set` in that case (:184).
  - Per-user cell: expander button, text `No users` or `N user|users` plus caret `▾`/`▴`; `aria-label` `"{featureName} — N user-level flag(s)"`. Toggles local `open`, which renders `UserLevelFlagsContainer` below the row.
  - Pressing the default toggle (`setDefault`, :146): **optimistic** through `useSettingSave` (holds the asked-for value until the server copy agrees; reverts on failure). Calls `updateFeatureFlag({ id, enabled })` if a default row exists, else `createFeatureFlag({ featureFlag: { name, user_id: null, enabled } })`, wrapped in `settleAction`. Failure → toast `Error` / server error (destructive). Success → toast title `Feature flag updated` (existing) or `Default flag created` (new), description `The default for "{featureName}" is now on|off.`, then `onChange()` = `router.refresh()` (:236).

##### `app/admin/feature-flags/user-level-flags-container.tsx`

- `UserLevelFlagsContainer` (:260): head `Forecaster`; rows sorted by `user_name`; empty state (when no overrides and not adding) `Nobody overrides this feature; everyone gets the default.`; trailing button `+ Add forecaster` which swaps to `AddUserFlagRow`. State: `adding`.
- `UserFlagRow` (:96): shows `user_id` and `user_name ?? "User {id}"` with a `SettingToggle`. Press → optimistic via `useSettingSave`, `updateFeatureFlag({ id, enabled })`. Failure toast `Error` / server error (destructive); success toast `Feature flag updated` / `{who} is now on|off.`, then `onChange()`.
- `AddUserFlagRow` (:143): on mount calls `getUsers` (via `settleAction`); failure → toast `Error` / `Failed to load users` (destructive, :166-170). Native `<select class="upick">` (`aria-label="Forecaster to override {featureName} for"`) with first option `Loading forecasters…` (while `users === null`) or `Choose a forecaster…`, then every user not already overridden (label `user.name`). Toggle label is the selected name or `New override`; the toggle is disabled until someone is selected. Press → `createFeatureFlag({ featureFlag: { name: featureName, user_id, enabled } })`; failure toast `Error` / server error; success toast `User-level flag created` / `{name} is now on|off for "{featureName}".`, then `onAdded()` (closes the add row and calls `onChange`). A `Cancel` button closes the add row.

##### `app/admin/forecast-progress/competition-picker.tsx`

- A `Select` (trigger class `riso-pick`, `aria-label="Competition"`; content class `riso-pick-list`) listing every competition by name. On change: copies the current search params, sets `competition=<id>`, and `router.push(`${pathname}?${params}`)` (:38-42) - a history entry per change. Reads no param itself; `selectedId` comes from the page.

##### `app/admin/forecast-progress/error-toast.tsx`

- Renders nothing. When `hasErrors` is true, fires once per mount/change: toast title `Partial Data Loaded`, description `Some user data could not be loaded. Affected users are marked 'no data' below. Check server logs for details.`, destructive (:17-22).

##### `app/admin/forecast-progress/forecast-progress-meter.tsx` and `progress.ts`

- Meter: `<span class="meter">` (plus class `unknown` when `value === null`) containing an `.axisline`, eleven `.grid` stops at 0,10,…,100% (`.grid.goal` at 100), and when the value is known a `.done` bar of width `clamp(value,0,1)*100%` and, if > 0, a `.mark` at that position (:77-97).
- `userProgress`: `forecasted` = forecasts whose `resolution_voided !== true`; `percentComplete = forecasted / (forecasted + unforecasted)` or `0` when the total is 0 (a fraction 0..1, despite the name).

##### `app/admin/stats/stats-sheet.tsx`, `active-users-chart.tsx`, `bar-chart.tsx`

- `StatsSheet` (:249): `<h1>Stats</h1>`, meta `As of <LocalDate includeTime>`; sections, in order:
  1. Kicker `At a glance` (aside `← Admin` → `/admin`): six figures - `Active users` (note `N deactivated`), `New this month` (`N last month`), `Forecasts` (`N in the last 7 days`), `Props` (value `props.inCompetitions`, note `plus N personal prop(s)`), `Competitions` (`N taking forecasts`), `Suggestions waiting` (`for review`).
  2. Kicker `Active users` (aside `UTC days`): figures `Today` (`so far, UTC`), `Last 7 days` (`distinct people`), `Last 30 days` (`distinct people`), `Of all accounts` (`round(last30DaysStillActive / users.active * 100)%` or `—`; note `of active accounts, used it in the last 30 days`), then `ActiveUsersChart`.
  3. Pair: `Sign-ups by month` (aside `Last 12, UTC`, `BarChart` labelled by short month) and `People forecasting, by week` (aside `Last 12, UTC`, `BarChart` with `liveLast`, labelled `Mon D`) with caption `People who made a forecast that week, or last changed one then. Weeks start on Monday; the red bar is this week, still counting.`
  4. Kicker `Competitions` (aside `N competition(s)`): empty → `No competitions yet.`; else a table with columns `Competition` (link `/competitions/{id}`), `State` (`CompetitionStamp`), `Members` (`—` when null), `Forecasters`, `Props`, `Forecasts`, `Complete` (`round(complete*100)%` or `—`). Caption: `Complete: forecasts made out of props × members (props × forecasters for a public competition, which has no member list).`
  5. Pair: `Email notifications` (aside `Turned off`) - per notification type: label, `N off`, description, `of N active`; and `Suggested props` - `Waiting for review`, `Accepted`, `Rejected` counts and link `Review suggestions →` → `/admin/suggested-props`.
- All numbers are formatted with `toLocaleString("en-US")`; all chart axis labels use `Intl.DateTimeFormat("en-US", { timeZone: "UTC" })` (`stats-sheet.tsx:214-222`, `active-users-chart.tsx:11-24`).
- `ActiveUsersChart` (:74): state `view: "daily" | "weekly" | "monthly"` (default `daily`) and `picked: number | null`. A `.riso-seg` group (`aria-label="Chart period"`) of buttons `Daily` / `Weekly` / `Monthly`; aside text `Last 30 days` / `Last 26 weeks` / `Last 12 months`. Readout line (`aria-live="polite"`): period name (`Mon D`, `Week of Mon D`, or `Mon YYYY`), `N person|people`, and `so far` when the last bar is the one shown. `BarChart` with `liveLast`, `showValues` only for monthly, `labelEvery` 7 / 4 / 1. Caption = per-view sentence + ` Point at or tap a bar to read it above. An admin impersonating someone counts as themselves. The red bar is still counting. Recorded only from the day this shipped.` Per-view sentences: `People who used Haruspex while signed in that UTC day.` / `Distinct people active each week, Monday to Sunday, UTC. Someone in every day counts once.` / `Distinct people active each calendar month, UTC.` Switching view resets `picked` to null (latest bar).
- `BarChart` (:10): bar height `count / max(1, …counts) * 100%`; grid gap `0.1875rem` if more than 20 points else `0.375rem`. With `onSelect`, each bar is a `<button class="stack pick">` (`aria-pressed`, `aria-label="{label}: {count}"`) that calls `onSelect(i)` on mouse enter, focus and click; without it the plot is `role="img"` with a comma-joined `aria-label`. Axis labels print for every `labelEvery`-th bar counted back from the last. Bars are keyed by `p.start.toISOString()` - `start` must be a real `Date`.

##### `app/admin/suggested-props/review-queue.ts`

- `reviewedFilterOf(params)`: reads `params.reviewed` (first element if an array); returns it only if exactly `"all"`, `"accepted"` or `"rejected"`, else `null`.
- `partitionQueue(suggestions, filter)` → `{ pending, reviewed, reviewedCount }`: `pending` = `status === null` in input order; `reviewed` = `[]` when `filter === null`, else reviewed rows matching the filter sorted by `decided_at` descending; `reviewedCount` = all reviewed rows regardless of filter.

##### `app/admin/suggested-props/suggested-props-review.tsx`

- Data is fetched client-side on mount: `getSuggestedProps()` and `getWritableCompetitions()` (both through `useServerActionNoParams` with `showToast: false`, :152-184).
- Sheet: `<h1>Suggested props</h1>`; kicker `In review · N` (count hidden while loading or on error), aside `← Admin` → `/admin`; lede `Propositions forecasters have sent in. Accept one that is going into a season and reject one that is not; either can be changed later.`
- Body states (:335-347): load error → `<p class="failed">{error}</p>`; loading → `Loading suggestions…`; no pending → `Nobody has suggested a prop yet.` (list entirely empty) or `Nothing left to review.`; else one `Suggestion` per pending row.
- `Suggestion` (:223): claim rendered as Markdown; optional `Notes` block (Markdown); footer `Suggested by {user_name} · <LocalDate created_at>`. Pending rows show buttons `Accept` and `Reject`; decided rows show `Reject instead` / `Accept instead` (the opposite of the current status) and `Reopen` (sets status `null`), plus a verdict line `{status}` + ` by {decided_by_name}` + ` · <LocalDate decided_at>`. All action buttons are disabled while any decision is in flight.
- Reviewed section (only when `reviewedCount > 0`, :349-397): the kicker is a toggle button `Reviewed · N` with caret `▾` (closed) / `▴` (open). **URL param `reviewed`**: absent = closed; `all` / `accepted` / `rejected` = open with that filter. Clicking the head sets `reviewed=all` or deletes the param; a `.riso-seg` bar with `All` / `Accepted` / `Rejected` sets it. Navigation is `router.replace(pathname?query, { scroll: false })` (:208) - no history entry. Empty filtered list: `Nothing accepted.` / `Nothing rejected.`
- `decide(prop, status)` (:213): calls `setSuggestedPropStatus({ id, status })` (no toast either way); on success refetches `getSuggestedProps()`. If `status === "accepted"` and there is at least one writable competition, it immediately (before the server responds) opens the follow-up dialog.
- Follow-up dialog (:402-452): title `Create a prop now?`; description `This will open the new prop form for {name}, with the claim and notes filled in.` (exactly one writable competition) or `Pick where it goes and the new prop form opens with the claim and notes filled in.`; one `.submit` button per writable competition (its name + `→`) that does `router.push(`/competitions/${competition.id}/props/new?from=${suggestion.id}`)`; footer button `Not now` closes.

##### `app/admin/users/[userId]/email/send-email-form.tsx`

- `FormSheet` title `Email {user.name}`, kicker `New message`, back `{ href: "/admin/users", label: "Users" }`, lede `Goes to {user.email}. They will not be able to tell it was written by hand rather than sent by the app.`
- Fields: `Subject` (placeholder `About your account`, counter to 200; errors `A subject is required`, `Keep the subject under 200 characters`); `EmailBodyField` (placeholder `Write your message…`, limit 10,000; errors `A message is required`, `Keep the message under 10000 characters`).
- Submit button `Queue email →` (`Queueing…` while saving). Calls `sendManualEmail({ userId, subject, body })`. Success → toast `Email queued` / `Queued for {result.data.email}.`, then `router.push("/admin/users")` and `router.refresh()` (:66-71). Failure → inline `Refusal` with `result.error`; thrown → inline `describeThrownError(err)`.

##### `app/admin/users/[userId]/user-detail-card.tsx`

- Sheet: `<h1>{user.name}</h1>`; meta `Account`, `UserRoleMark` (`Admin` if admin), `UserAccessMark` (`Deactivated` if not active), link `← Users` → `/admin/users`.
- Kicker `Identity`: lines `Email` (or `—`), `Username` (+ `Copy` button) or `—`, `Photo` (the URL as an external link) or `—`.
- Kicker `Record`: `Created` and `Updated` (`formatDate(new Date(...), browserTimezone)`), `Deactivated` (only when deactivated; `formatDateTime`), `User ID` (+ Copy), `IDP user ID` (+ Copy) or `—`.
- `Copy` (:157): `navigator.clipboard.writeText(value)` then toast `Copied` / `{label} copied to clipboard` (labels: `Username`, `User ID`, `IDP User ID`).
- Kicker `Actions`: `Impersonate` (only when `canImpersonate = !user.is_admin && isActive`), and `Deactivate account` (class `danger`) or `Activate account`. Role-conditional: admins and deactivated accounts cannot be impersonated.
- State: `isStatusDialogOpen`, `isImpersonateDialogOpen`, `isLoading` (shared by both actions).
- Impersonate dialog: title `Impersonate User?`; description `You will view the app as {name}. Your admin session remains active - click "Stop Impersonating" in the banner to return to your own view.`; buttons `Cancel`, `Impersonate →` (`Starting…`). Confirm → `startImpersonation(user.id)`. Success → toast `Impersonating` / `Now viewing as {name}`, close, `router.push("/")`, `router.refresh()`. `success: false` → toast `Error` / `result.error || "Failed to impersonate user"` (destructive). Thrown → toast `Error` / `Failed to impersonate user`.
- Status dialog: title `Deactivate User?` / `Activate User?`; description `Are you sure you want to deactivate {name}? They will no longer be able to access the system.` / `Are you sure you want to activate {name}? They will regain access to the system.`; buttons `Cancel` and `Deactivate →` (class `submit danger`) / `Activate →` (`Updating…`). Confirm → `setUserActive({ userId, active: !isActive })`, passed through `handleServerActionResult` (throws on failure). Success → toast `Success` / `User {updatedUser.name} has been activated|deactivated`, dialog closes; **no `router.refresh()`** - the page relies on the action's `revalidatePath("/admin/users")` (`lib/db_actions/users.ts:175`). Any failure → toast `Error` / `Failed to update user status` (destructive); the server's message is only `console.error`ed (:198-204).

##### `app/admin/users/user-actions-cell.tsx`

- Menu button `⋯` (shows `·` and is disabled while loading; `aria-label="Manage {name}"`). `DropdownMenu` (`align="end"`): label = `user.name` (class `riso-menu-heading`), separator, `Send email…` (only if `user.email`; `router.push(`/admin/users/${user.id}/email`)`), `Impersonate` (only if `canImpersonate`), a separator (if either of those printed), then `Deactivate account` (class `danger`) or `Activate account`.
- The two dialogs, their copy, the actions and the toasts are identical to `user-detail-card.tsx` (same strings; dialogs here add `className="sm:max-w-md"`). State: `impersonateOpen`, `statusOpen`, `isLoading`.

##### `app/admin/users/user-badges.tsx`, `user-name-cell.tsx`, `users-table.tsx`

- `UserRoleMark`: `<span class="mark">Admin</span>` or nothing. `UserAccessMark`: `<span class="mark">Deactivated</span>` or nothing.
- `UserNameCell`: optional 40x40 picture (`alt=""`), name as link to `/admin/users/{id}`, ` (you)` when `isViewer`, `Admin` mark when `showAdminMark && user.is_admin`, email below when present.
- `UsersTable` (:49): `<h1>Users</h1>`; meta `N account|accounts`, link `← Admin`. Empty data → `Nobody has signed up yet.` Otherwise a search input (placeholder and aria-label `Find a name or address`) with a `N found` tally (only when a query is typed and matches exist). State: `query`. Filtering is client-side, case-insensitive substring on `name` or `email`. Accounts are grouped under kickers `Admins · N`, `Forecasters · N`, `Deactivated · N` (a deactivated admin files under Deactivated and shows the `Admin` mark); alphabetical inside a group; empty groups are not printed. No match → `No account matches "{query}".` (curly quotes). Each entry is `div.acct` (+ `off` if deactivated, + `mine` if `user.id === currentUserId`) holding `UserNameCell` and `UserActionsCell`; the group container gets CSS variable `--rows = ceil(n / 2)` for the two-column layout.

##### `app/competitions/[competitionId]/access.ts` and `access-denied.tsx`

- `competitionAccess(idString)` returns one of:

| Condition (checked in order) | Result |
|---|---|
| `parseInt(id, 10)` is NaN (:24) | `{ ok: false, kind: "error", title: "Invalid competition ID '<raw>'" }` |
| `getCompetitionById` fails (:38) | `{ ok: false, kind: "error", title: <server error> }` |
| competition is private and `getCurrentUserRole` fails (:45) | `{ ok: false, kind: "error", title: <server error> }` |
| private and role is `null` (:48) | `{ ok: false, kind: "forbidden", title: "Private Competition", message: "You are not a member of this competition." }` |
| private and a member (:56) | `{ ok: true, competition, user, isAdmin: role === "admin" }` |
| public, status `"upcoming"`, and user is not a site admin (:69) | `{ ok: false, kind: "forbidden", title: "Competition Not Available", message: "This competition is not currently visible to users." }` |
| otherwise (:78) | `{ ok: true, competition, user, isAdmin: user.is_admin }` |

- Note `isAdmin` means **competition admin role** for private competitions and **site admin** for public ones. Status comes from `getCompetitionStatus(forecasts_open_date, forecasts_close_date, end_date)`.
- `AccessDenied`: `kind === "error"` → `<ErrorPage title>`; otherwise `<InaccessiblePage title message>`.
- Callers of `competitionAccess`: `app/competitions/[competitionId]/page.tsx`, `standings/page.tsx`, `forecast-stats/page.tsx`, `members/page.tsx`, `props/open/page.tsx`, `props/[propId]/page.tsx`, `props/prop-list-page.tsx`.

##### `app/competitions/[competitionId]/members/members-panel.tsx`

- Client-fetched roster. On mount and whenever `load` is called: inside a transition, `settleAction(() => getCompetitionMembers(competitionId))` (:43-56).
- Sheet: `<h1>` = link to `backHref` with the competition name; kicker `Members · N` (count only once loaded), aside link `← Overview` → `backHref`.
- States: error → `<p class="failed">{error}</p>`; loading or not yet loaded → `Loading the roster…`; loaded → head row `Forecaster` plus, when `canManage`, button `+ Add member`, then `MembersSheet` (shared component; `onChange={load}`).
- Role-conditional: `canManage` gates the add button and the `InviteMemberDialog` (rendered only while `inviting`; `onClose` clears it, `onMemberChange={load}`).

##### `app/competitions/[competitionId]/props/open/open-props-page.tsx`, `app/props/personal-props-page.tsx`

- Both are thin client wrappers around the shared `OpenProps` component whose only job is `onSaved={() => router.refresh()}`.
- `OpenPropsPage`: `title={competitionName}`, `backHref="/competitions/{id}"`, `newHref="/competitions/{id}/props/new"` only when `canWriteProps`, plus `currentUserId`, `isAdmin`.
- `PersonalPropsPage`: `title="Your props"`, `kicker="Personal props"`, `tabs="stage"`, `newHref="/props/new"`, `isAdmin` hard-coded true (every personal prop is the reader's own).

##### `app/competitions/[competitionId]/props/prop-list-page.tsx`

- Async server component for the `awaiting` and `resolved` routes. Runs `competitionAccess`; on refusal renders `AccessDenied`. Then `getPropsWithUserForecasts({ userId, competitionId })`; failure → `<ErrorPage title={error} />`. Computes `resolved = resolvedProps(data)` and `awaiting = awaitingResult(data, isPrivate, new Date())`, and renders `LayoutAxis` with `props = buildPropViews({ props: bucket's list, isPrivate })`, `resolved` (boolean), `competitionName`, `backHref="/competitions/{id}"`, `buckets={{ current: bucket, counts: { awaiting: n, resolved: n } }}`, `competitionId`.

##### `app/help/help-sheet.tsx` and `links.ts`

- `HELP_SECTIONS` (ids are deep-link anchors, e.g. `/help#mcp`): `how-it-works` "How Haruspex works", `competitions` "Competitions", `suggesting` "Suggesting a prop", `email` "Email notifications", `mcp` "Haruspex MCP".
- `<h1>Help</h1>`; `<nav aria-label="Contents">` with an ordered list of `01`..`05` + title, each `href="#id"`. Each topic is `<section class="topic" id>` with an `<h2 class="kicker" id="{id}-head">`.
- Copy, by section (verbatim, :127-206):
  - **how-it-works**: `Propositions, or props, are falsifiable predictions about the future. Most are yes or no, but some have multiple choices.` / `For each prop, you register a forecast: the probability you assign to it coming true.` / `Sometime after the deadline, a prop resolves when it's clear whether it came to pass.` / `Some props say up front what would void them. A voided prop is settled with no result, and counts toward nobody's score.` / `<h3>Scoring</h3>` / `Forecasts are scored by Brier score, the square of the "error". The error is the difference between your forecast and the result, encoded as 1 or 0. So a 70% forecast of a prop that resolved to true would have an error of 0.3 (1 − 0.70), for a Brier score of 0.09 (0.3²). If that prop hadn't come true, it would be an error of 0.7, for a score of 0.49.` ("Brier score" links to `https://en.wikipedia.org/wiki/Brier_score`; `props`, `forecast`, `resolves`, `voided` are `<strong>`.)
  - **competitions**: `Competitions are collections of props. There are both public and private competitions.` List: `Public seasons: Open to everyone with an account. Usually annual.` / `Private competitions: Visible only to members. No set schedule.`
  - **suggesting**: `You can suggest ideas for new props in the following year's public competition. Site admins review each suggestion and accept or reject it.` (`suggest ideas` → `/props/suggest`).
  - **email**: `Haruspex can email you about:` then one `<li>` per optional entry in `NOTIFICATIONS` (`{label}: {description}`), then `Turn any of these off under Account Settings, or with the unsubscribe link at the bottom of the email itself.` (`Account Settings` → `/account`).
  - **mcp**: when `mcpUrl` is null: `Connecting an assistant is not set up on this site.` Otherwise (`McpSetup`, :212): `You can connect your AI assistant — including Claude or ChatGPT — to your Haruspex account. This lets the AI see competitions, props, and forecasts.` / `You must have an existing Haruspex account before you can use the MCP.` / `<h3>Connecting</h3>` / `Use these instructions to connect common AI tools:` / links `Claude: custom connectors` (`https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp`) and `ChatGPT: custom MCP servers` (`https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt`) / `MCP URL: <code>{mcpUrl}</code>`.
- `helpLinks()` (`links.ts:10`): `mcpUrl = MCP_RESOURCE_URL` (trimmed) if set, else `${APP_BASE_URL without trailing slashes}/mcp` if `APP_BASE_URL` is set, else `null`.

##### `app/login/login-sheet.tsx`

- Centered `.hxl` box: the `Haruspecs` brand mark (`width={104} title="Haruspex"`), `<h1>Sign in</h1>`; when `initialError` is given, a `role="alert"` block with label `Authentication failed` and the error text; one button `Continue →` (`Redirecting…` when busy); note `You'll be redirected to your identity provider.`
- State: `leaving`. `busy = pending || leaving`. Click: sets `leaving` and `router.push(`/oauth/login?returnUrl=${encodeURIComponent(redirectUrl)}`)` (:166). `redirectUrl` defaults to `/`. `pending` is used by `app/login/loading.tsx` to draw the disabled door.

##### `app/props/suggest/suggest-prop-form.tsx`

- `FormSheet` title `Suggest a prop`, kicker `New suggestion`, back `{ href: "/", label: "Home" }`, lede `Propose something for a future season. An admin reviews every suggestion before it goes in.`
- Fields: `The claim` (textarea, 3 rows; hint `A statement that will turn out true or false. Markdown works.`; placeholder `Bitcoin closes the year above $150,000.`; counter to 500; errors `Say a little more — at least 8 characters`, `Keep the claim under 500 characters`). `Notes` (optional textarea, 3 rows; hint `How it should be settled, and anything a reader would need to judge it.`; placeholder `Settled on the closing price reported by Coinbase at 00:00 UTC on 1 January.`; counter to 500; error `Keep the notes under 500 characters`).
- Submit `Send suggestion →` (`Sending…`). Calls `createSuggestedProp({ prop: propText, notes: notes ?? null })`.
  - Success: form reset to empty; toast `Suggestion sent` / `An admin will look at it before it goes in a season.`; stays on the page.
  - `validationErrors` present: `prop[0]` is set on the claim field (focused), `notes[0]` on the notes field (focused only if the claim had none); if neither key has a message, the general `result.error` is shown inline (:73-91).
  - Other failure: inline `Refusal` with `result.error`. Thrown: inline `describeThrownError(err)`.

##### `app/standalone/calibration/calibration-sheet.tsx`

- `<h1>Calibration</h1>`; kicker `Your record · N resolved forecast|resolved forecasts` + ` · Brier 0.123` (3 decimals) when `brierScore !== null`.
- Filters (client-only state, not in the URL): a competition `Select` (shown only when more than one competition appears in the data; options `All competitions` + names sorted alphabetically; `aria-label="Competition"`) and a period `Select` (`All time`, `Last 12 months`, `Last 90 days`, `Last 30 days`; `aria-label="Period"`). State: `competition` (`"all"` or id string), `period`, `cutoff` (ms timestamp; computed as `Date.now() - PERIOD_MS[period]` in the change handler, `-Infinity` for all, :332-338). Filter keeps forecasts with matching competition and `createdAt >= cutoff`, then `computeCalibration`.
- Empty: `Nothing you have forecasted has resolved yet, so there is no calibration to read. It appears here as props settle.`
- Otherwise: `Diagram` (axis titles `What happened` (y) and `What you said` (x); ticks `0%`..`100%` by 25; dashed diagonal; one red square per bucket at `left = meanPredicted*100%`, `bottom = observedFrequency*100%`, side `clamp(9 + sqrt(share)*34, 9, 26)` px, `title="lo–hi%: N forecast(s)"`); lede `A mark on the dashed line is perfectly calibrated. Above it, things happened more often than you said; below, less often. A mark's size is how many forecasts fell in that band.`; kicker `By band · N`; table head `Band` / `Forecasts` / `You said` / `Happened`, rows `lo–hi%`, count, `round(meanPredicted*100)%`, `round(observedFrequency*100)%`.

##### `app/unsubscribe/unsubscribe-sheet.tsx`

- Always a `FormSheet` with back link `{ href: "/", label: "Haruspex" }`. `lower(label)` lower-cases the first letter, or `these` when no label.

| `state` | Kicker | Title | Body |
|---|---|---|---|
| `invalid` | `Unsubscribe` | `This link is not valid` | `It may have been mangled in transit, or it may be older than the key that signed it. Your settings are unchanged.` / `Every notification can be set from your account page.` |
| `off` | `Unsubscribed` | `No more {label}` | `That is switched off. Nothing else about your account has changed.` / button `Actually, keep sending these →` (posts `enabled=true`) / `Everything else is on your account page.` |
| `on` | `Back on` | `You will get {label} again` | `Switched back on.` / `Everything else is on your account page.` |
| `ask` (default) | `Unsubscribe` | `Stop sending {label}?` | `{description}` / button `Turn it off →` (posts `enabled=false`) / `Nothing is switched off until you press it. To set each notification separately, use your account page.` |

- `your account page` is `<a class="riso-md-link" href="/account">`. The button is a native form: `method="post" action="/api/unsubscribe?t=<encodeURIComponent(token)>"` with hidden input `enabled` = `"true"`/`"false"` (:157-161). No JavaScript, no state.

#### 4.2.3 Totals (app/ components)

| Measure | Count |
|---|---|
| Files documented | 38 (32 `.tsx`, 6 `.ts`) |
| Exported React components | 34 |
| Internal (non-exported) components | 13 (`AccountRecord`, `FeatureRow`, `UserFlagRow`, `AddUserFlagRow`, `Figures`, `Suggestion`, `Line`, `Copy`, `Topic`, `McpSetup`, `Diagram`, `Sheet`, `Press`) |
| Non-component modules | 6 (`row-css.ts`, `ledger-css.ts`, `progress.ts`, `review-queue.ts`, `links.ts`, `access.ts`) |
| Files with a story | 14 |
| portable as-is | 14 |
| portable after swap | 10 |
| needs rewriting | 14 |

Server actions called directly from this group (the API surface these components need): `setNotificationPreference`, `sendAnnouncement`, `getAnnouncementAudienceSize`, `deleteCompetition`, `createFeatureFlag`, `updateFeatureFlag`, `getUsers`, `getSuggestedProps`, `getWritableCompetitions`, `setSuggestedPropStatus`, `sendManualEmail`, `startImpersonation`, `setUserActive`, `getCompetitionMembers`, `createSuggestedProp`; server-side only: `getCompetitionById`, `getCurrentUserRole`, `getUserFromCookies`, `getPropsWithUserForecasts`.

### 4.3 components/ui primitives

16 primitive files plus one story (`components/ui/button.stories.tsx`, 126 lines, not counted). None imports anything from `next/*`, `@/lib/db_actions*`, `@/lib/auth*`, `@/lib/get-user` or `@sentry/nextjs` (verified by grep), so the "Server/Next imports" column is `none` for every row and is folded into the verdict.

#### 4.3.1 Inventory table

| File (lines) | Exports | Directive | Props | Package behind it | `riso-*` classes applied | Variants | Imported by (count: files) | Story? | Verdict |
|---|---|---|---|---|---|---|---|---|---|
| `alert-dialog.tsx` (136) | `AlertDialog`, `AlertDialogPortal`, `AlertDialogOverlay`, `AlertDialogTrigger`, `AlertDialogContent`, `AlertDialogHeader`, `AlertDialogFooter`, `AlertDialogTitle`, `AlertDialogDescription`, `AlertDialogAction`, `AlertDialogCancel` | `"use client"` | Radix props passed through; Header/Footer take `React.HTMLAttributes<HTMLDivElement>` | `@radix-ui/react-alert-dialog` | `riso-scrim` (overlay), `riso-dialog` + `hxf` (content), `riso-dialog-footer`, `riso-dialog-title`, `riso-dialog-desc`; Action gets form class `submit`, Cancel gets `quit` (:106, :118) | none | 2: `app/admin/competitions/competition-row.tsx`, `components/members/members-sheet.tsx` | no | portable as-is |
| `button.tsx` (58) | `Button`, `buttonVariants`, `ButtonProps` | none (shared) | `ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement>, VariantProps<typeof buttonVariants>` + `asChild?: boolean` | `@radix-ui/react-slot`, `class-variance-authority` | none (still shadcn tokens: `rounded-md`, `shadow`, `bg-primary`…) | `variant`: `default`, `destructive`, `outline`, `secondary`, `ghost`, `link`; `size`: `default` (`h-9 px-4 py-2`), `sm` (`h-8 rounded-md px-3 text-xs`), `lg` (`h-10 rounded-md px-8`), `icon` (`h-9 w-9`); defaults `variant: "default"`, `size: "default"` (:10-33) | 5 (+ story): `components/ui/calendar.tsx`, `components/navbar/navbar.tsx`, `components/navbar/theme-toggle.tsx`, `components/navbar/mobile-dropdown-item.tsx`, `components/bug-report/bug-report-button.tsx` | yes: `components/ui/button.stories.tsx` | portable as-is |
| `calendar.tsx` (213) | `Calendar`, `CalendarDayButton` | `"use client"` | `React.ComponentProps<typeof DayPicker> & { buttonVariant?: React.ComponentProps<typeof Button>["variant"] }`; defaults `showOutsideDays = true`, `captionLayout = "label"`, `buttonVariant = "ghost"` | `react-day-picker` ^10.0.2 (`DayPicker`, `DayButton`, `getDefaultClassNames`), `lucide-react` chevrons | none itself (callers pass `className="riso-cal"` and `classNames={{ today: "riso-today" }}`) | none of its own; nav buttons use `buttonVariants({ variant: buttonVariant })`, day buttons `Button variant="ghost" size="icon"` | 2: `components/ui/date-picker.tsx`, `components/ui/date-time-picker.tsx` | no | portable as-is |
| `command.tsx` (153) | `Command`, `CommandDialog`, `CommandInput`, `CommandList`, `CommandEmpty`, `CommandGroup`, `CommandItem`, `CommandShortcut`, `CommandSeparator` | `"use client"` | cmdk props passed through; `CommandDialog` takes Radix `DialogProps` | `cmdk` ^1.1.1 (+ `@radix-ui/react-dialog` type, `lucide-react` `Search`) | `riso-menu` (root), `riso-cmd-top` (input wrapper), `riso-cmd-input`, `riso-cmd-group`, `riso-menu-sep`, `riso-menu-item` | none | 1: `components/members/invite-member-dialog.tsx` | no | portable as-is |
| `date-picker.tsx` (62) | default `DatePicker` | `"use client"` | `value: Date \| undefined`<br>`onChange: (date: Date \| undefined) => void`<br>`timeZone?: string`<br>`placeholder?: string` (default `"No date set"`)<br>`disabled?: boolean` (default `false`) | `date-fns-tz` (`formatInTimeZone`), `Calendar`, `Popover` | `riso-cal`, `riso-today` (on the Calendar); trigger uses form classes `picker`, `none`, `car` | none | 1: `components/forms/create-edit-competition-form.tsx` (3 uses, all `timeZone="UTC"`) | no | portable as-is |
| `date-time-picker.tsx` (123) | `DateTimePicker` | `"use client"` | `value: Date \| undefined`<br>`onChange: (date: Date \| undefined) => void`<br>`timeZone?: string` (default `"UTC"`)<br>`placeholder?: string` (default `"No date set"`) | `date-fns-tz`, `Calendar`, `Popover` | `riso-cal`, `riso-today`, `riso-clock` | none | 1: `components/forms/new-prop-form.tsx` (2 uses, both `timeZone="UTC"`) | no | portable as-is |
| `dialog.tsx` (118) | `Dialog`, `DialogPortal`, `DialogOverlay`, `DialogTrigger`, `DialogClose`, `DialogContent`, `DialogHeader`, `DialogFooter`, `DialogTitle`, `DialogDescription` | `"use client"` | Radix props passed through | `@radix-ui/react-dialog`, `@radix-ui/react-icons` (`Cross2Icon`) | `riso-scrim`, `riso-dialog` + `hxf` (content), `riso-dialog-close` (built-in X button with sr-only text `Close`, :46-48), `riso-dialog-footer`, `riso-dialog-title`, `riso-dialog-desc` | none | 13: `app/account/account-details.tsx`, `app/admin/announcements/announcement-form.tsx`, `app/admin/competitions/competition-row.tsx`, `app/admin/competitions/create-competition-button.tsx`, `app/admin/suggested-props/suggested-props-review.tsx`, `app/admin/users/user-actions-cell.tsx`, `app/admin/users/[userId]/user-detail-card.tsx`, `components/ui/command.tsx`, `components/forms/create-edit-competition-form.stories.tsx`, `components/dialogs/prop-edit-dialog.tsx`, `components/dialogs/resolution-dialog.tsx`, `components/members/invite-member-dialog.tsx`, `components/bug-report/bug-report-dialog.tsx` | no | portable as-is |
| `dropdown-menu.tsx` (205) | `DropdownMenu`, `DropdownMenuTrigger`, `DropdownMenuContent`, `DropdownMenuItem`, `DropdownMenuCheckboxItem`, `DropdownMenuRadioItem`, `DropdownMenuLabel`, `DropdownMenuSeparator`, `DropdownMenuShortcut`, `DropdownMenuGroup`, `DropdownMenuPortal`, `DropdownMenuSub`, `DropdownMenuSubContent`, `DropdownMenuSubTrigger`, `DropdownMenuRadioGroup` | `"use client"` | Radix props + `inset?: boolean` on `SubTrigger`, `Item`, `Label`; `Content` default `sideOffset = 4` | `@radix-ui/react-dropdown-menu`, `@radix-ui/react-icons` | `riso-menu` (Content, SubContent), `riso-menu-item` (Item). Label and Separator carry no riso class by default (`px-2 py-1.5 text-sm font-semibold`, `-mx-1 my-1 h-px bg-muted`); callers add `riso-menu-heading` / `riso-menu-sep` | none | 5: `app/admin/competitions/competition-row.tsx`, `app/admin/users/user-actions-cell.tsx`, `components/navbar/user-status.tsx`, `components/members/members-sheet.tsx`, `components/prop-list/bucket-picker.tsx` | no | portable as-is |
| `navigation-menu.tsx` (128) | `navigationMenuTriggerStyle`, `NavigationMenu`, `NavigationMenuList`, `NavigationMenuItem`, `NavigationMenuContent`, `NavigationMenuTrigger`, `NavigationMenuLink`, `NavigationMenuIndicator`, `NavigationMenuViewport` | none (no `"use client"`) | Radix props passed through | `@radix-ui/react-navigation-menu`, `class-variance-authority`, `@radix-ui/react-icons` | none (shadcn tokens: `bg-background`, `rounded-md`, `hover:bg-accent`) | `navigationMenuTriggerStyle` is a `cva` with a base class only, no variants (:42-44) | 2: `components/navbar/navbar.tsx`, `components/navbar/dropdown-navbar-item.tsx` | no | portable as-is |
| `page-loading.tsx` (11) | `PageLoading` | none (shared) | `text?: string` (default `"Loading..."`) | none; renders `LoadingSheet label={text}` from `components/stop-sheet/loading-sheet` | none | none | 1: `app/competitions/loading.tsx` | no | portable as-is |
| `popover.tsx` (33) | `Popover`, `PopoverTrigger`, `PopoverContent`, `PopoverAnchor` | `"use client"` | Radix props; `PopoverContent` defaults `align = "center"`, `sideOffset = 4` | `@radix-ui/react-popover` | `riso-menu` (content) | none | 3: `components/ui/date-picker.tsx`, `components/ui/date-time-picker.tsx`, `components/members/invite-member-dialog.tsx` | no | portable as-is |
| `select.tsx` (164) | `Select`, `SelectGroup`, `SelectValue`, `SelectTrigger`, `SelectContent`, `SelectLabel`, `SelectItem`, `SelectSeparator`, `SelectScrollUpButton`, `SelectScrollDownButton` | `"use client"` | Radix props passed through | `@radix-ui/react-select`, `@radix-ui/react-icons` | `riso-field` (trigger), `riso-menu` (content), `riso-menu-item` (item); callers add `riso-pick` / `riso-pick-list` | none | 3: `app/standalone/calibration/calibration-sheet.tsx`, `app/admin/forecast-progress/competition-picker.tsx`, `components/open-props/open-props.tsx` | no | portable as-is |
| `sheet.tsx` (140) | `Sheet`, `SheetPortal`, `SheetOverlay`, `SheetTrigger`, `SheetClose`, `SheetContent`, `SheetHeader`, `SheetFooter`, `SheetTitle`, `SheetDescription` | `"use client"` | Radix Dialog props + `side` on `SheetContent` | `@radix-ui/react-dialog` (as a drawer), `class-variance-authority`, `@radix-ui/react-icons` | `riso-scrim`, `riso-drawer` (content), `riso-drawer-close` (built-in X, sr-only `Close`) | `side`: `top`, `bottom`, `left`, `right`; default `right` (left/right are `w-3/4 sm:max-w-sm`) (:35-47) | 4: `components/navbar/navbar.tsx`, `components/navbar/mobile-dropdown-item.tsx`, `components/prop-list/layout-axis.tsx`, `components/competition-view/competition-overview.tsx` | no | portable as-is |
| `spinner.tsx` (16) | `Spinner` | none (shared) | `React.ComponentProps<"svg">` | `lucide-react` (`Loader2Icon`) | none (`size-4 animate-spin`, `role="status"`, `aria-label="Loading"`) | none | 1: `components/members/invite-member-dialog.tsx` | no | portable as-is |
| `toast.tsx` (127) | `ToastProps` (type), `ToastActionElement` (type), `ToastProvider`, `ToastViewport`, `Toast`, `ToastTitle`, `ToastDescription`, `ToastClose`, `ToastAction` | `"use client"` | Radix Toast props + `variant` | `@radix-ui/react-toast`, `class-variance-authority`, `@radix-ui/react-icons` | `riso-toast` (root), `riso-toast-close`, `riso-toast-title`, `riso-toast-desc` | `variant`: `default` (`""`), `destructive` (`"destructive group"`); default `default` (:29-37) | 2: `components/ui/toaster.tsx`, `hooks/use-toast.ts` (type-only) | no | portable as-is |
| `toaster.tsx` (35) | `Toaster` | `"use client"` | none | `useToast` + the toast primitives | none of its own | none | 1: `app/layout.tsx` | no | portable as-is |

**Primitives that nothing imports: none.** Every file has at least one importer. Thinly used: `page-loading.tsx` (one `loading.tsx`), `spinner.tsx` and `command.tsx` (only the invite-member dialog), `calendar.tsx` (only via the two pickers). Unused *exports* inside used files were not audited exhaustively, but e.g. `DropdownMenuCheckboxItem`/`RadioItem`/`Sub*`/`Shortcut`, `SelectGroup`/`SelectLabel`/`SelectSeparator`, `CommandDialog`/`CommandShortcut`, `ToastAction`, `AlertDialogTrigger` and the `Button` `link`/`secondary` variants are part of the vendored shadcn surface rather than things a page relies on.

#### 4.3.2 Behaviour notes

- **Portals.** Dialog, AlertDialog, Sheet, DropdownMenu, Select, Popover and Toast all portal to `document.body`; that is why their look comes from unlayered `.riso-*` rules in `app/globals.css` and why `DialogContent`/`AlertDialogContent` add the `hxf` class themselves (so `.submit`/`.quit`/`.field` work inside a portal).
- **Dialog** (`dialog.tsx:32-52`): `DialogContent` always renders overlay + content + a close button (X icon, sr-only `Close`). Centered, `max-w-lg`. **AlertDialog** has no close button and by default closes on Action/Cancel; its Action and Cancel are rendered as the form vocabulary's `.submit` and `.quit` buttons.
- **Sheet**: Radix Dialog styled as an edge drawer; always renders a close X.
- **Toast** (`toast.tsx`): viewport is `fixed top-0 … sm:bottom-0 sm:right-0 sm:top-auto … md:max-w-[420px]` (top on phones, bottom-right from `sm`); swipe-to-dismiss classes are present; the close X is invisible until hover/focus (`opacity-0 … group-hover:opacity-100`, :78).
- **Toaster** (`toaster.tsx:13-34`): maps `useToast().toasts` to `<Toast>` with optional `ToastTitle`, `ToastDescription`, `action`, and always a `ToastClose`; `ToastProvider` is given no `duration`, so Radix's default auto-dismiss (5 s) applies. Mounted once in `app/layout.tsx`.
- **Select**: trigger has a `CaretSortIcon`; `SelectContent` defaults `position = "popper"` (`select.tsx:78`); items show a `CheckIcon` when selected.
- **PageLoading**: `text` is only the screen-reader label for `LoadingSheet`.

#### 4.3.3 Date pickers and time zones (exact behaviour)

Both pickers are only ever called with `timeZone="UTC"` (`components/forms/create-edit-competition-form.tsx:180,196,210`; `components/forms/new-prop-form.tsx:310,327`). Dates are entered and displayed in **UTC**, never in the viewer's local zone. The behaviour below is what the code does; where it depends on `react-day-picker`'s `timeZone` handling this is stated.

**`calendar.tsx` (shared calendar)**

| Aspect | What happens | Where |
|---|---|---|
| Library | `react-day-picker` v10 `DayPicker`; all props are passed straight through, including `timeZone` | `calendar.tsx:29, 170` |
| Time-zone logic of its own | None. The calendar's notion of "today", the month shown and the `Date` handed to `onSelect` are whatever `DayPicker` produces for the `timeZone` prop (with `timeZone` set, the library works in that zone and returns the selected day as a date at the start of that day in that zone) | `calendar.tsx:170` |
| Month dropdown label | `date.toLocaleString("default", { month: "short" })` - browser locale and browser zone (only used when `captionLayout` is a dropdown; the pickers use the default `"label"`) | `calendar.tsx:39-40` |
| Day button `data-day` | `day.date.toLocaleDateString()` - browser locale | `calendar.tsx:193` |
| Defaults | `showOutsideDays = true`, `captionLayout = "label"`, nav buttons `ghost` | `calendar.tsx:17-19` |

**`date-picker.tsx` (date only; competition open/close/end dates)**

| Aspect | What happens | Where |
|---|---|---|
| Trigger | `<button type="button" class="picker">`; honours `disabled` | `date-picker.tsx:35` |
| Trigger text | `formatInTimeZone(value, timeZone \|\| "UTC", "d MMM yyyy")` (e.g. `5 Jan 2027`) - **shown in the `timeZone` prop, falling back to UTC**; with no value, `<span class="none">{placeholder}</span>` (default `No date set`); then a `▾` caret | `date-picker.tsx:36-43` |
| Popover | `PopoverContent className="w-auto p-0" align="start"` | `date-picker.tsx:46` |
| Calendar | `mode="single"`, `selected={value}`, `autoFocus`, `timeZone={timeZone}` (passed as given - `undefined` if the caller omits it, in which case the calendar works in the browser's zone while the label still prints UTC) | `date-picker.tsx:47-58` |
| Value construction | None. `onChange(date)` is called with exactly the `Date \| undefined` the calendar emits, then the popover closes. No time-of-day is set by this component; with `timeZone="UTC"` the value is the start of the chosen UTC day as produced by the library. Clicking the already-selected day emits `undefined` (single mode is not `required`) | `date-picker.tsx:52-55` |
| Clock UI | None | - |

**`date-time-picker.tsx` (date + time; prop forecast/resolution deadlines)**

| Aspect | What happens | Where |
|---|---|---|
| Trigger text | `formatInTimeZone(value, timeZone, "d MMM yyyy 'at' HH:mm") + " UTC"` (e.g. `5 Jan 2027 at 12:00 UTC`). The date/time is formatted in the `timeZone` prop (default `"UTC"`), but the suffix ` UTC` is a hard-coded literal | `date-time-picker.tsx:22, 80-81` |
| No value | `<span class="none">{placeholder}</span>` (default `No date set`), caret `▾` | `date-time-picker.tsx:83-87` |
| Hours/minutes shown in the clock | Always **UTC**: `value.getUTCHours()` / `value.getUTCMinutes()`, zero-padded to 2 digits; with no value they display `12` and `00` | `date-time-picker.tsx:28-31` |
| Picking a day | `newDate = new Date(date)` (copy of the calendar's date); if a value already exists, `newDate.setUTCHours(value.getUTCHours(), value.getUTCMinutes(), 0, 0)` (keeps the current UTC time, zeroes seconds/ms); otherwise `newDate.setUTCHours(12, 0, 0, 0)` (**defaults to 12:00 UTC**). Then `onChange(newDate)`. The popover stays open (unlike `DatePicker`) | `date-time-picker.tsx:33-43` |
| Deselecting a day | `onChange(undefined)` | `date-time-picker.tsx:44-46` |
| Clock UI | Below the calendar, `<div class="riso-clock">`: text `Time · UTC`, `<input type="number" min="0" max="23" aria-label="Hour, UTC">`, a `:` separator, `<input type="number" min="0" max="59" aria-label="Minute, UTC">`. No seconds, no AM/PM, no zone selector | `date-time-picker.tsx:100-119` |
| Editing the time with a value set | Copies the value; `parseInt(val, 10)`; NaN is ignored (so the field cannot be cleared); hours accepted only in 0..23 → `setUTCHours(n)`; minutes only in 0..59 → `setUTCMinutes(n)`; then `onChange` | `date-time-picker.tsx:58-73` |
| Editing the time with no value | The typed number is discarded: a new `Date()` (now) is set to 12:00:00.000 UTC and emitted - i.e. today at noon UTC | `date-time-picker.tsx:50-56` |
| Calendar | `mode="single"`, `selected={value}`, `autoFocus`, `timeZone={timeZone}` | `date-time-picker.tsx:91-99` |

Net contract for a rebuild: the form holds a JS `Date` (an absolute instant). The date part is chosen on a UTC calendar, the time part is typed as UTC hours and minutes (24-hour), the default time is 12:00 UTC, and the trigger prints `d MMM yyyy` (date picker) or `d MMM yyyy 'at' HH:mm UTC` (date-time picker). Nothing in either picker uses the viewer's local zone when called as the app calls them.

#### 4.3.4 Totals (components/ui)

| Measure | Count |
|---|---|
| Files documented | 16 (+ 1 story file, `button.stories.tsx`) |
| Exported React components | 92 (alert-dialog 11, button 1, calendar 2, command 9, date-picker 1, date-time-picker 1, dialog 10, dropdown-menu 15, navigation-menu 8, page-loading 1, popover 4, select 10, sheet 10, spinner 1, toast 7, toaster 1); plus non-component exports `buttonVariants`, `navigationMenuTriggerStyle`, types `ButtonProps`, `ToastProps`, `ToastActionElement` |
| Files with a story | 1 (`button`) |
| portable as-is | 16 |
| portable after swap | 0 |
| needs rewriting | 0 |
| Primitives nothing imports | 0 |

### 4.4 hooks/

6 files. No stories. None is a React component.

#### 4.4.1 Inventory table

| File (lines) | Exports | Directive | Signature | Server/Next imports | Story? | Portability verdict |
|---|---|---|---|---|---|---|
| `hooks/getBrowserTimezone.ts` (12) | `getBrowserTimezone` (plain function, not a hook) | `"use client"` | `(): string` | none | no | portable as-is |
| `hooks/use-server-action.ts` (140) | `useServerAction`, `useServerActionNoParams` | `"use client"` | see 4.4.2 | none directly (imports `@/lib/server-action-result` types, `@/lib/thrown-error`, `@/hooks/use-toast`); the action function is injected by the caller | no | portable as-is (generic over any async function returning the `ServerActionResult` shape; callers must pass API-client functions instead of server actions) |
| `hooks/use-toast.ts` (193) | `useToast`, `toast`, `reducer` | `"use client"` | see 4.4.2 | none (`import type { ToastActionElement, ToastProps } from "@/components/ui/toast"`) | no | portable as-is |
| `hooks/useCurrentUser.ts` (18) | `useCurrentUser` | `"use client"` | `(): { user: VUser \| null \| undefined; isLoading: boolean; error: any; mutate }` | none (`import type { VUser } from "@/types/db_types"`); fetches `/api/me` | no | portable as-is (requires `GET /api/me` → `VUser \| null` JSON) |
| `hooks/useFeatureFlag.ts` (17) | `useFeatureFlag` | `"use client"` | `(featureName: string): { enabled: boolean; isLoading: boolean; error: any }` | none; fetches `/api/feature-flags/{featureName}` | no | portable as-is (requires `GET /api/feature-flags/:name` → JSON boolean) |
| `hooks/useLogout.ts` (19) | `useLogout` | none (no `"use client"`, yet uses hooks) | `(redirectTo?: string): () => Promise<void>` | `next/navigation` rt (`useRouter`, :1)<br>`@/lib/auth` rt (`logout`, :3 - the `"use server"` action in `lib/auth/logout.ts`) | no | needs rewriting (calls server action `logout`, which clears the `token` cookie server-side and `revalidatePath("/")`) |

#### 4.4.2 Contracts and callers

##### `getBrowserTimezone()`

- Returns `"UTC"` when `window` is undefined (server render) or when `Intl` throws; otherwise `Intl.DateTimeFormat().resolvedOptions().timeZone` (`getBrowserTimezone.ts:5-11`).
- Callers: `app/admin/competitions/competition-row.tsx:61`; `app/admin/users/[userId]/user-detail-card.tsx:179`; `components/local-date.tsx:12`.

##### `useServerAction<TParams = void, TResult = void>(action, options = {})`

- `action: (params: TParams) => Promise<ServerActionResult<TResult> | ServerActionResultWithValidation<TResult>>`.
- `options: { onSuccess?: (data: TResult) => void; onError?: (error: string, code?: string) => void; showToast?: boolean; successMessage?: string }`. Defaults: `showToast = true`, `successMessage = "Operation completed successfully"` (`use-server-action.ts:36-41`).
- Returns `{ execute, isLoading, error, validationErrors }`: `execute(params)` resolves to the action's result object (never rejects); `isLoading: boolean`; `error: string | null`; `validationErrors: Record<string, string[]> | null`.
- `execute` flow (:43-113): set `isLoading = true`, clear `error` and `validationErrors`; await the action.
  - `result.success`: if `showToast`, toast `{ title: "Success", description: successMessage }`; call `onSuccess(result.data)`; return the result.
  - `!result.success`: `error = result.error`; copy `result.validationErrors` if present; if `showToast`, toast `{ title: "Error", description: result.error, variant: "destructive" }`; call `onError(result.error, result.code)`; return the result.
  - Thrown: message = `describeThrownError(err, "An unexpected error occurred")`; same error state/toast; `onError(message)` (no code); returns `{ success: false, error: message }`.
  - `finally`: `isLoading = false`.
- `execute` is a `useCallback` over `[action, onSuccess, onError, showToast, successMessage, toast]`, so inline option callbacks give it a new identity every render.
- Callers: `app/admin/competitions/competition-row.tsx:69` (`deleteCompetition`); `app/admin/suggested-props/suggested-props-review.tsx:159` (`setSuggestedPropStatus`); `components/forms/new-prop-form.tsx:143` (`createProp`); `components/forms/create-edit-competition-form.tsx:65,70` (`createCompetition`, `updateCompetition`); `components/prop-sheet/prop-sheet.tsx:261,265` (`createForecast`, `updateForecast`); `components/forecast-card/use-choice-forecast-entry.ts:77` (`saveChoiceForecast`); `components/dialogs/resolution-dialog.tsx:81,86` (`resolveProp`, `unresolveProp`); `components/dialogs/prop-edit-dialog.tsx:47,50` (`updateProp`, `updatePropOptions`); `components/open-props/open-props.tsx:200,204` (`createForecast`, `updateForecast`); `components/members/invite-member-dialog.tsx:100` (`addCompetitionMemberById`); `components/members/members-sheet.tsx:153,157` (`removeCompetitionMember`, `updateMemberRole`); internally `hooks/use-server-action.ts:130`.

##### `useServerActionNoParams<TResult = void>(action, options = {})`

- Wraps `useServerAction<void, TResult>(() => action(), options)` and returns the same shape with `execute()` taking no argument (:124-140). The wrapped arrow is recreated every render.
- Callers: `app/admin/suggested-props/suggested-props-review.tsx:152` (`getSuggestedProps`) and `:174` (`getWritableCompetitions`).

##### `useToast()` / `toast()` / `reducer` (`use-toast.ts`)

- Module-level store (not React context): `memoryState: { toasts: ToasterToast[] }`, a `listeners` array, and `dispatch(action)` which runs `reducer` and notifies every listener (:129-138).
- **`TOAST_LIMIT = 1`** (:8): `ADD_TOAST` prepends and slices to 1, so a new toast replaces the one on screen immediately.
- **`TOAST_REMOVE_DELAY = 1000000`** ms (:9; about 16 min 40 s): after a toast is dismissed (`open: false`), it is removed from the store only after this delay (`addToRemoveQueue`, :58-72). Visible auto-dismissal is not governed by this constant; it is Radix Toast's own `duration` (default 5000 ms, since `Toaster` passes none).
- `toast(props: Omit<ToasterToast, "id">)` where `ToasterToast = ToastProps & { id: string; title?: React.ReactNode; description?: React.ReactNode; action?: ToastActionElement }`: generates an incrementing string id, dispatches `ADD_TOAST` with `open: true` and an `onOpenChange` that dismisses when closed; returns `{ id, dismiss, update }` (:142-170). `variant` is `"default" | "destructive"`.
- Actions: `ADD_TOAST`, `UPDATE_TOAST` (merge by id), `DISMISS_TOAST` (one id or all; sets `open: false` and queues removal - a side effect inside the reducer, :90-114), `REMOVE_TOAST` (one id or all).
- `useToast()` returns `{ toasts, toast, dismiss(toastId?) }`; subscribes its `setState` to `listeners` in an effect.
- Callers of `useToast`: `app/account/notification-settings.tsx:99`; `app/props/suggest/suggest-prop-form.tsx:47`; `app/admin/feature-flags/feature-widget.tsx:136`; `app/admin/feature-flags/user-level-flags-container.tsx:103,154`; `app/admin/announcements/announcement-form.tsx:104`; `app/admin/users/[userId]/email/send-email-form.tsx:43`; `app/admin/forecast-progress/error-toast.tsx:13`; `components/ui/toaster.tsx:14`; `hooks/use-server-action.ts:34`.
- Callers of the bare `toast` import: `app/admin/users/user-actions-cell.tsx:22` (calls at :57, :65, :73, :92, :101); `app/admin/users/[userId]/user-detail-card.tsx:17` (calls at :164, :192, :200, :215, :223, :231); `components/status-indicators/impersonation-indicator.tsx:6` (call at :27).
- `reducer` is exported but has no importer outside the file.

##### `useCurrentUser()`

- `useSWR<VUser | null>("/api/me", fetcher)` with **no options** (SWR defaults: revalidate on focus and reconnect, dedupe 2 s; there is no `SWRConfig` provider anywhere in the app). Key: the string `"/api/me"`.
- `fetcher`: `fetch(url, { cache: "no-store" })`; a non-OK response resolves to `null` (it does not throw, so `error` is only set on a network failure or bad JSON); otherwise the JSON body as `VUser | null` (`useCurrentUser.ts:6-10`).
- Returns `{ user: data, isLoading, error, mutate }`. `user` is `undefined` while loading, `null` when signed out.
- Server side today: `app/api/me/route.ts` returns `NextResponse.json(await getUserFromCookies())`.
- Callers: `app/account/account-details.tsx:134`; `components/navbar/user-status.tsx:24`; `components/navbar/navbar.tsx:48`; `hooks/useLogout.ts:7`.

##### `useFeatureFlag(featureName)`

- `useSWR<boolean>(`/api/feature-flags/${featureName}`, fetcher)`, no options. Key: that URL string. `fetcher`: `fetch(url, { cache: "no-store" })`; non-OK → `false`; else JSON boolean.
- Returns `{ enabled: data ?? false, isLoading, error }` - `false` while loading and on any failure.
- Server side today: `app/api/feature-flags/[featureName]/route.ts` returns `false` for a signed-out reader or on any error, else `hasFeatureEnabled({ featureName, userId })`.
- Caller: `components/navbar/navbar.tsx:49` (`useFeatureFlag("personal-props")`).

##### `useLogout(redirectTo?)`

- Returns `doLogout: () => Promise<void>`: `await logout()` (server action: sets cookie `token` to `""` with `maxAge: 0`, `httpOnly`, `sameSite: "lax"`, `path: "/"`, then `revalidatePath("/")` - `lib/auth/logout.ts:6-17`), `console.log("Logged out")`, `await mutate()` (re-fetch `/api/me`), then `router.push(redirectTo)` if given (`useLogout.ts:9-16`). No error handling.
- Caller: `components/navbar/user-status.tsx:26` (`useLogout("/login")`).

#### 4.4.3 Totals (hooks/)

| Measure | Count |
|---|---|
| Files documented | 6 |
| React components | 0 |
| Hooks | 6 (`useServerAction`, `useServerActionNoParams`, `useToast`, `useCurrentUser`, `useFeatureFlag`, `useLogout`) + 2 plain functions (`getBrowserTimezone`, `toast`) + `reducer` |
| portable as-is | 5 |
| portable after swap | 0 |
| needs rewriting | 1 (`useLogout`) |

#### Surprises in app/ components, ui and hooks

Portability traps

1. **`Date` objects are assumed everywhere, and a JSON API will deliver strings.** Server actions and RSC props preserve `Date`; the components call `Date` methods directly: `p.start.toISOString()` (`app/admin/stats/bar-chart.tsx:56,75,87`), `Intl.DateTimeFormat.format(d)` on series points (`app/admin/stats/active-users-chart.tsx:43-63`), `b.decided_at?.getTime()` (`app/admin/suggested-props/review-queue.ts:64`), `LocalDate date={...}` (`app/admin/competitions/competition-row.tsx:107,116`, `app/admin/suggested-props/suggested-props-review.tsx:243,300`, `app/admin/stats/stats-sheet.tsx:319`), `formatDateTime(competition.forecasts_open_date, …)` (`competition-row.tsx:85-89`). Only `user-detail-card.tsx:294-301` defensively wraps in `new Date(...)`. The SPA's API client must revive dates.
2. **A server-only helper is used in client event handlers.** `handleServerActionResult` (`lib/server-action-helpers.ts:8`, which calls `redirect()` from `next/navigation` on `UNAUTHORIZED`) is called inside `try` blocks in `app/admin/users/user-actions-cell.tsx:90` and `app/admin/users/[userId]/user-detail-card.tsx:190`. Whatever it throws - including the redirect signal - lands in the `catch`, which shows the fixed toast `Failed to update user status` and discards the server's actual message (`user-actions-cell.tsx:99-105`, `user-detail-card.tsx:198-204`).
3. **`LoginSheet` client-navigates to a route handler.** `router.push("/oauth/login?returnUrl=…")` (`app/login/login-sheet.tsx:166`) targets a server route that redirects to the IdP; in an SPA this must be `window.location.assign`. `leaving` is never reset, so the button stays `Redirecting…` if navigation fails.
4. **`router.refresh()` is the refetch mechanism** in five places (`app/admin/competitions/competition-row.tsx:73`, `app/admin/feature-flags/feature-widget.tsx:236`, `app/props/personal-props-page.tsx:35`, `app/competitions/[competitionId]/props/open/open-props-page.tsx:40`, `app/admin/users/[userId]/email/send-email-form.tsx:71`), and two status changes rely on the action's `revalidatePath` with no client refresh at all (`user-actions-cell.tsx:97-98`, `user-detail-card.tsx:197`; the action revalidates only `/admin/users`, `lib/db_actions/users.ts:175`, so the detail page at `/admin/users/[userId]` depends on that being enough).
5. **`competitionAccess` asserts a user exists.** `user!` at `app/competitions/[competitionId]/access.ts:59,69,78`; for a public competition `user!.is_admin` (:69) throws if `getUserFromCookies()` returned null, so the gate depends on upstream auth middleware. Also `isAdmin` in the result means competition-role admin for private competitions (:60) but site admin for public ones (:78).
6. **`helpLinks()` reads `process.env` at request time** (`app/help/links.ts:11-12`); the MCP URL shown on `/help` is per-deployment server config, not a build constant.
7. **`next/image` with IdP-hosted avatars** (`app/account/account-details.tsx:203,213`, `app/admin/users/user-name-cell.tsx:43`) depends on Next's remote image config; plain `<img>` needs explicit sizing (80, 300 and 40 px).
8. **`AdminStats` is typed from a `server-only` module** (`import type … from "@/lib/admin-stats"` in `app/admin/stats/stats-sheet.tsx:5` and `active-users-chart.tsx:5`); the type has to be re-declared for the SPA.

Date pickers

9. **Hard-coded ` UTC` suffix and UTC clock regardless of the `timeZone` prop** (`components/ui/date-time-picker.tsx:28-31, 81, 101`): passing any other zone would print a mislabelled time. Harmless today because both callers pass `"UTC"`.
10. **`DatePicker` label/calendar mismatch when `timeZone` is omitted**: the label formats in `timeZone || "UTC"` (`components/ui/date-picker.tsx:37`) but the calendar receives `timeZone={undefined}` (:57) and so works in the browser's zone.
11. **Typing a time with no date set discards the typed digits** and sets today 12:00 UTC (`date-time-picker.tsx:50-56`); the hour/minute inputs cannot be cleared because NaN is ignored (:61) and the controlled value is a zero-padded string in a `type="number"` input (:106, :115).
12. **Changing the hour or minute does not zero seconds** (`date-time-picker.tsx:65,70`) whereas picking a day does (:38); and `DatePicker` closes on select (`date-picker.tsx:54`) while `DateTimePicker` stays open.
13. **Clicking the selected day clears the value** in both pickers (single mode without `required`; `date-picker.tsx:52-53`, `date-time-picker.tsx:44-46`), which the forms type-cast away with `d as Date` (`components/forms/create-edit-competition-form.tsx:178`, `components/forms/new-prop-form.tsx:309`).

Toasts and hooks

14. **`TOAST_REMOVE_DELAY = 1000000`** (`hooks/use-toast.ts:9`) is the unmodified shadcn value: dismissed toasts linger in the store for about 16.7 minutes (invisible). With `TOAST_LIMIT = 1` (:8) a second toast silently replaces the first, e.g. `useServerAction`'s error toast and any follow-up.
15. **`useToast` re-subscribes on every state change** (effect dependency `[state]`, `hooks/use-toast.ts:183`), and `DISMISS_TOAST` performs side effects inside the reducer (:93-101).
16. **`useLogout.ts` has no `"use client"` directive** though it uses hooks (`hooks/useLogout.ts:1`), leaves a `console.log("Logged out")` in (:11), and has no error handling around `logout()`.
17. **`useCurrentUser` and `useFeatureFlag` swallow HTTP errors** (non-OK → `null` / `false`; `hooks/useCurrentUser.ts:8`, `hooks/useFeatureFlag.ts:7`), so a 500 is indistinguishable from "signed out" / "flag off".
18. **`useServerAction.execute` changes identity every render** when options are inline (`hooks/use-server-action.ts:112`), which is why `suggested-props-review.tsx:183` needs an `eslint-disable` to run its mount effect once.
19. **Default success toast is generic**: title `Success`, description `Operation completed successfully` unless `successMessage` is passed (`hooks/use-server-action.ts:40, 54-57`).

Component quirks

20. **`Suggestion` is declared inside the parent's render** (`app/admin/suggested-props/suggested-props-review.tsx:223`), so every suggestion remounts on each render; it also carries a redundant `key` on its root (:225).
21. **Accepting a suggestion opens the "Create a prop now?" dialog before the server confirms** (`suggested-props-review.tsx:213-220`), and a failed `setSuggestedPropStatus` is silent: `showToast: false` (:160) and `setStatusAction.error` is never rendered.
22. **`FeatureFlagsSheet` lives in a file called `feature-widget.tsx`** (`app/admin/feature-flags/feature-widget.tsx:228`); no export is named "widget".
23. **`AddUserFlagRow` hides the real error** behind `Failed to load users` (`app/admin/feature-flags/user-level-flags-container.tsx:166-170`) and lists every user including deactivated ones (:181).
24. **`PersonalPropsPage` hard-codes `isAdmin`** (`app/props/personal-props-page.tsx:34`), deliberately (the reader authored every row), but it reuses the prop that elsewhere means competition/site admin.
25. **`userProgress().percentComplete` is a 0..1 fraction**, not a percentage (`app/admin/forecast-progress/progress.ts:20`).
26. **`ErrorToast` tells the user to "Check server logs for details."** (`app/admin/forecast-progress/error-toast.tsx:20`) - admin-only page, but user-visible copy.
27. **Announcement test-send ignores the `{ queued, failed }` counts** and always says `A copy is on its way to you.` (`app/admin/announcements/announcement-form.tsx:129-135`); the confirm dialog title can read `Send to 0 people?` (:173, :264).
28. **The unsubscribe token travels in the POST URL's query string** (`app/unsubscribe/unsubscribe-sheet.tsx:159`), by design (no-JS form), so it appears in access logs.
29. **Duplicate logic**: the impersonate/activate handlers, dialogs and copy are written twice, in `app/admin/users/user-actions-cell.tsx:52-109,160-230` and `app/admin/users/[userId]/user-detail-card.tsx:183-239,345-416`.
30. **A stale-route comment is preserved in JSX** (`app/admin/competitions/competition-row.tsx:139-141`): the old `/competitions/{id}/forecasts` link 404'd; the menu now points at `/forecast-stats`.
31. **Redundant riso classes passed by callers**: `DialogContent className="riso-dialog"`, `DialogTitle className="riso-dialog-title"` etc. in `suggested-props-review.tsx:408-413,442` repeat what `components/ui/dialog.tsx:40,75,89,101` already applies.

Primitives vs. the design language

32. **`Button` and `NavigationMenu` are still stock shadcn** - `rounded-md`, `shadow`, `bg-primary` (`components/ui/button.tsx:8-27`; `components/ui/navigation-menu.tsx:42-44`) - against the "nothing is rounded, no shadows" rule; `Calendar` inherits them and is restyled only through `.riso-cal` from the pickers. `DropdownMenuLabel`/`DropdownMenuSeparator`, `SelectLabel`/`SelectSeparator`, `SheetTitle`/`SheetDescription` likewise keep shadcn tokens (`bg-muted`, `text-muted-foreground`; `components/ui/dropdown-menu.tsx:155,171`, `components/ui/select.tsx:113,147`, `components/ui/sheet.tsx:111,123`) unless a caller adds a riso class.
33. **`navigation-menu.tsx` and `button.tsx` have no `"use client"`** (`components/ui/navigation-menu.tsx:1`, `components/ui/button.tsx:1`) while every other Radix wrapper does; they work because their importers are client components.
34. **CLAUDE.md names the segmented bar `.seg`, but the class in code and in `app/globals.css` is `.riso-seg`** (`app/admin/stats/active-users-chart.tsx:91`, `suggested-props-review.tsx:371`, `components/setting-toggle/setting-toggle.tsx:55`); there is no `.seg` rule in globals.
35. **Toast close button is invisible until hover/focus** (`components/ui/toast.tsx:78`), so on touch devices a toast can only be swiped away or left to time out.

---

## 5. Forms, mutations and server actions

All paths are relative to the repo root. `path:line` citations refer to the worktree as read. "Action" means a Next.js server action (an exported async function in a `"use server"` module) that the browser calls like an RPC. Dates cross the wire as JS `Date` instants (the server-action protocol serialises them as absolute instants, so there is no local-time ambiguity once the `Date` is constructed).

Conventions used below:

- **Toast** = the app's single toast surface (`hooks/use-toast.ts`, rendered by `<Toaster />` in `app/layout.tsx:53`). Only ONE toast is shown at a time (`TOAST_LIMIT = 1`, `hooks/use-toast.ts:8`); a new toast replaces the previous one. A toast has `title`, `description` and optional `variant: "destructive"`.
- **Refusal** = the inline error block `components/form-sheet/form-sheet.tsx:73-80`: `<div class="failed" role="alert">` containing the fixed label **"That didn't save"** and the message in a `<p>`.
- **Field** = `components/form-sheet/form-sheet.tsx:21-70`: label (with ` · optional` suffix when `optional`), control, then an "under" row with `hint` and an optional counter `used/limit` (class `count over` when `used > limit`, i.e. it only reddens, it does not block typing), then the field error as `<p class="bad-msg">`. The wrapper gets class `field bad` when an error is present.

### 5.1 The contract

#### 5.1.1 Result shapes (`lib/server-action-result.ts`)

```ts
// lib/server-action-result.ts:8-19
type ServerActionResult<T> =
  | { success: true; data: T }
  | { success: false; error: string; code?: string };

type ServerActionResultWithValidation<T> =
  | { success: true; data: T }
  | { success: false; error: string; code?: string;
      validationErrors?: Record<string, string[]> };
```

Helpers (server side): `success(data)`, `error(message, code?)`, `validationError(message, validationErrors?, code?)` (`lib/server-action-result.ts:24-38`). `safeServerAction(fn)` (`:55-78`) wraps a throwing function: an `Error` whose message contains `"Unauthorized"` becomes `error("You are not authorized to perform this action", "UNAUTHORIZED")`; any other `Error` becomes `error(err.message, "UNKNOWN_ERROR")`; a non-Error becomes `error("An unexpected error occurred", "UNKNOWN_ERROR")`.

`ERROR_CODES` (`lib/server-action-result.ts:43-49`) — the complete set:

| Code | Meaning in practice |
|---|---|
| `UNAUTHORIZED` | Not signed in, or signed in without the needed role |
| `NOT_FOUND` | Target row does not exist (or is hidden by row-level security) |
| `VALIDATION_ERROR` | Input refused by a server-side rule |
| `DATABASE_ERROR` | Caught exception in the action's `try` |
| `UNKNOWN_ERROR` | Fallback (also used by `settleAction` for thrown errors, and by the email/announcement publish failures) |

No client component branches on `code`. The only place `code` is read in the browser is `handleServerActionResult` (`lib/server-action-helpers.ts:19`), a server-component helper that two client components misuse (see 5.6 #1). Everything else shows `error` verbatim.

Exceptions to the shape: `startImpersonation` returns `{ success: boolean; error?: string }` (no `data`, no `code`; `lib/auth/impersonation.ts:40`); `stopImpersonation` and `logout` return `void`.

#### 5.1.2 `useServerAction` (`hooks/use-server-action.ts:24-121`)

Signature: `useServerAction<TParams, TResult>(action, options?)` where `action: (params: TParams) => Promise<ServerActionResult<TResult> | ServerActionResultWithValidation<TResult>>`.

| Option | Type | Default | Effect |
|---|---|---|---|
| `onSuccess` | `(data: TResult) => void` | none | Called after the success toast, with `result.data` |
| `onError` | `(error: string, code?: string) => void` | none | Called after the error toast. On a throw it is called with the message only (no code) |
| `showToast` | `boolean` | `true` | Whether to toast on success AND on error |
| `successMessage` | `string` | `"Operation completed successfully"` | Success toast description |

Returns `{ execute, isLoading, error, validationErrors }`.

`execute(params)` behaviour, in order (`hooks/use-server-action.ts:43-113`):

1. `isLoading = true`, `error = null`, `validationErrors = null`.
2. Awaits `action(params)`.
3. **Success** (`result.success === true`): if `showToast`, toast `{ title: "Success", description: successMessage }` (default variant); call `onSuccess(result.data)`; return the result.
4. **Failure result**: `error = result.error`; if the result carries `validationErrors`, store them in `validationErrors`; if `showToast`, toast `{ title: "Error", description: result.error, variant: "destructive" }`; call `onError(result.error, result.code)`; return the result.
5. **Throw** (network, 401 from the proxy, stale deployment): `message = describeThrownError(err, "An unexpected error occurred")`; `error = message`; if `showToast`, toast `{ title: "Error", description: message, variant: "destructive" }`; call `onError(message)`; return `{ success: false, error: message }` (no `code`). `execute` therefore never rejects.
6. `finally`: `isLoading = false`.

State semantics: `error` holds the last failure message (string) or `null`; it is cleared only at the start of the next `execute`. `validationErrors` is `Record<string, string[]> | null`. **No caller reads `validationErrors`** — every `useServerAction` consumer shows only `error` (via a Refusal) and/or the toast.

Because most forms both pass no `showToast: false` and render `{error && <Refusal …/>}`, a failure is normally shown **twice**: a destructive "Error" toast and the inline "That didn't save" block.

`useServerActionNoParams(action, options)` (`hooks/use-server-action.ts:124-140`): same options and return value; wraps a zero-argument action; `execute()` takes no arguments.

#### 5.1.3 `describeThrownError` and `settleAction` (`lib/thrown-error.ts`)

Canned messages, verbatim:

| Constant | Text | When |
|---|---|---|
| `STALE_PAGE_MESSAGE` (`:16-17`) | `Haruspex was updated while this page was open. Copy anything you want to keep, reload the page, and try again.` | Thrown error message matches `/Server Action .* was not found on the server/` (page older than the deployment) |
| `SIGNED_OUT_MESSAGE` (`:24-25`) | `You've been signed out. Sign in again to send this.` | Body of the proxy's 401 (see 5.1.4) |
| `NETWORK_MESSAGE` (`:32-33`) | `Couldn't reach Haruspex. Check your connection and try again.` | A `TypeError` whose message is exactly one of `"Load failed"` (Safari), `"Failed to fetch"` (Chrome), `"NetworkError when attempting to fetch resource."` (Firefox) (`:35-43`) |

`describeThrownError(err, fallback = "Something went wrong.")` (`:49-59`): non-`Error` → `fallback`; stale-page regex → `STALE_PAGE_MESSAGE`; network error → `NETWORK_MESSAGE`; otherwise `err.message` unchanged (this is how `SIGNED_OUT_MESSAGE` passes through). Note the two different fallbacks: `"An unexpected error occurred"` inside `useServerAction`, `"Something went wrong."` everywhere else.

`settleAction(call)` (`:75-83`): `await call()`; on a throw returns `error(describeThrownError(err), "UNKNOWN_ERROR")`. Used for actions a component calls on its own (effects, transitions, toggles) so a throw lands in the normal `if (!result.success)` branch instead of an unhandled rejection or the error boundary.

`isSignedOutError(err)` (`:45-47`) is exported but has no callers.

#### 5.1.4 The signed-out path (`proxy.ts:96-108`)

When the session cannot be established and the request is a server-action call (`request.method === "POST"` and it has a `next-action` header), the proxy answers **HTTP 401, `content-type: text/plain`, body = `SIGNED_OUT_MESSAGE`** instead of redirecting to `/login`. Next surfaces that body as the `message` of an `Error` thrown from the action call. Consequences per calling style:

| Calling style | What the user sees when signed out |
|---|---|
| `useServerAction` | Destructive toast "Error" / "You've been signed out. Sign in again to send this." and, where the form renders `error`, the same text in a Refusal. Inputs are untouched |
| `settleAction` | Whatever that call site does with `result.error` (toast or inline text) with the same message |
| Hand-rolled `try/catch` + `describeThrownError` (suggest-a-prop, announcement, one-to-one email) | The message in a Refusal |
| Hand-rolled `try/catch` with a fixed string (impersonate, activate/deactivate, stop impersonating) | The fixed generic toast; the signed-out reason is lost |
| No handling (`useLogout`) | Unhandled promise rejection |

A rebuilt SPA should treat "HTTP 401 on a mutation" as this case and show the same sentence without discarding form input.

#### 5.1.5 Every caller of `useServerAction` / `useServerActionNoParams`

| # | File:line | Action | Options passed |
|---|---|---|---|
| 1 | `components/forms/create-edit-competition-form.tsx:65` | `createCompetition` | `successMessage: "Competition Created!"`, `onSuccess: () => onSubmit?.()` |
| 2 | `components/forms/create-edit-competition-form.tsx:70` | `updateCompetition` | `successMessage: "Competition Updated!"`, `onSuccess: () => onSubmit?.()` |
| 3 | `components/forms/new-prop-form.tsx:143` | `createProp` | `successMessage: "Prop created"`, `onSuccess: () => router.push(home)` |
| 4 | `components/dialogs/prop-edit-dialog.tsx:47` | `updateProp` | `successMessage: "Prop updated!"` |
| 5 | `components/dialogs/prop-edit-dialog.tsx:50` | `updatePropOptions` | `successMessage: "Option labels updated!"` |
| 6 | `components/dialogs/resolution-dialog.tsx:81` | `resolveProp` | `successMessage: "Resolution updated!"`, `onSuccess: handleSuccess` (`router.refresh(); onClose()`) |
| 7 | `components/dialogs/resolution-dialog.tsx:86` | `unresolveProp` | `successMessage: "Prop unresolved!"`, `onSuccess: handleSuccess` |
| 8 | `components/open-props/open-props.tsx:200` | `createForecast` | `successMessage: "Forecast recorded"`, `onSuccess: onSaved` |
| 9 | `components/open-props/open-props.tsx:204` | `updateForecast` | `successMessage: "Forecast updated"`, `onSuccess: onSaved` |
| 10 | `components/prop-sheet/prop-sheet.tsx:261` | `createForecast` | `successMessage: "Forecast recorded"`, `onSuccess: () => router.refresh()` |
| 11 | `components/prop-sheet/prop-sheet.tsx:265` | `updateForecast` | `successMessage: "Forecast updated"`, `onSuccess: () => router.refresh()` |
| 12 | `components/forecast-card/use-choice-forecast-entry.ts:77` | `saveChoiceForecast` | `successMessage: "Forecast saved!"`, `onSuccess: onSaved` (callers pass `router.refresh()`) |
| 13 | `components/members/invite-member-dialog.tsx:100` | `addCompetitionMemberById` | `successMessage: "Member added successfully"`, `onSuccess: handleSuccess` |
| 14 | `components/members/members-sheet.tsx:153` | `removeCompetitionMember` | `successMessage: "Member removed"`, `onSuccess: done` (`router.refresh(); onChange?.()`) |
| 15 | `components/members/members-sheet.tsx:157` | `updateMemberRole` | `successMessage: "Role updated"`, `onSuccess: done` |
| 16 | `app/admin/competitions/competition-row.tsx:69` | `deleteCompetition` | `successMessage: "Competition deleted"`, `onSuccess: () => { setConfirmingDelete(false); router.refresh(); }` |
| 17 | `app/admin/suggested-props/suggested-props-review.tsx:152` | `getSuggestedProps` (NoParams) | `showToast: false`, `onSuccess: (data) => setSuggestedProps(data)` |
| 18 | `app/admin/suggested-props/suggested-props-review.tsx:159` | `setSuggestedPropStatus` | `showToast: false`, `onSuccess: () => getSuggestedPropsAction.execute()` |
| 19 | `app/admin/suggested-props/suggested-props-review.tsx:174` | `getWritableCompetitions` (NoParams) | `showToast: false`, `onSuccess: (data) => setWritable(data)` |

Callers of `settleAction`: `components/navbar/navbar.tsx:59` (`getCompetitions`), `components/members/invite-member-dialog.tsx:80` (`getEligibleMembers`), `app/competitions/[competitionId]/members/members-panel.tsx:48` (`getCompetitionMembers`), `app/account/notification-settings.tsx:112` (`setNotificationPreference`), `app/admin/feature-flags/feature-widget.tsx:148` (`updateFeatureFlag` / `createFeatureFlag`), `app/admin/feature-flags/user-level-flags-container.tsx:118` (`updateFeatureFlag`), `:161` (`getUsers`), `:216` (`createFeatureFlag`).

Direct calls with a hand-rolled `try/catch`: `createSuggestedProp` (`app/props/suggest/suggest-prop-form.tsx:63`), `sendAnnouncement` (`app/admin/announcements/announcement-form.tsx:124`), `getAnnouncementAudienceSize` (`:159`), `sendManualEmail` (`app/admin/users/[userId]/email/send-email-form.tsx:60`), `startImpersonation` (`app/admin/users/user-actions-cell.tsx:55`, `app/admin/users/[userId]/user-detail-card.tsx:213`), `setUserActive` (`user-actions-cell.tsx:86`, `user-detail-card.tsx:186`), `stopImpersonation` (`components/status-indicators/impersonation-indicator.tsx:22`). Direct call with no handling: `logout` (`hooks/useLogout.ts:10`).

### 5.2 Master table: control → action

Columns: **Route(s)** | **Component** | **Control** | **Who sees it** | **Action + argument** | **On success** | **On error** | **Pending**.

"Std error" = destructive toast `Error` / `<message>` AND a Refusal ("That didn't save" + message) inside the form/dialog; inputs keep their values.

#### Competitions (site admin)

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/admin/competitions` | `app/admin/competitions/create-competition-button.tsx:21` | Button `+ New competition` → opens dialog titled `Create new competition` | Site admins (admin layout guard, `app/admin/layout.tsx:9-19`) | none (opens dialog) | — | — | — |
| `/admin/competitions` (create dialog) | `components/forms/create-edit-competition-form.tsx:220` | Submit `Create competition →` | Site admins | `createCompetition({ competition: { name, is_private, forecasts_open_date, forecasts_close_date, end_date } })` (`lib/db_actions/competitions.ts:254`); dates are `null` when `is_private` | Toast `Success` / `Competition Created!`; `onSubmit()` → dialog closes (`create-competition-button.tsx:29`). No client refresh; list updates via server `revalidatePath("/admin/competitions")` | Std error | Text `Creating…`; submit, name input, radios, date pickers all disabled |
| `/admin/competitions` (row menu) | `app/admin/competitions/competition-row.tsx:126-152` | Row menu trigger `⋯` (aria-label `Manage <name>`), items `Edit competition`, `Forecast stats` (link to `/competitions/{id}/forecast-stats`), `Delete competition` (danger) | Site admins | none (open dialogs / navigate) | — | — | Trigger is NOT disabled while a delete is pending |
| `/admin/competitions` (edit dialog, title `Edit competition`) | `components/forms/create-edit-competition-form.tsx:220` | Submit `Save changes →` | Site admins | `updateCompetition({ id, competition: { name, is_private, forecasts_open_date, forecasts_close_date, end_date } })` (`competitions.ts:122`); server deletes `is_private` from the payload | Toast `Success` / `Competition Updated!`; dialog closes (`competition-row.tsx:164`). No client refresh; relies on `revalidatePath` | Std error | Text `Saving…`; all controls disabled |
| `/admin/competitions` (delete confirm, title `Delete <name>?`) | `app/admin/competitions/competition-row.tsx:192-203` | AlertDialog action `Hard delete` (danger). Only rendered when the row's prop count is 0; otherwise only a `Close` button is offered. Cancel button reads `Cancel` (deletable) or `Close` | Site admins | `deleteCompetition({ id })` (`competitions.ts:350`) | Toast `Success` / `Competition deleted`; dialog closes; `router.refresh()` | Toast `Error`/message + Refusal inside the alert dialog (`competition-row.tsx:186`); dialog stays open (`e.preventDefault()` stops Radix auto-close) | Text `Deleting…`; action and cancel disabled; dialog cannot be dismissed while pending (`:171`) |

#### Props

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/competitions/{id}/props/new` (optionally `?from=<suggestionId>`), `/props/new` | `components/forms/new-prop-form.tsx:359` | Submit `Create prop →`; link `Cancel` (to `home`) | Competition route: private competition → members with role `admin`; public competition → site admins (`canCreateProps`, `lib/prop-write-access.ts:18-29`; guard at `app/competitions/[competitionId]/props/new/page.tsx:52-69`). Personal route: signed-in users with feature flag `personal-props` (`app/props/new/page.tsx:19-33`) | `createProp({ prop: { text, kind, notes, category_id, competition_id, user_id, forecasts_due_date, resolution_due_date, created_by_user_id }, options?: string[], notifyMembers: boolean })` (`lib/db_actions/props.ts:207`) | Toast `Success` / `Prop created`; `router.push(home)` where `home` = `/competitions/{id}` or `/props` (`new-prop-form.tsx:141-146`) | Std error (Refusal at `:356`). Server field-level `validationErrors` are NOT shown; only the summary string | Text `Creating…`; submit disabled; Cancel link gets `aria-disabled` only (still clickable); inputs NOT disabled |
| `/competitions/{id}/props/open`, `/props` (each row) | `components/open-props/open-props.tsx:341-347` | Button `Edit prop` → opens Edit dialog | Competition open list: site admin or competition role `admin` (`app/competitions/[competitionId]/props/open/page.tsx:44-46`). Personal list: always (`isAdmin` hard-coded true, `app/props/personal-props-page.tsx:34`) | none | On dialog close (any reason): `router.refresh()` (`open-props.tsx:356-359`) | — | — |
| `/props/{propId}`, `/competitions/{id}/props/{propId}` | `components/prop-sheet/prop-sheet.tsx:374-382` | Button `Edit prop` | `canEdit`: site admin, or competition `admin`, or the prop's owner (`prop_user_id === user.id`) (`app/props/[propId]/page.tsx:68-70`, `app/competitions/[competitionId]/props/[propId]/page.tsx:59`) | none | On dialog close: `router.refresh()` (`prop-sheet.tsx:664-667`) | — | — |
| Edit dialog (title `Edit proposition`) | `components/dialogs/prop-edit-dialog.tsx:196-205` | Submit `Update →`; `Cancel` | as above | 1) `updateProp({ id: prop_id, prop: { text: text.trim(), notes: notes.trim() \|\| null } })` (`lib/db_actions/props.ts:135`); then, only if any option label changed, 2) `updatePropOptions({ propId, options: [{ id, text: trimmed }] })` for ALL options (`lib/db_actions/prop-options.ts:24`) | Toast `Success` / `Prop updated!`, then (if labels changed) toast `Success` / `Option labels updated!` (replaces the first); then `router.refresh()` and `onClose()` (`prop-edit-dialog.tsx:89-90`) | Std error (Refusal at `:184`); dialog stays open. If step 1 succeeds and step 2 fails the claim/notes are already saved | Text `Saving…`; submit, Cancel, all inputs disabled; dialog cannot be dismissed (`:93-97`) |
| `/props/{propId}`, `/competitions/{id}/props/{propId}` | `components/prop-sheet/prop-sheet.tsx:383-391` | Button `Resolve` → opens Resolution dialog | `canResolve` = `canResolveProp`: site admin, or competition role `admin`, or prop owner (`lib/prop-write-access.ts:40-56`) | none | On dialog close: `router.refresh()` (`prop-sheet.tsx:674-677`) | — | — |
| Resolution dialog (title `Resolve proposition`, description = prop text) | `components/dialogs/resolution-dialog.tsx:314-329` | Submit, label by mode: `Resolve →`, `Void →`, `Unresolve →`; `Cancel` | as above | Resolve/void: `resolveProp({ propId, notes, overwrite: true, resolution? \| outcomes? \| voided? })` (`props.ts:47`). Unresolve: `unresolveProp({ propId })` (`props.ts:68`). See 5.3.4 for the exact argument per mode | Toast `Success` / `Resolution updated!` or `Success` / `Prop unresolved!`; `router.refresh()`; dialog closes (and the parent's `onClose` calls `router.refresh()` again) | Std error (Refusal at `:302`); dialog stays open | Text `Saving…`; submit, Cancel, radios, checkboxes, notes disabled; cannot dismiss |

#### Forecast entry

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/competitions/{id}/props/open`, `/props` — binary prop row | `components/open-props/open-props.tsx:316-337` | `Save` and `Cancel`, shown only when the row is dirty | Any reader with access to the list; inputs disabled unless the prop's status is `open` | No existing forecast: `createForecast({ forecast: { prop_id, user_id: currentUserId, forecast: number 0..1 } })` (`lib/db_actions/forecasts.ts:122`). Existing: `updateForecast({ id: user_forecast_id, forecast: { forecast: number } })` (`forecasts.ts:207`) | Toast `Success` / `Forecast recorded` (create) or `Forecast updated` (update); `onSaved()` → `router.refresh()` (`open-props-page.tsx:40`, `personal-props-page.tsx:35`) | Toast `Error`/message only (no inline text); the local value stays, so the row stays dirty | `Save` text `Saving…`, disabled when `saving \|\| local === null`; `Cancel` disabled while saving. Gauge and percent field are NOT disabled while saving |
| same — choice prop row | `open-props.tsx:316-337` + `components/forecast-card/use-choice-forecast-entry.ts` | `Save` / `Cancel` when dirty | same | `saveChoiceForecast({ propId, probabilities: [{ optionId, probability }] })` — one entry per option, all options (`forecasts.ts:319`) | Toast `Success` / `Forecast saved!`; `onSaved()` → `router.refresh()` | Toast `Error`/message only; values stay | `Saving…`; `Save` disabled when `!canSave \|\| isSaving`; `Cancel` disabled while saving |
| `/props/{propId}`, `/competitions/{id}/props/{propId}` — binary | `components/prop-sheet/prop-sheet.tsx:409-430` | `Save` / `Cancel` in the "Your forecast" section head, shown only when `canForecast && dirty` | Any reader of the prop; `canForecast` = prop status `open` | Same `createForecast` / `updateForecast` calls (`prop-sheet.tsx:293-309`) | Toast `Success` / `Forecast recorded` or `Forecast updated`; `router.refresh()` | Toast only | Same as list row |
| same — choice | `prop-sheet.tsx:409-430`, `:480-487` | `Save` / `Cancel` | same | `saveChoiceForecast(...)` | Toast `Success` / `Forecast saved!`; `router.refresh()` | Toast only | Same |

#### Members (private competitions)

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/competitions/{id}/members` | `app/competitions/[competitionId]/members/members-panel.tsx:43-56` | (automatic load on mount) | Members of the private competition | `getCompetitionMembers(competitionId)` via `settleAction` (`lib/db_actions/competition-members.ts:41`) | Roster rendered | Inline `<p class="failed">` with the error; no toast | Text `Loading the roster…` |
| `/competitions/{id}/members` | `members-panel.tsx:90-96` | Button `+ Add member` → opens dialog | `canManage` = member with role `admin` (`members/page.tsx:35`, `access.ts:60`) | none | — | — | — |
| Add-member dialog (title `Add Member`, description `Search for a user to add to this competition.`) | `components/members/invite-member-dialog.tsx:74-89` | (automatic load when the dialog opens) | competition admins | `getEligibleMembers(competitionId)` via `settleAction` (`competition-members.ts:422`) | List fills the picker | Error text shown inside the picker popover in place of the list (`:162-165`) | Spinner inside the popover |
| Add-member dialog | `invite-member-dialog.tsx:260-269` | Submit `Add member →`; `Cancel` | competition admins | `addCompetitionMemberById({ competitionId, userId, role: "forecaster" \| "admin" })` (`competition-members.ts:499`) | Toast `Success` / `Member added successfully`; `router.refresh()`; selection and role reset; eligible list cleared; `onMemberChange()` (panel reloads roster); dialog closes (`:91-98`) | Toast `Error`/message ONLY — this dialog renders no Refusal; selection stays | Text `Adding…`; submit, Cancel, picker trigger, radios disabled; cannot dismiss |
| `/competitions/{id}/members` (each row except your own) | `components/members/members-sheet.tsx:172-219` | Menu trigger `⋯` (aria-label `Manage <name>`); items `Promote to admin` or `Demote to forecaster`; `Remove from competition` (danger) | `canManage && !isYou` | Promote/demote: `updateMemberRole({ competitionId, userId, newRole: "admin" \| "forecaster" })` (`competition-members.ts:259`), fired immediately, no confirm | Toast `Success` / `Role updated`; `router.refresh()`; `onChange()` (roster reload) | Toast `Error`/message only | Trigger shows `·` and is disabled while either action is pending. `Demote to forecaster` is disabled when the roster has ≤1 admin; `Remove from competition` is disabled when the target is an admin and the roster has ≤1 admin |
| Remove confirm (AlertDialog title `Remove member`, body `Remove <name> from this competition? They will lose access to its props, forecasts and scores.`) | `members-sheet.tsx:238-250` | Action `Remove` (danger); `Cancel` | same | `removeCompetitionMember({ competitionId, userId })` (`competition-members.ts:154`) | Toast `Success` / `Member removed`; `router.refresh()`; `onChange()`; dialog closes | Toast `Error`/message; dialog closes anyway (Radix auto-close plus `setConfirmRemove(false)` after the await, `:241-247`) | Action and Cancel disabled |

#### Suggestions

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/props/suggest` | `app/props/suggest/suggest-prop-form.tsx:146` | Submit `Send suggestion →` | Any signed-in user | `createSuggestedProp({ prop: string, notes: string \| null })` (`lib/db_actions/suggested-props.ts:81`) | Form reset to empty; toast `Suggestion sent` / `An admin will look at it before it goes in a season.`; stays on the page | Server `validationErrors.prop[0]` / `.notes[0]` are set as field errors (focus moves to the first); otherwise Refusal with the message. No toast on error. Input persists | Text `Sending…`; submit disabled; textareas not disabled |
| `/admin/suggested-props` (`?reviewed=all\|accepted\|rejected`) | `app/admin/suggested-props/suggested-props-review.tsx:180-184` | (automatic load on mount) | Site admins | `getSuggestedProps()` and `getWritableCompetitions()` | List / writable list stored in state | List load: inline `<p class="failed">` with the message. Writable-competitions load failure: silent (list stays empty, so the follow-up dialog is never offered) | `Loading suggestions…` |
| `/admin/suggested-props` (pending item) | `suggested-props-review.tsx:248-263` | Buttons `Accept`, `Reject` | Site admins | `setSuggestedPropStatus({ id, status: "accepted" \| "rejected" })` (`suggested-props.ts:142`) | No toast. Refetches the whole list (`getSuggestedProps`). If the new status is `accepted` AND at least one writable competition is loaded, the "Create a prop now?" dialog opens — immediately on click, before the action settles (`:213-221`) | **Nothing is shown** (`showToast: false`, `error` not rendered) | All decision buttons on the page disabled while any decision is in flight |
| `/admin/suggested-props` (reviewed item) | `suggested-props-review.tsx:267-287` | Buttons `Reject instead` / `Accept instead`; `Reopen` | Site admins | `setSuggestedPropStatus({ id, status })` with the opposite status, or `status: null` for Reopen | Same as above | Same (silent) | Same |
| `/admin/suggested-props` | `suggested-props-review.tsx:355-366`, `:372-381` | Section toggle `Reviewed · N ▾/▴`; filter cells `All`, `Accepted`, `Rejected` | Site admins | none — `router.replace` of `?reviewed=` (`:200-211`) | — | — | — |
| "Create a prop now?" dialog | `suggested-props-review.tsx:420-438`, `:443-449` | One button per writable competition, labelled with the competition name `→`; `Not now` | Site admins | none — `router.push("/competitions/{competitionId}/props/new?from={suggestionId}")` | Navigates to the seeded new-prop form | — | — |

#### Admin email

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/admin/announcements` | `app/admin/announcements/announcement-form.tsx:239-244` | Submit `Send to everyone →` | Site admins | After client validation: `getAnnouncementAudienceSize()` (`lib/db_actions/admin-announcement.ts:55`) | Stores the count and opens the confirm dialog | Refusal in the form | Text `Counting…`; both form buttons disabled |
| `/admin/announcements` | `announcement-form.tsx:245-252` | Button `Send a test to me` | Site admins | After client validation: `sendAnnouncement({ subject, body, buttonLabel, buttonLink, test: true })` (`admin-announcement.ts:90`) | Toast `Test queued` / `A copy is on its way to you.`; stays on the page, form untouched | Refusal in the form | Text `Queueing…`; both buttons disabled |
| Confirm dialog (title `Send to N people?` / `Send to 1 person?`; body `“<subject>” will be queued for N people at once. This cannot be undone.` or, when N = 0, `Nobody would receive this: every active user has turned announcements off.`) | `announcement-form.tsx:280-290` | `Send →`; `Cancel` | Site admins | `sendAnnouncement({ subject, body, buttonLabel, buttonLink, test: false })` | Toast `Announcement queued` / `Queued for N person\|people.` or, when some failed, `Queued for N person\|people; M could not be queued.` with destructive variant; dialog closes; `router.push("/admin")` | Refusal in the form **behind** the still-open dialog | Text `Queueing…`; `Send` disabled while sending or when N = 0; `Cancel` disabled while sending; dialog cannot be dismissed while sending |
| `/admin/users/{userId}/email` | `app/admin/users/[userId]/email/send-email-form.tsx:116` | Submit `Queue email →` | Site admins; page redirects to `/admin/users` for an unknown user and to `/admin/users/{id}` when the user has no email (`email/page.tsx:16-30`) | `sendManualEmail({ userId, subject, body })` (`lib/db_actions/admin-email.ts:33`) | Toast `Email queued` / `Queued for <email>.`; `router.push("/admin/users")`; `router.refresh()` | Refusal | Text `Queueing…`; submit disabled |

#### Admin users and impersonation

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/admin/users` (each row) | `app/admin/users/user-actions-cell.tsx:113-158` | Menu trigger `⋯` (aria-label `Manage <name>`); heading = user's name; items `Send email…` (only if the user has an email; `router.push("/admin/users/{id}/email")`), `Impersonate` (only if target is not an admin and is active), `Deactivate account` (danger) / `Activate account` | Site admins | none (open dialogs / navigate) | — | — | Trigger shows `·` and is disabled while loading |
| `/admin/users` and `/admin/users/{userId}` — dialog `Impersonate User?` (body: `You will view the app as <name>. Your admin session remains active - click "Stop Impersonating" in the banner to return to your own view.`) | `user-actions-cell.tsx:179-189`; `app/admin/users/[userId]/user-detail-card.tsx:367-377` (opened by button `Impersonate`, `:325-332`) | `Impersonate →`; `Cancel` | Site admins; target must be non-admin and active | `startImpersonation(userId: number)` (`lib/auth/impersonation.ts:38`) | Toast `Impersonating` / `Now viewing as <name>`; dialog closes; `router.push("/")`; `router.refresh()` | Failure result: toast `Error` / `<result.error>` (fallback `Failed to impersonate user`), destructive. Throw: toast `Error` / `Failed to impersonate user`. Dialog stays open | Text `Starting…`; both buttons disabled |
| same — dialog `Deactivate User?` / `Activate User?` (body: `Are you sure you want to deactivate <name>? They will no longer be able to access the system.` / `Are you sure you want to activate <name>? They will regain access to the system.`) | `user-actions-cell.tsx:217-227`; `user-detail-card.tsx:403-413` (opened by button `Deactivate account` / `Activate account`, `:334-341`) | `Deactivate →` (danger) / `Activate →`; `Cancel` | Site admins | `setUserActive({ userId, active: boolean })` (`lib/db_actions/users.ts:130`) | Toast `Success` / `User <name> has been activated\|deactivated`; dialog closes. No client refresh; relies on `revalidatePath("/admin/users")` | ANY failure (including a returned error with a specific message): toast `Error` / `Failed to update user status`, destructive; dialog stays open (see 5.6 #1) | Text `Updating…`; both buttons disabled |
| `/admin/users/{userId}` | `user-detail-card.tsx:157-170` | `Copy` buttons beside Username, User ID, IDP user ID | Site admins | none — `navigator.clipboard.writeText` | Toast `Copied` / `<Label> copied to clipboard` (labels: `Username`, `User ID`, `IDP User ID`) | none | — |
| Every page, while impersonating (banner `Viewing as <name>`) | `components/status-indicators/impersonation-indicator.tsx:43-50` | Button `Stop impersonating` | Shown when an impersonation cookie resolves to an admin + target (`impersonation-indicator-wrapper.tsx:4-14`) | `stopImpersonation()` (`lib/auth/impersonation.ts:111`) | `router.push("/admin/users")`; `router.refresh()`; no toast | Throw: toast `Error` / `Failed to stop impersonation. Please try again.`, destructive | Text `Stopping…`; disabled |

#### Feature flags (site admin)

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/admin/feature-flags` (each feature row, column "Default") | `app/admin/feature-flags/feature-widget.tsx:146-171`, `:178-183` | Two-cell toggle `Off` / `On` (aria-labels `<feature> default off` / `<feature> default on`); caption `Not set` when no default row exists | Site admins | Existing default row: `updateFeatureFlag({ id, enabled })` (`lib/db_actions/feature_flags.ts:153`). No row: `createFeatureFlag({ featureFlag: { name, user_id: null, enabled } })` (`feature_flags.ts:101`) | Toast `Feature flag updated` (update) or `Default flag created` (create) / `The default for "<feature>" is now on\|off.`; `router.refresh()` | Toast `Error` / message, destructive; toggle reverts | Both cells disabled; wrapper gets class `busy`; toggle shows the asked-for value |
| `/admin/feature-flags` (column "Per-user") | `feature-widget.tsx:187-207` | Expander `N users ▾/▴` or `No users ▾` (aria-label `<feature> — N user-level flag(s)`) | Site admins | none (local expand) | — | — | — |
| expanded per-user list, existing override | `app/admin/feature-flags/user-level-flags-container.tsx:112-137` | Toggle `Off` / `On` per user (aria-label `<user name> off/on`) | Site admins | `updateFeatureFlag({ id, enabled })` | Toast `Feature flag updated` / `<who> is now on\|off.`; `router.refresh()` | Toast `Error` / message; reverts | as above |
| expanded per-user list | `user-level-flags-container.tsx:300` | Button `+ Add forecaster` | Site admins | none; reveals the add row, which loads `getUsers()` via `settleAction` (`:161`) | select fills | Toast `Error` / `Failed to load users` (fixed text); the select stays on `Loading forecasters…` forever | select placeholder `Loading forecasters…` |
| add row | `user-level-flags-container.tsx:187-244` | `<select>` (placeholder `Choose a forecaster…`, options = user names not already overridden) + toggle `Off` / `On` (inert until a user is chosen); `Cancel` | Site admins | `createFeatureFlag({ featureFlag: { name, user_id, enabled } })` | Toast `User-level flag created` / `<name> is now on\|off for "<feature>".`; add row closes; `router.refresh()` | Toast `Error` / message; reverts | cells disabled |

#### Account, session, misc

| Route(s) | Component | Control | Who sees it | Action + argument | On success | On error | Pending |
|---|---|---|---|---|---|---|---|
| `/account` (section "Notifications") | `app/account/notification-settings.tsx:101-125`; toggle `components/setting-toggle/setting-toggle.tsx:38-72` | One `Off` / `On` toggle per optional notification: `Added to a competition`, `New props`, `Announcements` (aria-labels `<label> off/on`) | Signed-in user (section omitted when the preferences read failed) | `setNotificationPreference({ type: "competition.member_added" \| "competition.prop_added" \| "admin.announcement", enabled })` via `settleAction` (`lib/db_actions/notification-preferences.ts:57`) | No toast; the optimistic value simply stays | Value reverts; toast `That didn't save` / message, destructive | The pressed toggle's cells disabled + `busy` class |
| `/account` | `app/account/account-details.tsx:267-277` | Link `Manage account details ↗` (new tab, to `<IDP_PUBLIC_URL>/oauth/account-settings`); shows `No identity provider is configured` when the URL is unset | Signed-in user | none (external link). The account record (name, username, email, picture) is read-only | — | — | — |
| `/unsubscribe?t=<token>[&done=on\|off]` | `app/unsubscribe/unsubscribe-sheet.tsx:147-170` | Plain HTML form, `method="post"`, `action="/api/unsubscribe?t=<urlencoded token>"`, hidden input `enabled=false\|true`, submit button `Turn it off →` (ask state) or `Actually, keep sending these →` (after turning off) | Anyone holding a valid signed token; no session needed | `POST /api/unsubscribe` (`app/api/unsubscribe/route.ts:23`) — not a server action | 303 redirect to `/unsubscribe?t=<token>&done=off\|on` when `Accept` includes `text/html`; otherwise 200 text/plain `Unsubscribed. You will not get these again.` / `Turned back on.` | 400 text/plain `This unsubscribe link is not valid.`; 500 text/plain `Something went wrong. Please try again.` (raw text page; no UI) | none (native submit) |
| Navbar (all pages, signed in) | `components/bug-report/bug-report-button.tsx:48-58` + `bug-report-dialog.tsx:119-132` | Icon button (title `Report a problem`) → dialog `Report a problem`; submit `Send →`; `Cancel`; after success a single `Close →` | Signed-in users (`components/navbar/navbar.tsx:269`) | `Sentry.sendFeedback({ message, name, email, url: window.location.href, source: "navbar-bug-button", tags: { user_id } }, { includeReplay: true })` — not a server action | Dialog description becomes `Thanks — your report is in.` and the form is replaced by `Close →`; text cleared when the dialog closes | Field error `That didn’t send. Your text is still here; try again in a moment.`; text kept | Text `Sending…`; submit, Cancel, textarea disabled; cannot dismiss |
| Navbar user menu | `components/navbar/user-status.tsx:82-85` | Menu item `Log out` (other items: `Account Settings` → `/account`, `Help` → `/help`) | Signed-in users | `logout()` (`lib/auth/logout.ts:6`) | SWR `mutate()` of `/api/me`; `router.push("/login")` (`hooks/useLogout.ts:9-16`); no toast | none handled (unhandled rejection on throw) | none |
| Navbar (signed out) | `user-status.tsx:97-99` | Link `Sign in` → plain `<a href="/oauth/login">` | Signed-out | none | — | — | — |
| `/login` | `app/login/login-sheet.tsx:183-193` | Button `Continue →` | Signed-out | none — `router.push("/oauth/login?returnUrl=<encoded>")` | — | An `initialError` prop renders a block labelled `Authentication failed` | Text `Redirecting…`; disabled |
| Navbar (background) | `components/navbar/navbar.tsx:54-75` | (automatic) | everyone once `/api/me` settles | `getCompetitions()` via `settleAction`; client filters out `upcoming` competitions for non-admins | menu populated | `console.warn` only | none |

Exported mutating actions with **no browser caller**: `deleteProp` (`lib/db_actions/props.ts:299`), `deleteResolution` (`props.ts:230`), `updateUser` (`lib/db_actions/users.ts:203`). There is no UI to delete a prop or to edit a user profile.

### 5.3 Per-form detail

#### 5.3.1 Create / edit competition

Files: `components/forms/create-edit-competition-form.tsx`, `components/forms/competition-form-schema.ts`, `components/ui/date-picker.tsx`. Rendered inside a dialog (`create-competition-button.tsx`, `competition-row.tsx:157-167`). Edit mode = `initialCompetition` prop present.

react-hook-form: `useForm({ resolver: zodResolver(competitionFormSchema), defaultValues })` (`:49-60`). No `mode` given, so validation runs on submit and then re-validates registered inputs on change.

| Field | Label / hint | Control | Placeholder | Default (create) | Default (edit) |
|---|---|---|---|---|---|
| `name` | `Name` / `What forecasters will see it called.` | `<input type="text" autocomplete="off">` | `2027 Open` | `""` | `initialCompetition.name` |
| `is_private` | `Who can see it` | Two radios: `Public` ` — anyone can forecast, on season-wide deadlines`; `Private` ` — invited members only, with a deadline per prop`. **Only rendered in create mode** (`:122`) | — | `false` | `initialCompetition.is_private` (not editable) |
| `forecasts_open_date` | `Forecasts open` / `When the season starts taking forecasts.` | `DatePicker timeZone="UTC"` | `No date set` | `undefined` | existing value or `undefined` |
| `forecasts_close_date` | `Forecasts due` / `After this, no more forecasts and scoring begins.` | `DatePicker timeZone="UTC"` | `No date set` | `undefined` | existing or `undefined` |
| `end_date` | `Season ends` / `When every prop should be settled and the result stands.` | `DatePicker timeZone="UTC"` | `No date set` | `undefined` | existing or `undefined` |

The three date fields are rendered only when `is_private` is false (`:167`).

Schema, verbatim (`competition-form-schema.ts:3-71`):

```ts
z.object({
  name: z.string().min(8).max(1000),
  is_private: z.boolean(),
  forecasts_open_date: z.date().optional(),
  forecasts_close_date: z.date().optional(),
  end_date: z.date().optional(),
}).superRefine((values, ctx) => {
  if (is_private) return;                       // private: no dates required
  if (!forecasts_open_date)  -> issue on forecasts_open_date:  "Open date is required for public competitions"
  if (!forecasts_close_date) -> issue on forecasts_close_date: "Close date is required for public competitions"
  if (!end_date)             -> issue on end_date:             "End date is required for public competitions"
  if (all three present) {
    if (forecasts_open_date >= forecasts_close_date)
      -> forecasts_open_date:  "Open date must be before close date"
      -> forecasts_close_date: "Close date must be after open date"
    if (forecasts_close_date >= end_date)
      -> forecasts_close_date: "Close date must be before end date"
      -> end_date:             "End date must be after close date"
  }
})
```

`name` uses Zod's default messages (no custom text). No client-side trimming of `name`.

Date value sent: `DatePicker` (`components/ui/date-picker.tsx:18-62`) is a popover calendar (react-day-picker `mode="single"`, `timeZone="UTC"`) with **no time input**; selecting a day calls `onChange(date)` and closes the popover. The form stores that `Date` as-is and sends it. With `timeZone="UTC"` the calendar works in UTC, so the value is the start of the chosen calendar day in UTC (by the library's time-zone behaviour; not runtime-verified here). The trigger shows `formatInTimeZone(value, "UTC", "d MMM yyyy")`, e.g. `1 Jan 2027`. In edit mode the stored instant is kept unless the admin picks a new day.

Submit payload (`:79-101`): `{ name, is_private, forecasts_open_date, forecasts_close_date, end_date }` with all three dates forced to `null` when `is_private`. Create → `createCompetition({ competition })`; edit → `updateCompetition({ id, competition })`.

Errors: field errors under each Field; server refusal as Refusal above the submit row (`:217`) plus the toast. Submit is enabled except while loading. After success the parent closes the dialog; the form unmounts with it, so reopening starts from the props again.

#### 5.3.2 New prop (competition and personal)

Files: `components/forms/new-prop-form.tsx`, `components/forms/prop-form-schema.ts`, `components/forms/options-editor.tsx`, `components/ui/date-time-picker.tsx`, `lib/prop-kind.ts`, `lib/choice-forecast.ts`.

Page chrome (`FormSheet`): masthead title = competition name (links to `/competitions/{id}`) or `Your props`; kicker `New prop`; back link `← Overview` (competition) or `← Your props` (personal).

react-hook-form: `useForm({ resolver: zodResolver(formSchema), defaultValues })` (`:124-139`); default mode (validate on submit).

| Field | Label / hint | Control | Placeholder | Default | Limit / counter |
|---|---|---|---|---|---|
| `text` | `The claim` / `A statement that will turn out true or false. Markdown works.` | `<textarea rows=3>` | `Bitcoin closes the year above $150,000.` | `initialText` (`""` unless seeded) | counter `n/300` |
| `kind` | `Kind` / `A yes/no claim, one option of several, or any that apply.` | `<select>`: `binary` → `Yes / No`, `one_of` → `Pick one`, `any_of` → `Any that apply` (`lib/prop-kind.ts:13-21`) | — | `binary` | — |
| `options` | `Options` / `Forecasters see these in the order listed here.` (only when kind is `one_of`/`any_of`) | `OptionsEditor` | per row `Option N` | `[]`; becomes two blank rows when the kind first becomes a choice kind | per-row `maxLength=200`; footer counter `n/20` |
| `notes` | `Notes · optional` / `How it should be settled, and anything a reader needs to judge it.` | `<textarea rows=3>` | `Settled on the closing price reported by Coinbase at 00:00 UTC on 1 January.` | `initialNotes` (`null` unless seeded) | counter `n/1000` |
| `category_id` | `Category · optional` | `<select>`: `None` (value `"null"` → `null`) then one option per category (`value = id`, label = name) | — | `null` | — |
| `forecasts_due_date` | `Forecasts due` / `After this, nobody can change their number.` | `DateTimePicker timeZone="UTC"` | `When forecasts close` | `undefined` | — |
| `resolution_due_date` | `Resolves` / `When the answer should be known.` | `DateTimePicker timeZone="UTC"` | `When it settles` | `undefined` | — |
| `notify_members` | `Announce it`; checkbox label `Email the members` ` — each gets a link to forecast on it. Untick when adding several at once.` | `<input type="checkbox">`. **Only rendered when `audience` is non-null**, which today means a private competition that schedules by prop (`lib/competition-status.ts:96-102`) | — | `true` | — |

Below the buttons is a static tips list headed `What makes a good prop`: `It can only turn out one way, and you will know which.` / `Name the date, the number, or the source that settles it.` / `Put the resolution criteria in the notes, not in your head.` / `Close forecasting before the answer starts becoming obvious.`

Schema, verbatim (`new-prop-form.tsx:30-63`, `CLAIM_MAX = 300`, `NOTES_MAX = 1000`):

```ts
z.object({
  text: z.string()
    .min(8, "Say a little more — at least 8 characters")
    .max(300, "Keep the claim under 300 characters"),
  kind: z.enum(["binary", "one_of", "any_of"]),
  options: z.array(z.object({ text: z.string() })),
  notes: z.string()
    .max(1000, "Keep the notes under 1000 characters")
    .nullable()
    .transform((val) => (val === "" ? null : val)),
  category_id: z.number().nullable(),
  forecasts_due_date: z.date({ message: "A forecast deadline is required" }),
  resolution_due_date: z.date({ message: "A resolution date is required" }),
  notify_members: z.boolean(),
})
.refine((d) => d.forecasts_due_date > new Date(),
        { message: "The forecast deadline must be in the future", path: ["forecasts_due_date"] })
.refine((d) => d.resolution_due_date > new Date(),
        { message: "The resolution date must be in the future", path: ["resolution_due_date"] })
.refine((d) => d.resolution_due_date > d.forecasts_due_date,
        { message: "It has to resolve after forecasting closes", path: ["resolution_due_date"] })
.superRefine(refineKindOptions)
```

`refineKindOptions` (`prop-form-schema.ts:38-55`): for a choice kind, every message from `validateOptionLabels(options.map(o => o.text))` becomes an issue on path `["options"]`; for `binary` with any options, the issue `Yes/no propositions do not have options` on `["options"]`.

`validateOptionLabels` (`lib/choice-forecast.ts:26-45`) — labels are trimmed first, then:

| Rule | Message |
|---|---|
| fewer than 2 options | `At least 2 options are required` |
| more than 20 options | `At most 20 options are allowed` |
| any blank after trim | `Options cannot be blank` |
| any longer than 200 | `Options must be at most 200 characters` |
| duplicates after trim (case-sensitive) | `Options must be unique` |

Constants: `MIN_OPTIONS = 2`, `MAX_OPTIONS = 20`, `MAX_OPTION_LENGTH = 200` (`lib/prop-kind.ts:23-25`).

Options editor (`options-editor.tsx`): controlled list of text inputs, each numbered `01`, `02`, … with a `×` remove button (aria-label `Remove option N`; disabled when there are ≤ 2 rows, with title `At least 2 options are required`); footer button `+ Add option` (disabled at 20 rows) and counter `n/20`. No reordering. Option errors render as a list of `bad-msg` paragraphs in a `role="alert"` block under the editor (whole-list errors, not per-row).

Kind change (`:160-171`): switching to a choice kind seeds two blank rows only if there are currently none; switching to `binary` clears the options; any option error is cleared.

Date-time value sent (`components/ui/date-time-picker.tsx`): popover with a UTC calendar plus two number inputs (`Hour, UTC` 0–23, `Minute, UTC` 0–59) under the caption `Time · UTC`.

- Picking a day with no value yet → that day with the time set to **12:00:00.000 UTC** (`:39-42`).
- Picking a day when a value exists → new day, existing UTC hour and minute kept, seconds/ms zeroed (`:37-38`).
- Editing hour/minute with a value → `setUTCHours` / `setUTCMinutes` on a copy; out-of-range or non-numeric input is ignored (`:58-73`).
- Editing hour/minute with NO value → creates **today at 12:00 UTC** and discards the typed number (`:50-56`).
- The popover does not auto-close.
- Trigger text: `formatInTimeZone(value, "UTC", "d MMM yyyy 'at' HH:mm") + " UTC"`, e.g. `1 Jan 2027 at 12:00 UTC`.

The `Date` is sent unchanged; everything is constructed and displayed in UTC regardless of the browser's zone.

Submit payload (`:173-195`):

```ts
createProp({
  prop: {
    text, kind, notes, category_id,
    competition_id: target.kind === "competition" ? target.id : null,
    user_id:        target.kind === "personal"    ? userId    : null,
    forecasts_due_date, resolution_due_date,
    created_by_user_id: userId,
  },
  options: isChoiceKind(kind) ? options.map(o => o.text) : undefined,   // untrimmed
  notifyMembers: audience !== null && notify_members,
})
```

Seeding (`app/competitions/[competitionId]/props/new/page.tsx:78-97`): `?from=<id>` is parsed with `Number()`; if it is an integer the page calls `getSuggestedPropById({ id })` server-side and, on success, passes `initialText = suggestion.prop_text` and `initialNotes = suggestion.notes`. Any failure (bad id, not found, not an admin) silently yields an empty form. The personal route has no seeding.

After success: toast `Success` / `Prop created` and `router.push(home)`. The form is not reset (the navigation replaces it).

#### 5.3.3 Prop edit dialog

File: `components/dialogs/prop-edit-dialog.tsx`. Plain `useState`, no react-hook-form, no Zod. The dialog is mounted only while open, so state re-seeds from the prop each time.

Title `Edit proposition`; description `The claim, the notes, and what each option is called.` (choice prop) or `The claim and the notes.`

| Field | Label / hint | Control | Initial | Rule |
|---|---|---|---|---|
| claim | `The claim` / `Markdown works.` | `<textarea rows=3>`, counter `n/300` | `prop.prop_text` | Valid when `text.trim().length >= 8`. Error `Say a little more — at least 8 characters` shown live once the trimmed text is non-empty but short. **No maximum is enforced** (the counter only reddens) |
| notes | `Notes · optional` / `How it should be settled. Markdown works.` | `<textarea rows=3>`, counter `n/1000` | `prop.prop_notes \|\| ""` | No validation; blank → `null` |
| option labels (choice props only) | `Options` / `Labels only — options can't be added or removed after creation.` | one `<input type="text" maxLength=200>` per existing option, numbered | `option.text` | Each must be non-blank after trim. No uniqueness or count check client-side |

Submit enabled when not loading AND claim valid AND all labels non-blank (`:199`). Kind, category, deadlines and the option set cannot be edited anywhere in the UI.

Sequence on submit: `updateProp` first; if it fails, stop. Then `updatePropOptions` only when at least one trimmed label differs from the stored text (`:61-63`, `:78-87`), sending every option `{ id, text }`. Then `router.refresh()` and close.

#### 5.3.4 Resolution dialog

Files: `components/dialogs/resolution-dialog.tsx`, `components/dialogs/resolution-request.ts`. Plain state. Title `Resolve proposition`; description = the prop text.

Which variant: `isChoice` = prop kind is `one_of`/`any_of` AND the prop carries at least one option (`:39-40`); a choice prop with no options falls back to the binary controls.

**Binary variant** — field `Resolution`, four radios: `True`, `False`, `Void`, `Unresolved`. Initial (`resolution-request.ts:20-24`): `Void` if `resolution_voided`; else `Unresolved` if `resolution === null`; else `True`/`False`.

**Choice variant** — field `Resolution`, three radios: `Resolved`, `Void`, `Unresolved`. Initial (`:30-33`): `Void` if voided; else `Unresolved` if `resolution_id === null`; else `Resolved`. When `Resolved` is selected a second field appears:

- `one_of`: label `Winning option`, radios (one per option, label = option text), hint `Pick the option that happened.` while none is chosen. Initial winner = the option whose `outcome === true`, else none. Submit is disabled until a winner is chosen.
- `any_of`: label `Options that happened`, checkboxes, hint `Nothing selected — resolves as none of these happened.` while none is ticked. Initial = options with `outcome === true`. Submitting with nothing ticked is allowed.

**Notes** field: `<textarea rows=3>`, initial `prop.resolution_notes || ""`. Label `Notes · optional` except in Unresolved mode (plain `Notes`). Hint by mode: `How it was settled. Markdown works.` / `Why it was voided. Markdown works.` / `Removed when the prop is unresolved.` Disabled in Unresolved mode.

Submit button label: `Resolve →` / `Void →` / `Unresolve →`.

Request built by `resolutionRequest` (`resolution-request.ts:53-90`). `notes` is `notes.trim() || undefined`.

| Mode | Call |
|---|---|
| Binary `True` | `resolveProp({ propId, notes, overwrite: true, resolution: true })` |
| Binary `False` | `resolveProp({ propId, notes, overwrite: true, resolution: false })` |
| `Void` (either variant) | `resolveProp({ propId, notes, overwrite: true, voided: true })` — no `resolution`, no `outcomes` |
| Choice `Resolved`, `one_of` | `resolveProp({ propId, notes, overwrite: true, outcomes: [{ optionId, outcome: optionId === winnerId }, …] })` — every option listed, exactly one `true` |
| Choice `Resolved`, `any_of` | same shape, `outcome: checked.has(optionId)`; zero or more `true` |
| `Unresolved` (either variant) | `unresolveProp({ propId })` — notes are dropped |

`overwrite: true` is always sent, so the dialog both sets and corrects a resolution. Submitting `Unresolved` on a prop that has no resolution returns the server error `Proposition <id> has no resolution`.

#### 5.3.5 Forecast entry

Shared controls: `components/prop-sheet/entry.tsx`. Used by the list rows (`components/open-props/open-props.tsx`) and the single-prop page (`components/prop-sheet/prop-sheet.tsx`). All values are probabilities in `0..1` held as numbers; the UI works in **whole percents** only.

**`Gauge`** (`entry.tsx:163-256`) — a horizontal 0–100% rule, `role="slider"`.

| Input | Result |
|---|---|
| Pointer down / drag | `snap(clamp((clientX - left) / width, 0, 1))` where `snap(v) = Math.round(v * 100) / 100`; pointer capture keeps tracking outside the rule |
| `ArrowLeft` / `ArrowDown` | −0.01 (−0.10 with Shift), floored at 0, snapped |
| `ArrowRight` / `ArrowUp` | +0.01 (+0.10 with Shift), capped at 1, snapped |
| `Home` / `End` | 0 / 1 |
| Arrow keys with no value yet | start from 0.5 |

Shows the community average as a non-interactive tick (list rows only pass `crowd`), the user's mark, and the hint `Click the rule to set your forecast` while unset and enabled. Disabled → not focusable, no pointer handling.

**`PercentField`** (`entry.tsx:262-305`) — a small text input (`inputMode="numeric"`, placeholder `––`) followed by a `%` sign. Shows `Math.round(value * 100)`. Editing keeps a local draft; on blur: empty, whitespace or non-numeric → no change; otherwise `clamp(Math.round(Number(draft)), 0, 100) / 100`. `Enter` blurs (commits). `Escape` is intended to revert (see 5.6 #9).

**Single-prop page figure** (`prop-sheet.tsx:280-291`, `:508-537`) — the big percentage is a button (title `Type a value`; shows `—` and caption `Not set` when unset, else `NN%` and caption `Your forecast`); clicking swaps it for a text input pre-filled with the whole percent and selected. Commit on blur or `Enter`: empty, non-numeric, `< 0` or `> 100` → **discarded** (no clamping); otherwise `Math.round(n) / 100`. `Escape` cancels.

**Binary props**

- State: `local` (number | null), seeded once from `prop.user_forecast`.
- "Changed" = `local !== prop.user_forecast`. `Save` / `Cancel` appear only while changed (list row: `open-props.tsx:312-339`; page: only when also `canForecast`, `prop-sheet.tsx:407`). There is no other dirty indicator.
- `Save` is disabled while saving or when `local === null`. `Cancel` restores `prop.user_forecast`.
- Save: `createForecast` when `prop.user_forecast_id === null`, else `updateForecast` (argument shapes in 5.2).
- There is no way to clear/delete a forecast once made.
- List rows also show the tag ` · To do` (red) while the prop is open and the user has no forecast (`open-props.tsx:253-255`).

**Choice props** (`use-choice-forecast-entry.ts`, `choice-entry.ts`)

- One `PercentField` per option (aria-label `Your forecast for <option text>, percent`); no gauge. Values keyed by option id, each `number | null`, seeded from each option's `user_forecast`.
- Running total = `Math.round(sum of set values * 100)`; unset counts as 0 (`choice-entry.ts:28-34`).
- `one_of` shows `Must total 100% · NN%` (styled "short" when the total is not exactly 100). `any_of` shows no total and has no sum constraint.
- `hasChanges` = any option's value differs from the saved one.
- `canSave` (`isEntryComplete`, `choice-entry.ts:52-60`) = every option has a value AND, for `one_of`, the rounded total is exactly 100.
- `Save` disabled when `!canSave || isSaving`; `Cancel` restores the saved values.
- Save posts the whole set in one call: `saveChoiceForecast({ propId, probabilities: optionIds.map(id => ({ optionId: id, probability: values[id] })) })`.
- Server check for `one_of`: `|sum − 1| ≤ 1e-6` (`lib/choice-forecast.ts:24`, `:85-90`), each probability finite and within `[0, 1]`, every option present exactly once.
- Re-seeding: when the `prop.options` array identity changes (i.e. after a refresh delivers new data) local edits are dropped and replaced with the server's values (`use-choice-forecast-entry.ts:70-75`).

**Per-row vs bulk**: every prop saves on its own; there is no "save all". Several rows can be dirty at once and each keeps its own `Save` / `Cancel`.

**When entry is locked**: list rows disable both controls unless `getPropStatusFromProp(prop) === "open"` (`open-props.tsx:197-198`); the page uses the same status via `canForecast`. On the page, a locked binary prop shows one of (`components/prop-sheet/build.ts:94-113`): `This prop was voided, so it takes no forecasts.` / `This prop was voided, so your forecast is not scored.` / `You did not forecast this one before the deadline.` / `Forecasting is closed. This is the forecast you submitted.` Deadline used by the client (`lib/prop-status.ts:105-109`): private competition → the prop's own `prop_forecasts_due_date`; otherwise the competition's `forecasts_close_date`, falling back to the prop's own date (personal props).

List filters (not mutations, for completeness): search box (placeholder `Search props…`, matches claim and notes, case-insensitive), category select (`All categories` + names; only when more than one category is present), and a segmented control stored in `?tab=` via `router.replace` — competition list: `To do` (default), `Done`, `All`; personal list: `Open`, `Scoring`, `Final`, `All` (default) (`components/open-props/tabs.ts:22-53`). The kicker shows `N of M forecast` or `all M forecast`.

#### 5.3.6 Add-member dialog

File: `components/members/invite-member-dialog.tsx`. Plain state.

| Field | Label | Control | Default |
|---|---|---|---|
| user | `Who` | Popover combobox. Trigger shows the chosen user or `Nobody chosen yet`. Search input placeholder `Search by name or username...`; empty text `No users found.`; each item `Name (username)` or just `Name`; selecting the already-selected item deselects it | none |
| role | `Role` | Radios: `Forecaster` ` — can forecast, and read the field`; `Admin` ` — all of that, plus props and the roster` | `forecaster` |

Eligible users are fetched each time the dialog opens (`getEligibleMembers`): active users who are not already members (server-side). Submit enabled only when a user is selected and not loading. No other validation. Closing (Cancel / outside click) resets the selection and role.

#### 5.3.7 Suggest a prop

File: `app/props/suggest/suggest-prop-form.tsx`; limits in `lib/suggested-prop.ts` (`CLAIM_MIN_LENGTH = 8`, `CLAIM_MAX_LENGTH = 500`, `NOTES_MAX_LENGTH = 500`).

Page chrome: title `Suggest a prop`, kicker `New suggestion`, back `← Home` (`/`), lede `Propose something for a future season. An admin reviews every suggestion before it goes in.`

react-hook-form: `useForm({ resolver: zodResolver(formSchema), defaultValues: { propText: "", notes: "" } })`.

| Field | Label / hint | Control | Placeholder | Counter |
|---|---|---|---|---|
| `propText` | `The claim` / `A statement that will turn out true or false. Markdown works.` | `<textarea rows=3>` (`aria-invalid` when in error) | `Bitcoin closes the year above $150,000.` | `n/500` |
| `notes` | `Notes · optional` / `How it should be settled, and anything a reader would need to judge it.` | `<textarea rows=3>` | `Settled on the closing price reported by Coinbase at 00:00 UTC on 1 January.` | `n/500` |

Schema, verbatim (`:18-40`):

```ts
z.object({
  propText: z.string().trim()
    .min(8,   "Say a little more — at least 8 characters")
    .max(500, "Keep the claim under 500 characters"),
  notes: z.string().trim()
    .max(500, "Keep the notes under 500 characters")
    .optional(),
})
```

Sent: `createSuggestedProp({ prop: values.propText, notes: values.notes ?? null })` (trimmed by Zod; an empty notes string is sent as `""` and the server turns blank into `null`). The server re-runs the same three checks with the same messages (`lib/suggested-prop.ts:21-53`) and returns them as `validationErrors: { prop: [msg] }` or `{ notes: [msg] }`, which the form maps onto `propText` / `notes`.

#### 5.3.8 Suggested-props review

File: `app/admin/suggested-props/suggested-props-review.tsx`. No form fields. Data is fetched client-side on mount and refetched after every decision. Sections: `In review · N` (pending, oldest first) and a collapsible `Reviewed · N` whose open state and filter live in `?reviewed=all|accepted|rejected` (`review-queue.ts:13-30`; anything else = closed). Empty states: `Nobody has suggested a prop yet.` / `Nothing left to review.` / `Nothing .` / `Nothing accepted.` / `Nothing rejected.` Each item shows the claim, optional notes, `Suggested by <name> · <date>`, and for decided ones `<status> by <name> · <date>`.

Follow-up dialog after an accept: title `Create a prop now?`; body `This will open the new prop form for <name>, with the claim and notes filled in.` (exactly one writable competition) or `Pick where it goes and the new prop form opens with the claim and notes filled in.`; one button per writable competition; `Not now`. Writable competitions = those where `canCreateProps` holds for this admin (public ones for a site admin; private ones only where they are a member admin).

#### 5.3.9 Announcement

File: `app/admin/announcements/announcement-form.tsx`; limits in `lib/announcement.ts` / `lib/manual-email.ts`: `SUBJECT_MAX_LENGTH = 200`, `BODY_MAX_LENGTH = 10_000`, `BUTTON_LABEL_MAX_LENGTH = 60`, `BUTTON_LINK_MAX_LENGTH = 2_000`.

Page chrome: title `Send an announcement`, kicker `Announcement`, back `← Admin`, lede `Goes to every active user who has not turned announcements off. Each email carries a link to unsubscribe.`

react-hook-form: `useForm({ resolver: zodResolver(formSchema), defaultValues: { subject: "", body: "", buttonLabel: "", buttonLink: "" } })`.

| Field | Label / hint | Control | Placeholder | Counter |
|---|---|---|---|---|
| `subject` | `Subject` | `<input type="text">` | `Ideas for next season` | `n/200` |
| `body` | `Message` / see EmailBodyField below | `<textarea rows=14>` with Write/Preview | `Hello fellow forecasters,` | `n/10000` |
| `buttonLabel` | `Button label · optional` / `Fill in both the label and the link, or leave both empty.` | `<input type="text">` | `Suggest a prop` | none |
| `buttonLink` | `Button link · optional` / `A path on Haruspex, like /props/suggest, or a full https:// URL.` | `<input type="text">` | `/props/suggest` | none |

Schema, verbatim (`:33-85`):

```ts
z.object({
  subject:     z.string().trim().min(1, "A subject is required")
                 .max(200,   "Keep the subject under 200 characters"),
  body:        z.string().trim().min(1, "A message is required")
                 .max(10000, "Keep the message under 10000 characters"),
  buttonLabel: z.string().trim().max(60,   "Keep the label under 60 characters"),
  buttonLink:  z.string().trim().max(2000, "That link is too long"),
}).superRefine((values, ctx) => {
  if (buttonLabel && !buttonLink) -> buttonLink:  "A button needs a link too"
  if (buttonLink && !buttonLabel) -> buttonLabel: "A button needs a label too"
  if (buttonLink && !resolveButtonLink(buttonLink, "https://haruspex.invalid"))
                                  -> buttonLink:  "Use a path like /props/suggest, or an https:// URL"
})
```

`resolveButtonLink` (`lib/announcement.ts:38-52`): accepts a string starting with `/` but not `//` (treated as a site path), or anything `new URL()` parses with protocol `https:`; everything else is rejected.

Two submit paths, both through `form.handleSubmit` (so both validate first): the form's submit → `confirm(values)` (count, then dialog); `Send a test to me` → `send(values, true)`. The confirm dialog sends the values captured when it opened. Nothing resets the form after a test; after a real send the page navigates to `/admin`.

**`EmailBodyField`** (`components/email-body-field/email-body-field.tsx`): label `Message`; hint `Markdown: **bold**, *italic*, ## Section, - list, [words](https://…). Line breaks are kept. No greeting is added; write your own.`; a two-cell segmented control `Write` / `Preview` (`aria-pressed`). In Preview the textarea stays mounted but `hidden`, and a preview box shows `renderEmailMarkdown(value)` or `Nothing to preview yet.` when blank. Counter `n/limit`.

#### 5.3.10 One-to-one email

File: `app/admin/users/[userId]/email/send-email-form.tsx`. Page chrome: title `Email <name>`, kicker `New message`, back `← Users` (`/admin/users`), lede `Goes to <email>. They will not be able to tell it was written by hand rather than sent by the app.`

`useForm({ resolver: zodResolver(formSchema), defaultValues: { subject: "", body: "" } })`.

| Field | Label | Control | Placeholder | Counter |
|---|---|---|---|---|
| `subject` | `Subject` | `<input type="text">` | `About your account` | `n/200` |
| `body` | `Message` (EmailBodyField) | `<textarea rows=14>` | `Write your message…` | `n/10000` |

Schema, verbatim (`:17-28`):

```ts
z.object({
  subject: z.string().trim().min(1, "A subject is required")
             .max(200,   "Keep the subject under 200 characters"),
  body:    z.string().trim().min(1, "A message is required")
             .max(10000, "Keep the message under 10000 characters"),
})
```

#### 5.3.11 Notification settings and the setting toggle

`SettingToggle` (`components/setting-toggle/setting-toggle.tsx:38-72`): two adjacent buttons `Off` and `On` with `aria-pressed` on the one matching `value`; `value === null` means neither is pressed (no stored row). Clicking the already-active cell does nothing. Both cells are disabled when `busy` or when no `onSet` is supplied.

`useSettingSave(actual)` (`:83-99`, used by the feature-flag toggles): holds the asked-for value in front of the server's value while saving; clears the hold when the server value catches up or the save returns `false`.

Notification types offered (`lib/notifications/types.ts:32-60`), each defaulting to on for a user who never chose:

| Type key | Label | Description |
|---|---|---|
| `competition.member_added` | `Added to a competition` | `When someone adds you to a private competition.` |
| `competition.prop_added` | `New props` | `When a prop is added to an open competition of yours.` |
| `admin.announcement` | `Announcements` | `Occasional messages to everyone on Haruspex, like the yearly call for prop ideas.` |

Section heading `Notifications`; lede `Which emails Haruspex sends you. A message written to you by an admin is not on this list: those are always delivered.` Each toggle saves on its own press; only the touched setting is written.

#### 5.3.12 Unsubscribe page

`app/unsubscribe/page.tsx` reads `?t=` and `?done=`, verifies the token server-side with no session, and renders one of four states (`unsubscribe-sheet.tsx`); `<label>` below is the notification label lower-cased at its first letter:

| State | Kicker / title | Body | Control |
|---|---|---|---|
| invalid token | `Unsubscribe` / `This link is not valid` | `It may have been mangled in transit, or it may be older than the key that signed it. Your settings are unchanged.` + link to `/account` | none |
| ask (no `done`) | `Unsubscribe` / `Stop sending <label>?` | the notification's description; `Nothing is switched off until you press it. To set each notification separately, use your account page.` | form, `enabled=false`, button `Turn it off →` |
| `done=off` | `Unsubscribed` / `No more <label>` | `That is switched off. Nothing else about your account has changed.` | form, `enabled=true`, button `Actually, keep sending these →` |
| `done=on` | `Back on` / `You will get <label> again` | `Switched back on.` | none |

The POST endpoint also serves mail clients' one-click unsubscribe: `enabled` is read from the query string, else the form body, else defaults to `false` (`app/api/unsubscribe/route.ts:85-97`). The GET page never writes.

#### 5.3.13 Bug report

`components/bug-report/bug-report-dialog.tsx`. Title `Report a problem`; description `Something broken, wrong or confusing? Say what you were doing and what happened. The page you’re on and your account are attached.` One field: label `What went wrong?`, `<textarea rows=7>`, placeholder `I opened a prop and the chart was empty…`, counter `n/5000` (`BUG_REPORT_MAX_LENGTH = 5_000`). Submit enabled when the trimmed text is non-empty and ≤ 5000 characters and not sending. The trimmed text is sent. Closing after a successful send clears the text; closing after a failure or without sending keeps it for next time.

### 5.4 Server actions called from the browser

"Role check" is what the action itself enforces before touching data; database row-level security applies in addition (not documented here). "Revalidates" lists every `revalidatePath` call; no action uses `revalidateTag` or `redirect`.

| Action | Module:line | Parameters | Returns (`data`) | Errors the UI can receive (message → code) | Revalidates | Role check |
|---|---|---|---|---|---|---|
| `createCompetition` | `lib/db_actions/competitions.ts:254` | `{ competition: { name: string; is_private: boolean; forecasts_open_date, forecasts_close_date, end_date: Date \| null } }` | `void` | `Only admins can create competitions` → UNAUTHORIZED; `Open date must be before close date` / `Close date must be before end date` → VALIDATION_ERROR (only when all three dates are present); `Failed to create competition` → DATABASE_ERROR | `/competitions`, `/admin/competitions` | Site admin. For a private competition the creator is also inserted as a member |
| `updateCompetition` | `competitions.ts:122` | `{ id: number; competition: Partial<…> }` (`is_private` is stripped) | `void` | `You must be logged in` → UNAUTHORIZED; `Only admins can update competitions` → UNAUTHORIZED; `Competition not found` → NOT_FOUND; the two date-order messages → VALIDATION_ERROR; `Failed to update competition` → DATABASE_ERROR | `/competitions`, `/admin/competitions` | Site admin, or member `admin` of a private competition |
| `deleteCompetition` | `competitions.ts:350` | `{ id: number }` | `void` | `Only admins can delete competitions` → UNAUTHORIZED; `This competition still has N prop(s). Delete or move them first.` → VALIDATION_ERROR; `Competition not found` → NOT_FOUND; `Failed to delete competition` → DATABASE_ERROR | `/competitions`, `/admin/competitions` | Site admin |
| `getCompetitions` | `competitions.ts:115` | none | `Competition[]` | (logged to console only) | — | none beyond RLS |
| `getWritableCompetitions` | `competitions.ts:105` | none | `Competition[]` | `You must be logged in` → UNAUTHORIZED; `Failed to retrieve competitions` → DATABASE_ERROR | — | Signed in; filtered by `canCreateProps` |
| `createProp` | `lib/db_actions/props.ts:207` → `lib/core/props.ts:556` | `{ prop: { text, kind?, notes, category_id, competition_id, user_id, forecasts_due_date, resolution_due_date, created_by_user_id }; options?: string[]; notifyMembers?: boolean }` | `void` | `You must be logged in to create propositions` → UNAUTHORIZED; `Please fix the validation errors` → VALIDATION_ERROR with `validationErrors` keyed `text` (`Proposition text must be at least 8 characters long`), `category_id` (`Category is required` / `Category is required for public competition props`), `forecasts_due_date` (`Forecast deadline must be in the future`), `resolution_due_date` (`Resolution deadline must be in the future`, `Resolution deadline must be after forecast deadline`), `kind` (`Unknown proposition type`), `options` (the `validateOptionLabels` messages or `Yes/no propositions do not have options`); `You cannot create personal propositions` → UNAUTHORIZED; `Competition not found` → NOT_FOUND; `Only competition admins can create props` → UNAUTHORIZED; `A proposition with this text already exists` → VALIDATION_ERROR; `Failed to create proposition` → DATABASE_ERROR | `/competitions/{competition_id}` (only when the prop has a competition) | Competition prop: `canCreateProps` (private → member `admin`; public → site admin). Personal prop: `user_id` must equal the caller and the `personal-props` flag must be on. Emails members when `notifyMembers` and the competition has an audience |
| `updateProp` | `props.ts:135` | `{ id: number; prop: { text?: string; notes?: string \| null; … } }` | `void` | `You must be logged in to update propositions` → UNAUTHORIZED; `The kind of a proposition cannot be changed` → VALIDATION_ERROR; `Proposition text must be at least 8 characters long` → VALIDATION_ERROR (+ `validationErrors.text: ["Text is too short"]`); `Failed to update proposition` → DATABASE_ERROR | **none** | Signed in only; who may write is left to RLS. A write RLS filters out still returns success |
| `updatePropOptions` | `lib/db_actions/prop-options.ts:24` | `{ propId: number; options: { id: number; text: string }[] }` | `void` | `You must be logged in to edit propositions` → UNAUTHORIZED; `Please fix the validation errors` → VALIDATION_ERROR (+ `validationErrors.options`); `Proposition not found or has no options` → NOT_FOUND; `Options cannot be added or removed; only their labels can change` → VALIDATION_ERROR; `Proposition not found or you cannot edit it` → NOT_FOUND; `Options must be unique` → VALIDATION_ERROR; `Failed to update options` → DATABASE_ERROR | `/competitions` | Signed in; RLS decides, and a zero-row update is reported as not found |
| `resolveProp` | `props.ts:47` → `lib/core/props.ts:335` | `{ propId: number; resolution?: boolean; outcomes?: { optionId: number; outcome: boolean }[]; voided?: boolean; notes?: string; overwrite?: boolean }` | `void` | `You must be logged in to resolve propositions` → UNAUTHORIZED; `voided must be true or false` → VALIDATION_ERROR; `Proposition not found` → NOT_FOUND; `Only the prop's owner, a competition admin or a site admin can resolve it` → UNAUTHORIZED; `A void carries no resolution or outcomes` / `Yes/no propositions resolve with a single true/false` / `Choice propositions resolve with an outcome per option` → VALIDATION_ERROR; joined `validateChoiceOutcomes` messages (e.g. `A pick-one prop must resolve with exactly one option true`, `Missing outcome for option N`) → VALIDATION_ERROR; `Proposition N already has a resolution` → VALIDATION_ERROR (only without `overwrite`); `Failed to resolve prop` → DATABASE_ERROR | **none** | `canResolveProp`: site admin, competition `admin`, or prop owner |
| `unresolveProp` | `props.ts:68` | `{ propId: number }` | `void` | `You must be logged in to unresolve propositions` → UNAUTHORIZED; `Proposition not found` → NOT_FOUND; `Only the prop's owner, a competition admin or a site admin can unresolve it` → UNAUTHORIZED; `Proposition N has no resolution` → NOT_FOUND; `Failed to unresolve prop` → DATABASE_ERROR | **none** | same as resolve |
| `createForecast` | `lib/db_actions/forecasts.ts:122` | `{ forecast: { prop_id: number; user_id: number; forecast: number } }` | `number` (new forecast id) | `Cannot create forecasts past the due date` → VALIDATION_ERROR; `Use the per-option form for this proposition` → VALIDATION_ERROR; `Failed to create forecast` → DATABASE_ERROR (also what a signed-in-but-forbidden or duplicate insert surfaces as) | `/competitions` | No explicit check in the action; `user_id` comes from the client and RLS decides |
| `updateForecast` | `forecasts.ts:207` | `{ id: number; forecast: { forecast: number } }` — exactly that one key | `void` | `Unauthorized` → UNAUTHORIZED (payload has any key other than `forecast`); `Forecast not found` → VALIDATION_ERROR; `Cannot update forecasts past the due date` → VALIDATION_ERROR; `Use the per-option form for this proposition` → VALIDATION_ERROR; `Failed to update forecast` → DATABASE_ERROR | `/competitions` | RLS only |
| `saveChoiceForecast` | `forecasts.ts:319` | `{ propId: number; probabilities: { optionId: number; probability: number }[] }` | `number` (forecast header id) | `You must be logged in to forecast` → UNAUTHORIZED; `Proposition not found` → NOT_FOUND; `This is a yes/no proposition; submit a single probability instead` → VALIDATION_ERROR; `Cannot save forecasts past the due date` → VALIDATION_ERROR; joined `validateChoiceForecast` messages (`Unknown option N`, `Option N appears more than once`, `Missing probability for option N`, `Probabilities must be between 0 and 1`, `Probabilities for a pick-one prop must sum to 100%`) → VALIDATION_ERROR; `Failed to save forecast` → DATABASE_ERROR | `/competitions` | Signed in; always saves as the caller. Replaces the whole set atomically |
| `getCompetitionMembers` | `lib/db_actions/competition-members.ts:41` | `competitionId: number` | `CompetitionMemberRow[]` (`membership_id`, `user_id`, `user_name`, `user_email`, `role`, …); `user_email` is nulled unless the caller is a site admin or an admin of that competition | `Failed to retrieve competition members` → DATABASE_ERROR | — | RLS |
| `getEligibleMembers` | `competition-members.ts:422` | `competitionId: number` | `{ id, name, username }[]` | `You must be logged in` → UNAUTHORIZED; `Only competition admins can view eligible members` → UNAUTHORIZED; `Failed to fetch eligible users` → DATABASE_ERROR | — | Site admin or member `admin` |
| `addCompetitionMemberById` | `competition-members.ts:499` | `{ competitionId: number; userId: number; role: "admin" \| "forecaster" }` | `CompetitionMember` row | `You must be logged in` → UNAUTHORIZED; `Only competition admins can add members` → UNAUTHORIZED; `No active user found with that ID` → NOT_FOUND; `User is already a member of this competition` → VALIDATION_ERROR; `Failed to add member` → DATABASE_ERROR | `/competitions/{competitionId}` | Site admin or member `admin`. Emails the added user (private competitions, if they have not opted out) |
| `removeCompetitionMember` | `competition-members.ts:154` | `{ competitionId: number; userId: number }` | `void` | `You must be logged in` → UNAUTHORIZED; `Only competition admins can remove members` → UNAUTHORIZED; `Cannot remove the last admin from a competition` → VALIDATION_ERROR (only checked when removing yourself); `Member not found in this competition` → NOT_FOUND; `Failed to remove member` → DATABASE_ERROR | `/competitions/{competitionId}` | Member `admin` only (a site admin who is not a member admin is refused) |
| `updateMemberRole` | `competition-members.ts:259` | `{ competitionId: number; userId: number; newRole: "admin" \| "forecaster" }` | `void` | `You must be logged in` → UNAUTHORIZED; `Only competition admins can update roles` → UNAUTHORIZED; `Member not found in this competition` → NOT_FOUND; `Cannot demote the last admin` → VALIDATION_ERROR; `Failed to update role` → DATABASE_ERROR | `/competitions/{competitionId}` | Member `admin` only |
| `createSuggestedProp` | `lib/db_actions/suggested-props.ts:81` | `{ prop: string; notes: string \| null }` | `void` | `You must be logged in` → UNAUTHORIZED; the three `checkSuggestion` messages → VALIDATION_ERROR with `validationErrors.prop` or `.notes`; `Failed to create suggested prop` → DATABASE_ERROR | `/admin/suggested-props` | Signed in |
| `getSuggestedProps` | `suggested-props.ts:19` | none | `VSuggestedProp[]` (`id`, `prop_text`, `notes`, `user_name`, `created_at`, `status`, `decided_by_name`, `decided_at`, …) | `Only admins can view suggested props` → UNAUTHORIZED; `Failed to retrieve suggested props` → DATABASE_ERROR | — | Site admin |
| `setSuggestedPropStatus` | `suggested-props.ts:142` | `{ id: number; status: "accepted" \| "rejected" \| null }` | `void` | `Only admins can review suggested props` → UNAUTHORIZED; `Failed to update the suggestion` → DATABASE_ERROR | `/admin/suggested-props` | Site admin. Sets `decided_by` / `decided_at` from the session; `null` clears both |
| `getAnnouncementAudienceSize` | `lib/db_actions/admin-announcement.ts:55` | none | `number` | `You must be logged in to send announcements` / `Only admins can send announcements` → UNAUTHORIZED; `Failed to count recipients` → DATABASE_ERROR | — | Site admin |
| `sendAnnouncement` | `admin-announcement.ts:90` | `{ subject: string; body: string; buttonLabel?: string; buttonLink?: string; test: boolean }` | `{ queued: number; failed: number }` | the two auth messages → UNAUTHORIZED; `validateAnnouncement` messages → VALIDATION_ERROR: `Subject and body are both required`, `Subject must be 200 characters or fewer`, `Body must be 10000 characters or fewer`, `A button needs both a label and a link, or neither`, `Button label must be 60 characters or fewer`, `Button link must be 2000 characters or fewer`, `Button link must be a path like /props/suggest or an https:// URL`; `You have no email address on file to send a test to` → VALIDATION_ERROR; `Failed to queue the announcement` → UNKNOWN_ERROR (recipients exist but none queued); `Failed to send the announcement` → UNKNOWN_ERROR | — | Site admin. `test: true` sends only to the admin |
| `sendManualEmail` | `lib/db_actions/admin-email.ts:33` | `{ userId: number; subject: string; body: string }` | `{ email: string }` | `You must be logged in to send email` / `Only admins can send email` → UNAUTHORIZED; `Subject and body are both required`, `Subject must be 200 characters or fewer`, `Body must be 10000 characters or fewer` → VALIDATION_ERROR; `User not found` → NOT_FOUND; `That user has no email address on file` → VALIDATION_ERROR; `Failed to send email` → UNKNOWN_ERROR | — | Site admin |
| `setUserActive` | `lib/db_actions/users.ts:130` | `{ userId: number; active: boolean }` | `VUser` (the updated user) | `You must be logged in to modify user status` / `Only admins can modify user status` → UNAUTHORIZED; `Failed to update user status` → DATABASE_ERROR (the UI replaces all of these with its own fixed text) | `/admin/users` | Site admin |
| `getUsers` | `users.ts:21` | `{ sort? }` (called with no argument from the browser) | `VUser[]` | `Only admins can view users` → UNAUTHORIZED; `Failed to fetch users` → DATABASE_ERROR (UI shows fixed `Failed to load users`) | — | Site admin |
| `createFeatureFlag` | `lib/db_actions/feature_flags.ts:101` | `{ featureFlag: { name: string; user_id: number \| null; enabled: boolean } }` | `number` (new id) | `Only admins can create feature flags` → UNAUTHORIZED; `Failed to create feature flag` → DATABASE_ERROR | `/admin/feature-flags` | Site admin |
| `updateFeatureFlag` | `feature_flags.ts:153` | `{ id: number; enabled: boolean }` | `void` | `Only admins can update feature flags` → UNAUTHORIZED; `Failed to update feature flag` → DATABASE_ERROR | `/admin/feature-flags` | Site admin |
| `setNotificationPreference` | `lib/db_actions/notification-preferences.ts:57` | `{ type: OptionalNotificationType; enabled: boolean }` | `void` | `You must be signed in to change your notification settings` → UNAUTHORIZED; `That notification cannot be turned off` → VALIDATION_ERROR; `Failed to save your notification setting` → DATABASE_ERROR | none | Signed in; writes the caller's own row |
| `startImpersonation` | `lib/auth/impersonation.ts:38` | `targetUserId: number` | `{ success: boolean; error?: string }` (non-standard shape) | `Not authenticated`; `Not authorized`; `User not found`; `Cannot impersonate yourself`; `Cannot impersonate another admin`; `User is deactivated` | `/` | The REAL signed-in user (ignoring any current impersonation) must be a site admin. Sets an httpOnly cookie `impersonate` (signed, 1 hour, `sameSite: lax`) |
| `stopImpersonation` | `impersonation.ts:111` | none | `void` | none returned (throws only) | `/` | none; deletes the `impersonate` cookie |
| `logout` | `lib/auth/logout.ts:6` | none | `void` | none | `/` | none; overwrites the httpOnly `token` cookie with an empty value and `maxAge: 0` |

Non-action HTTP endpoints the browser uses: `GET /api/me` (current user JSON or `null`; SWR key, `hooks/useCurrentUser.ts`), `GET /api/feature-flags/{name}` (JSON boolean; `hooks/useFeatureFlag.ts`; the navbar asks for `personal-props`), `POST /api/unsubscribe?t=…` (5.3.12), and Sentry's feedback transport (tunnelled through `/monitoring`).

### 5.5 Optimistic updates and local state after mutation

There is no `useOptimistic` anywhere. The patterns in use:

**Optimistic / held values**

| Where | Pattern |
|---|---|
| `app/account/notification-settings.tsx:101-125` | Fully optimistic. Local `values` state is flipped before the request; on failure it is put back and a toast is shown. On success nothing else happens: no refresh, no refetch — local state is the source of truth until the page reloads |
| `components/setting-toggle/setting-toggle.tsx:83-99` (`useSettingSave`), used by all feature-flag toggles | The asked-for value is shown while the save and the following `router.refresh()` run; it is dropped when the server prop equals it or when the save callback returns `false` |
| `app/admin/suggested-props/suggested-props-review.tsx:213-221` | The "Create a prop now?" dialog opens as soon as `Accept` is clicked, without waiting for (or checking) the action's result |
| Forecast entry (`open-props.tsx:192`, `prop-sheet.tsx:253`, `use-choice-forecast-entry.ts:66`) | Not optimistic, but purely local until `Save`: the edited value lives in component state; "dirty" is derived by comparing it with the server prop |

**`router.refresh()` after a mutation**

| File:line | After |
|---|---|
| `app/competitions/[competitionId]/props/open/open-props-page.tsx:40` | any forecast save on the competition's open list (`onSaved`) |
| `app/props/personal-props-page.tsx:35` | any forecast save on the personal list |
| `components/prop-sheet/prop-sheet.tsx:263`, `:267`, `:273` | binary create / update, choice save on the prop page |
| `components/prop-sheet/prop-sheet.tsx:666`, `:676` | Edit dialog / Resolution dialog closing for ANY reason, including Cancel |
| `components/open-props/open-props.tsx:358` | Edit dialog closing from a list row, for any reason |
| `components/dialogs/prop-edit-dialog.tsx:89` | successful edit (in addition to the parent's refresh on close) |
| `components/dialogs/resolution-dialog.tsx:77` | successful resolve / unresolve (in addition to the parent's) |
| `components/members/invite-member-dialog.tsx:92` | member added |
| `components/members/members-sheet.tsx:150` | member removed / role changed |
| `app/admin/competitions/competition-row.tsx:73` | competition deleted |
| `app/admin/feature-flags/feature-widget.tsx:236` | any feature-flag change (`onChange`) |
| `app/admin/users/user-actions-cell.tsx:63`, `app/admin/users/[userId]/user-detail-card.tsx:221` | impersonation started (after `router.push("/")`) |
| `components/status-indicators/impersonation-indicator.tsx:24` | impersonation stopped (after `router.push("/admin/users")`) |
| `app/admin/users/[userId]/email/send-email-form.tsx:71` | email queued (after `router.push("/admin/users")`) |

**Manual refetch callbacks (client-fetched data)**

| File:line | What is refetched | Trigger |
|---|---|---|
| `app/competitions/[competitionId]/members/members-panel.tsx:43-56` (`load`) | roster via `getCompetitionMembers` | on mount; passed as `onChange` to `MembersSheet` (after remove / role change) and as `onMemberChange` to the add dialog. The roster is client-fetched, so `router.refresh()` alone would not update it |
| `app/admin/suggested-props/suggested-props-review.tsx:162-166` | whole suggestions list via `getSuggestedProps` | after every successful `setSuggestedPropStatus` |
| `components/members/invite-member-dialog.tsx:74-89` | eligible users via `getEligibleMembers` | every time the dialog opens |
| `app/admin/feature-flags/user-level-flags-container.tsx:159-176` | all users via `getUsers` | each time the add-override row mounts |
| `hooks/useLogout.ts:12` | `/api/me` via SWR `mutate()` | after `logout()` |

**Mutations that rely only on server-side revalidation (no client refresh)**: create competition, update competition, activate/deactivate user. A rebuilt SPA must refetch the admin competitions list and the users list explicitly after these.

**Redirect-after-success**: new prop → `/competitions/{id}` or `/props`; announcement (real send) → `/admin`; one-to-one email → `/admin/users`; impersonate → `/`; stop impersonating → `/admin/users`; logout → `/login`; accept-then-create → `/competitions/{id}/props/new?from={suggestionId}`.

**State that re-seeds from server data**: choice forecast values (on new `prop.options` identity); dialogs for edit/resolve (mounted only while open). **State that does NOT re-seed**: the binary forecast `local` value in list rows and on the prop page is initialised once from `prop.user_forecast`; a refresh that delivers a different server value leaves the old local value in place and the row reads as dirty.

#### Surprises in forms and actions

1. **Activate/deactivate swallows the real error and misuses a server-only helper.** `app/admin/users/user-actions-cell.tsx:90` and `app/admin/users/[userId]/user-detail-card.tsx:190` pass the result to `handleServerActionResult` (`lib/server-action-helpers.ts:8-33`), which calls `redirect("/login")` for `UNAUTHORIZED` and throws otherwise. Both are inside a `try`, so every failure — including a thrown redirect — ends in the fixed toast `Failed to update user status`. The server's specific message never reaches the admin.
2. **Suggestion decisions fail silently.** `setSuggestedPropStatus` is called with `showToast: false` and its `error` is never rendered (`app/admin/suggested-props/suggested-props-review.tsx:159-166`, `:188`). On failure the buttons just re-enable. Worse, `decide` opens "Create a prop now?" before the result is known (`:213-221`), so the dialog can offer to create a prop from a suggestion whose acceptance was refused.
3. **"Category · optional" is not optional for public competitions.** The form marks it optional and the schema allows `null` (`components/forms/new-prop-form.tsx:46`, `:278`), but the server refuses with `Category is required for public competition props` (`lib/core/props.ts:700-711`). Because no caller reads `validationErrors` (5.1.2), the user only sees `Please fix the validation errors` with no field named. The same generic message hides every other server-side field error from `createProp`.
4. **Claim length limits disagree across three forms.** Suggest: 8–500 after trim (`lib/suggested-prop.ts:9-10`). New prop: 8–300, untrimmed (`new-prop-form.tsx:30-38`). Edit dialog: ≥ 8 after trim and no maximum at all — the `n/300` counter only turns red (`components/dialogs/prop-edit-dialog.tsx:57`, `:117`). Server (`createProp`, `updateProp`): ≥ 8 after trim, no maximum. So an accepted suggestion of 301–500 characters seeded through `?from=` cannot be submitted until it is shortened, a claim of eight spaces passes the new-prop form and is refused by the server, and the edit dialog will save a 5,000-character claim. Notes: 500 (suggest) vs 1000 (new prop) vs unlimited (edit).
5. **Forecast deadline checks differ between client and server.** The client locks entry using the prop's own deadline for private competitions and personal props (`lib/prop-status.ts:105-109`), but `createForecast`, `updateForecast` and `saveChoiceForecast` compare only `competition_forecasts_close_date` (`lib/db_actions/forecasts.ts:143-153`, `:246-256`, `:358-368`). By the action code alone, a per-prop deadline is not enforced server-side (a database trigger or view may cover it; not inspected). A SPA rebuild should not assume the API rejects late forecasts on by-prop competitions.
6. **Announcement send errors appear behind the modal.** A failed real send calls `setError`, which renders the Refusal in the page form, while the confirm dialog stays open on top (`app/admin/announcements/announcement-form.tsx:125-128`, `:236`, `:256-293`). The admin sees the button go back to `Send` with no visible message until they cancel the dialog.
7. **Role checks are inconsistent for site admins on private competitions.** `addCompetitionMemberById` and `getEligibleMembers` admit a site admin (`lib/db_actions/competition-members.ts:524`, `:439`); `removeCompetitionMember` and `updateMemberRole` admit only a member with role `admin` (`:183`, `:291`). Separately, `updateProp` performs no role check of its own and returns success even when row-level security filtered the write to zero rows (`lib/db_actions/props.ts:182-194`), so an unauthorised edit toasts `Prop updated!`.
8. **`updateProp`, `resolveProp` and `unresolveProp` revalidate nothing** (`lib/db_actions/props.ts:68-133`, `:135-205`; `lib/core/props.ts:335-554`). The UI compensates with `router.refresh()`, sometimes twice (dialog success handler plus parent `onClose`: `resolution-dialog.tsx:77` + `prop-sheet.tsx:676`), and also refreshes when a dialog is merely cancelled (`prop-sheet.tsx:664-667`, `open-props.tsx:356-359`).
9. **Three percent-entry behaviours.** `PercentField` clamps out-of-range input to 0–100 (`components/prop-sheet/entry.tsx:292`), while the prop page's large figure discards anything outside 0–100 (`components/prop-sheet/prop-sheet.tsx:289`). And in `PercentField`, `Escape` calls `setDraft(null)` then `blur()` in the same handler (`entry.tsx:296-299`); the blur handler still sees the typed draft, so by reading the code Escape appears to commit rather than revert (not runtime-verified).
10. **Edit dialog is two non-atomic calls with two toasts.** `updateProp` then `updatePropOptions` (`prop-edit-dialog.tsx:69-87`); if the second fails the claim is already saved, the dialog stays open showing the options error, and with a one-toast limit the first success toast is replaced.
11. **Errors are shown twice in most forms, once in others, differently worded in a third group.** `useServerAction` forms toast `Error` AND render "That didn't save". Forecast saves, member add/remove/role toast only (the add-member dialog has no inline error, `invite-member-dialog.tsx`). Notification settings toast with the title `That didn't save` instead of `Error` (`app/account/notification-settings.tsx:119-123`). Suggest/announcement/email forms show inline only, no toast.
12. **Success-toast copy is inconsistent.** `Competition Created!`, `Prop created`, `Prop updated!`, `Forecast recorded`, `Forecast saved!`, `Member added successfully`, `Member removed` — mixed capitalisation and punctuation, all under the generic title `Success` (see 5.1.5). Dialog titles likewise mix `Add Member` / `Impersonate User?` (title case) with `Edit proposition` / `Remove member` (sentence case), and the impersonation dialog says `"Stop Impersonating"` while the banner button reads `Stop impersonating` (`user-actions-cell.tsx:166` vs `impersonation-indicator.tsx:49`).
13. **Controls that stay live while a request is pending.** New-prop inputs and its `Cancel` link (only `aria-disabled`, `new-prop-form.tsx:365`); gauge and percent fields during a forecast save (`open-props.tsx:293-308`); suggest-form textareas; the admin competition row menu during a delete (`competition-row.tsx:126-132`). Logout has no pending state or error handling at all (`hooks/useLogout.ts:9-16`).
14. **Programmatic `setValue` does not re-validate.** Dates, kind, options, category and the visibility radios are written with `form.setValue(name, value)` and no `shouldValidate` (`create-edit-competition-form.tsx:135`, `:177-179`; `new-prop-form.tsx:161-167`, `:250-255`, `:284-288`, `:309`, `:324-326`), so after a failed submit their error messages remain until the next submit even once fixed; only the registered text inputs clear as you type.
15. **Date-time picker quirk.** Typing an hour or minute before choosing a day creates "today at 12:00 UTC" and throws away the typed number (`components/ui/date-time-picker.tsx:50-56`). The competition form's dates have no time control at all and no way to clear a chosen date.
16. **Option labels are sent untrimmed** by the new-prop form (`new-prop-form.tsx:188-190`) and trimmed by the server (`lib/core/props.ts`, `trimmedOptions`); the edit dialog trims client-side. Duplicate detection is case-sensitive in both places.
17. **Competition name validation is client-only and unbranded.** `z.string().min(8).max(1000)` with Zod's default messages (`components/forms/competition-form-schema.ts:5`); `createCompetition` / `updateCompetition` validate only date order. `is_private` is sent on update and silently dropped by the server (`lib/db_actions/competitions.ts:143-145`).
18. **`getUsers` failure leaves the add-override select stuck** on `Loading forecasters…` with a fixed toast `Failed to load users`, discarding the server's message (`app/admin/feature-flags/user-level-flags-container.tsx:161-172`, `:197-199`). `getWritableCompetitions` failure is entirely silent (`suggested-props-review.tsx:174-177`).
19. **`startImpersonation` and `stopImpersonation` do not follow the result contract** (`lib/auth/impersonation.ts:40`, `:111`): no `data`, no `code`, and `stopImpersonation` returns nothing, so its only failure signal is a throw, shown as `Failed to stop impersonation. Please try again.`
20. **Remove-member confirm closes even on failure** (`components/members/members-sheet.tsx:241-247`), unlike the delete-competition confirm, which deliberately stays open to show the refusal (`competition-row.tsx:195-200`).

---

## 6. Dates and time zones

All paths are relative to the repo root. "Server" means a React Server Component or a server action in the current Next.js app; "client" means a `"use client"` component.

### 6.1 The rule, as written

`CLAUDE.md` ("Dates & Timezones"), quoted exactly:

> All dates render in the **browser's** timezone. `getBrowserTimezone()` (`hooks/getBrowserTimezone.ts`) reads `Intl.DateTimeFormat().resolvedOptions().timeZone`; `lib/time-utils.ts` (`formatDate` / `formatDateTime`) does the formatting and defaults to `UTC` when no timezone is passed. Prefer the `LocalDate` component (`components/local-date.tsx`) over calling the formatters directly.
>
> - **`LocalDate` needs `suppressHydrationWarning`** — the server renders UTC and the client re-renders in local time, so the markup legitimately differs on first paint. Don't "fix" the mismatch by removing it.
> - **There is deliberately no per-user timezone preference.** A DB-backed version (a `timezone` column on `users`, a settings UI, a timezone-constants file) was designed and rejected in favor of browser detection, which shipped in #109. Don't re-propose it — there is no `timezone` column, no migration, and no `useUserTimezone` hook.

So: there is deliberately no per-user timezone preference. The zone is whatever the browser reports, read fresh on every render, never stored.

The rule is true for *displayed* dates that go through `LocalDate`/`formatDate`/`formatDateTime`. It is **not** true for date *entry* (both pickers work in UTC and say so) nor for the admin Stats charts (UTC on purpose). See 6.5 and 6.6.

### 6.2 The three building blocks, exactly

#### `getBrowserTimezone` — `hooks/getBrowserTimezone.ts` (12 lines, whole file)

```ts
"use client";

const DEFAULT_TIMEZONE = "UTC";

export function getBrowserTimezone(): string {
  if (typeof window === "undefined") return DEFAULT_TIMEZONE;
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone;
  } catch {
    return DEFAULT_TIMEZONE;
  }
}
```

- Despite living in `hooks/` it is a plain function, not a hook: no state, no effect, no memo. It is called during render.
- On the server (`typeof window === "undefined"`) it returns the literal `"UTC"`.
- In the browser it returns the IANA zone name (e.g. `"America/New_York"`); if `Intl` throws it returns `"UTC"`.

#### `formatDate` / `formatDateTime` — `lib/time-utils.ts` (50 lines, whole file)

```ts
const DEFAULT_TIMEZONE = "UTC";

export function formatDate(date: Date, timezone: string = DEFAULT_TIMEZONE): string {
  return new Intl.DateTimeFormat(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: timezone,
  }).format(date);
}

export function formatDateTime(date: Date, timezone: string = DEFAULT_TIMEZONE): string {
  const dateStr = new Intl.DateTimeFormat(undefined, {
    month: "short", day: "numeric", year: "numeric", timeZone: timezone,
  }).format(date);

  const timeStr = new Intl.DateTimeFormat(undefined, {
    hour: "2-digit", minute: "2-digit", hour12: false, timeZone: timezone,
  }).format(date);

  // Get the timezone abbreviation (e.g., EST, PST, UTC)
  const tzAbbr = new Intl.DateTimeFormat(undefined, {
    timeZoneName: "short", timeZone: timezone,
  })
    .formatToParts(date)
    .find((part) => part.type === "timeZoneName")?.value ?? timezone;

  return `${dateStr} at ${timeStr} ${tzAbbr}`;
}
```

| Property | Value |
|---|---|
| Locale | `undefined` — the runtime's default locale (the browser's in the browser, the Node process's on the server). There is no app-level locale. |
| Date part | `month: "short"`, `day: "numeric"`, `year: "numeric"` → in `en-US`: `Sep 2, 2026` |
| Time part | `hour: "2-digit"`, `minute: "2-digit"`, `hour12: false` → 24-hour, `14:30`, `00:05` |
| Zone label | The `timeZoneName: "short"` part from `formatToParts`; falls back to the raw `timezone` string if no such part. It is whatever the engine prints: `EDT`, `UTC`, or an offset such as `GMT+5:30` where the locale has no abbreviation |
| Shape of `formatDateTime` | `` `${dateStr} at ${timeStr} ${tzAbbr}` `` — the word "at" is a hard-coded English literal even though the date and time are locale-formatted |
| Default zone | `"UTC"` when the second argument is omitted |

Verified outputs (Node, `en-US`), for `2026-09-02T00:05:00Z`: `formatDate` → `Sep 2, 2026`; `formatDateTime` → `Sep 2, 2026 at 00:05 UTC`; with `"America/New_York"` → `Sep 1, 2026 at 20:05 EDT`. For `2026-09-02T18:30:00Z` with `"Asia/Kolkata"` → `Sep 3, 2026 at 00:00 GMT+5:30`.

Both take a real `Date`. Neither accepts a string; callers that might hold a string wrap it in `new Date(...)` first (see the table).

#### `LocalDate` — `components/local-date.tsx` (20 lines, whole file)

```tsx
"use client";

import { formatDate, formatDateTime } from "@/lib/time-utils";
import { getBrowserTimezone } from "@/hooks/getBrowserTimezone";

interface LocalDateProps {
  date: Date;
  includeTime?: boolean;
}

export function LocalDate({ date, includeTime = false }: LocalDateProps) {
  const timezone = getBrowserTimezone();
  return (
    <span suppressHydrationWarning>
      {includeTime
        ? formatDateTime(date, timezone)
        : formatDate(date, timezone)}
    </span>
  );
}
```

| Aspect | Detail |
|---|---|
| Props | `date: Date` (required); `includeTime?: boolean` (default `false`) |
| Markup | One bare `<span>` with no class, no `<time>` element, no `dateTime`/`title` attribute. Its only child is the formatted string |
| `suppressHydrationWarning` | On the `<span>`. Required because the text differs between server HTML and first client render |
| Styling | None of its own; it inherits from wherever it is placed (e.g. `.hxp .dateline.mono.num`) |

### 6.3 The hydration rule, and what it means for an SPA

What happens today:

1. The server renders `LocalDate`. `getBrowserTimezone()` returns `"UTC"`, and `Intl` uses the **server's** default locale. HTML ships with e.g. `Sep 2, 2026`.
2. The browser hydrates. `getBrowserTimezone()` now returns the real zone and `Intl` uses the **browser's** locale, so the same instant may print `Sep 1, 2026` (or `1 Sept 2026` in `en-GB`). React would report a text mismatch; `suppressHydrationWarning` silences it and React keeps the client text.
3. Net effect: a reader west of UTC can see a date flip by a day a moment after first paint.

`suppressHydrationWarning` only covers an element's own text and attributes. Two other call sites lean on it the same way:

- `app/admin/competitions/competition-row.tsx:105,114` — `<span className="cell due" title={schedule} suppressHydrationWarning>`: the `title` attribute is built with `formatDateTime(..., getBrowserTimezone())`. The comment at `:103-104` says: "suppressHydrationWarning: the title is written in the browser's timezone, so the server's UTC markup legitimately differs."
- `components/prop-sheet/prop-sheet.tsx:361` — `<span className="left" suppressHydrationWarning>` around the "N days left" text, which is computed from `Date.now()` during render.

What the code implies for a client-only SPA (no redesign, just the consequence of removing the server render):

- There is no server pass, so there is no UTC first paint, no flip and nothing to suppress. `getBrowserTimezone()` always takes its browser branch; the `typeof window === "undefined"` branch and every `suppressHydrationWarning` listed here become dead but harmless.
- `formatDate`/`formatDateTime` keep their `"UTC"` default; only code that forgets to pass the zone would print UTC.
- Today `Date` objects cross the server→client boundary intact (React's RSC serialisation preserves `Date`). Over a JSON API they arrive as ISO strings. The code is only partly defensive about that: some sites wrap in `new Date(...)` (`prop-sheet.tsx:314,370`, `user-detail-card.tsx:294-301`, `competition-view/sheet.tsx:359`, `build-view-data.ts:84`, `prop-status.ts:137`, `build-prop-views.ts:56`, `calibration/page.tsx:31`), others call `Date` methods or pass the value straight to `LocalDate`/`formatDateTime` (`competition-row.tsx:85-89,107,116`, `competitions-list.tsx:133,213,222`, `suggested-props-review.tsx:243,300`, `stats-sheet.tsx:319`, `bar-chart.tsx:56`, `competition-status.ts:36-40` which compares with `<`). An SPA must parse every date field to a `Date` at the API boundary for these to keep working.
- "Now" is currently fixed once on the server and passed down in three places (see 6.4, "server now"). In an SPA "now" is the browser clock at render time.

### 6.4 Every place a date or time is displayed or computed

Scope: `app/`, `components/`, `hooks/` (tests, stories and fixtures excluded; they are listed at the end). "Zone" is one of: **browser** (via `getBrowserTimezone`), **UTC (deliberate)**, **server now** (a `new Date()` taken during a server render), **client now** (taken in the browser), **n/a** (pure instant arithmetic, zone-free).

#### Displayed dates

| File:line | What date | How formatted | Zone | Notes |
|---|---|---|---|---|
| `components/prop-sheet/prop-sheet.tsx:359` | A prop's forecast deadline (`prop.prop_forecasts_due_date`, wrapped `new Date(...)` at `:313-315`) | `<LocalDate date={due} />` → `formatDate`; prints `—` when null. Preceded by the literal "Forecasts due " | browser | Date only; the time of day of the deadline is never shown to a forecaster on this page |
| `components/prop-sheet/prop-sheet.tsx:360-365` | Time left to that deadline | `timeLeft(due)` (`:199-206`): `Math.ceil((due − Date.now()) / 86_400_000)`; `null` if `< 0` or `> 30`; `0` → `due today`; `1` → `1 day left`; else `N days left`. Rendered as ` · {left}` | client now; n/a | **No LocalDate.** Only when status is `open` (`:316`). Wrapped in `<span className="left" suppressHydrationWarning>`. `Math.ceil` |
| `components/prop-sheet/prop-sheet.tsx:367-372` | A prop's resolution due date (`prop.prop_resolution_due_date`) | `Resolves <LocalDate date={new Date(...)} />` | browser | Rendered only if non-null |
| `components/competitions-list/competitions-list.tsx:213` | A public season's `forecasts_close_date` | `<LocalDate>` (date only). Private seasons print the literal `Per-prop`; null prints `—` | browser | Column head "Forecasts due" |
| `components/competitions-list/competitions-list.tsx:214` | Time left to forecast | `timeLeft(due, now)` (`:131-138`): `Math.ceil`; `null` if `< 0` or `> 30`; `0` → `Due today`; `1` → `1 day left`; else `N days left` | server now | **No LocalDate.** `now` defaults to `new Date()` in the props (`:151`); the component has no `"use client"`, so it is evaluated on the server and the text is baked into the HTML. Note the capital in `Due today` here vs `due today` on the prop sheet |
| `components/competitions-list/competitions-list.tsx:222` | A season's `end_date` | `<LocalDate>`; null → `—` | browser | Column head "Ends" |
| `app/admin/competitions/competition-row.tsx:107` | `forecasts_close_date` | `<LocalDate>`; private → `Per-prop`; else `—` | browser | |
| `app/admin/competitions/competition-row.tsx:116` | `end_date` | `<LocalDate>`; null → `—` | browser | |
| `app/admin/competitions/competition-row.tsx:82-92` → `title` at `:105,114` | All three season dates, to the minute | `formatDateTime(date, timezone)` joined with `\n` as `Forecasts open: …`, `Forecasts close: …`, `Ends: …`; fallback string `Private competition with per-prop deadlines` | browser | **No LocalDate** (direct formatter call, zone passed). A native `title` tooltip on both date cells; `suppressHydrationWarning` on the cells |
| `app/admin/suggested-props/suggested-props-review.tsx:243` | A suggestion's `created_at` | `Suggested by {name} · <LocalDate>` | browser | |
| `app/admin/suggested-props/suggested-props-review.tsx:300` | A suggestion's `decided_at` | `{status} by {name} · <LocalDate>` | browser | Only when decided |
| `app/admin/stats/stats-sheet.tsx:319` | `stats.asOf` (the server's `now` when the stats were computed, `lib/admin-stats.ts:315`) | `As of <LocalDate date={stats.asOf} includeTime />` → `formatDateTime` | browser | The only `includeTime` use of `LocalDate` in the app |
| `app/admin/users/[userId]/user-detail-card.tsx:294` | User `created_at` | `formatDate(new Date(user.created_at), timezone)` | browser | **No LocalDate**, direct call with `getBrowserTimezone()` (`:179`). No `suppressHydrationWarning` on the enclosing element, so in the current app this *can* raise a hydration mismatch for an admin outside UTC |
| `app/admin/users/[userId]/user-detail-card.tsx:297` | User `updated_at` | `formatDate(new Date(...), timezone)` | browser | Same as above |
| `app/admin/users/[userId]/user-detail-card.tsx:301` | User `deactivated_at` | `formatDateTime(new Date(...), timezone)` | browser | Same; only for a deactivated user |
| `app/admin/stats/active-users-chart.tsx:11-24, 43-44, 53-54, 62-63` | Start of each day / week / month bucket on the active-users chart | Module-level `Intl.DateTimeFormat("en-US", …, timeZone: "UTC")`: `dayFmt` `{month:"short", day:"numeric"}` (`Sep 2`); `monthFmt` `{month:"short"}` (`Sep`); `monthYearFmt` `{month:"short", year:"numeric"}` (`Sep 2026`). Weekly readout is `` `Week of ${dayFmt.format(d)}` `` | UTC (deliberate) | **No LocalDate; locale pinned to `en-US`.** Buckets are UTC days/weeks/months computed in SQL, so local formatting would mislabel them. The page says so in words: captions "…that UTC day.", "Monday to Sunday, UTC.", "each calendar month, UTC." |
| `app/admin/stats/stats-sheet.tsx:214-222, 349, 359` | Bucket starts for "Sign-ups by month" and "People forecasting, by week" | `monthFmt` `{month:"short"}` and `weekFmt` `{month:"short", day:"numeric"}`, both `"en-US"`, `timeZone: "UTC"` | UTC (deliberate) | **No LocalDate.** Section asides read `Last 12, UTC`, `UTC days`; the "Today" figure's note is `so far, UTC` (`:289`) |
| `app/admin/stats/bar-chart.tsx:56,75,87` | Bucket start | `p.start.toISOString()` | UTC | Used only as a React `key`, never shown |
| `app/admin/stats/bar-chart.tsx:58,72` | Bucket start | `label(p.start)` inside `aria-label` strings (`"Sep 2: 14"`) | UTC (deliberate) | Uses the caller's formatter above |
| `components/ui/date-picker.tsx:37` | The picked date on the trigger button | `formatInTimeZone(value, timeZone \|\| "UTC", "d MMM yyyy")` (`date-fns-tz`) → `2 Sep 2026` | UTC (deliberate) | **No LocalDate.** English month names (date-fns default locale). See 6.5 |
| `components/ui/date-time-picker.tsx:81` | The picked date-time on the trigger button | `formatInTimeZone(value, timeZone, "d MMM yyyy 'at' HH:mm") + " UTC"` → `2 Sep 2026 at 12:00 UTC` | UTC (deliberate) | **No LocalDate.** The `" UTC"` suffix is a string literal, not derived from the `timeZone` prop |
| `components/ui/date-time-picker.tsx:28-31, 101-118` | Hour and minute fields | `value.getUTCHours()` / `getUTCMinutes()`, zero-padded to 2; label `Time · UTC`; `aria-label`s `Hour, UTC` / `Minute, UTC` | UTC (deliberate) | |
| `components/ui/calendar.tsx:39-40` | Month names in the month dropdown | `date.toLocaleString("default", { month: "short" })` | browser locale / zone | Only used when `captionLayout` is a dropdown; both pickers use the default `"label"` caption, so this formatter is not reached today |
| `components/ui/calendar.tsx:193` | Each day cell | `data-day={day.date.toLocaleDateString()}` | browser locale | A data attribute, not visible text |
| `components/competition-view/sheet.tsx:364-379` (`DueLabel`), used at `competition-overview.tsx:265` | Days until each owed prop's deadline | `daysUntil` (`:357-362`): `Math.floor((new Date(deadline) − now) / 86_400_000)`. `null` → `no deadline`; `≤ 0` → `due today` (class `due soon`); `1` → `1 day`; else `N days`; class `due soon` when `≤ 7` | server now | **No LocalDate.** `Math.floor` ("two hours out is 'today', not '1 day'"). The docstring: "Deliberately coarse: the page only needs 'is this urgent', and an exact clock would be wrong anyway once the server-rendered string meets the browser's timezone." No absolute deadline date is shown on the overview |
| `components/competition-view/competition-overview.tsx:132, 239-246` | Days until the soonest owed prop | `daysUntil(owed[0].deadline, now)`; printed as ` · next due today` or ` · next in Nd`; class `due soon` when `≤ 7` | server now | **No LocalDate** |
| `components/competition-view/sheet.tsx:545-547` (`ScoreLine`) | Same figure, optional `nextDue` prop | ` · next due today` / ` · next due in Nd` | server now | The only caller (`competition-overview.tsx:180`) does not pass `nextDue`, so this branch never renders |
| `app/props/suggest/suggest-prop-form.tsx:137`, `components/forms/new-prop-form.tsx:273` | — | Placeholder text: `Settled on the closing price reported by Coinbase at 00:00 UTC on 1 January.` | n/a | Static copy, not a date |

Pages that show **no** dates at all, despite dealing in deadlines: the signed-out landing page (`components/signed-out-landing.tsx` — no `Date` anywhere in the file), the dashboard (`components/dashboard/dashboard-view.tsx`), the open-props list (`components/open-props/open-props.tsx`), the awaiting/resolved lists (`components/prop-list/layout-axis.tsx`), standings, forecast stats, user scores, calibration (dates are filtered on but never printed), members, account, help, login.

#### Computed dates and clocks (not printed as dates)

| File:line | What | How | Zone | Notes |
|---|---|---|---|---|
| `app/competitions/[competitionId]/page.tsx:50,57,73` | "now" for the competition overview | `const now = new Date()` on the server; passed to `buildViewData` and as the `now` prop of `CompetitionOverview` | server now | Comment: "One `now` for the whole render, so the markup and the deadline arithmetic agree." `CompetitionOverview` has no `"use client"`, so `now` never actually crosses to the browser |
| `components/competition-view/build-view-data.ts:63-64, 81-85, 104-109` | Which props are open; sort owed props by deadline; the season's status | `isOpenInCompetition(p, isPrivate, now)`; `new Date(a.deadline).getTime() − new Date(b.deadline).getTime()` (null deadlines last); `getCompetitionStatus(open, close, end, now)` | server now; n/a | |
| `components/dashboard/riso-dashboard.tsx:54,23,37` | "now" for the dashboard | `const now = new Date()` on the server; filters out `upcoming` seasons and feeds `buildStanding` | server now | Comment: "One clock for the whole render, so two seasons can't disagree about now." |
| `components/dashboard/build-standing.ts:42-61` | A season's phase | `getCompetitionStatusFromObject(competition, now)` mapped through `PHASE_OF` | server now | |
| `app/competitions/[competitionId]/props/open/page.tsx:33-35` | Which props are open | `const now = new Date()`; `isOpenInCompetition(p, competition.is_private, now)` | server now | |
| `app/competitions/[competitionId]/props/prop-list-page.tsx:35` | Which props are awaiting a result | `awaitingResult(props, isPrivate, new Date())` → `components/prop-list/build-prop-views.ts:49-57`: `new Date(d) <= now && p.resolution_id === null` | server now | |
| `app/competitions/page.tsx:21,26` | Season status for the competitions list; hides `upcoming` from non-admins | `getCompetitionStatusFromObject(c)` with no clock → `new Date()` default (`lib/competition-status.ts:113`) | server now | Called once per competition, each with its own `new Date()` |
| `app/competitions/[competitionId]/access.ts:64-68` | Season status for the access gate | `getCompetitionStatus(open, close, end)` → default `new Date()` | server now | |
| `components/navbar/navbar.tsx:69` | Hides `upcoming` seasons from non-admins in the nav menu | `getCompetitionStatusFromObject(comp)` → default `new Date()` | client now | Client component, inside an effect |
| `app/admin/competitions/competition-row.tsx:77` | The row's status stamp | `getCompetitionStatusFromObject(competition)` → default `new Date()` | server now, then client now | Client component: evaluated on the server for the HTML and again in the browser on hydration |
| `app/props/[propId]/page.tsx:67`, `app/competitions/[competitionId]/props/[propId]/page.tsx:58` | `canForecast` for the prop sheet | `getPropStatusFromProp(prop) === "open"` → `lib/prop-status.ts:52` default `new Date()`; `closeDate.getTime() − currentDate.getTime() <= 0` → `unresolved` | server now | |
| `components/prop-sheet/prop-sheet.tsx:250` | The sheet's own status label | `getPropStatusFromProp(prop)` → default `new Date()` | server now, then client now | Client component |
| `components/open-props/open-props.tsx:197`, `components/open-props/tabs.ts:89` | Whether a row is still settable; which tab a prop falls in | `getPropStatusFromProp(prop)` → default `new Date()` | client now (and server now on first render) | Comment at `open-props.tsx:194-196`: "a deadline can pass while the page is open" |
| `lib/competition-status.ts:21-45` | The status ladder | `currentDate < forecastsOpenDate` → `upcoming`; `< forecastsCloseDate` → `forecasts-open`; `< endDate` → `forecasts-closed`; else `ended`; any null date → `private` | n/a | Compares `Date` objects with `<` (so strings would compare lexically and wrongly) |
| `app/standalone/calibration/page.tsx:31` | A forecast's creation instant | `new Date(f.forecast_created_at).getTime()` → `createdAt: number` (ms) | n/a | Comment in the sheet (`calibration-sheet.tsx:23`): "Forecast creation time as a ms timestamp, serializable across the RSC boundary." |
| `app/standalone/calibration/calibration-sheet.tsx:38-43, 332-338, 287` | The period filter (`All time` / `Last 12 months` / `Last 90 days` / `Last 30 days`) | `PERIOD_MS` = `Infinity`, `365·24·60·60·1000`, `90·…`, `30·…`; on change `setCutoff(next === "all" ? -Infinity : Date.now() − PERIOD_MS[next])`; filter `f.createdAt >= cutoff` | client now; n/a | **Rolling windows from the click**, not calendar periods; "Last 12 months" is exactly 365 days. The cutoff is computed in the change handler and stored in state "so render stays pure" (`:266-268`) |
| `app/admin/suggested-props/review-queue.ts:64` | Sort decided suggestions newest first | `(b.decided_at?.getTime() ?? 0) − (a.decided_at?.getTime() ?? 0)` | n/a | |
| `components/forms/new-prop-form.tsx:51,55,59` | Form validation | `forecasts_due_date > new Date()`, `resolution_due_date > new Date()`, `resolution_due_date > forecasts_due_date` | client now | Messages: "The forecast deadline must be in the future", "The resolution date must be in the future", "It has to resolve after forecasting closes" |
| `components/forms/competition-form-schema.ts:44-69` | Form validation | `forecasts_open_date >= forecasts_close_date`, `forecasts_close_date >= end_date` are errors | n/a | No "must be in the future" check for seasons |
| `components/ui/date-time-picker.tsx:36-43, 52-53, 58-71` | Building the picked `Date` | `new Date(date)`, `setUTCHours`, `setUTCMinutes`, `new Date()` for "today" | UTC (deliberate) | See 6.5 |
| `app/api/health/route.ts:23` | Health endpoint timestamp | `new Date().toISOString()` | UTC | API, not UI |

Dates in stories and fixtures (pinned so screenshots are stable): `components/competition-view/fixtures.ts:4` `NOW = new Date("2026-09-02T12:00:00Z")`; `components/prop-list/fixtures.ts:3` and `components/prop-sheet/fixtures.ts:7` `day(n) = new Date(Date.UTC(2026, 8, 2) + n * 86_400_000)`.

#### Places that format dates WITHOUT `LocalDate` (summary)

| Where | What it does instead | Is the zone right? |
|---|---|---|
| `app/admin/users/[userId]/user-detail-card.tsx:294,297,301` | Calls `formatDate`/`formatDateTime` directly | Browser zone, but no `suppressHydrationWarning` |
| `app/admin/competitions/competition-row.tsx:85-89` | `formatDateTime` into a `title` attribute | Browser zone; suppressed on the element |
| `app/admin/stats/active-users-chart.tsx:11-24`, `app/admin/stats/stats-sheet.tsx:214-222` | Own `Intl.DateTimeFormat("en-US", { timeZone: "UTC" })` instances | UTC on purpose; locale pinned to `en-US` |
| `components/ui/date-picker.tsx:37`, `components/ui/date-time-picker.tsx:81` | `date-fns-tz` `formatInTimeZone` | UTC on purpose |
| `components/prop-sheet/prop-sheet.tsx:199-206` | "N days left" from `Date.now()` | Zone-free, client clock, `ceil` |
| `components/competitions-list/competitions-list.tsx:131-138` | "N days left" from a server `now` | Zone-free, server clock, `ceil` |
| `components/competition-view/sheet.tsx:357-379`, `competition-overview.tsx:239-246` | "N days" / "in Nd" from a server `now` | Zone-free, server clock, **`floor`** |

The three relative-time helpers disagree with each other: two `ceil`, one `floor`; two say `N days left`, one says `N days`; one capitalises `Due today`.

### 6.5 The date pickers, exactly

There are two, both built on the shadcn `Calendar` wrapper (`components/ui/calendar.tsx`) over `react-day-picker` 10.0.2, inside a Radix `Popover`. Both are `"use client"`.

| | `DatePicker` (`components/ui/date-picker.tsx`, default export) | `DateTimePicker` (`components/ui/date-time-picker.tsx`, named export) |
|---|---|---|
| Props | `value: Date \| undefined`, `onChange: (date: Date \| undefined) => void`, `timeZone?: string`, `placeholder = "No date set"`, `disabled = false` | `value`, `onChange` (same types), `timeZone = "UTC"`, `placeholder = "No date set"`. **No `disabled` prop** |
| Trigger | `<button type="button" className="picker" disabled={disabled}>` — the `.hxf .picker` field-on-a-rule | `<button type="button" className="picker">` |
| Trigger text, value set | `formatInTimeZone(value, timeZone \|\| "UTC", "d MMM yyyy")` → `2 Sep 2026` | `formatInTimeZone(value, timeZone, "d MMM yyyy 'at' HH:mm") + " UTC"` → `2 Sep 2026 at 12:00 UTC` |
| Trigger text, no value | `<span className="none">{placeholder}</span>` | same |
| Caret | `<span className="car" aria-hidden="true">▾</span>` | same |
| Popover | `<PopoverContent className="w-auto p-0" align="start">` (portalled; panel styled by `.riso-menu`) | same |
| Calendar | `<Calendar className="riso-cal" classNames={{ today: "riso-today" }} mode="single" selected={value} onSelect={…} autoFocus timeZone={timeZone} />` | same, `onSelect={handleDateSelect}` |
| Below the calendar | nothing | `<div className="riso-clock">`: `<span>Time · UTC</span>`, `<input type="number" min="0" max="23" value={hours} aria-label="Hour, UTC">`, `<span aria-hidden="true">:</span>`, `<input type="number" min="0" max="59" value={minutes} aria-label="Minute, UTC">` |
| On picking a day | `onChange(date); setOpen(false)` — the popover closes | `handleDateSelect` — the popover **stays open** so the time can be set; it closes only on Escape or an outside click |

**What the calendar shows, and in which zone.** Every caller passes `timeZone="UTC"`. With that prop, `react-day-picker` converts `selected`, "today" and the visible month into that zone (`node_modules/react-day-picker/dist/esm/DayPicker.js:35-86`), so the grid is a grid of **UTC calendar days**: the highlighted "today" (class `riso-today`, red and bold, never filled) is today's UTC date, and the inked cell is the UTC date of the value. The caption is month and year (`captionLayout="label"`), with previous/next arrows; `showOutsideDays` is `true`, so leading and trailing days of adjacent months show, faint.

**How the picked value becomes a `Date`.**

- `DatePicker`: the `Date` handed over by `react-day-picker` goes straight to `onChange`. With `timeZone="UTC"` that is the start of the picked day in UTC, i.e. `YYYY-MM-DDT00:00:00.000Z` (the library hands back its own `Date` subclass from `@date-fns/tz`; it behaves as a `Date`). So **a season's open, close and end are always UTC midnight**.
- `DateTimePicker.handleDateSelect` (`:33-47`): copies the picked day into `new Date(date)`; if a value already exists, `setUTCHours(value.getUTCHours(), value.getUTCMinutes(), 0, 0)` (keeps the time, zeroes seconds and ms); otherwise `setUTCHours(12, 0, 0, 0)` — **a fresh pick defaults to 12:00 UTC**. If the day is cleared (`date` undefined), `onChange(undefined)`.
- `DateTimePicker.handleTimeChange` (`:49-74`): if there is no value yet, it sets the value to **today at 12:00 UTC and discards what was typed**. Otherwise `parseInt(val, 10)`; `NaN` (an emptied field) is ignored; hours are accepted only in `0–23` and applied with `setUTCHours(n)`, minutes only in `0–59` with `setUTCMinutes(n)`. Out-of-range input is silently dropped, and because the inputs are controlled (`value={hours}`) the field snaps back.
- The hour/minute inputs initialise to `"12"` and `"00"` when no value is set (`:28-31`).

**Where "UTC" is printed deliberately.** The trigger suffix `" UTC"` (`date-time-picker.tsx:81`), the clock label `Time · UTC` (`:101`), and the two `aria-label`s (`:107,116`). `DatePicker` prints no zone at all, although its dates are UTC days.

**Constraints.** None on either calendar: no `disabled` matcher, no `startMonth`/`endMonth`, no `required`. Any past or future day can be picked. Because `mode="single"` is not `required`, clicking the already-selected day deselects it and `onSelect` receives `undefined` (callers cast with `d as Date` and store `undefined`). The only limits are on the clock inputs (`min`/`max` and the range checks above) and the Zod rules in the forms (6.4).

**Keyboard.** The trigger is a native button (Enter/Space opens; Radix moves focus into the popover and returns it on close; Escape closes). `autoFocus` is passed to the calendar, and `CalendarDayButton` focuses whichever day the library marks focused (`calendar.tsx:183-186`). Inside the grid the keys are `react-day-picker`'s own: arrows move by day/week, PageUp/PageDown by month, Home/End to the ends of the week, Enter/Space selects. The focused day is outlined `2px solid var(--riso-red-text)` (`globals.css:937-942`). The clock inputs are native number inputs: Tab reaches them, Up/Down step by one; their spinners are hidden by CSS (`globals.css:976-983`).

**Styling.** `.riso-cal` (`globals.css:877-946`) and `.riso-clock` (`:949-986`); see 7.6. The clock inputs are 16px on purpose ("or iOS zooms the page on focus and the calendar slides off-screen", `:965`).

**Which forms use them.**

| Form | File:line | Picker | Field label / hint | Bound to |
|---|---|---|---|---|
| Create / edit competition (public only; hidden when Private) | `components/forms/create-edit-competition-form.tsx:175-182` | `DatePicker`, `timeZone="UTC"`, `disabled={isLoading}` | "Forecasts open" / "When the season starts taking forecasts." | `forecasts_open_date` |
| same | `:191-198` | `DatePicker` | "Forecasts due" / "After this, no more forecasts and scoring begins." | `forecasts_close_date` |
| same | `:207-212` | `DatePicker` | "Season ends" / "When every prop should be settled and the result stands." | `end_date` |
| New prop (competition or personal) | `components/forms/new-prop-form.tsx:307-312` | `DateTimePicker`, `timeZone="UTC"`, `placeholder="When forecasts close"`, wrapped in `<div className="borrowed">` | "Forecasts due" / "After this, nobody can change their number." | `forecasts_due_date` |
| same | `:322-329` | `DateTimePicker`, `placeholder="When it settles"` | "Resolves" / "When the answer should be known." | `resolution_due_date` |

No other form has a date control. In particular the prop edit dialog (`components/dialogs/prop-edit-dialog.tsx`) cannot change a prop's dates.

Consequence worth stating plainly: **dates are entered in UTC and read back in the browser's zone.** An admin in New York who picks "2 Sep 2026" as the forecast close stores `2026-09-02T00:00Z`, and every reader in New York then sees `Sep 1, 2026` in the lists.

### 6.6 Libraries

| Package (`package.json`) | Installed | Actually imported? |
|---|---|---|
| `date-fns-tz` `^3.2.0` | 3.2.0 | **Yes, in exactly two files**, one function: `import { formatInTimeZone } from "date-fns-tz"` at `components/ui/date-picker.tsx:3` and `components/ui/date-time-picker.tsx:3`, for the trigger label only |
| `date-fns` `^4.4.0` | 4.4.0 | **Never imported directly** by app code (`grep 'from "date-fns"'` finds nothing). It is present as the peer dependency of `date-fns-tz` and a dependency of `react-day-picker` |
| `react-day-picker` `^10.0.2` | 10.0.2 | `components/ui/calendar.tsx:9` only. Brings `@date-fns/tz` 1.5.0, which does the calendar's own zone handling |
| `Intl.DateTimeFormat` (built in) | — | `lib/time-utils.ts`, `hooks/getBrowserTimezone.ts`, `app/admin/stats/active-users-chart.tsx`, `app/admin/stats/stats-sheet.tsx` |

Number formatting next to dates: the admin Stats page formats every count with `value.toLocaleString("en-US")` (`stats-sheet.tsx:225-298, 425-444`, `active-users-chart.tsx:112`) — pinned to `en-US`, unlike `formatDate`, which follows the browser locale.

### 6.7 Surprises

| # | What | Where |
|---|---|---|
| 1 | Entry is UTC, display is local: a season "due 2 Sep" (UTC midnight) reads `Sep 1` for anyone west of UTC, and nothing on the read side says so | `create-edit-competition-form.tsx:180,196,210` vs `competitions-list.tsx:213` |
| 2 | `DatePicker` prints no zone on its trigger even though the day is a UTC day; only `DateTimePicker` says "UTC" | `date-picker.tsx:37` |
| 3 | `DateTimePicker` appends a literal `" UTC"` and reads `getUTCHours()` regardless of its `timeZone` prop; passing any other zone would mislabel the value. `DatePicker` formats its label with `timeZone \|\| "UTC"` but hands the calendar the raw (possibly undefined) prop, so an omitted prop would show a local-zone grid under a UTC label. All five call sites pass `"UTC"`, so neither bug is reachable today | `date-time-picker.tsx:28-31,81`; `date-picker.tsx:37,57` |
| 4 | Typing into the hour or minute field before picking a day sets "today, 12:00 UTC" and throws the typed number away | `date-time-picker.tsx:50-56` |
| 5 | The prop sheet shows the forecast deadline as a date only; a prop due at 12:00 UTC gives no time of day to the forecaster | `prop-sheet.tsx:359` |
| 6 | Three near-identical "days left" helpers with different rounding and wording | `prop-sheet.tsx:199-206`, `competitions-list.tsx:131-138`, `competition-view/sheet.tsx:357-379` |
| 7 | `user-detail-card.tsx` formats browser-zone dates during render with no `suppressHydrationWarning` | `app/admin/users/[userId]/user-detail-card.tsx:294-301` |
| 8 | On the prop sheet the "days left" span itself is conditional on `Date.now()`; `suppressHydrationWarning` covers its text, not its presence | `prop-sheet.tsx:316,360-365` |
| 9 | The word "at" in `formatDateTime` is English while the date around it follows the browser locale | `lib/time-utils.ts:49` |
| 10 | "Last 12 months" on Calibration is a rolling 365 days measured from the moment the filter was changed, and is not recomputed afterwards | `calibration-sheet.tsx:38-43,332-338` |
| 11 | `getBrowserTimezone` sits in `hooks/` and carries `"use client"` but is not a hook | `hooks/getBrowserTimezone.ts:1-12` |

---

## 7. The design system as code

All paths are relative to the repo root. `globals.css` means `app/globals.css` (1,436 lines). Versions in the "installed" columns were read from `node_modules/*/package.json`.

### 7.1 Fonts

#### What `app/layout.tsx` loads

Four `next/font/google` faces are instantiated at module level (`app/layout.tsx:2,10-30`):

| Const | Import | Options (exact) | CSS variable | Line |
|---|---|---|---|---|
| `geistSans` | `Geist` | `{ subsets: ["latin"], variable: "--font-geist-sans" }` | `--font-geist-sans` | `:10-13` |
| `geistMono` | `Geist_Mono` | `{ subsets: ["latin"], variable: "--font-geist-mono" }` | `--font-geist-mono` | `:14-17` |
| `archivo` | `Archivo` | `{ subsets: ["latin"], display: "swap", variable: "--font-archivo" }` | `--font-archivo` | `:21-25` |
| `robotoMono` | `Roboto_Mono` | `{ subsets: ["latin"], display: "swap", variable: "--font-roboto-mono" }` | `--font-roboto-mono` | `:26-30` |

No `weight` is given for any of them, so all four load as variable fonts across their full weight range (the sheets use 400, 500, 600, 700 and 800). Geist has no explicit `display`. The comment above the print faces (`:19-20`): "The print faces. Loaded once here rather than per page, so the navbar can use them and the sheets stop instantiating their own copies."

Where the classes go (`app/layout.tsx:43-48`):

```tsx
<html
  lang="en"
  suppressHydrationWarning
  className={`${geistSans.variable} ${geistMono.variable} ${archivo.variable} ${robotoMono.variable}`}
>
  <body className="font-sans antialiased">
```

All four `.variable` classes are on `<html>`; they only *define* the custom properties. `<body>` gets Tailwind's `font-sans antialiased` (and again from `globals.css:176-178`, `@apply bg-background text-foreground font-sans antialiased`).

#### What `font-sans` and `font-mono` resolve to

From the `@theme` block (`globals.css:11-14`):

```css
--font-sans:
  var(--font-geist-sans), ui-sans-serif, system-ui, -apple-system, sans-serif;
--font-mono:
  var(--font-geist-mono), ui-monospace, "SF Mono", Menlo, monospace;
```

So the body's default face is **Geist**, not Archivo. Every sheet then overrides `font-family` on its own root, which is why most of the app reads in Archivo.

#### Where each face is actually referenced (`grep -- '--font-'`)

| Variable | Referenced in | Notes |
|---|---|---|
| `--font-geist-sans` | `globals.css:12` only | Via `font-sans`. Reaches whatever has no sheet: the navbar's dropdown and drawer text, banners' inherited base, dialog body text (`.riso-dialog` sets no family), toast descriptions, menu items, the `Button` primitive |
| `--font-geist-mono` | `globals.css:14` only | Via `font-mono`. **No element in `app/` or `components/` uses the `font-mono` utility**, so Geist Mono is loaded and never painted |
| `--font-archivo` | `globals.css:543` (`.hxf` inputs), `:1359` (`.hxf .picker`); `components/prop-list/sheet.tsx:18` (`.hxp` root); `components/competition-view/sheet.tsx` (`.hxc` root); `components/dashboard/dashboard-view.tsx` (`.hxd`); `components/standings/standings.tsx` (`.hxs`); `app/login/login-sheet.tsx:17` (`.hxl`); `components/open-props/open-props.tsx` (×1); `app/admin/users/ledger-css.ts` (×1); `components/stop-sheet/stop-sheet.tsx:21` (with a fallback, below) | Always written `var(--font-archivo), ui-sans-serif, system-ui, sans-serif` |
| `--font-roboto-mono` | `globals.css` ×25 (every `.riso-*` label, `.hxf` labels/counts/submit); every sheet string (`grep` counts: `competition-view/sheet.tsx` 12, `standings.tsx` 11, `stats-sheet.tsx` 8, `dashboard-view.tsx` 6, `layout-axis.tsx` 6, `prop-list/sheet.tsx` 5, `prop-sheet.tsx` 5, `forecast-progress/page.tsx` 5, `calibration-sheet.tsx` 5, and 1–4 each in the rest); `components/navbar/wordmark.tsx:24` as a Tailwind arbitrary value `font-[family-name:var(--font-roboto-mono)]` | Always written `var(--font-roboto-mono), ui-monospace, monospace` |

#### Fallbacks inside the sheets

| Sheet | Stack as written | Why |
|---|---|---|
| Normal sheets (`.hxp`, `.hxc`, `.hxd`, `.hxs`, `.hxl`, `.hxf`) | `var(--font-archivo), ui-sans-serif, system-ui, sans-serif` and `var(--font-roboto-mono), ui-monospace, monospace` | The variable is assumed to exist |
| `StopSheet` (`.hxstop`) | `font-family: var(--font-archivo, ui-sans-serif), system-ui, sans-serif;` (`components/stop-sheet/stop-sheet.tsx:21`) and `font-family: var(--font-roboto-mono, ui-monospace), monospace;` (`:85,118,126`) | `app/global-error.tsx` replaces the root layout and renders its own `<html><body>`, so neither the font variables nor `globals.css` are present. The fallback is inside the `var()` so an undefined variable does not invalidate the whole declaration. Docstring (`stop-sheet.tsx:6-9`): "Self-contained on purpose: `global-error` replaces the root layout, so this cannot assume the app's fonts or the `.hxp` sheets are on the page. Every token falls back to a literal, and the font stacks name their own fallbacks rather than relying on a `--font-*` variable existing." |
| `LoadingSheet` (`.hxload`) | Sets **no** `font-family` (it prints only blocks, no text) | — |
| Landing page (`.hx3`) | `var(--hx3-sans), ui-sans-serif, system-ui, sans-serif` and `var(--hx3-mono), ui-monospace, monospace` | `components/signed-out-landing.tsx:24-33` instantiates **its own second copies** of Archivo and Roboto Mono with `variable: "--hx3-sans"` / `"--hx3-mono"` and puts both classes on the `.hx3` root (`:678`). It does not use `--font-archivo` / `--font-roboto-mono` at all |

### 7.2 Tailwind

| Item | Fact |
|---|---|
| Version | `tailwindcss` `^4.3.5` (installed 4.3.5), a devDependency |
| PostCSS | `postcss.config.mjs` (whole file): `const config = { plugins: { "@tailwindcss/postcss": {} } }; export default config;` — `@tailwindcss/postcss` `^4.3.5`. `postcss` `^8.5.33` is pinned and also forced through `overrides` |
| Config file | **There is no `tailwind.config.*` file in the repo.** `components.json:7` still says `"config": "tailwind.config.ts"`; that path does not exist. Configuration is v4 CSS-first, entirely in `globals.css` |
| Animation plugin | `tailwindcss-animate` `^1.0.7`, loaded with `@plugin` (below). It supplies `animate-in`, `animate-out`, `fade-in-0`, `zoom-in-95`, `slide-in-from-top-2`, … used by the Radix wrappers |
| Class merging | `lib/utils.ts:4-6`: `export function cn(...inputs: ClassValue[]) { return twMerge(clsx(inputs)); }` (`clsx` `^2.1.1`, `tailwind-merge` `^3.7.1`), plus `class-variance-authority` `^0.7.1` in `button`, `toast`, `sheet`, `navigation-menu` |

The head of `globals.css`, quoted (`:1-51`):

```css
@import "tailwindcss";
@plugin "tailwindcss-animate";

@custom-variant dark (&:is(.dark *));

@theme {
  --radius-lg: var(--radius);
  --radius-md: calc(var(--radius) - 2px);
  --radius-sm: calc(var(--radius) - 4px);

  --font-sans:
    var(--font-geist-sans), ui-sans-serif, system-ui, -apple-system, sans-serif;
  --font-mono:
    var(--font-geist-mono), ui-monospace, "SF Mono", Menlo, monospace;

  --color-background: var(--background);
  --color-foreground: var(--foreground);
  --color-card: var(--card);
  --color-card-foreground: var(--card-foreground);
  --color-popover: var(--popover);
  --color-popover-foreground: var(--popover-foreground);
  --color-primary: var(--primary);
  --color-primary-foreground: var(--primary-foreground);
  --color-secondary: var(--secondary);
  --color-secondary-foreground: var(--secondary-foreground);
  --color-muted: var(--muted);
  --color-muted-foreground: var(--muted-foreground);
  --color-accent: var(--accent);
  --color-accent-foreground: var(--accent-foreground);
  --color-destructive: var(--destructive);
  --color-destructive-foreground: var(--destructive-foreground);
  --color-success: var(--success);
  --color-success-foreground: var(--success-foreground);
  --color-success-muted: var(--success-muted);
  --color-success-muted-foreground: var(--success-muted-foreground);
  --color-destructive-muted: var(--destructive-muted);
  --color-destructive-muted-foreground: var(--destructive-muted-foreground);
  --color-border: var(--border);
  --color-input: var(--input);
  --color-ring: var(--ring);
}
```

(Blank lines between colour groups removed here; the file has them.)

**How `dark:` is defined.** `@custom-variant dark (&:is(.dark *));` — a `dark:` utility applies to any element that is a **descendant** of an element with class `dark`. It is class-driven, not `prefers-color-scheme`-driven, and it does not match the `.dark` element itself (`<html>`), only what is inside it.

The rest of the file's structure:

| Lines | Block | Content |
|---|---|---|
| `53-69` | `@layer base` | v3 compatibility: `*, ::after, ::before, ::backdrop, ::file-selector-button { border-color: var(--color-gray-200, currentColor); }` |
| `71-169` | `@layer base` | shadcn tokens on `:root` and `.dark` (7.3) |
| `171-179` | `@layer base` | `* { @apply border-border; }` and `body { @apply bg-background text-foreground font-sans antialiased; }` |
| `190-205` | `@layer base` | The four riso inks on `:root` and `.dark` |
| `207-1436` | **unlayered** | Every `.riso-*` class and the whole `.hxf` vocabulary (7.6) |

Why unlayered matters (`globals.css:207-209`): "Deliberately unlayered: Tailwind's utilities live in @layer utilities and would otherwise beat these, leaving rounded corners and the indigo primary on the chrome. Scoped tightly so the escape hatch stays contained." In the cascade, unlayered rules beat any `@layer` rule regardless of specificity, so `.riso-icon-btn { border-radius: 0 }` wins over `rounded-md` on the same element.

### 7.3 Tokens

#### The four riso inks (`globals.css:190-205`)

| Token | Light (`:root`) | Dark (`.dark`) | What it is for |
|---|---|---|---|
| `--riso-paper` | `oklch(95.8% 0.012 62)` | `oklch(18.5% 0.014 45)` | The stock: every sheet's background, the navbar, dialogs, menus, toasts; also the knock-out text colour on an ink or red plate |
| `--riso-ink` | `oklch(21% 0.022 32)` | `oklch(93% 0.014 68)` | Text, rules, plates. Muted/faint/rule shades are always `color-mix(in oklab, var(--riso-ink) N%, transparent)` |
| `--riso-red` | `oklch(57% 0.165 22)` | `oklch(57% 0.165 22)` (unchanged) | The second ink as a flat fill: the offset plate behind `.riso-btn`, `.riso-banner.alarm`, `.submit` hover, failure rules, marks |
| `--riso-red-text` | `oklch(52% 0.16 22)` | `oklch(64% 0.17 24)` | The legible red: red *text*, focus outlines, and any fill that text is knocked out of (`.riso-stamp.open`). Comment `:195`: "prints darker than the drum, which is what clears AA at small sizes" |

Comment (`:184-188`): "Two inks on stock, one registration error, hard edges. … `--riso-red` does not change between editions: only the stock and the other plate do. Shifting it would put a third ink on the page."

The fixed set of ink percentages used across `globals.css` and the sheets:

| Percent of `--riso-ink` | Local alias | Used for |
|---|---|---|
| 70% | `--ink-muted` | Secondary text, descriptions, labels |
| 62% | (none; `.riso-kicker`, `.riso-quiet`) | Nav links, a secondary line in a menu |
| 55% | `.riso-scrim` | Dialog/drawer overlay |
| 50% | `.riso-stamp.upcoming` | Un-inked stamp |
| 45% | (calendar weekday, command placeholder) | |
| 40% | (`.quit`, `.add` underline) | |
| 38% | `--ink-faint` | Tertiary text, close marks, disabled submit |
| 35% | (calendar outside/disabled days) | |
| 22% | `--rule` | Every 1px hairline |
| 12% / 11% / 10% | `.riso-wait` / `--block` (loading) / calendar hover | Placeholder blocks |

#### Legacy shadcn tokens (`globals.css:71-169`)

| Token | Light (`:root`) | Dark (`.dark`) | What it is for |
|---|---|---|---|
| `--radius` | `0.625rem` | `0.625rem` | Base radius; feeds `--radius-lg/md/sm`. The riso classes zero it wherever they apply |
| `--background` | `oklch(98.4% 0.0015 286)` | `oklch(0.165 0.012 277)` | `body` background before a sheet's `body:has(…)` rule repaints it; `bg-background` in `button` (outline), `calendar`, `navigation-menu` |
| `--foreground` | `oklch(21.03% 0.0059 285.89)` | `oklch(0.97 0.004 277)` | `body` text; `text-foreground` in `ui/sheet.tsx` (`SheetTitle`) |
| `--muted` | `oklch(96.7% 0.0025 286)` | `oklch(0.26 0.012 277)` | `bg-muted` separators in `dropdown-menu`, `select`; `border-muted/40` in `ToastAction`. Re-declared locally on `.riso-nav` (`:212`) |
| `--muted-foreground` | `oklch(55.2% 0.0125 286)` | `oklch(0.66 0.012 277)` | `text-muted-foreground` in `calendar`, `command`, `select`, `sheet` |
| `--popover` | `oklch(100% 0 0)` | `oklch(0.205 0.013 277)` | `bg-popover` in `calendar` dropdown, `navigation-menu` viewport |
| `--popover-foreground` | `oklch(21.03% 0.0059 285.89)` | `oklch(0.97 0.004 277)` | `navigation-menu` viewport |
| `--card` | `oklch(100% 0 0)` | `oklch(0.205 0.013 277)` | **No utility uses it** |
| `--card-foreground` | `oklch(21.03% 0.0059 285.89)` | `oklch(0.97 0.004 277)` | **No utility uses it** |
| `--border` | `oklch(0% 0 0 / 9%)` | `oklch(1 0 0 / 11%)` | Default border colour of every element (`* { @apply border-border }`); `bg-border` in `navigation-menu` |
| `--input` | `oklch(0% 0 0 / 13%)` | `oklch(1 0 0 / 14%)` | `border-input` in `button` (outline), `calendar` |
| `--primary` | `oklch(48.5% 0.176 277)` (indigo) | `oklch(66% 0.155 274)` | `bg-primary`/`text-primary` in `button` (default, link) and the calendar's selected day (overridden by `.riso-cal`) |
| `--primary-foreground` | `oklch(98% 0.01 277)` | `oklch(0.17 0.02 277)` | Same primitives |
| `--secondary` | `oklch(94% 0.003 286)` | `oklch(0.28 0.013 277)` | `button` (secondary), `ToastAction` hover |
| `--secondary-foreground` | `oklch(33% 0.006 286)` | `oklch(0.92 0.004 277)` | `button` (secondary) |
| `--accent` | `oklch(96.7% 0.0025 286)` | `oklch(0.26 0.012 277)` | Hover/open fills in `button` (ghost, outline), `calendar`, `dropdown-menu`, `navigation-menu` |
| `--accent-foreground` | `oklch(21.03% 0.0059 285.89)` | `oklch(0.97 0.004 277)` | Same |
| `--destructive` | `oklch(57.71% 0.2152 27.33)` | `oklch(63% 0.19 25)` | `button` (destructive), `ToastAction` |
| `--destructive-foreground` | `oklch(97.05% 0.0129 17.38)` | `oklch(0.97 0.02 25)` | Same |
| `--destructive-muted` | `oklch(95.5% 0.025 27)` | `oklch(0.3 0.06 25)` | **No utility uses it** |
| `--destructive-muted-foreground` | `oklch(50% 0.17 27.5)` | `oklch(0.8 0.09 25)` | **No utility uses it** |
| `--success` | `oklch(60% 0.135 152)` | `oklch(66% 0.14 152)` | **No utility uses it** |
| `--success-foreground` | `oklch(98% 0.02 152)` | `oklch(0.17 0.03 152)` | **No utility uses it** |
| `--success-muted` | `oklch(95% 0.045 152)` | `oklch(0.3 0.05 152)` | **No utility uses it** |
| `--success-muted-foreground` | `oklch(44% 0.11 152)` | `oklch(0.82 0.1 152)` | **No utility uses it** |
| `--ring` | `oklch(48.5% 0.176 277)` | `oklch(66% 0.155 274)` | `ring-ring` focus rings in `button`, `calendar`, `ToastAction`; `lib/utils.ts` `focusRing` (itself unused) |

Note the mixed notation: light values use percentages for lightness, most dark values use the `0–1` form. Both are valid `oklch()`.

#### Chart colours (`globals.css:151-167`) — defined on `.dark` only

| Token | Light | Dark | Used? |
|---|---|---|---|
| `--chart-1` | — | `oklch(52.92% 0.1931 262.13)` | No |
| `--chart-2` | — | `oklch(61.23% 0.2093 6.39)` | No |
| `--chart-3` | — | `oklch(72.32% 0.15 60.63)` | No |
| `--chart-4` | — | `oklch(61.92% 0.2037 312.73)` | No |
| `--chart-5` | — | `oklch(69.83% 0.1337 165.46)` | No |
| `--chart-6` | — | `oklch(100% 0 0)` | No |
| `--chart-7` | — | `oklch(79.61% 0.0973 19.44)` | No |
| `--chart-8` | — | `oklch(86.66% 0.1647 88.68)` | No |
| `--chart-9` … `--chart-16` | — | The same eight values repeated in order (comment `:159`: "After 8, we start repeating colors") | No |

Sixteen tokens that exist only in the dark edition, are not mapped in `@theme`, and are referenced by nothing in `app/`, `components/` or `lib/`. They are leftovers from a charting library that is no longer installed (7.9).

#### `@theme` mappings (`globals.css:6-51`)

| Theme key | Maps to | Generates |
|---|---|---|
| `--radius-lg` | `var(--radius)` | `rounded-lg` = 0.625rem |
| `--radius-md` | `calc(var(--radius) - 2px)` | `rounded-md` |
| `--radius-sm` | `calc(var(--radius) - 4px)` | `rounded-sm` |
| `--font-sans` | `var(--font-geist-sans), ui-sans-serif, system-ui, -apple-system, sans-serif` | `font-sans` |
| `--font-mono` | `var(--font-geist-mono), ui-monospace, "SF Mono", Menlo, monospace` | `font-mono` |
| `--color-<name>` for `background`, `foreground`, `card`, `card-foreground`, `popover`, `popover-foreground`, `primary`, `primary-foreground`, `secondary`, `secondary-foreground`, `muted`, `muted-foreground`, `accent`, `accent-foreground`, `destructive`, `destructive-foreground`, `success`, `success-foreground`, `success-muted`, `success-muted-foreground`, `destructive-muted`, `destructive-muted-foreground`, `border`, `input`, `ring` | `var(--<name>)` | `bg-*`, `text-*`, `border-*`, `ring-*` utilities for each |

The riso inks are **not** in `@theme`: there is no `bg-riso-paper` utility. They are consumed only as `var(--riso-*)` in plain CSS.

### 7.4 Dark and light

| Piece | Exact fact |
|---|---|
| Library | `next-themes` `^0.4.6` (installed 0.4.6) |
| Provider | `app/layout.tsx:49`: `<ThemeProvider attribute="class">` wrapping `StatusIndicatorStack`, `NavBar`, the page and `Toaster`. `attribute="class"` is the **only** prop set |
| Defaults that therefore apply (read from `node_modules/next-themes/dist/index.mjs`: `enableSystem:s=!0`, `enableColorScheme:u=!0`, `storageKey:m="theme"`, `defaultTheme:l=s?"system":"light"`) | `storageKey` = `"theme"` in `localStorage`; `defaultTheme` = `"system"`; `enableSystem` = `true` (follows `prefers-color-scheme` until the reader chooses); `enableColorScheme` = `true` (also sets `style="color-scheme: …"` on `<html>`); `themes` = `["light", "dark"]`; `disableTransitionOnChange` = `false`; no `forcedTheme`, no `nonce` |
| What it writes | Class `light` or `dark` on `<html>`, set by an inline script before first paint; `localStorage["theme"]` = `"light"` / `"dark"` once the toggle is used (never written back to `"system"` by this app) |
| `<html suppressHydrationWarning>` | `app/layout.tsx:45`. Needed because the class and `color-scheme` style are added by that script before React hydrates |
| How CSS reacts | `.dark { … }` token blocks in `globals.css:113-168` and `:199-204`; the `dark:` variant (7.2); the landing page's own `.dark body:has(.hx3)` block and `.dark .hx3 …` selectors |

#### The two toggles

| | `components/navbar/theme-toggle.tsx` (default export `ThemeToggle`) | `components/landing-theme-toggle.tsx` (`LandingThemeToggle`) |
|---|---|---|
| Where | Right end of the navbar, last of the three controls (`navbar.tsx:270`) | In the landing page's colophon line (`signed-out-landing.tsx:773`) |
| Markup | `<Button variant="outline" size="icon" className="riso-icon-btn" onClick=…>` containing `<Sun className="h-4 w-4 dark:hidden" aria-hidden="true" />`, `<Moon className="hidden h-4 w-4 dark:block" aria-hidden="true" />`, `<span className="sr-only">Toggle theme</span>` | `<button type="button" className="stock-link" onClick=…>` containing `<span className="ink-light">Print it on black</span>` and `<span className="ink-dark">Print it on white</span>` |
| Which child shows | Tailwind `dark:hidden` / `hidden dark:block` | Sheet CSS (`signed-out-landing.tsx:497-499`): `.hx3 .ink-dark { display: none; }`, `.dark .hx3 .ink-light { display: none; }`, `.dark .hx3 .ink-dark { display: inline; }` |
| Click | `setTheme(resolvedTheme === "dark" ? "light" : "dark")` | identical |
| Reads theme during render? | No — `resolvedTheme` is read only inside the click handler | No |

The landing colophon has a second always-render-both pair, the ink names: `<span className="stock-light">Warm Black + Bright Red on Warm White</span>` / `<span className="stock-dark">Warm White + Bright Red on Warm Black</span>` (`signed-out-landing.tsx:766-771`, CSS `:508-510`).

#### The always-render-both rule, and why

Quoted from `components/navbar/theme-toggle.tsx:7-18`:

> Both icons are always rendered and CSS shows the one for the active theme, from the `.dark` class next-themes puts on <html> before first paint: the landing page's LandingThemeToggle does the same with its labels.
>
> Choosing the icon from `resolvedTheme` during render broke hydration in dark mode (Sentry HARUSPEX-APP-B7, React error #418): the server cannot know the theme and rendered the sun, while the browser's first render already knew it and rendered the moon. suppressHydrationWarning did not help, as it covers an element's own text and attributes, not a child element swapped for another. The theme is read only on click, when it is always known.

And `components/landing-theme-toggle.tsx:8-12`: "Both labels are always rendered and CSS picks one from the `.dark` class on the root, so the server markup is already correct for the active theme — no mounted flag, no hydration mismatch, nothing flipping after paint. The inactive label is `display: none` and therefore out of the accessibility tree, so exactly one directional name is ever exposed."

The rule for anything theme-dependent: **never branch markup on the theme; render both and let `.dark` pick.**

#### Storybook

`.storybook/preview.ts:17-25` uses `withThemeByClassName({ themes: { light: "", dark: "dark" }, defaultTheme: "light" })` from `@storybook/addon-themes`: a toolbar switch that adds or removes class `dark` on the preview's root element. There is no `ThemeProvider` in Storybook, so `useTheme()` returns next-themes' inert default and the two toggles' click handlers do nothing there; the icons and labels still follow the toolbar because they are CSS-driven.

### 7.5 The "sheets" pattern

A sheet is a CSS string held in a module-level template literal, scoped under a short root class, and injected by the component that owns the surface with

```tsx
<div className="hxp">
  <style dangerouslySetInnerHTML={{ __html: sheetCss + axisCss + ownCss }} />
  …
</div>
```

The `<style>` element is rendered inside the scoped root, as its first child. Strings are concatenated with `+`; there is no bundling, hashing, de-duplication or ordering beyond the order of the `+`.

#### Scope classes

| Scope | Surface | Base string | Local aliases it declares (exact) | Sets `body` background? |
|---|---|---|---|---|
| `.hxp` | Prop lists, the prop sheet, every admin page, account, help, calibration, competitions list, members, forms (as the page around `.hxf`), unsubscribe | `sheetCss`, `components/prop-list/sheet.tsx:8-176` | `--paper: var(--riso-paper)`; `--ink: var(--riso-ink)`; `--red: var(--riso-red)`; `--red-text: var(--riso-red-text)`; `--rule: color-mix(in oklab, var(--ink) 22%, transparent)`; `--ink-muted: color-mix(in oklab, var(--ink) 70%, transparent)`; `--ink-faint: color-mix(in oklab, var(--ink) 38%, transparent)` (`:10-16`) | `body:has(.hxp) { background: var(--riso-paper); }` (`:28`) |
| `.hxc` | Competition overview | `sheetCss` (**same export name, different file**), `components/competition-view/sheet.tsx:16-331` | `--paper`, `--ink`, `--red`, `--red-text`, `--rule` (22%), `--ink-muted` (70%), `--offset: 6px` (`:18-24`). No `--ink-faint` | `body:has(.hxc)` (`:36`) |
| `.hxd` | Signed-in dashboard | `css`, `components/dashboard/dashboard-view.tsx:65-324` | `--paper`, `--ink`, `--red`, `--red-text`, `--rule`, `--ink-muted`, `--offset: 6px` (`:67-73`). No `--ink-faint` | `body:has(.hxd)` (`:85`) |
| `.hxs` | Full standings | `css`, `components/standings/standings.tsx:11-368` | `--paper`, `--ink`, `--red`, `--red-text`, `--rule`, `--ink-muted`, `--ink-faint`, `--offset: 6px` (`:13-20`) | `body:has(.hxs)` (`:32`) |
| `.hxl` | Login | `sheetCss` (a third, **module-private**, const of that name), `app/login/login-sheet.tsx:8-137` | `--paper`, `--ink`, `--red`, `--red-text`, `--ink-muted`, `--ink-faint` (`:10-15`). No `--rule` | `body:has(.hxl)` (`:35`), plus `body:has(.hxl) > div:has(.hxl) { display: flex; flex: 1; }` (`:41`) |
| `.hxf` | The form vocabulary | **Not injected** — lives in `globals.css:508-742, 785-788, 1190-1387` | `--paper`, `--ink`, `--red`, `--red-text`, `--rule`, `--ink-muted`, `--ink-faint` (`globals.css:509-515`), each derived from `var(--riso-ink)` directly rather than from `var(--ink)` | No |
| `.hxload` | Loading skeleton | `loadingCss`, `components/stop-sheet/loading-sheet.tsx:1-79` | `--paper: var(--riso-paper, #f4efe8)`; `--ink: var(--riso-ink, #2b1e1a)`; `--rule` (22%); `--block: color-mix(in oklab, var(--ink) 11%, transparent)` (`:3-6`) | `body:has(.hxload) { background: var(--riso-paper, #f4efe8); }` (`:14`) |
| `.hxstop` | Errors, 404, refusals | `stopCss`, `components/stop-sheet/stop-sheet.tsx:11-142` | `--paper: var(--riso-paper, #f4efe8)`; `--ink: var(--riso-ink, #2b1e1a)`; `--red: var(--riso-red, #c0392f)`; `--red-text: var(--riso-red-text, #b03328)`; `--rule`; `--ink-muted`; `--ink-faint` (`:13-19`); `--offset: 0.075em` on `.code` (`:64`) | `body:has(.hxstop) { background: var(--riso-paper, #f4efe8); margin: 0; }` (`:29`) |
| `.hx3` | Signed-out landing page (**not listed in CLAUDE.md**) | `css`, `components/signed-out-landing.tsx:67-562` | Hard-coded copies of the inks, on `body:has(.hx3)` (`:70-79`): `--paper: oklch(95.8% 0.012 62)`, `--ink: oklch(21% 0.022 32)`, `--red: oklch(57% 0.165 22)`, `--red-text: oklch(52% 0.16 22)`, `--block-opacity: 0.4`, `--tint: color-mix(in oklab, var(--red) 14%, transparent)`; and on `.dark body:has(.hx3)` (`:85-96`): `--paper: oklch(18.5% 0.014 45)`, `--ink: oklch(93% 0.014 68)`, `--red: oklch(57% 0.165 22)`, `--red-text: oklch(64% 0.17 24)`, `--block-opacity: 0.55`, `--tint: … 24%`. On `.hx3` (`:99-101`): `--rule`, `--ink-muted`, `--offset: 6px` | Yes, and `body:has(.hx3) nav { display: none; }` (`:114`) hides the navbar |

Every sheet root also paints the same halftone "tooth" with `::before`: two `radial-gradient(var(--ink) 0.7px, transparent 0.9px)` layers, `background-size: 8.5px 8.5px`, positions `0 0, 4.25px 4.25px`, `opacity: 0.05`, `pointer-events: none` (`prop-list/sheet.tsx:30-42`; identical in `.riso-nav::after`, `globals.css:224-237`). The `.hxp` content column is `.col`: `max-width: 58rem; margin: 0 auto; padding: 0 1.75rem 5rem` (`:44-50`).

#### Every injected CSS string (38 strings)

"Needs" = the other strings that must be on the page for this one to work (it uses their aliases or classes). "Injected at" lists application code first, then stories.

| # | Scope | Defined at (const) | Injected at | Needs |
|---|---|---|---|---|
| 1 | `.hxp` | `components/prop-list/sheet.tsx:8-176` (`export const sheetCss`) | `components/prop-list/layout-axis.tsx:277`; `components/form-sheet/form-sheet.tsx:104`; `components/prop-sheet/prop-sheet.tsx:321-323`; `components/open-props/open-props.tsx:454-456`; `components/user-scores/user-scores.tsx:174`; `components/forecast-stats/forecast-stats.tsx:391`; `components/competitions-list/competitions-list.tsx:164`; `app/standalone/calibration/calibration-sheet.tsx:295`; `app/help/help-sheet.tsx:106`; `app/account/account-details.tsx:138-140`; `app/competitions/[competitionId]/members/members-panel.tsx:62`; `app/admin/page.tsx:55`; `app/admin/competitions/page.tsx:68`; `app/admin/users/users-table.tsx:88`; `app/admin/users/[userId]/user-detail-card.tsx:244`; `app/admin/feature-flags/feature-widget.tsx:249-251`; `app/admin/forecast-progress/page.tsx:278`; `app/admin/suggested-props/suggested-props-review.tsx:312`; `app/admin/stats/page.tsx:11`. Stories: `app/admin/admin-section-list.stories.tsx:49`, `app/admin/competitions/competition-row.stories.tsx:31`, `app/admin/competitions/competition-status-badge.stories.tsx:36`, `app/admin/users/user-badges.stories.tsx:11`, `app/admin/users/user-name-cell.stories.tsx:75-77`, `app/admin/stats/stats-sheet.stories.tsx:66`, `app/admin/forecast-progress/forecast-progress-meter.stories.tsx:25`, `app/account/notification-settings.stories.tsx:14`, `components/setting-toggle/setting-toggle.stories.tsx:12`, `components/members/members-sheet.stories.tsx:45` | — (it is the base) |
| 2 | `.hxp` | `components/prop-list/layout-axis.tsx:11-221` (`export const axisCss`) — the shared 0–100% plot: `.cols`, `.axis-head`, `.ticks`, `.plot`, `.axisline`, `.grid`, `.you`, `.them`, `.truth`, `.tail`, `.val`, `.legend`, `.plotrow`, `.grouprow`, `.cell-r` | `layout-axis.tsx:277`; `prop-sheet.tsx:322`; `open-props.tsx:455`; `user-scores.tsx:174`; `forecast-stats.tsx:391` | 1 |
| 3 | `.hxp` | `components/prop-sheet/entry.tsx:22-123` (`export const entryCss`) — `.gauge`, `.mark`, `.crowd`, `.scale`, `.optbox` | `prop-sheet.tsx:322`; `open-props.tsx:455` | 1, 2 |
| 4 | `.hxp` | `components/prop-sheet/prop-sheet.tsx:25-184` (`const ownCss`) | `prop-sheet.tsx:322` | 1, 2, 3 |
| 5 | `.hxp` | `components/open-props/open-props.tsx:44-166` (`const ownCss`) | `open-props.tsx:455` | 1, 2, 3 |
| 6 | `.hxp` | `components/user-scores/user-scores.tsx:23-94` (`const ownCss`) | `user-scores.tsx:174` | 1, 2 |
| 7 | `.hxp` | `components/forecast-stats/forecast-stats.tsx:19-237` (`const ownCss`) | `forecast-stats.tsx:391` | 1, 2 |
| 8 | `.hxp` | `components/competitions-list/competitions-list.tsx:13-107` (`const ownCss`) | `competitions-list.tsx:164` | 1 |
| 9 | `.hxp` | `components/members/members-sheet.tsx:31-124` (`export const membersCss`, re-exported from `components/members/index.ts:1`) | `app/competitions/[competitionId]/members/members-panel.tsx:62`; story `components/members/members-sheet.stories.tsx:45` | 1. **`MembersSheet` does not inject it itself** — the parent must |
| 10 | `.hxp` | `app/competitions/[competitionId]/members/members-panel.tsx:15-17` (`const ownCss`, 2 lines) | `members-panel.tsx:62` | 1, 9 |
| 11 | `.hxp` | `components/forms/new-prop-form.tsx:67-73` (`const ownCss`, the `.tips` list) | Passed as `extraCss={ownCss}` to `FormSheet` (`new-prop-form.tsx:205`) → `form-sheet.tsx:104` | 1 |
| 12 | `.hxp` | `app/unsubscribe/unsubscribe-sheet.tsx:3-19` (`export const unsubCss`) | Passed as `extraCss={unsubCss}` (`unsubscribe-sheet.tsx:136`) → `form-sheet.tsx:104` | 1, `.hxf` (globals) |
| 13 | `.hxf` | `components/email-body-field/email-body-field.tsx:15-68` (`export const emailBodyFieldCss`) | **By the component itself**, `email-body-field.tsx:102` — one `<style>` per `EmailBodyField` instance | `.hxf` (globals), `.riso-seg`, `.riso-md-link`. Uses `var(--rule, currentColor)` and `var(--ink-muted, inherit)` fallbacks |
| 14 | `.riso-seg` | `components/setting-toggle/setting-toggle.tsx:26-36` (`export const toggleCss`) — `.riso-seg.flip`, `.riso-seg.flip.busy` | `app/account/account-details.tsx:139`; `app/admin/feature-flags/feature-widget.tsx:250`; stories `app/account/notification-settings.stories.tsx:14`, `components/setting-toggle/setting-toggle.stories.tsx:12` | `.riso-seg` (globals). **`SettingToggle` does not inject it itself.** Not under a sheet scope at all |
| 15 | `.hxp` | `app/account/account-details.tsx:14-116` (`const ownCss`) | `account-details.tsx:139` | 1 |
| 16 | `.hxp` | `app/account/notification-settings.tsx:16-40` (`export const notifyCss`) | `account-details.tsx:139`; story `notification-settings.stories.tsx:14` | 1, 14 |
| 17 | `.hxp` | `app/help/help-sheet.tsx:26-80` (`const ownCss`) | `help-sheet.tsx:106` | 1 |
| 18 | `.hxp` | `app/standalone/calibration/calibration-sheet.tsx:45-152` (`const ownCss`) | `calibration-sheet.tsx:295` | 1, `.riso-pick` (globals) |
| 19 | `.hxp` | `app/admin/admin-section-list.tsx:9-34` (`export const sectionsCss`) | `app/admin/page.tsx:55`; story `admin-section-list.stories.tsx:49` | 1 |
| 20 | `.hxp` | `app/admin/competitions/row-css.ts:9-136` (`export const rowCss`) | `app/admin/competitions/page.tsx:68`; story `competition-row.stories.tsx:31` | 1 |
| 21 | `.hxp` | `app/admin/competitions/competition-status-badge.tsx:15-23` (`export const statusCss`, one rule: `.hxp .lock`) | `app/admin/competitions/page.tsx:68`; stories `competition-row.stories.tsx:31`, `competition-status-badge.stories.tsx:36` | 1, `.riso-stamp` (globals) |
| 22 | `.hxp` | `app/admin/users/ledger-css.ts:16-248` (`export const ledgerCss`) | `app/admin/users/users-table.tsx:88`; story `user-name-cell.stories.tsx:76` | 1 |
| 23 | `.hxp` | `app/admin/users/user-badges.tsx:10-20` (`export const userMarksCss`, `.hxp .mark`) | `app/admin/users/[userId]/user-detail-card.tsx:244`; story `user-badges.stories.tsx:11` | 1 |
| 24 | `.hxp` | `app/admin/users/[userId]/user-detail-card.tsx:37-136` (`const ownCss`) | `user-detail-card.tsx:244` | 1, 23 |
| 25 | `.hxp` | `app/admin/feature-flags/feature-widget.tsx:19-124` (`const ownCss`) | `feature-widget.tsx:250` | 1, 14, 26 |
| 26 | `.hxp` | `app/admin/feature-flags/user-level-flags-container.tsx:22-93` (`export const userFlagsCss`) | `feature-widget.tsx:250` | 1, 14 |
| 27 | `.hxp` | `app/admin/forecast-progress/forecast-progress-meter.tsx:15-65` (`export const meterCss`) | `app/admin/forecast-progress/page.tsx:278`; story `forecast-progress-meter.stories.tsx:25` (with a story-local `board` string) | 1 |
| 28 | `.hxp` | `app/admin/forecast-progress/page.tsx:20-129` (`const ownCss`) | `page.tsx:278` | 1, 27, `.riso-pick` |
| 29 | `.hxp` | `app/admin/stats/stats-sheet.tsx:16-212` (`export const statsCss`) | **`app/admin/stats/stats-sheet.tsx:313`, alone** — `StatsSheet` injects `statsCss` but not `sheetCss` | 1, which is injected separately by `app/admin/stats/page.tsx:11` (and by the story's decorator, `stats-sheet.stories.tsx:66`). Two `<style>` elements on this route |
| 30 | `.hxp` | `app/admin/suggested-props/suggested-props-review.tsx:39-135` (`const ownCss`) | `suggested-props-review.tsx:312` | 1, `.riso-seg`, `.riso-dialog*` |
| 31 | `.hxc` | `components/competition-view/sheet.tsx:16-331` (`export const sheetCss`) | `components/competition-view/competition-overview.tsx:138` | — |
| 32 | `.hxc` | `components/competition-view/competition-overview.tsx:16-90` (`const variantCss`) | `competition-overview.tsx:138` | 31, `.riso-stamp` |
| 33 | `.hxd` | `components/dashboard/dashboard-view.tsx:65-324` (`const css`) | `dashboard-view.tsx:471` | `.riso-seg`, `.riso-stamp` |
| 34 | `.hxs` | `components/standings/standings.tsx:11-368` (`const css`) | `standings.tsx:505` | — |
| 35 | `.hxl` | `app/login/login-sheet.tsx:8-137` (`const sheetCss`) | `login-sheet.tsx:171` | — |
| 36 | `.hxload` | `components/stop-sheet/loading-sheet.tsx:1-79` (`const loadingCss`) | `loading-sheet.tsx:101` | — (self-sufficient) |
| 37 | `.hxstop` | `components/stop-sheet/stop-sheet.tsx:11-142` (`const stopCss`) | `stop-sheet.tsx:176` | — (self-sufficient, literal fallbacks) |
| 38 | `.hx3` | `components/signed-out-landing.tsx:67-562` (`const css`) | `signed-out-landing.tsx:679` | — (carries its own inks and fonts) |

There are 39 `dangerouslySetInnerHTML` call sites in `app/` and `components/`: 38 inject CSS (28 in application code, 10 in stories; most inject more than one string), and one injects markdown HTML (`email-body-field.tsx:138`, see 7.10).

#### Trap 3 audit

- **Imported but not injected: none found.** Every file that imports a `*Css` name also puts it in a `__html` expression (checked for `sheetCss`, `axisCss`, `entryCss`, `toggleCss`, `notifyCss`, `membersCss`, `ledgerCss`, `rowCss`, `statusCss`, `userMarksCss`, `meterCss`, `sectionsCss`, `userFlagsCss`).
- **The live hazard is the other direction:** a leaf component whose styles live in a string its *parent* must inject. Rendered alone these are silently unstyled: `MembersSheet` (#9), `SettingToggle` (#14), `NotificationSettings`/`NotificationList` (#16), `AdminSectionList` (#19), `CompetitionRow` (#20, #21), `UserNameCell` (#22), `UserRoleMark`/`UserAccessMark` (#23), `UserLevelFlagsContainer` (#26), `ForecastProgressMeter` (#27), `StatsSheet` (#29 needs #1), `Gauge`/`PercentField`/`Ticks`/`Scale` (#3), `Penalty` (#1), `ActiveUsersChart`/`BarChart` (#29). This is why their stories carry decorators.
- **Injected more than once on one route: none.** No route repeats the same string. Routes with two `<style>` elements: `/admin/stats` (`sheetCss` from the page, `statsCss` from `StatsSheet`), and the two admin email forms (`FormSheet`'s `sheetCss` plus `EmailBodyField`'s own). A page that mounted two `EmailBodyField`s would inject #13 twice.

### 7.6 Shared classes in `globals.css`

#### The `.riso-*` marks (all unlayered)

| Class group | `globals.css` lines | What it styles | Modifiers / states | Applied by |
|---|---|---|---|---|
| `.riso-nav` | `211-241`, `267-271` | The navbar: `position: sticky; top: 0; z-index: 50`, paper ground, `border-bottom: 3px solid` ink, halftone `::after`, children lifted with `z-index: 1`. Re-declares `--muted` locally as 70% ink. `.riso-nav button, a, [role="button"] { border-radius: 0 }` | — | `components/navbar/navbar.tsx:174` |
| `.riso-navlinks` | `370-374` | The desktop link cluster: `margin-left: 1rem; padding-left: 1rem; border-left: 1px solid` 22% ink | — | `navbar.tsx:243` |
| `.riso-wordmark` | `358-367` | Masthead: full ink, `font-weight: 600`. `@media (max-width: 23rem) { .riso-nav .riso-wordmark > svg { display: none } }` drops the mark on very narrow screens | — | `components/navbar/wordmark.tsx:24` |
| `.riso-kicker` | `243-264` | A nav link/trigger: Roboto Mono, `0.75rem`, `letter-spacing: 0.16em`, uppercase, 62% ink, no ground, `padding: 0.5rem 0.75rem`, `line-height: 1.2`, `transition: color 140ms ease` | `:hover` and `[data-state="open"]` → `--riso-red-text`; `:focus-visible` → `outline: 2px solid` red-text, offset 2px | `navbar.tsx:214,251`; `dropdown-navbar-item.tsx:39`; `mobile-dropdown-item.tsx` |
| `.riso-icon-btn` | `275-308` | A 2.25rem square utility button: 1px 22%-ink hairline, paper ground | `:hover` inverts (ink ground, paper mark); `:focus-visible` red-text outline, offset 1px; `.is-avatar` → no ground, no padding, `overflow: hidden`, `border-radius: 9999px` (the one round thing in the system); `.is-avatar:hover` → ink border only | `navbar.tsx:185` (menu), `theme-toggle.tsx:26`, `bug-report-button.tsx:51`, `user-status.tsx:55` |
| `.riso-btn` | `321-355` | The press button: paper ground, `2px solid` ink border, Roboto Mono `0.6875rem`/`0.14em` uppercase, `padding: 0.5rem 1.25rem`; `::before` is a red plate at `inset: -2px; z-index: -1; transform: translate(6px, 6px)` (the 6px registration error) | `:hover` → ink ground, paper text, plate slides into register (`transform: none`, 140ms); `:focus-visible` → 2px ink outline, offset 4px | `user-status.tsx:97` ("Sign in") only |
| `.riso-surface` | `311-316` | Paper ground, ink text, 22%-ink border colour, no radius | — | `navbar.tsx:193` (mobile drawer), `user-status.tsx:61` (user menu) |
| `.riso-quiet` | `441-443` | 62% ink text | — | `user-status.tsx:65` |
| `.riso-wait` | `444-446` | 12% ink block (avatar placeholder) | — | `user-status.tsx:91` (with `animate-pulse`) |
| `.riso-menu` | `378-384` | Any floating panel: paper, ink, `2px solid` ink border, no radius, `box-shadow: none` | — | `ui/dropdown-menu.tsx:54,72`; `ui/popover.tsx:24`; `ui/select.tsx:83`; `ui/command.tsx:18`; `dropdown-navbar-item.tsx:42` |
| `.riso-menu-heading` | `385-391` | Mono `0.625rem`/`0.14em` uppercase, red-text | — | `dropdown-navbar-item.tsx:47`; `mobile-dropdown-item.tsx`; `app/admin/users/user-actions-cell.tsx` |
| `.riso-menu-item` | `392-401`, `430-433`, `1156-1169` | A row in a panel: ink text, no ground, no radius | `:hover`, `:focus-visible`, `[data-highlighted]` (Radix keyboard), `[data-state="open"]`, `[data-selected="true"]` (cmdk) → ink ground, paper text. `.danger` → red-text; `.danger:hover` / `.danger[data-highlighted]` → red ground, paper text | `ui/dropdown-menu.tsx:91`; `ui/select.tsx:126`; `ui/command.tsx:118`; `dropdown-navbar-item.tsx:22`; `mobile-dropdown-item.tsx`. `danger` at `competition-row.tsx:147`, `user-actions-cell.tsx:152`, `members-sheet.tsx:212,239` |
| `.riso-menu-sep` | `404-406` | Separator ground = 22% ink | — | `ui/command.tsx:105`; passed by callers at `user-actions-cell.tsx:131,149` |
| `.riso-cmd-top`, `.riso-cmd-input`, `.riso-cmd-group`, `.riso-cmd-empty` | `411-436` | The searchable list (cmdk): hairline under the input; ink input text, 45%-ink placeholder; group heading in mono red-text caps; empty state in red-text | — | `ui/command.tsx:42,47,90`; `riso-cmd-empty` at `components/members/invite-member-dialog.tsx` |
| `.riso-scrim` | `462-464` | Overlay: 55% ink | — | `ui/dialog.tsx:23`, `ui/alert-dialog.tsx:20`, `ui/sheet.tsx:23` |
| `.riso-dialog` | `466-473` | Dialog panel: paper, ink, `border: 3px solid` ink, no radius, no shadow, `padding: 1.75rem` | — | `ui/dialog.tsx:40`, `ui/alert-dialog.tsx:38` (always together with `hxf`); `suggested-props-review.tsx` |
| `.riso-dialog .riso-dialog-title` | `474-483` | Mono `0.75rem`/`0.16em` uppercase, weight 400, red-text, `padding-bottom: 0.875rem`, `border-bottom: 2px solid` ink | — | `ui/dialog.tsx:89`, `ui/alert-dialog.tsx:81` |
| `.riso-dialog .riso-dialog-desc` | `484-487` | 70% ink, `0.9375rem` | — | `ui/dialog.tsx:101`, `ui/alert-dialog.tsx:93` |
| `.riso-dialog .riso-dialog-close` | `489-501` | The × mark: 38% ink, no radius | `:hover` → red-text; `:focus-visible` → `2px solid var(--riso-red)` outline, offset 2px | `ui/dialog.tsx:46` |
| `.riso-dialog-footer` | `747-751` | `padding-top: 1.75rem; gap: 1.5rem; align-items: center` | — | `ui/dialog.tsx:75`, `ui/alert-dialog.tsx:67` |
| `.riso-dialog .submit`, `.riso-dialog .submitrow`, `.riso-dialog .submit .arrow`, `.riso-dialog .quit` | `752-756`, `775-781`, `792-794` | Form vocabulary re-sized for a dialog: submit `flex: 0 0 auto; padding: 0.8125rem 1.125rem; font-size: 0.75rem`; submit row `padding-top: 1.75rem; justify-content: flex-end`; arrow `margin-left: 1.5rem`; quit `align-self: center` | — | Any dialog body |
| `.riso-dialog-choices` | `762-771` | A dialog that asks "where?": column of full-width `.submit` plates, `gap: 0.75rem`, `padding-top: 1.25rem` | — | `suggested-props-review.tsx:420` |
| `.riso-toast`, `-title`, `-desc`, `-close` | `807-842` | See 7.11 | `.destructive` | `ui/toast.tsx` |
| `.riso-drawer`, `.riso-drawer-close` | `846-865` | Mobile nav drawer: paper, ink, no radius/shadow, `border-left: 3px solid` ink; close mark 38% ink | close `:hover` red-text; `:focus-visible` red outline | `ui/sheet.tsx:33,67` |
| `.riso-cal` (+ `.riso-today`) | `877-946` | The calendar grid: mono, tabular, `--cell-size: 2.125rem`, square buttons; caption `0.6875rem`/`0.14em` caps; prev/next with a hairline box; weekday heads `0.5625rem`/`0.12em` caps at 45% ink | Day `:hover` → 10% ink; `[data-selected-single="true"]` → ink ground, paper text; `.riso-today button:not([data-selected-single="true"])` → red-text, bold, no fill; `[data-focused="true"] button` / `button:focus-visible` → `outline: 2px solid` red-text, offset −2px, no ring; `.rdp-outside`, `.rdp-disabled` → 35% ink | `ui/date-picker.tsx:48-49`, `ui/date-time-picker.tsx:92-93` (`className="riso-cal" classNames={{ today: "riso-today" }}`) |
| `.riso-clock` | `949-986` | Time row under the calendar: hairline top, `padding: 0.75rem`, flex with `gap: 0.5rem`, mono `0.625rem`/`0.12em` caps at 70% ink. Inputs: `width: 3rem`, centred, mono **`1rem`** (iOS zoom), tabular, rule underneath, spinners removed | `input:focus` → ink rule | `ui/date-time-picker.tsx:100` |
| `.riso-md-link` | `992-999` | Links in rendered markdown: red-text, underlined, `text-underline-offset: 0.2em` | `:hover` → ink | `components/markdown.tsx:25`; `lib/email-markdown.ts:50`; `app/unsubscribe/unsubscribe-sheet.tsx` (×4); overridden to `color: inherit` inside the email preview (`email-body-field.tsx:67`) |
| `.riso-seg` | `1011-1046` | The segmented bar: `display: inline-flex`, `1px solid` ink frame, mono `0.625rem`/`0.12em` caps, `line-height: 1`. Cells are `<button>`s: 70% ink, `border-left: 1px solid` ink (none on the first), `padding: 0.5rem 0.6875rem 0.4375rem` | `button:hover` → ink text; **`button[aria-pressed="true"]`** → ink ground, paper text (the selected state is driven by `aria-pressed`, not a class); `:focus-visible` → red-text outline, offset 1px. Extra modifiers `.flip`, `.flip.busy` come from `toggleCss` (7.5 #14) | `components/setting-toggle/setting-toggle.tsx`; `components/dashboard/season-filter.tsx:27`; `components/user-scores/user-scores.tsx:209`; `components/open-props/open-props.tsx`; `components/email-body-field/email-body-field.tsx:110`; `app/admin/stats/active-users-chart.tsx:91`; `app/admin/suggested-props/suggested-props-review.tsx` |
| `.riso-stamp` | `1063-1093` | A season's state: inline-flex, mono `0.625rem`, weight 500, `0.16em` caps, `padding: 0.375rem 0.5rem 0.3125rem`, `border: 1.5px solid currentColor` | `.open` → paper text on **`--riso-red-text`** fill and border; `.final` → paper on ink; `.scoring` → ink outline; `.upcoming` → 50% ink outline | `components/competition-stamp/competition-stamp.tsx:41` (`` `riso-stamp ${state}` ``); used on the overview, dashboard, competitions list, admin competitions, admin stats |
| `.riso-banner` | `1100-1115` | The banners above the navbar: ink ground, paper text, mono `0.6875rem`/`0.16em` caps; links inherit colour and are underlined | `.alarm` → `--riso-red` ground | `components/status-indicators/status-indicator.tsx:22-28`: variants `info`, `accent`, `success` → `riso-banner`; `warning`, `danger` → `riso-banner alarm` |
| `.riso-banner-act` | `1119-1142` | A control on a banner: inherits font and colour, underlined with `border-bottom: 1px solid currentColor`, no box | `:hover:not(:disabled)` → `opacity: 0.72`; `:disabled` → `opacity: 0.5`; `:focus-visible` → 2px `currentColor` outline, offset 3px | `components/status-indicators/impersonation-indicator.tsx:45` ("Stop impersonating") |
| `.riso-field` | `1172-1185` | The trigger a select opens from: no box, a 22%-ink rule underneath, ink text | `:focus`, `:focus-visible` → ink rule, no outline/ring | `ui/select.tsx:27` (`SelectTrigger`) |
| `.riso-pick` | `1394-1410` | A filter trigger sized to its content: `width: auto; height: auto; gap: 0.75rem`, mono `0.6875rem`/`0.12em` caps, `padding-bottom: 0.25rem`; un-clamps the value (`[class*="line-clamp"] { overflow: visible }`); icon at `opacity: 0.38` | — | `SelectTrigger className="riso-pick"` at `calibration-sheet.tsx:317,341`, `open-props.tsx`, `app/admin/forecast-progress/competition-picker.tsx`, `forecast-progress/page.tsx` |
| `.riso-pick-list` | `1416-1436` | The panel a filter opens: mono, uppercase; rows `0.6875rem`/`0.1em`, `padding` 0.4375rem top and bottom | `.riso-menu-item .n` → right-aligned tabular count at `opacity: 0.6`; `.riso-menu-item[aria-current="true"]` → bold | `SelectContent className="riso-pick-list"` in the same files; `components/prop-list/bucket-picker.tsx` (a `DropdownMenuContent`, with `aria-current` at `:60`) |

Note on naming: CLAUDE.md lists "`.seg` (a segmented filter bar)" and its backtick trap says "Write `.seg`". **The class in the code is `.riso-seg`; no `.seg` class exists anywhere.**

#### The `.hxf` form vocabulary

Defined in `globals.css`, unlayered, so one copy serves a full-page form and a portalled dialog. `hxf` is added by `FormSheet` (`<div className="hxf form">`, `form-sheet.tsx:118`), by `DialogContent` and `AlertDialogContent` (`"riso-dialog hxf …"`), and by hand where a dialog footer or body needs it (`<DialogFooter className="hxf">`, `<div className="hxf">`).

| Selector | Lines | What it does | Markup contract |
|---|---|---|---|
| `.hxf` | `508-516` | Declares the aliases (7.5) | Any wrapper |
| `.hxf.form` | `517-519` | `max-width: 34rem` | The page form wrapper |
| `.hxf .field` | `521-523` | `padding-top: 2rem` — a control sits *under* its air | `<div class="field">` per control |
| `.hxf .field > label`, `.hxf .field > .lbl` | `524-533` | The label: block, mono `0.6875rem`/`0.12em` caps, 70% ink, `padding-bottom: 0.5rem` | A direct-child `<label for>` or `<span class="lbl" id>` |
| `.hxf .field .opt` | `534-536` | Faint ink | `<span class="opt"> · optional</span>` inside the label |
| `.hxf .field input[type="text"]`, `input[type="email"]`, `textarea` | `538-554` | Field on a rule: Archivo `1rem`/`1.5`, no ground, no box, `border-bottom: 1px solid var(--rule)`, `padding: 0 0 0.5rem`, no outline, `resize: vertical` | **Only `type="text"` and `type="email"` are styled.** An `<input>` with no `type` attribute, or `type="number"`/`"search"`/`"password"`, gets nothing |
| `.hxf .field textarea` | `555-557` | `min-height: 4.5rem` | |
| `…input:focus`, `…textarea:focus` | `558-561` | Rule turns ink. There is no focus ring: the rule *is* the focus state | |
| `…::placeholder` | `562-565` | Faint ink | |
| `.hxf .field.bad input`, `textarea`, `.pick` | `566-570` | Rule turns `--red` | `field bad` on the wrapper |
| `.hxf .field .pick` | `572-590` | A native `<select>` as a rule: mono `0.8125rem`/`0.08em`, `appearance: none`, hairline underneath | `<select class="pick">` — used only at `new-prop-form.tsx:230,281` |
| `@media (pointer: coarse) { .hxf .field .pick { font-size: 1rem } }` | `593-595` | Stops iOS zoom on focus | |
| `.hxf .field .under` | `597-603` | Row under the control: flex, baseline, space-between, `gap: 1.5rem`, `padding-top: 0.5rem` | `<div class="under">` holding `.hint` and `.count` |
| `.hxf .field .hint` | `604-607` | 70% ink, `0.8125rem` | `<span class="hint">` |
| `.hxf .field .count`, `.count.over` | `608-617` | Mono `0.6875rem` tabular, faint; `.over` → red-text | `<span class="count">12/300</span>` |
| `.hxf .field .bad-msg` | `618-625` | Field error: mono `0.6875rem`/`0.12em` caps, red-text, `padding-top: 0.5rem` | `<p class="bad-msg">` |
| `.hxf .pair`, `.hxf .pair .field` | `627-634`, `737-742` | Two fields side by side: `grid-template-columns: 1fr 1fr; gap: 0 2rem`; one column under `46rem` | `<div class="pair">` |
| `.hxf .submitrow` | `636-644` | Flex, centred, `flex-wrap: wrap`, `gap: 1rem 1.5rem`, `padding-top: 2.5rem` | `<div class="submitrow">` |
| `.hxf .submit` | `645-671` | **The one filled block**: `flex: 1 1 auto`, `padding: 1.0625rem 1.25rem`, ink ground, paper text, no border/radius, mono `0.8125rem`/`0.16em` caps weight 700, `text-align: left`, `transition: background-color 120ms ease` | `:hover:not(:disabled)` → `--red`; `:focus-visible` → `2px solid var(--red)` outline, offset 3px; `:disabled` → faint-ink ground, default cursor |
| `.hxf .submit .arrow` | `672-677` | `float: right; margin-left: 2rem` | `<span class="arrow" aria-hidden="true">→</span>` as the button's last child |
| `.hxf .submit.danger` | `698-703` | Destructive twin: red ground; hover → ink | `class="submit danger"` (`user-actions-cell.tsx:219`, `user-detail-card.tsx:405`) |
| `.hxf .quit` | `678-696`, `785-788` | Cancel / secondary: text on a rule. Mono `0.6875rem`/`0.12em` caps, 70% ink, `border-bottom: 1px solid` 40% ink, `padding: 0 0 0.25rem`, `white-space: nowrap`, no underline | `:hover` → red-text and red-text rule; `:focus-visible` → red outline, offset 3px. Works on `<button>` or `<a>` |
| `.hxf .failed`, `.failed .lbl`, `.failed p` | `705-722` | The server's refusal: `margin-top: 2rem; border-left: 3px solid var(--red); padding: 0.125rem 0 0.125rem 1rem`; label mono caps red-text; message `0.875rem` 70% ink | `<div class="failed" role="alert"><span class="lbl">…</span><p>…</p></div>` |
| `.hxf .borrowed …` | `726-735` | Re-colours shadcn utility classes inside a borrowed editor: `.border` and `[class*="border-input"]` → `--rule`; `.text-foreground` → ink; `.text-muted-foreground` → 70% ink | `<div class="borrowed">` — only at `new-prop-form.tsx:306,321` |
| `.hxf .field .opts`, `.row`, `.n`, `.drop`, `.foot`, `.add`, `.count` | `1190-1271` | The options editor: grid of rows (`2rem 1fr`; `2rem minmax(0,1fr) 1.75rem` when the list `:has(.drop)`); faint mono row numeral; `×` remove control (hover red-text, disabled `opacity: 0.35`); foot with `+ Add option` (text on a rule) and a `n/max` count | `components/forms/options-editor.tsx:42-97`; read-only variant in `prop-edit-dialog.tsx` |
| `.hxf .choose`, `label`, `input`, `.what`, `.who` | `1276-1350` | A radio/checkbox list where the whole row is the label: grid `max-content minmax(0,1fr)`, `gap: 0 0.75rem`, `0.9375rem`. Input: `appearance: none`, a `0.75rem` square with a 1px 70%-ink border; `:checked` fills with ink. A **checkbox** is `0.875rem` and when checked carries an X knocked out in `--paper`, drawn with two 45° `linear-gradient`s at `background-size: 62% 62%`. `:focus-visible` → red outline, offset 2px. `.what` is muted; `label:has(input:checked) .who` is bold | `<div class="choose" role="radiogroup|group"><label><input type="radio|checkbox"><span><span class="who">…</span><span class="what"> — …</span></span></label>…</div>` |
| `.hxf .picker`, `.none`, `.car` | `1353-1387` | The control a picker opens from: full-width flex button, Archivo `1rem`, rule underneath, `padding: 0 0 0.5rem` | `:hover:not(:disabled)` → ink rule; `:focus-visible` → red outline, offset 3px; `:disabled` → faint. `.none` = placeholder (faint); `.car` = the `▾` caret (faint, `0.75rem`). Used by both date pickers and the member picker in `invite-member-dialog.tsx` |

**The React API over it** — `components/form-sheet/form-sheet.tsx`:

| Export | Props | Renders |
|---|---|---|
| `Field` (`:21-70`) | `label: string`; `htmlFor?: string`; `labelId?: string`; `optional = false`; `hint?: string`; `count?: [number, number]` (`[used, limit]`); `error?: string`; `children` | `<div className={error ? "field bad" : "field"}>` → a `<label htmlFor>` if `htmlFor` is given, else `<span className="lbl" id={labelId}>`; label text plus `<span className="opt"> · optional</span>` when `optional`; then `children`; then, if `hint` or `count`, `<div className="under"><span className="hint">{hint}</span>{count && <span className={count[0] > count[1] ? "count over" : "count"}>{count[0]}/{count[1]}</span>}</div>`; then `{error && <p className="bad-msg">{error}</p>}`. Docstring: "`htmlFor` is omitted for a group of inputs that has no single labelable element — an options editor, a date picker — and those pass `labelId` instead so the group can point at the label itself." |
| `Refusal` (`:73-80`) | `message: string` | `<div className="failed" role="alert"><span className="lbl">That didn&apos;t save</span><p>{message}</p></div>` |
| `FormSheet` (`:86-122`) | `title: string`; `kicker: string`; `back?: { href: string; label: string }`; `lede?: string`; `extraCss = ""`; `children` | `<div className="hxp"><style …sheetCss + extraCss /><div className="col"><header className="masthead"><h1>{back ? <Link href={back.href}>{title}</Link> : title}</h1></header><h2 className="kicker"><span>{kicker}</span>{back && <Link className="aside" href={back.href}>← {back.label}</Link>}</h2>{lede && <p className="lede">{lede}</p>}<div className="hxf form">{children}</div></div></div>` |

Users of `FormSheet`: `components/forms/new-prop-form.tsx:198`, `app/props/suggest/suggest-prop-form.tsx:103`, `app/admin/announcements/announcement-form.tsx:176`, `app/admin/users/[userId]/email/send-email-form.tsx:83`, `app/unsubscribe/unsubscribe-sheet.tsx:132`. `Refusal` is also used inside dialogs (`competition-row.tsx:186`, `resolution-dialog.tsx:302`, `prop-edit-dialog.tsx:184`, `create-edit-competition-form.tsx:217`).

### 7.7 The design rules and the three traps

Quoted from `CLAUDE.md` ("Design Language"), each with one concrete instance.

#### Rules

| Rule (verbatim) | Example in the code |
|---|---|
| "**Flat**: depth is a hairline, never a shadow, and nothing is rounded." | `.riso-menu { … border: 2px solid var(--riso-ink); border-radius: 0; box-shadow: none; }` (`globals.css:378-384`); comment `:376-377`: "depth on a printed sheet comes from the rule, not a drop shadow." The one exception is the avatar, `.riso-icon-btn.is-avatar { border-radius: 9999px }` (`:303`) |
| "**Two rule weights, two meanings**: 2px ink opens a section, a 1px hairline separates two items." | Section head: `.hxp h2.kicker { … border-bottom: 2px solid var(--ink); }` (`prop-list/sheet.tsx:71`). Item separator: `--rule: color-mix(in oklab, var(--ink) 22%, transparent)` used as `border-bottom: 1px solid var(--rule)`. (The navbar and dialogs use a third weight, 3px, for the outer frame: `globals.css:220,469`) |
| "**Numerics are mono + tabular**: scores, counts, ranks, percentages." | `.hxp .pen { font-family: var(--font-roboto-mono), ui-monospace, monospace; font-variant-numeric: tabular-nums; font-size: 0.8125rem; }` (`prop-list/sheet.tsx:170-174`), rendered by `Penalty` as `value.toFixed(3)` |
| "**Kickers**: section and field labels are uppercase mono, ~0.625–0.6875rem at 0.12–0.16em tracking." | Field label: `.hxf .field > label { font-size: 0.6875rem; letter-spacing: 0.12em; text-transform: uppercase; }` (`globals.css:524-533`). Section kicker is larger: `0.75rem`/`0.16em`, red-text (`prop-list/sheet.tsx:62-68`) |
| "**Red is the second ink**, and it is spoken for: "this is you", "this failed", "this is still live". Don't spend it on decoration." | You: `row.isCurrentUser ? "mine"` on the standings row and dot (`standings.tsx:598,622`). Failed: `.hxf .failed { border-left: 3px solid var(--red) }` (`globals.css:705-709`). Still live: `liveLast && i === last ? "bar live"` on the bar for the period still being counted (`app/admin/stats/bar-chart.tsx:42`); `.riso-stamp.open` (`globals.css:1076-1080`) |
| "**No raw Tailwind palette colours** (`bg-green-100`, `text-red-600`) anywhere." | A grep for `(bg\|text\|border\|ring\|fill\|stroke)-(red\|green\|blue\|…)-NNN` over `app/` and `components/` returns nothing. The status banners are the worked example: five hues became two inks (`status-indicator.tsx:13-28`) |

#### Traps

| Trap (verbatim) | Example in the code |
|---|---|
| "**A backtick inside an injected CSS string terminates it** — including in a CSS comment. Write `.seg`, never the backticked form, inside a `*Css` literal." | Comments inside the literals name classes bare: `/* The bar itself is .riso-seg, from globals. … */` (`setting-toggle.tsx:27`); `/* the filter controls are styled in globals.css as .riso-pick */` (`calibration-sheet.tsx:53`). Several strings carry the guard comment "Module-level constant, no interpolation: this is a stylesheet, not content." (`forecast-stats.tsx:17`, `ledger-css.ts:14`, `competition-overview.tsx:15`). `globals.css` itself is a real stylesheet, so its comments *do* use backticks freely (e.g. `:504`, `:874-876`) — do not copy a globals comment into a `*Css` string |
| "**Radix portals dialogs, menus, popovers and toasts to `document.body`**, so a rule scoped under a page class can never reach them. Anything inside a portal is styled by a `.riso-*` class in globals." | `DialogContent` is rendered inside `<DialogPortal>` (`ui/dialog.tsx:35-51`) and so carries `riso-dialog hxf` rather than relying on `.hxp`. `globals.css:449-455`: "Radix portals dialog content to document.body, so a rule scoped under a page's own class can never reach it. The riso tokens are already on :root, so a portalled panel can read them — it was only ever the selectors that were out of reach." That is the whole reason `.hxf` lives in globals and re-declares the aliases itself |
| "**A sheet must inject every `*Css` it imports.** Forgetting silently yields an unstyled control rather than an error." | `app/account/account-details.tsx:138-140` injects `sheetCss + ownCss + notifyCss + toggleCss`: `toggleCss` belongs to `SettingToggle`, two components down, and nothing would complain if it were dropped. `EmailBodyField` avoids the trap by injecting its own string; its comment (`email-body-field.tsx:12-13`): "injected here because a sheet must inject every Css it uses." |

### 7.8 shadcn

`components.json` (whole file): `"style": "new-york"`, `"rsc": true`, `"tsx": true`, `"tailwind": { "config": "tailwind.config.ts", "css": "app/globals.css", "baseColor": "zinc", "cssVariables": true, "prefix": "" }`, `"aliases": { "components": "@/components", "utils": "@/lib/utils", "ui": "@/components/ui", "lib": "@/lib", "hooks": "@/hooks" }`. The `tailwind.config.ts` it names does not exist; there is no `iconLibrary` key (new-york's default icon set, `@radix-ui/react-icons`, is what the vendored files import).

#### Primitives in `components/ui/`

| File | Built on (version in `package.json`) | Restyled with riso classes? | Used by |
|---|---|---|---|
| `alert-dialog.tsx` | `@radix-ui/react-alert-dialog` `^1.2.1` | **Yes.** Overlay `riso-scrim`; content `riso-dialog hxf`; footer `riso-dialog-footer`; title `riso-dialog-title`; description `riso-dialog-desc`; `AlertDialogAction` is `className="submit"`, `AlertDialogCancel` is `"quit mt-2 sm:mt-0"` | `app/admin/competitions/competition-row.tsx`, `components/members/members-sheet.tsx` |
| `button.tsx` | `@radix-ui/react-slot` `^1.5.0`, `class-variance-authority` `^0.7.1` | **No.** Stock shadcn: `rounded-md`, `shadow`, indigo `bg-primary`; variants `default`, `destructive`, `outline`, `secondary`, `ghost`, `link`; sizes `default` (`h-9 px-4 py-2`), `sm`, `lg`, `icon` (`h-9 w-9`). In the app it is only ever a carrier for a riso class that overrides it | `navbar.tsx`, `theme-toggle.tsx`, `mobile-dropdown-item.tsx`, `bug-report-button.tsx`, `user-status.tsx` (all with `riso-icon-btn` or `riso-kicker`), `ui/calendar.tsx` |
| `calendar.tsx` | `react-day-picker` `^10.0.2`; icons from `lucide-react` | **From outside.** The file is stock shadcn (accent "today", primary selected day, `rounded-md`). Both pickers pass `className="riso-cal"` and `classNames={{ today: "riso-today" }}`, and `.riso-cal` (unlayered) overrides the baked-in utilities | `ui/date-picker.tsx`, `ui/date-time-picker.tsx` |
| `command.tsx` | `cmdk` `^1.1.1`; `DialogProps` type from `@radix-ui/react-dialog`; `Search` from `lucide-react` | **Yes.** Root `riso-menu`; input wrapper `riso-cmd-top`; input `riso-cmd-input`; group `riso-cmd-group`; separator `riso-menu-sep`; item `riso-menu-item`. `CommandEmpty` is plain (`py-6 text-center text-sm`). `CommandDialog` and `CommandShortcut` are exported but unused | `components/members/invite-member-dialog.tsx` |
| `date-picker.tsx` | `date-fns-tz` `^3.2.0`, `calendar`, `popover` | **Yes** (`.picker`, `.riso-cal`). Not a shadcn file; app-authored | `components/forms/create-edit-competition-form.tsx` |
| `date-time-picker.tsx` | same | **Yes** (`.picker`, `.riso-cal`, `.riso-clock`) | `components/forms/new-prop-form.tsx` |
| `dialog.tsx` | `@radix-ui/react-dialog` `^1.3.1`; `Cross2Icon` from `@radix-ui/react-icons` | **Yes.** Overlay `riso-scrim fixed inset-0 z-50 …`; content `riso-dialog hxf fixed left-[50%] top-[50%] z-50 grid w-full max-w-lg translate-x-[-50%] translate-y-[-50%] gap-4 duration-200 …` with fade and zoom-95 animations; close `riso-dialog-close absolute right-4 top-4`; footer `riso-dialog-footer flex flex-col-reverse sm:flex-row sm:justify-end`; title `riso-dialog-title`; description `riso-dialog-desc`. Header is stock (`flex flex-col space-y-1.5 text-center sm:text-left`) | 12 files (admin dialogs, account, bug report, invite member, prop edit, resolution, create competition) |
| `dropdown-menu.tsx` | `@radix-ui/react-dropdown-menu` `^2.2.1`; `CheckIcon`, `ChevronRightIcon`, `DotFilledIcon` from `@radix-ui/react-icons` | **Mostly.** Content and sub-content `riso-menu`; item `riso-menu-item`. Not restyled: sub-trigger, checkbox item and radio item (stock `focus:bg-accent`), label (`px-2 py-1.5 text-sm font-semibold`), and **the separator, still `-mx-1 my-1 h-px bg-muted`** — callers must add `riso-menu-sep` themselves | `user-status.tsx`, `competition-row.tsx`, `user-actions-cell.tsx`, `members-sheet.tsx`, `bucket-picker.tsx` |
| `navigation-menu.tsx` | `@radix-ui/react-navigation-menu` `^1.4.1`; `ChevronDownIcon` from `@radix-ui/react-icons` | **From outside.** Stock shadcn (`bg-background`, `hover:bg-accent`, `rounded-md` viewport with `bg-popover` and `shadow`). Callers add `riso-kicker` to triggers/links and `riso-menu` to content; `.riso-nav button, a { border-radius: 0 }` squares the rest. Not portalled: the viewport renders inline under the bar | `navbar.tsx`, `dropdown-navbar-item.tsx` |
| `popover.tsx` | `@radix-ui/react-popover` `^1.3.1` | **Yes.** Content `z-50 w-72 riso-menu p-4 outline-hidden …`; defaults `align = "center"`, `sideOffset = 4`; portalled | both date pickers, `invite-member-dialog.tsx` |
| `select.tsx` | `@radix-ui/react-select` `^2.4.1`; `CaretSortIcon`, `CheckIcon`, `ChevronDownIcon`, `ChevronUpIcon` from `@radix-ui/react-icons` | **Mostly.** Trigger `riso-field flex h-9 w-full items-center justify-between whitespace-nowrap px-0 py-2 text-sm …`; content `riso-menu`, `position = "popper"`; item `riso-menu-item`. Separator still `bg-muted` (unused by the app) | `calibration-sheet.tsx`, `forecast-progress/competition-picker.tsx`, `open-props.tsx` |
| `sheet.tsx` (the Radix side drawer, **not** a CSS "sheet") | `@radix-ui/react-dialog` `^1.3.1`; `Cross2Icon` | **Yes.** Overlay `riso-scrim`; panel `riso-drawer fixed z-50 gap-4 p-6 …` with `side` variants `top`/`bottom`/`left`/`right` (default `right`; `left` = `inset-y-0 left-0 h-full w-3/4 border-r … sm:max-w-sm`); close `riso-drawer-close`. `SheetTitle` (`text-lg font-semibold text-foreground`) and `SheetDescription` (`text-sm text-muted-foreground`) are stock | `navbar.tsx`, `mobile-dropdown-item.tsx` (the mobile nav drawer only) |
| `spinner.tsx` | `Loader2Icon` from `lucide-react` | No (`size-4 animate-spin`, `role="status"`, `aria-label="Loading"`) | `invite-member-dialog.tsx` only |
| `toast.tsx` / `toaster.tsx` | `@radix-ui/react-toast` `^1.3.1`; `Cross2Icon` | **Yes** — see 7.11. `ToastAction` is stock shadcn and unused | `app/layout.tsx` |
| `page-loading.tsx` | — | Wraps `LoadingSheet`: `PageLoading({ text = "Loading..." })` → `<LoadingSheet label={text} />` | `app/competitions/loading.tsx` |

Absent from `components/ui/` (so not available as primitives): `input`, `label`, `textarea`, `checkbox`, `radio-group`, `switch`, `tabs`, `tooltip`, `card`, `badge`, `table`, `form`, `avatar`, `skeleton`. Forms use native elements under `.hxf`.

#### Dependencies no file imports

| Package | In `package.json` | Evidence |
|---|---|---|
| `@radix-ui/react-label` | `^2.1.17` | `grep -r "react-label"` over `app components lib hooks` → no matches. There is no `components/ui/label.tsx` |
| `@tanstack/react-table` | `^9.3.1` | `grep -r "react-table"` → no matches. Every table is hand-built grids or a plain `<table>` |
| `date-fns` | `^4.4.0` | `grep 'from "date-fns"'` → no matches; needed only as a peer of `date-fns-tz` and `react-day-picker` |

Checked and **in use**: `@radix-ui/react-icons` `^1.3.2` (six `components/ui` files: `sheet`, `navigation-menu`, `toast`, `dialog`, `dropdown-menu`, `select`); `cmdk` (`ui/command.tsx:5`); `swr` `^2.5.1` (`hooks/useCurrentUser.ts:3`, `hooks/useFeatureFlag.ts:3`); `marked` `^18.2.1` (`lib/email-markdown.ts:1`); `markdown-to-jsx` `^9.10.6` (`components/markdown.tsx:1`); `@radix-ui/react-navigation-menu`; `@radix-ui/react-slot`; `server-only` (many `lib/` files).

### 7.9 Charts

**CLAUDE.md is wrong.** It says "**Charts**: Recharts for score visualization". Verified: `recharts` is not in `package.json` (dependencies or devDependencies), `node_modules/recharts` does not exist, and `grep -r recharts app components lib hooks .storybook` returns nothing. No charting library of any kind is installed (no d3, visx, chart.js, nivo, victory).

Every visualisation is hand-rolled: absolutely-positioned `<span>`s with inline `left`/`width`/`height` percentages on a CSS-drawn rule, plus two small inline SVGs. The shared idea is one fixed axis per page so marks in different rows can be compared by eye.

| Visualisation | File:lines | Drawn with | Inputs | Axes | Interaction |
|---|---|---|---|---|---|
| **The common axis** (awaiting / resolved prop lists) | `components/prop-list/layout-axis.tsx:327-339` (head), `:388-436` (row); CSS `axisCss` `:11-221` | `<div class="plot">`: `.axisline`, five `.grid` spans at 0/25/50/75/100% (`.mid` at 50), optional `.tail` (`left: min(you, truth)`, `width: |you − truth|`), `.them` (field average), `.truth` (0 or 1), `.you`, and a `.val` label (`at-start` when `you ≤ 0.06`, `at-end` when `≥ 0.94`) | `PropView[]` → lines with `yourForecast`, `communityAverage`, `outcome` | X: probability 0–100%, ticks `0%`, `50%`, `100%`. No Y: one row per prop (or per option of a choice prop) | None on the plot. Claims link to the prop; the section head can be a bucket picker. Legend: "Your forecast", "Field average", "What happened" (resolved only) |
| **User score sheet** | `components/user-scores/user-scores.tsx:281-326` | Same marks as above, without `.them` | `ScoreSection[]` (per-category, or one flat list) | Same 0–100% axis | `.riso-seg` "By category / All", stored in `?by=all` via `router.replace` (`:149-166`) |
| **Prop sheet: your forecast** (binary) | `components/prop-sheet/entry.tsx:163-256` (`Gauge`), `:126-154` (`Ticks`, `Scale`) | `<div class="gauge" role="slider">` with `.axisline`, nine `.grid` ticks at 10–90% (`.mid` at 50), optional `.crowd`, the `.mark`, and a `.hint` when unset | `value: number \| null`, `crowd?`, `hint?`, `disabled` | 0–100%, labels `0%`/`50%`/`100%` | **Draggable.** Pointer down/move with pointer capture sets `snap((clientX − left) / width)` (whole percents). Keys: ←/↓ −1%, →/↑ +1%, with Shift ±10%, Home 0, End 100 (from 50% if unset). ARIA `valuemin 0`, `valuemax 100`, `valuenow`, `valuetext "Not set"`/`"NN%"` |
| **Prop sheet: typed forecast** | `components/prop-sheet/prop-sheet.tsx:506-537` | The big figure is a button; clicking swaps it for a text input | `local` | — | Commit on blur or Enter, cancel on Escape; `title="Type a value"` |
| **Prop sheet: the field** | `components/prop-sheet/prop-sheet.tsx:592-651` | One row per forecaster: `<Ticks />`, a full-height `.grid.avg` at the field mean, optional `.tail` to the truth, `.mark` (`.mine` for the reader), `.truth` | `field: FieldEntry[]`, `summary.average/low/high`, `truth` | 0–100%; right column prints the percent and, once resolved, `((forecast − truth) ** 2).toFixed(3)` | Sort toggle button `Forecast ↓/↑` (`:596-602`) |
| **Prop sheet / open props: choice options** | `prop-sheet.tsx:454-502`; `open-props.tsx:273-302` | Per option: `<Ticks />`, `.crowd` at the option's community average, `.mark.mine` at yours; a `PercentField` box | `prop.options`, per-option values | 0–100% | Typed percent per option (`entry.tsx:262-305`: commit on blur/Enter, Escape reverts, clamped 0–100, rounded). A "Must total 100%" line for one-of props |
| **Open props list: inline gauge** | `components/open-props/open-props.tsx:293-302` | `Gauge` + `PercentField` per row | each prop's forecast and community average | 0–100% | Same drag/keyboard as above |
| **Standings board** | `components/standings/standings.tsx:370-390` (constants), `:481-493` (`Axis`), `:572-585` (head), `:617-650` (rows) | `<span class="plot">` with `.axisline`, eleven `.grid` stops every 0.05 (the 0.25 stop is `.grid.coin`), one `.dot` per forecaster (`.mine`, `.partial`), and `.tick`s for category scores in an expanded row | `CompetitionScore` (overall + per-category scores, incomplete user ids), `categories` | X: **Brier score, fixed 0–0.5** (`AXIS_FROM = 0`, `AXIS_TO = 0.5`, `STEP = 0.05`); head labels `0.0`, `0.25`, `0.5`; `COIN_FLIP = 0.25` sits mid-axis; scores past 0.5 clamp to the end | Each row is a `<button aria-expanded>`; click expands the forecaster's category scores on the same axis plus an "Every forecast →" link. A link toggles partial forecasters |
| **Forecast stats: most divisive** | `components/forecast-stats/forecast-stats.tsx:296-315` (`Axis`), `:452-506` | `.box` from the 25th to the 75th percentile (omitted when `n < MIN_FOR_BOX`), `.mark.mine-mark` at the reader's forecast | `data.spreads` (`p25`, `p75`, `n`, `yours`) | 0–100%, grid at 0/25/50/75/100; right column "Spread" = `pct(p75 − p25)` and `n=…` | **Tooltip panel**: `<span class="tip" role="tooltip">` listing 25th / 75th / You. Opens on `pointerenter` for a mouse/pen, toggles on `pointerdown` for touch (`:349-361`). Column head is a sort button with `↓`/`↑` |
| **Forecast stats: boldest takes** | same file `:538-601` | `.gap` (from forecast to crowd mean), `.avg`, `.mark`; the gap figure is positioned with a `--mid` custom property | `data.boldest` (`forecast`, `crowdMean`, `userName`) | 0–100% | Same tooltip (Crowd average / the forecaster), sortable by gap |
| **Forecast stats: certainty** | same file `:620-650` | `.box` centred on 50%: `left: 0.5 − certainty`, `width: certainty × 2` | `data.certainties` | 0–100% | Tooltip `Certainty ±NN%`, sortable. The three views are tabs chosen by `?view=` |
| **Calibration: reliability diagram** | `app/standalone/calibration/calibration-sheet.tsx:162-250` | An **inline SVG** (`viewBox="0 0 100 100"`, `preserveAspectRatio="none"`, `aria-hidden`) draws only the grid lines at 25/50/75 (`strokeOpacity 0.1`) and the dashed diagonal (`strokeDasharray="4 4"`, `strokeOpacity 0.45`), all `vectorEffect="non-scaling-stroke"`. The data are HTML: one absolutely-positioned red square per bucket at `left: meanPredicted%`, `bottom: observedFrequency%`, side `max(9, min(26, 9 + √share × 34))` px | `CalibrationBucket[]` from `computeCalibration` (`binStart`, `binEnd`, `count`, `meanPredicted`, `observedFrequency`) | X "What you said" 0–100%; Y "What happened" 0–100%; ticks at 0/25/50/75/100 on both | Native `title` on each square: `"70–80%: 12 forecasts"`. Two `Select` filters (competition, period) recompute client-side. A "By band" table repeats the data |
| **Admin stats: bar charts** | `app/admin/stats/bar-chart.tsx:10-94`; CSS in `statsCss` | A CSS grid of `repeat(n, minmax(0, 1fr))` columns (gap `0.1875rem` past 20 bars, else `0.375rem`); each `.stack` holds an optional `.n` count and a `.bar` whose `height` is `(count / max) × 100%`; the last bar is `.bar.live` (red) when `liveLast`. A second grid row prints axis labels, every `labelEvery`-th counted back from the last | `points: { start: Date; count: number }[]`, `label(d)`, `liveLast`, `showValues`, `labelEvery`, `selected`, `onSelect` | X: time buckets (UTC). Y: implicit, scaled to the maximum (`Math.max(1, …)`); no Y axis or gridlines | Without `onSelect`: static, `role="img"` with an `aria-label` listing every bar. With `onSelect`: every bar is a `<button aria-pressed>` that reports itself on `mouseenter`, `focus` and `click` |
| **Admin stats: active users** | `app/admin/stats/active-users-chart.tsx:74-136` | `BarChart` + a `.riso-seg` Daily / Weekly / Monthly switch + a readout line | `stats.activeUsers.{daily, weekly, monthly}` (all three arrive at once) | Daily: 30 bars, label every 7th, no values. Weekly: 26 bars, label every 4th. Monthly: 12 bars, every label, values printed | Pointing at / focusing / tapping a bar updates the `aria-live="polite"` readout (`when`, `N people`, and "so far" on the last bar); changing the view resets the pick |
| **Admin stats: sign-ups by month, forecasters by week** | `app/admin/stats/stats-sheet.tsx:347-360` | `BarChart` (static) | `stats.signupsByMonth`, `stats.forecastersByWeek` (12 each) | Month / week-start labels, UTC | None |
| **Forecast progress meter** | `app/admin/forecast-progress/forecast-progress-meter.tsx:68-98` | `<span class="meter">`: `.axisline`, eleven `.grid` stops at 0–100 by tens (`.goal` at 100, printed heavier), `.done` with `width: pct%`, and a square `.mark` at `left: pct%` when `pct > 0`; `.meter.unknown` prints an empty axis | `value: number \| null` (fraction, clamped to 0–1) | Shared 0–100 axis down the column | None |
| **Loading skeleton** | `components/stop-sheet/loading-sheet.tsx:82-116` | Blocks of fixed widths `["78%", "54%", "88%", "42%", "70%", "60%"]` | `rows = 6` | — | `role="status"` |
| **Landing page gauge** | `components/signed-out-landing.tsx:564-674` | Two stacked **inline SVGs** (`viewBox="0 0 1000 700"`): a dial arc (`R = 430`, 140° sweep, centre `500,620`, `strokeWidth 11`, `strokeOpacity 0.28`) with major ticks at 0/.25/.5/.75/1 and minor ticks at the eighths, a hub circle; and a red tapered needle path rotated to `resting = 0.56`, screened with a halftone CSS mask | none (decorative, `aria-hidden`) | — | None. The needle wavers: `animation: hx3-waver 11s ease-in-out infinite`, disabled under `prefers-reduced-motion: reduce` (`:170-183`). Rendered twice: full-bleed (`.gauge`) and cropped in-flow (`.gauge-inline`, `viewBox="0 130 1000 570"`) |
| **Big offset numerals** (not a chart, but the signature device) | `dashboard-view.tsx:326-336` (`Rank`), `competition-view/sheet.tsx:340-350` (`BigRank`), `user-scores.tsx:202-207`, `stop-sheet.tsx:178-183`, landing `:696-701` | Two overlaid spans: `<span class="ghost" aria-hidden="true">` in red, translated by `--offset` (6px, or `0.075em` on the stop sheet), under `<span class="top-ink">` | A rank ordinal, a score, an error code | — | None |

The dashboard has no chart: ranks and scores only.

### 7.10 Markdown on the client

Two different renderers, for two different jobs.

#### `markdown-to-jsx` `^9.10.6` — prop text and notes

`components/markdown.tsx:17-49`, `MarkdownRenderer({ children: string, className?: string })`:

```tsx
<Markdown
  options={{
    overrides: {
      a: { component: "a", props: { className: "riso-md-link", target: "_blank", rel: "noopener noreferrer" } },
      strong: { component: "strong", props: { className: "font-semibold" } },
      em: { component: "em", props: { className: "italic" } },
    },
  }}
  className={className}
>
  {children}
</Markdown>
```

| Aspect | Fact |
|---|---|
| Overrides | Exactly three: `a`, `strong`, `em` |
| Link attributes | `class="riso-md-link"`, `target="_blank"`, `rel="noopener noreferrer"` on **every** link, including same-site ones |
| Other options | None set. So `markdown-to-jsx`'s defaults apply: raw HTML in the source is parsed into React elements (`disableParsingRawHTML` is not set), headings, lists, images, tables and code are all rendered, and the wrapper element is chosen by the library (`forceBlock`/`forceInline`/`wrapper` not set) |
| Sanitisation | None of the app's own; no DOMPurify anywhere in the repo. What protection there is comes from the library building React elements rather than HTML strings |
| Styling | Only links are coloured (`.riso-md-link`). `font-semibold` and `italic` are Tailwind utilities. Headings, lists and images inherit whatever the surrounding sheet gives them |

Every caller:

| File:line | Content | Wrapper |
|---|---|---|
| `components/prop-sheet/prop-sheet.tsx:328` | The prop's text (`prop.prop_text`) | `<h1 className="claimhead"><MarkdownRenderer className="md">…` |
| `components/prop-sheet/prop-sheet.tsx:351-353` | The prop's notes (`prop.prop_notes`) | `<p className="lede"><MarkdownRenderer className="md">…` |
| `components/prop-sheet/prop-sheet.tsx:398-400` | The resolution notes (`prop.resolution_notes`) | `<p className="lede"><MarkdownRenderer className="md">…` under an `<h2 className="kicker">Resolution</h2>` |
| `components/open-props/open-props.tsx:240` | Prop text, in each row of the open list | no `className` |
| `components/open-props/open-props.tsx:245` | Prop notes, in each row | no `className` |
| `app/admin/suggested-props/suggested-props-review.tsx:227` | A suggested prop's text | `className="md"` |
| `app/admin/suggested-props/suggested-props-review.tsx:234` | A suggested prop's notes | `className="md"` |

Everywhere else prop text is printed as a **plain string**, markdown characters and all: the awaiting/resolved lists (`layout-axis.tsx:350,381`), the competition overview docket (`competition-overview.tsx:262`), the dashboard's "Recently resolved" (`dashboard-view.tsx:508`), forecast stats (`forecast-stats.tsx:465,560`), user scores (`user-scores.tsx:250,277`). Option labels and category names are always plain.

#### `marked` `^18.2.1` — the admin email preview

`lib/email-markdown.ts` (65 lines). The docstring: "comms renders the real email from the same parser with the same options — see its `src/emails/markdown-body.tsx` — so a preview here is what the reader gets." It uses `marked` rather than `markdown-to-jsx` "because that has no way to keep single line breaks".

```ts
export const EMAIL_MARKDOWN_OPTIONS = { gfm: true, breaks: true } as const;

export function isSafeHref(href: string): boolean {
  try {
    const { protocol } = new URL(href);
    return protocol === "https:" || protocol === "http:" || protocol === "mailto:";
  } catch {
    return false;
  }
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

const renderer = new Renderer();
// Raw HTML, block or inline: the characters as typed.
renderer.html = ({ text }: Tokens.HTML | Tokens.Tag) => escapeHtml(text);
renderer.link = function ({ href, tokens }: Tokens.Link) {
  const text = this.parser.parseInline(tokens);
  if (!isSafeHref(href)) return text;
  return `<a href="${escapeHtml(href)}" class="riso-md-link" target="_blank" rel="noopener noreferrer">${text}</a>`;
};
// No images in these emails: the alt text stands in.
renderer.image = ({ text }: Tokens.Image) => escapeHtml(text);

export function renderEmailMarkdown(source: string): string {
  return marked.parse(source, { ...EMAIL_MARKDOWN_OPTIONS, renderer, async: false });
}
```

| Aspect | Fact |
|---|---|
| Options | `gfm: true`, `breaks: true` (a single newline becomes `<br>`), `async: false`, plus the custom renderer |
| Raw HTML | **Escaped, not rendered**: the `html` renderer returns the source characters HTML-escaped, for both block and inline HTML |
| Links | Only `http:`, `https:`, `mailto:` become `<a>`; anything else (including relative URLs, which fail `new URL`) is printed as its link text. The link `title` is dropped |
| Images | Replaced by their escaped alt text |
| Sanitiser | **No DOMPurify or other sanitiser.** Safety rests on `marked` escaping text nodes itself plus these three overrides. The function comment: "Safe to set as inner HTML: every piece of text marked emits is escaped, and the overrides above escape the rest." |
| Where the HTML is injected | One place: `components/email-body-field/email-body-field.tsx:135-139`, `<div className="preview" dangerouslySetInnerHTML={{ __html: renderEmailMarkdown(value) }} />`, with the comment "Escaped by construction; see lib/email-markdown.ts." The input is what the admin is typing into their own form |

#### `EmailBodyField` — the write/preview field

`components/email-body-field/email-body-field.tsx:80-148`. Props: `id: string`, `value: string`, `limit: number`, `error?: string`, `registration: UseFormRegisterReturn`, `placeholder?: string`, `initiallyPreviewing = false`.

Structure: `<div className="email-body">` → its own `<style>` (`emailBodyFieldCss`) → `<Field label="Message" htmlFor={id} hint={HINT} count={[value.length, limit]} error={error}>` containing:

1. `<div className="riso-seg" role="group" aria-label="Message view">` with two buttons, `Write` (`aria-pressed={!previewing}`) and `Preview` (`aria-pressed={previewing}`).
2. `<textarea id={id} rows={14} placeholder={placeholder} hidden={previewing} {...registration} />` — it **stays mounted** while previewing, only `hidden`, "so the form's registration and the admin's cursor and undo history survive a look at the preview."
3. When previewing: the injected HTML in `<div className="preview">`, or, if `value.trim()` is empty, `<div className="preview"><p className="empty">Nothing to preview yet.</p></div>`.

The hint, verbatim: `Markdown: **bold**, *italic*, ## Section, - list, [words](https://…). Line breaks are kept. No greeting is added; write your own.`

Preview typography (`emailBodyFieldCss`): a 1px rule box, `padding: 0.875rem 1rem`, `min-height: 18rem`, `1rem`/`1.625`, `overflow-wrap: anywhere`; `h1` and `h2` both `1.3125rem`/`1.75rem` bold; `h3`–`h6` `1.0625rem` bold; discs and decimals for lists; a 2px rule for blockquotes; code in Roboto Mono `0.875rem` `pre-wrap`; links in ink rather than red ("Ink, as the email prints links, rather than the app's red.").

Used by `app/admin/announcements/announcement-form.tsx:197` and `app/admin/users/[userId]/email/send-email-form.tsx:104`.

### 7.11 Toasts

| Aspect | Fact |
|---|---|
| Library | `@radix-ui/react-toast` `^1.3.1`, wrapped in `components/ui/toast.tsx`; state in `hooks/use-toast.ts` (the shadcn store) |
| Mount point | `<Toaster />` at `app/layout.tsx:53`, inside `ThemeProvider`, after the page. Not mounted by `app/global-error.tsx`, nor in Storybook's preview |
| `Toaster` (`components/ui/toaster.tsx`) | `<ToastProvider>` → for each toast `<Toast key={id} {...props}><div className="grid gap-1">{title && <ToastTitle>}{description && <ToastDescription>}</div>{action}<ToastClose /></Toast>` → `<ToastViewport />` |
| Viewport position | `fixed top-0 z-100 flex max-h-screen w-full flex-col-reverse p-4 sm:bottom-0 sm:right-0 sm:top-auto sm:flex-col md:max-w-[420px]` — **top, full width on phones; bottom-right from `sm` up**, at most 420px wide from `md` |
| `TOAST_LIMIT` | `1` (`use-toast.ts:8`) — a new toast replaces the one showing (`[action.toast, ...state.toasts].slice(0, TOAST_LIMIT)`) |
| `TOAST_REMOVE_DELAY` | `1000000` ms (`:9`) — about 16.7 minutes between a toast being dismissed (`open: false`) and its record leaving the store. It is not the on-screen time |
| On-screen duration | Not set anywhere (no `duration` on `ToastProvider`, `Toast` or any `toast()` call), so Radix's default applies: `duration = 5e3` (5 s), `swipeDirection = "right"`, `swipeThreshold = 50` (`node_modules/@radix-ui/react-toast/dist/index.mjs:48-50`) |
| Variants | `default` → no extra class; `destructive` → classes `destructive group` (`toast.tsx:29-34`) |
| Root classes | `riso-toast group pointer-events-auto relative flex w-full items-center justify-between space-x-2 overflow-hidden p-4 pr-6 transition-all` + swipe transforms + `animate-in`/`animate-out`, `fade-out-80`, `slide-out-to-right-full`, `slide-in-from-top-full`, `sm:slide-in-from-bottom-full` |
| `.riso-toast` (`globals.css:807-842`) | Paper ground, ink text, `border: 2px solid` ink, no radius, no shadow. `.destructive` → **red border** (`--riso-red`), still paper and ink. Title `.riso-toast-title`: mono `0.6875rem`/`0.12em` caps, weight 400, ink; under `.destructive` → red-text. Description `.riso-toast-desc`: `0.875rem`, 70% ink (and the title's `[&+div]:text-xs` utility also targets it). Close `.riso-toast-close`: 38% ink, hover red-text, `absolute right-1 top-1`, hidden (`opacity-0`) until the toast is hovered or the button focused |
| API | `toast({ title?, description?, variant?, action?, …ToastProps })` returns `{ id, dismiss, update }`. Importable as a bare function (`import { toast } from "@/hooks/use-toast"`) or from the hook (`const { toast } = useToast()`); both hit the same module-level store. No call site passes `action` |

#### Toasts raised by `useServerAction` (`hooks/use-server-action.ts`)

Options: `onSuccess?`, `onError?`, `showToast = true`, `successMessage = "Operation completed successfully"`.

| Line | When | Title | Description | Variant |
|---|---|---|---|---|
| `:54-57` | The action returned `success: true` and `showToast` | `Success` | `successMessage` | default |
| `:73-77` | The action returned `success: false` and `showToast` | `Error` | `result.error` | destructive |
| `:93-97` | The action threw | `Error` | `describeThrownError(err, "An unexpected error occurred")` | destructive |

Every caller, with the success description it supplies (title is always `Success`):

| File:line | Action | `successMessage` |
|---|---|---|
| `app/admin/competitions/competition-row.tsx:69-70` | `deleteCompetition` | `Competition deleted` |
| `components/forms/create-edit-competition-form.tsx:65-66` | `createCompetition` | `Competition Created!` |
| `components/forms/create-edit-competition-form.tsx:70-71` | `updateCompetition` | `Competition Updated!` |
| `components/prop-sheet/prop-sheet.tsx:261-262` | `createForecast` | `Forecast recorded` |
| `components/prop-sheet/prop-sheet.tsx:265-266` | `updateForecast` | `Forecast updated` |
| `components/open-props/open-props.tsx:200-201` | `createForecast` | `Forecast recorded` |
| `components/open-props/open-props.tsx:204-205` | `updateForecast` | `Forecast updated` |
| `components/forecast-card/use-choice-forecast-entry.ts:77-78` | `saveChoiceForecast` | `Forecast saved!` |
| `components/forms/new-prop-form.tsx:143-144` | `createProp` | `Prop created` |
| `components/dialogs/resolution-dialog.tsx:81-82` | `resolveProp` | `Resolution updated!` |
| `components/dialogs/resolution-dialog.tsx:86-87` | `unresolveProp` | `Prop unresolved!` |
| `components/dialogs/prop-edit-dialog.tsx:47-48` | `updateProp` | `Prop updated!` |
| `components/dialogs/prop-edit-dialog.tsx:50-51` | `updatePropOptions` | `Option labels updated!` |
| `components/members/invite-member-dialog.tsx:100-101` | `addCompetitionMemberById` | `Member added successfully` |
| `components/members/members-sheet.tsx:153-154` | `removeCompetitionMember` | `Member removed` |
| `components/members/members-sheet.tsx:157-158` | `updateMemberRole` | `Role updated` |
| `app/admin/suggested-props/suggested-props-review.tsx:152-153, 159-160, 174-175` | `getSuggestedProps`, `setSuggestedPropStatus`, `getWritableCompetitions` | `showToast: false` — **no toast** on success or failure |

#### Direct `toast(` calls

| File:line | Title | Description | Variant |
|---|---|---|---|
| `app/props/suggest/suggest-prop-form.tsx:69` | `Suggestion sent` | `An admin will look at it before it goes in a season.` | default |
| `app/account/notification-settings.tsx:119` | `That didn't save` | `result.error` | destructive |
| `app/admin/announcements/announcement-form.tsx:131` | `Test queued` | `A copy is on its way to you.` | default |
| `app/admin/announcements/announcement-form.tsx:137` | `Announcement queued` | `` `Queued for ${queued} ${queued === 1 ? "person" : "people"}; ${failed} could not be queued.` `` if `failed > 0`, else `` `Queued for ${queued} ${queued === 1 ? "person" : "people"}.` `` | `failed > 0 ? "destructive" : "default"` |
| `app/admin/users/[userId]/email/send-email-form.tsx:66` | `Email queued` | `` `Queued for ${result.data.email}.` `` | default |
| `app/admin/feature-flags/feature-widget.tsx:156` | `Error` | `result.error` | destructive |
| `app/admin/feature-flags/feature-widget.tsx:163` | `defaultFlag ? "Feature flag updated" : "Default flag created"` | `` `The default for "${featureName}" is now ${enabled ? "on" : "off"}.` `` | default |
| `app/admin/feature-flags/user-level-flags-container.tsx:122` | `Error` | `result.error` | destructive |
| `app/admin/feature-flags/user-level-flags-container.tsx:129` | `Feature flag updated` | `` `${who} is now ${enabled ? "on" : "off"}.` `` | default |
| `app/admin/feature-flags/user-level-flags-container.tsx:166` | `Error` | `Failed to load users` | destructive |
| `app/admin/feature-flags/user-level-flags-container.tsx:226` | `Error` | `result.error` | destructive |
| `app/admin/feature-flags/user-level-flags-container.tsx:233` | `User-level flag created` | `` `${selected.name} is now ${enabled ? "on" : "off"} for "${featureName}".` `` | default |
| `app/admin/users/user-actions-cell.tsx:57` | `Impersonating` | `` `Now viewing as ${user.name}` `` | default |
| `app/admin/users/user-actions-cell.tsx:65` | `Error` | `result.error \|\| "Failed to impersonate user"` | destructive |
| `app/admin/users/user-actions-cell.tsx:73` | `Error` | `Failed to impersonate user` | destructive |
| `app/admin/users/user-actions-cell.tsx:92` | `Success` | `` `User ${updatedUser.name} has been ${!isActive ? "activated" : "deactivated"}` `` | default |
| `app/admin/users/user-actions-cell.tsx:101` | `Error` | `Failed to update user status` | destructive |
| `app/admin/users/[userId]/user-detail-card.tsx:164` | `Copied` | `` `${label} copied to clipboard` `` | default |
| `app/admin/users/[userId]/user-detail-card.tsx:192` | `Success` | `` `User ${updatedUser.name} has been ${!isActive ? "activated" : "deactivated"}` `` | default |
| `app/admin/users/[userId]/user-detail-card.tsx:200` | `Error` | `Failed to update user status` | destructive |
| `app/admin/users/[userId]/user-detail-card.tsx:215` | `Impersonating` | `` `Now viewing as ${user.name}` `` | default |
| `app/admin/users/[userId]/user-detail-card.tsx:223` | `Error` | `result.error \|\| "Failed to impersonate user"` | destructive |
| `app/admin/users/[userId]/user-detail-card.tsx:231` | `Error` | `Failed to impersonate user` | destructive |
| `app/admin/forecast-progress/error-toast.tsx:17` | `Partial Data Loaded` | `Some user data could not be loaded. Affected users are marked 'no data' below. Check server logs for details.` | destructive |
| `components/status-indicators/impersonation-indicator.tsx:27` | `Error` | `Failed to stop impersonation. Please try again.` | destructive |

That is 25 direct call sites plus the 3 inside `useServerAction`.

### 7.12 Icons

#### `lucide-react` `^1.77.0`

| Icon | File:line | Where it appears |
|---|---|---|
| `Menu` | `components/navbar/navbar.tsx:26,187` | Mobile menu button (`h-6 w-6`) |
| `Medal` | `navbar.tsx:20,96,136` | Each competition in the Competitions menu; admin "Competitions" (`size={16}`) |
| `User2` | `navbar.tsx:24,119`; `user-status.tsx:15,43` | "Your props" link; the user button when there is no photo and the user is not an admin |
| `Target` | `navbar.tsx:23,127` | "Calibration" |
| `Users` | `navbar.tsx:25,132` | Admin "Users" |
| `Megaphone` | `navbar.tsx:21,141` | Admin "Announcements" |
| `Flag` | `navbar.tsx:19,146` | Admin "Feature Flags" |
| `MessageCircle` | `navbar.tsx:22,151` | Admin "Suggested Props" |
| `Activity` | `navbar.tsx:17,156` | Admin "Stats" |
| `BarChartHorizontal` | `navbar.tsx:18,161` | Admin "Forecast Progress" |
| `UserRoundPen` | `user-status.tsx:16,41` | The user button for an admin with no photo |
| `Settings` | `user-status.tsx:14,72` | "Account Settings" menu item |
| `CircleHelp` | `user-status.tsx:12,78` | "Help" menu item |
| `LogOut` | `user-status.tsx:13,83` | "Log out" menu item |
| `Sun`, `Moon` | `components/navbar/theme-toggle.tsx:4,29-30` | Theme toggle |
| `Bug` | `components/bug-report/bug-report-button.tsx:4,55` | "Report a problem" |
| `ChevronDown` | `components/navbar/mobile-dropdown-item.tsx:4` | Expand a group in the mobile drawer |
| `Check` | `components/members/invite-member-dialog.tsx:5` | The chosen member in the picker list |
| `Search` | `components/ui/command.tsx:6,43` | Command input |
| `ChevronDownIcon`, `ChevronLeftIcon`, `ChevronRightIcon` | `components/ui/calendar.tsx:5-7,138-157` | Calendar previous / next (and dropdown caret) |
| `Loader2Icon` | `components/ui/spinner.tsx:1,7` | `Spinner` |

The icons on top-level nav links (`icon: <… size={16} />`) are only rendered inside dropdown/drawer items (`LinkItem`); a top-level desktop link prints its label alone.

#### `@radix-ui/react-icons` `^1.3.2` (in use, only inside vendored primitives)

| Icon | File |
|---|---|
| `Cross2Icon` | `ui/dialog.tsx:6,47`; `ui/sheet.tsx:7,68`; `ui/toast.tsx:7,84` (every close mark, `h-4 w-4`) |
| `ChevronDownIcon` | `ui/navigation-menu.tsx:2` (trigger caret, rotates 180° when open); `ui/select.tsx` (scroll-down) |
| `CheckIcon`, `ChevronRightIcon`, `DotFilledIcon` | `ui/dropdown-menu.tsx:5-9` |
| `CaretSortIcon`, `CheckIcon`, `ChevronUpIcon` | `ui/select.tsx:4-9` (trigger caret, selected mark, scroll-up) |

So the app ships two icon sets. Text glyphs do a lot of the same work in the sheets: `→`, `←`, `↻`, `▾`, `×`, `⋯`, `↓`, `↑`, `·`, `—`.

#### The Haruspecs brand mark

`components/brand/haruspecs.tsx` — `Haruspecs({ width = 52, className?, title? })`. An inline SVG of two gauge dials read as spectacles with the arm swept up:

- `viewBox="0 -7 170 48"`, `width={width}`, `height={width * RATIO}` where `RATIO = 48 / 170`; `fill="none"`, `stroke="currentColor"`, `strokeWidth={4}`, `strokeLinecap="round"`, `strokeLinejoin="round"`.
- Dials: `<path d="M23 36V28a21 21 0 0 1 42 0v8zM75 36V28a21 21 0 0 1 42 0v8z" strokeWidth={2.7} />`.
- Ticks, drawn twice via `[0, 52].map(dx => <g transform={`translate(${dx} 0)`}>…)`: `<path d="M23 28h3.75M44 7v3.75M65 28h-3.75" strokeWidth={1.5} />` and `<path d="M29.2 13.2l1.5 1.5M58.8 13.2l-1.5 1.5" strokeWidth={1.2} />`. Drawn twice rather than with `<use href="#id">` "because the navbar renders the mark twice on one page — desktop bar and mobile drawer — and that would duplicate the id."
- Needles: `<g fill="currentColor" stroke="none"><polygon points="55,17 43.6,31.9 40.1,28.4" /><polygon points="107,17 95.6,31.9 92.1,28.4" /></g>`.
- Bridge and arms: `<path d="M65 28h10M24.6 26.9l39.4-27.6q3.3-2.3 5.6 1l2.3 3.3M117 28l41-28.7q3.3-2.3 5.6 1l2.3 3.3" />`.
- Colour is always `currentColor`: "Give it a colour by setting `color` on it or on a parent, never by editing this file." Legible "down to roughly 40px wide".
- Accessibility: with `title` → `role="img"` and `aria-label={title}`; without → `aria-hidden`.

Used by `components/navbar/wordmark.tsx:28` (`<Haruspecs width={52} />` followed by the text `Haruspex` in `riso-wordmark inline-flex select-none items-center gap-2 font-[family-name:var(--font-roboto-mono)] text-sm uppercase tracking-[0.18em]`) and by the landing page header (`signed-out-landing.tsx:685`, `width={46}`). Below 23rem viewport width the navbar hides the mark and keeps the word (`globals.css:365-367`).

#### Favicon and metadata

`app/favicon.ico` — a Windows icon resource with 4 images (16×16 and 32×32 among them), served by the App Router file convention. There is no `public/` directory, no `icon.svg`, no `apple-icon`, no Open Graph image, no web manifest. `metadata` (`app/layout.tsx:32-35`): `title: "Haruspex"`, `description: "Put a number on it."`; no page overrides the title.

#### Surprises in the design system

| # | What | Where |
|---|---|---|
| 1 | CLAUDE.md says "Charts: Recharts for score visualization". Recharts is not a dependency and is imported nowhere; all charts are hand-built HTML/CSS and two inline SVGs | `package.json`; 7.9 |
| 2 | Sixteen `--chart-N` tokens are defined **only under `.dark`**, mapped by nothing and used by nothing | `globals.css:151-167` |
| 3 | `--card*`, `--success*` and `--destructive-muted*` (ten tokens, light and dark, plus their `@theme` mappings) have no consumer | `globals.css:19-20, 40-46, 84-85, 102-108, 119-120, 140-146` |
| 4 | CLAUDE.md names the segmented bar `.seg`; the class is `.riso-seg` and no `.seg` exists | `globals.css:1011` |
| 5 | The comment on `.riso-seg` says "four surfaces now use it, on three different sheets: the prop lists, the score breakdown, the feature flags, and the dashboard"; seven files use it now (add the email preview, admin stats chart, suggested-props review, notification settings) | `globals.css:1008-1010` |
| 6 | The comment heading the last block of globals lists "tooltips" among the portalled surfaces it styles. There is no tooltip primitive and no tooltip rule in the block; the only tooltip in the app is a non-portalled `<span role="tooltip">` on the forecast-stats sheet | `globals.css:1145-1148`; `forecast-stats.tsx:285` |
| 7 | Three different consts are all called `sheetCss`: the exported `.hxp` base, the exported `.hxc` base, and a private `.hxl` one. Importing the wrong one compiles | `prop-list/sheet.tsx:8`, `competition-view/sheet.tsx:16`, `login-sheet.tsx:8` |
| 8 | The landing page is a ninth sheet scope, `.hx3`, absent from CLAUDE.md's list. It hard-codes its own copies of all four inks for both editions (on `body:has(.hx3)`) instead of reading `--riso-*`, and loads second instances of Archivo and Roboto Mono under `--hx3-sans`/`--hx3-mono`, despite the layout comment that the faces are "Loaded once here rather than per page" | `signed-out-landing.tsx:24-33, 70-96`; `app/layout.tsx:19-20` |
| 9 | The dashboard's own header comment admits the duplication: "the rest of this (scoped to `hxd`) still duplicates a core that signed-out-landing.tsx also carries. Those two should be factored into one module." `ordinal()` is likewise defined twice, identically | `dashboard-view.tsx:16-18, 59-63`; `competition-view/sheet.tsx:333-337` |
| 10 | Geist Mono is downloaded and assigned to `font-mono`, but no element uses `font-mono` | `app/layout.tsx:14-17`; `globals.css:13-14` |
| 11 | `components.json` points at `tailwind.config.ts`, which does not exist | `components.json:7` |
| 12 | `Button` is still stock shadcn (indigo, rounded, shadowed) and is rescued at every call site by an unlayered riso class. A bare `<Button>` anywhere prints the old design. `ToastAction`, `CommandDialog`, the dropdown sub-trigger / checkbox / radio items and `SheetDescription` are also still stock | `ui/button.tsx:7-35`; `ui/toast.tsx:56-69` |
| 13 | `DropdownMenuSeparator` and `SelectSeparator` keep `bg-muted`, the near-white the globals comment calls out as vanishing on riso paper. Callers must remember `className="riso-menu-sep"`; the members menu forgets | `ui/dropdown-menu.tsx:170`; `ui/select.tsx:147`; `components/members/members-sheet.tsx:210`; cf. `globals.css:402-403` |
| 14 | `.riso-drawer` rules the panel's **left** edge (`border-left: 3px solid`), written for a right-hand drawer, but the only drawer in the app opens from the **left** (`side="left"`), where that rule lands against the screen edge; the navbar adds `border-r-[3px]` to compensate, coloured by `.riso-surface`'s 22% ink rather than full ink | `globals.css:846-852`; `navbar.tsx:191-194` |
| 15 | `.hxf .borrowed` re-colours `.border`, `[class*="border-input"]`, `.text-foreground` and `.text-muted-foreground`, but the only thing wrapped in `.borrowed` is `DateTimePicker`, whose trigger is now a plain `.picker` button with none of those classes. The rule looks dead | `globals.css:726-735`; `new-prop-form.tsx:306,321` |
| 16 | `.hxf` text styling matches only `input[type="text"]`, `input[type="email"]` and `textarea`. An input without an explicit `type` is unstyled | `globals.css:538-540` |
| 17 | `.riso-nav` re-declares the shadcn token `--muted` as a *text* colour (70% ink) for everything inside the navbar, changing the meaning of `bg-muted` there | `globals.css:212` |
| 18 | The base layer sets `border-color` twice: first `var(--color-gray-200, currentColor)` (a Tailwind v3→v4 migration shim), then `* { @apply border-border }` | `globals.css:61-69, 171-174` |
| 19 | `focusRing` is exported from `lib/utils.ts` and imported by nothing; it also describes an indigo ring the design says it does not have | `lib/utils.ts:14-15` |
| 20 | Prop text is markdown on the prop sheet and the open list but printed raw on the awaiting/resolved lists, the overview docket, the dashboard, forecast stats and user scores, so `[a link](https://…)` or `**bold**` shows its syntax there. This contradicts the globals comment "a link can appear anywhere a prop appears" | 7.10; `globals.css:989-991` |
| 21 | `MarkdownRenderer` is placed inside `<p className="lede">` and `<h1>`; multi-paragraph notes make `markdown-to-jsx` emit block elements inside a `<p>`, which is invalid nesting | `prop-sheet.tsx:350-354, 397-401` |
| 22 | `markdown-to-jsx` is used with raw-HTML parsing left on, while the email renderer goes out of its way to escape raw HTML. The two markdown paths have different safety postures | `components/markdown.tsx:19-47`; `lib/email-markdown.ts:44-46` |
| 23 | Every markdown link opens in a new tab, including links to the app itself | `components/markdown.tsx:26` |
| 24 | `StatsSheet` injects only `statsCss`; the `.hxp` base it depends on is injected by the route file. Rendering `StatsSheet` anywhere else gives an unstyled page | `stats-sheet.tsx:313`; `app/admin/stats/page.tsx:11` |
| 25 | `toggleCss` is the one injected string not scoped under a sheet class: it targets the global `.riso-seg.flip`, so once injected it applies page-wide | `setting-toggle.tsx:26-36` |
| 26 | `TOAST_REMOVE_DELAY = 1000000` reads like a display time but is only the garbage-collection delay; the visible time is Radix's unstated 5 s default. With `TOAST_LIMIT = 1`, a second toast replaces the first immediately, so two saves in quick succession show one receipt | `hooks/use-toast.ts:8-9` |
| 27 | Toast copy is inconsistent in register: `Competition Created!`, `Forecast saved!`, `Prop updated!` beside `Forecast recorded`, `Member removed`, and a generic title `Success` on every `useServerAction` receipt | 7.11 |
| 28 | The standings docstring says the axis "snaps to a 0.05 grid over the whole field and always contains 0.25", but the constants beside it fix the axis at 0–0.5 for everyone | `standings.tsx:418-420` vs `:373-381` |
| 29 | `--riso-red` vs `--riso-red-text` is easy to get wrong: focus outlines use `--riso-red-text` in the chrome (`.riso-kicker`, `.riso-icon-btn`, `.riso-seg`, calendar) but `--riso-red` in dialogs and forms (`.riso-dialog-close`, `.hxf .submit`, `.choose input`, `.picker`, `.quit`) | `globals.css:262, 293, 498, 665, 786, 939, 1044, 1342, 1374` |
| 30 | The stop sheet's literal fallbacks are hex (`#f4efe8`, `#2b1e1a`, `#c0392f`, `#b03328`) approximating the light edition only; under `global-error` the page is always light, whatever the reader's theme | `stop-sheet.tsx:13-16, 29` |

---

## 8. Client-side state and data fetching today

(section body to follow)

---

## 9. Storybook

All paths are relative to the repo root.

### 9.1 Versions and packages

Everything Storybook-related is a devDependency (`package.json:62-94`). Installed version read from `node_modules/storybook/package.json`: **10.6.8**.

| Package | Range | Role | Actually wired? |
|---|---|---|---|
| `storybook` | `^10.6.8` | CLI and core; also the source of `storybook/test` (`fn`) | Yes |
| `@storybook/react-vite` | `^10.6.8` | **The framework** (`.storybook/main.ts:17-20`) and the import every story takes `Meta`/`StoryObj` from | Yes |
| `@storybook/react` | `^10.6.8` | Renderer; `.storybook/preview.ts:1` imports the `Preview` type from it | Yes (type only) |
| `@storybook/addon-docs` | `^10.6.8` | Autodocs pages (every story file has `tags: ["autodocs"]`) | Yes |
| `@storybook/addon-themes` | `^10.6.8` | The light/dark toolbar switch (`withThemeByClassName`) | Yes |
| `@storybook/addon-onboarding` | `^10.6.8` | The first-run tour | Listed in `addons`; inert after onboarding |
| `@chromatic-com/storybook` | `^5.6.0` | Chromatic visual-test panel | Listed in `addons`; there is no Chromatic script, token or CI step in the repo |
| `@storybook/addon-vitest` | `^10.6.8` | Run stories as Vitest tests | Listed in `addons`, but `vitest.config.ts` has no Storybook project or plugin and there is no `.storybook/vitest.setup.*`. Stories are **not** run as tests |
| `@vitest/browser` `^5.1.1`, `playwright` `^1.65.1` | | What `addon-vitest` would need | Present; unused for stories |
| `eslint-plugin-storybook` | `^10.6.8` | Lint rules | Yes: `eslint.config.mjs:17` extends `plugin:storybook/recommended`; `storybook-static/**` is ignored (`:29`) |

Scripts (`package.json:19-20`): `"storybook": "storybook dev -p 6006"`, `"build-storybook": "storybook build"`. Output goes to `storybook-static/` (git-ignored, `.gitignore:51-52`). CLAUDE.md's instruction is to verify a new story with `npm run build-storybook`.

Note the consequence of the framework choice: this is **`@storybook/react-vite`, not `@storybook/nextjs`**. Nothing from Next is provided for free — no router, no `next/link`, no `next/image`, no `next/font`, no server actions. Everything Next-shaped that a story touches has to be aliased to a mock by hand (9.3).

### 9.2 `.storybook/main.ts` (69 lines)

| Key | Value |
|---|---|
| `stories` | `"../stories/**/*.mdx"`, `"../stories/**/*.stories.@(js\|jsx\|mjs\|ts\|tsx)"`, `"../components/**/*.stories.@(js\|jsx\|mjs\|ts\|tsx)"`, `"../app/**/*.stories.@(js\|jsx\|mjs\|ts\|tsx)"`. There are no `.mdx` files in the repo, so the first glob matches nothing. `lib/` and `hooks/` are not scanned |
| `addons` | In this order: `"@storybook/addon-onboarding"`, `"@chromatic-com/storybook"`, `"@storybook/addon-vitest"`, `"@storybook/addon-themes"`, `"@storybook/addon-docs"` |
| `framework` | `{ name: "@storybook/react-vite", options: {} }` |
| `staticDirs` | **Not set.** There is no `public/` directory either, so stories cannot load static files by URL; the two stories that need a picture build `data:` SVG URIs inline (`app/admin/users/user-name-cell.stories.tsx:18-21`, `users-table.stories.tsx:16-25`) |
| `docs`, `typescript`, `core`, `features` | Not set |
| `viteFinal` | Sets `resolve.alias` and `define` (below) and returns the config |

#### `viteFinal` aliases, in the order written

`config.resolve.alias` is replaced by an object literal. The app's own entries come first, then whatever Storybook already had (`...config.resolve.alias`), then `"@"` last.

| # | Alias key | Target | Comment in the file |
|---|---|---|---|
| 1 | `"@/lib/db_actions/props"` | `.storybook/mocks/db_actions-props.ts` | "Mock DB-coupled server actions so components that import them can render in Storybook without bundling the Postgres client or next/cache. The more specific subpath must be listed before the barrel." |
| 2 | `"@/lib/db_actions/competition-members"` | `.storybook/mocks/db_actions-competition-members.ts` | |
| 3 | `"@/lib/db_actions/users"` | `.storybook/mocks/db_actions-users.ts` | |
| 4 | `"@/lib/auth/impersonation"` | `.storybook/mocks/auth-impersonation.ts` | |
| 5 | `"@/lib/db_actions"` | `.storybook/mocks/db_actions.ts` | The barrel |
| 6 | `"next/link"` | `.storybook/mocks/next-link.tsx` | "next/link's app-router internals trip a circular-import TDZ under Vite dev; render a plain anchor instead." |
| 7 | `"next/image"` | `.storybook/mocks/next-image.tsx` | "next/image routes every src through /_next/image, which only the Next server answers; render a plain img so photos load in a story." |
| 8 | `"next/navigation"` | `.storybook/mocks/next-navigation.ts` | "the app router's hooks throw outside a mounted router, which takes down any story for a component that refreshes after a save" |
| 9 | `...config.resolve.alias` | (Storybook's own) | |
| 10 | `"@"` | The repo root (`new URL("../", import.meta.url).pathname`) | Mirrors the `@/*` path alias in `tsconfig.json` |

Each target is built as `new URL("./mocks/…", import.meta.url).pathname`.

Two properties of this that matter:

- **Order is load-bearing.** Vite matches string aliases by prefix, in insertion order. `"@/lib/db_actions"` would otherwise swallow `"@/lib/db_actions/props"`, so the three subpath mocks are listed before the barrel, and all of them before `"@"`.
- **The barrel alias also catches every un-mocked subpath.** An import of `"@/lib/db_actions/competitions"`, `"@/lib/db_actions/forecasts"` or `"@/lib/db_actions/admin-email"` is rewritten to `…/mocks/db_actions.ts/competitions` and so on, which is not a file. Any story that pulls one of those in as a value fails to resolve (9.4).

#### `viteFinal` define

```ts
config.define = { ...config.define, global: "globalThis" };
```

One entry: the identifier `global` is replaced with `globalThis`. (The comment says "Ensure React is available globally", which is not what it does.) No `process.env.*` defines are added, so code that reads a `process.env` value at module scope gets whatever Vite gives it.

### 9.3 `.storybook/preview.ts` (28 lines)

```ts
import type { Preview } from "@storybook/react";
import { withThemeByClassName } from "@storybook/addon-themes";
import "@/app/globals.css";

const preview: Preview = {
  parameters: {
    controls: { matchers: { color: /(background|color)$/i, date: /Date$/i } },
    nextjs: { appDirectory: true },
  },
  decorators: [
    withThemeByClassName({ themes: { light: "", dark: "dark" }, defaultTheme: "light" }),
  ],
};

export default preview;
```

| Piece | What it does |
|---|---|
| `import "@/app/globals.css"` | The whole design system loads in every story: Tailwind v4 (through the project's `postcss.config.mjs`, `@tailwindcss/postcss`), the tokens, every `.riso-*` class and `.hxf`. This is the only global setup |
| `withThemeByClassName` | Adds a theme switch to the toolbar. `light` → no class; `dark` → class `dark` on the preview root. Default `light`. This is what `.dark { … }` and the `dark:` variant key off |
| `controls.matchers` | Args whose names end in `background`/`color` get a colour picker; names ending in `Date` get a date picker |
| `nextjs.appDirectory: true` | A parameter read only by the `@storybook/nextjs` framework. **It does nothing under `@storybook/react-vite`** |
| Not present | No global `layout` (each story file sets its own), no `backgrounds`, no viewport presets, no `ThemeProvider` (next-themes), no `<Toaster />`, no font loader, no MSW, no global `args`/`argTypes` |

What the missing pieces mean in practice:

- **Fonts.** `next/font/google` is not run, so `--font-archivo`, `--font-roboto-mono`, `--font-geist-sans` and `--font-geist-mono` are undefined in Storybook. Every `font-family: var(--font-archivo), ui-sans-serif, …` falls through to the system sans, and every mono label to `ui-monospace`. Stories show the layout faithfully and the typefaces not at all.
- **Toasts.** `useServerAction` and direct `toast()` calls run, but with no `<Toaster />` mounted nothing appears.
- **Theme toggles.** `useTheme()` returns next-themes' default (a no-op `setTheme`), so clicking a toggle in a story does nothing; the icon or label still follows the toolbar switch because it is CSS-driven.

### 9.4 The mocks

All in `.storybook/mocks/`. The server-action mocks share one shape: an `async` function that ignores its arguments and resolves to `success(value)` from the real `@/lib/server-action-result`, so `useServerAction` takes its success path.

| Mock file | Stands in for | Exports (exact) | Fidelity |
|---|---|---|---|
| `db_actions.ts` | `@/lib/db_actions` (the barrel) | `createForecast`, `updateForecast`, `updatePropOptions` → `success(undefined)`; `saveChoiceForecast` → `success(1)`; `createCompetition`, `updateCompetition`, `deleteCompetition` → `success(undefined)`; `createFeatureFlag`, `updateFeatureFlag` → `success(undefined)`; `getUsers` → `success([])`; `setNotificationPreference` → `success(undefined)` | Eleven of the barrel's many exports. Always succeeds; never returns an error, a validation error, or realistic data (`createForecast` in the app returns the created row). No delay, so "Saving…" states flash past. Anything else the barrel exports — `createProp`, `createSuggestedProp`, `getCompetitions`, `getCompetitionScores`, `getForecasts`, `getProps`, `getFeatureFlags`, `getCompetitionById`, `getRecentlyResolvedForecasts`, … — is **absent** |
| `db_actions-props.ts` | `@/lib/db_actions/props` | `updateProp`, `resolveProp`, `unresolveProp` → `success(undefined)` | Enough for `PropEditDialog` and `ResolutionDialog` |
| `db_actions-competition-members.ts` | `@/lib/db_actions/competition-members` | `type CompetitionRole = "admin" \| "forecaster"`; `getCompetitionMembers` → `success([])`; `getCurrentUserRole` → `success(null)`; `removeCompetitionMember`, `updateMemberRole`, `addCompetitionMemberById` → `success(undefined)`; `getMemberCount` → `success(0)`; `getEligibleMembers` → `success([])` | The invite dialog's picker is therefore always empty in its story |
| `db_actions-users.ts` | `@/lib/db_actions/users` | `setUserActive` → `success(undefined)` | The real action returns the updated user, and the callers read `updatedUser.name` from it for their toast (`user-actions-cell.tsx:92`); with `undefined` that path would throw. Harmless only because no toaster is mounted and the story does not click through |
| `auth-impersonation.ts` | `@/lib/auth/impersonation` | `startImpersonation` → `success(undefined)` | **`stopImpersonation` is not exported**, so `ImpersonationIndicator` cannot be storied |
| `next-link.tsx` | `next/link` | default `Link`: a `forwardRef` `<a ref href {...props}>{children}</a>`; `href` may be a string or `{ pathname?: string }` (falls back to `"#"`) | A plain anchor: clicking it navigates the preview iframe for real. No prefetch, no `replace`/`scroll`/`prefetch` handling — those props are spread onto the `<a>` and React will warn about unknown attributes if a caller passes them |
| `next-image.tsx` | `next/image` | default `Image`: `<img src alt width height {...props}>`; accepts `src` as a string or `{ src: string }`; swallows `fill`, `priority`, `quality`, `unoptimized`, `placeholder`, `blurDataURL`, `loader`, `sizes` so they do not reach the DOM | No optimisation, no `fill` layout, no lazy-loading behaviour |
| `next-navigation.ts` | `next/navigation` | `useRouter()` → one shared object `{ push, replace, refresh, back, forward, prefetch }`; `usePathname()`; `useSearchParams()`; `useParams()` → `{}`; `useSelectedLayoutSegment()` → `null`; `useSelectedLayoutSegments()` → `[]`; `redirect`, `notFound` | See below |

The `next/navigation` mock is the one with behaviour. It keeps a module-level `let url = new URL("http://storybook.local/")` and a listener set:

- `push(href, …)` and `replace(href, …)` log `[storybook] router.push|replace` with `console.info`, set `url = new URL(href, url)`, and notify listeners.
- `usePathname()` and `useSearchParams()` subscribe through `useSyncExternalStore` (snapshot = `url.href`, a stable string) and return `new URL(href).pathname` / `new URLSearchParams(new URL(href).search)`.
- `refresh`, `back`, `forward`, `prefetch`, `redirect`, `notFound` only log.

The file's own explanation: "This keeps a URL of its own rather than being wholly inert, because a component that holds state in the query string reads it back through `useSearchParams`: if `replace` did nothing, its controls would not move." That is what makes the query-string filters work in stories (`SeasonFilter` `?show=all`, `UserScores` `?by=all`, the open-props tabs). Limits: the URL is shared by every story on the page and never reset, `useParams()` is always empty, `redirect()`/`notFound()` do not throw as the real ones do, and `router.refresh()` re-fetches nothing — a component that relies on a refresh to pick up its saved value keeps showing the old one.

#### What is NOT mocked

A story that reaches any of these as a runtime (non-`type`) import will not build or will throw.

| Module | Imported by | Why it breaks |
|---|---|---|
| `@/lib/db_actions/competitions` | `components/navbar/navbar.tsx:38` | Caught by the barrel alias and rewritten to a path that does not exist |
| `@/lib/db_actions/forecasts` | `app/competitions/[competitionId]/props/prop-list-page.tsx:1` | Same |
| `@/lib/db_actions/admin-email` | `app/admin/users/[userId]/email/send-email-form.tsx:12` | Same |
| `@/lib/db_actions/admin-stats` | `app/admin/stats/page.tsx:2` | Same |
| Barrel exports missing from the mock: `createProp` | `components/forms/new-prop-form.tsx:21` | Not exported by `mocks/db_actions.ts` |
| … `createSuggestedProp` | `app/props/suggest/suggest-prop-form.tsx:10` | Same |
| … the announcement, suggested-props and read actions (`getCompetitions`, `getCompetitionScores`, `getRecentlyResolvedForecasts`, `getSuggestedProps`, …) | `app/admin/announcements/announcement-form.tsx`, `app/admin/suggested-props/suggested-props-review.tsx`, `components/dashboard/riso-dashboard.tsx` | Same |
| `stopImpersonation` from `@/lib/auth/impersonation` | `components/status-indicators/impersonation-indicator.tsx:5` | Not exported by the mock |
| `@/lib/auth` (`logout`) | `hooks/useLogout.ts:3` → `components/navbar/user-status.tsx` | No alias; the real module is server code |
| `@/lib/get-user` | `components/status-indicators/*-wrapper.tsx`, every `page.tsx` | No alias; reads cookies on the server |
| `swr` data (`/api/me`, `/api/feature-flags/…`) | `hooks/useCurrentUser.ts`, `hooks/useFeatureFlag.ts` → navbar, user menu | `swr` itself loads, but there is no API to answer and no MSW |
| `next/font/google` | `app/layout.tsx`, `components/signed-out-landing.tsx:1` | No alias and no Next compiler; the import cannot be satisfied under plain Vite |
| `next-themes` provider | `components/navbar/theme-toggle.tsx`, `components/landing-theme-toggle.tsx` | Loads, but no provider is mounted (inert, not broken) |
| `<Toaster />` | every `useServerAction` consumer | Not mounted (silent, not broken) |
| `@sentry/nextjs` | `components/bug-report/bug-report-button.tsx:3`, `app/error.tsx`, `app/global-error.tsx` | No alias. The bug-report story avoids it by storying the dialog (`BugReportDialog`, which takes a `send` prop) rather than the button |
| `next/headers`, `next/cache`, `server-only`, `pg`/Kysely | anything server-side | No aliases |

This is the reason for CLAUDE.md's rule: "Story presentational leaf components (plain props); skip router-coupled orchestrators. Storybook aliases `@/lib/db_actions*` and `next/navigation` to mocks in `.storybook/mocks/`, so keep leaf-component db imports `import type` (erased at build)."

### 9.5 Every story file

Counted mechanically (`find app components stories -name '*.stories.tsx'`, and `^export const` per file): **38 story files, 136 stories.** Every file imports `Meta`/`StoryObj` from `@storybook/react-vite`, uses a `const meta = { … } satisfies Meta<typeof X>` default export, and has `tags: ["autodocs"]`. 37 files sit beside their component; one lives in `stories/`. All 136 exports are typed `Story` except one (`Loading` in the stop-sheet file, typed `StoryObj<typeof LoadingSheet>`). No story has a `play` function. Three files use `fn()` from `storybook/test` for callback args (`notification-settings`, `setting-toggle`, `bug-report-dialog`).

"Decorators" lists meta-level decorators only; "—" means the component is rendered bare (it injects its own sheet).

| # | File | `title` | Component | Stories | Story names | `layout` | Decorators |
|---|---|---|---|---|---|---|---|
| 1 | `app/account/notification-settings.stories.tsx` | `Account/NotificationList` | `NotificationList` | 4 | `Defaults`, `OneTurnedOff`, `Saving`, `ReadOnly` | fullscreen | A local `Sheet`: `<div className="hxp">` + `<style>` of `sheetCss + notifyCss + toggleCss` |
| 2 | `app/admin/admin-section-list.stories.tsx` | `Admin/AdminSectionList` | `AdminSectionList` | 2 | `Default`, `LongDescription` | fullscreen | A local `Sheet` (`.hxp`, `sheetCss + sectionsCss`), given `count={context.args.sections.length}` |
| 3 | `app/admin/competitions/competition-row.stories.tsx` | `Competition/AdminCompetitionRow` | `CompetitionRow` | 2 | `Deletable`, `HasProps` | fullscreen | `.hxp` + `sheetCss + statusCss + rowCss`, wrapped in `<div className="col"><div className="comps">` (the row is only laid out inside its table's grid) |
| 4 | `app/admin/competitions/competition-status-badge.stories.tsx` | `Competition/CompetitionStatusBadge` | `CompetitionStatusBadge` | 2 | `Default`, `AllStatuses` | centered | `.hxp` + `sheetCss + statusCss`, `.col` with `paddingTop: "1.5rem"` |
| 5 | `app/admin/feature-flags/feature-widget.stories.tsx` | `Admin/FeatureFlags` | `FeatureFlagsSheet` | 4 | `Default`, `UnsetDefault`, `Empty`, `Failed` | fullscreen | — |
| 6 | `app/admin/forecast-progress/forecast-progress-meter.stories.tsx` | `Admin/ForecastProgressMeter` | `ForecastProgressMeter` | 5 | `Default`, `Complete`, `NotStarted`, `NoData`, `Field` | fullscreen | A local `Sheet`: `.hxp` + `sheetCss + meterCss + board` (`board` is a story-local CSS string for the surrounding grid) |
| 7 | `app/admin/stats/stats-sheet.stories.tsx` | `Admin/StatsSheet` | `StatsSheet` | 2 | `Default`, `Empty` | fullscreen | A fragment that injects `sheetCss` (the component injects only `statsCss`) |
| 8 | `app/admin/users/user-badges.stories.tsx` | `Admin/UserMarks` | `UserRoleMark` | 3 | `Role`, `Access`, `Both` | fullscreen | A local `Sheet` (`.hxp`, `sheetCss + userMarksCss`) |
| 9 | `app/admin/users/user-name-cell.stories.tsx` | `Admin/UserNameCell` | `UserNameCell` | 6 | `WithPhoto`, `WithoutPhoto`, `Deactivated`, `DeactivatedAdmin`, `Mine`, `Ledger` | fullscreen | `.hxp` + `sheetCss + ledgerCss`, `.col` with `paddingTop: "2.5rem"`, inside `<div className="dir" style={{ "--rows": 4 }}>` |
| 10 | `app/admin/users/users-table.stories.tsx` | `Admin/UsersDirectory` | `UsersTable` | 3 | `Directory`, `Empty`, `NoneDeactivated` | fullscreen | — |
| 11 | `app/help/help-sheet.stories.tsx` | `Help/HelpSheet` | `HelpSheet` | 2 | `Prod`, `NoAssistantSetup` | fullscreen | — |
| 12 | `app/login/login-sheet.stories.tsx` | `Chrome/LoginSheet` | `LoginSheet` | 3 | `Default`, `Failed`, `Pending` | fullscreen | — |
| 13 | `app/standalone/calibration/calibration-sheet.stories.tsx` | `Calibration/CalibrationSheet` | `CalibrationSheet` | 3 | `Default`, `Sparse`, `Empty` | fullscreen | — |
| 14 | `app/unsubscribe/unsubscribe-sheet.stories.tsx` | `Account/UnsubscribeSheet` | `UnsubscribeSheet` | 4 | `Ask`, `TurnedOff`, `BackOn`, `Invalid` | fullscreen | — |
| 15 | `components/bug-report/bug-report-dialog.stories.tsx` | `Chrome/BugReportDialog` | `BugReportDialog` | 3 | `Empty`, `Written`, `SendFails` | (not set) | — |
| 16 | `components/competition-stamp/competition-stamp.stories.tsx` | `Competition/CompetitionStamp` | `CompetitionStamp` | 2 | `Default`, `EveryState` | centered | — |
| 17 | `components/competition-view/competition-view.stories.tsx` | `Competition/Overview` | `CompetitionOverview` | 8 | `MidSeason`, `PreSeason`, `Scoring`, `Final`, `SmallPrivate`, `CanWriteProps`, `EmptyButWritable`, `EmptyAndReadOnly` | fullscreen | — |
| 18 | `components/competitions-list/competitions-list.stories.tsx` | `Competition/CompetitionsList` | `CompetitionsList` | 3 | `Default`, `AsAdmin`, `Empty` | fullscreen | — |
| 19 | `components/dashboard/dashboard-view.stories.tsx` | `Dashboard/DashboardView` | `DashboardView` | 8 | `Default`, `ShowingAll`, `InPlayOnly`, `StillScoring`, `Unscored`, `PublicOnly`, `ResolvedOutcomes`, `Empty` | fullscreen | — |
| 20 | `components/dialogs/prop-edit-dialog.stories.tsx` | `Dialogs/PropEditDialog` | `PropEditDialog` | 2 | `Binary`, `WithOptions` | fullscreen | — |
| 21 | `components/dialogs/resolution-dialog.stories.tsx` | `Dialogs/ResolutionDialog` | `ResolutionDialog` | 4 | `Binary`, `Voided`, `OneOf`, `AnyOf` | fullscreen | — |
| 22 | `components/email-body-field/email-body-field.stories.tsx` | `Admin/EmailBodyField` | `Harness` (a story-local wrapper that owns a `react-hook-form` form) | 3 | `Write`, `Preview`, `EmptyPreview` | fullscreen | — (the harness supplies the form and sheet) |
| 23 | `components/forecast-stats/forecast-stats.stories.tsx` | `Competition/ForecastStats` | `ForecastStats` | 4 | `Default`, `BoldestTakes`, `Certainty`, `Empty` | fullscreen | — |
| 24 | `components/form-sheet/form-sheet.stories.tsx` | `Chrome/FormSheet` | `FormSheet` | 2 | `Default`, `WithErrors` | fullscreen | — |
| 25 | `components/forms/create-edit-competition-form.stories.tsx` | `Competition/CreateEditCompetitionForm` | `CreateEditCompetitionForm` | 3 | `Create`, `Edit`, `Private` | fullscreen | `<Dialog open><DialogContent><DialogHeader><DialogTitle>Create new competition</DialogTitle></DialogHeader><Story /></DialogContent></Dialog>` (the form only ever appears in a dialog) |
| 26 | `components/forms/options-editor.stories.tsx` | `Forms/OptionsEditor` | `StatefulOptionsEditor` (a story-local stateful wrapper) | 4 | `Empty`, `Filled`, `WithErrors`, `Disabled` | padded | `<div className="hxf" style={{ maxWidth: "28rem", padding: "1.5rem" }}><Field label="Options" labelId="opts-story"><Story /></Field></div>` |
| 27 | `components/members/invite-member-dialog.stories.tsx` | `Competition/InviteMemberDialog` | `InviteMemberDialog` | 1 | `Open` | fullscreen | — |
| 28 | `components/members/members-sheet.stories.tsx` | `Competition/MembersSheet` | `MembersSheet` | 4 | `Default`, `AsAdmin`, `LastAdmin`, `Empty` | fullscreen | A local `Sheet` (`.hxp`, `sheetCss + membersCss`) |
| 29 | `components/navbar/wordmark.stories.tsx` | `Navbar/Wordmark` | `Wordmark` | 2 | `Default`, `OnMutedSurface` | padded | — |
| 30 | `components/open-props/open-props.stories.tsx` | `Competition/OpenProps` | `OpenProps` | 5 | `Default`, `AsAdmin`, `AllDone`, `Empty`, `Personal` | fullscreen | — |
| 31 | `components/prop-list/prop-list.stories.tsx` | `Props/PropList` | `LayoutAxis` | 4 | `AwaitingResult`, `Resolved`, `NothingResolvedYet`, `Empty` | fullscreen | — |
| 32 | `components/prop-sheet/prop-sheet.stories.tsx` | `Prop/PropSheet` | `PropSheet` | 6 | `Open`, `Untouched`, `Closed`, `Resolved`, `Choice`, `AsAdmin` | fullscreen | — |
| 33 | `components/setting-toggle/setting-toggle.stories.tsx` | `Controls/SettingToggle` | `SettingToggle` | 5 | `On`, `Off`, `NotSet`, `Busy`, `ReadOnly` | fullscreen | A local `Sheet` (`.hxp`, `sheetCss + toggleCss`) |
| 34 | `components/standings/standings.stories.tsx` | `Competition/Standings` | `Standings` | 4 | `Default`, `WithPartial`, `SmallField`, `Empty` | fullscreen | — |
| 35 | `components/stop-sheet/stop-sheet.stories.tsx` | `Chrome/StopSheet` | `StopSheet` | 5 | `NotFound`, `Failed`, `Boundary`, `Locked`, `Loading` (renders `LoadingSheet`) | fullscreen | — |
| 36 | `components/ui/button.stories.tsx` | `UI/Button` | `Button` | 5 | `Default`, `Variants`, `Sizes`, `Disabled`, `WithIcon` | centered | — |
| 37 | `components/user-scores/user-scores.stories.tsx` | `Competition/UserScores` | `UserScores` | 3 | `OtherForecaster`, `YourOwn`, `Empty` | fullscreen | — |
| 38 | `stories/ThemeToggle.stories.tsx` | `Navbar/ThemeToggle` | `ThemeToggle` | 1 | `Default` (`args: {}`) | centered | — |
| | **Total** | | | **136** | | | 12 files have a meta decorator |

Stories per title group: `Competition/*` 12 files, 46 stories; `Admin/*` 8 files, 28; `Chrome/*` 4 files, 13; `Account/*` 2 files, 8; `Dialogs/*` 2 files, 6; `Navbar/*` 2 files, 3; and one file each for `Dashboard` (8), `Prop` (6), `UI` (5), `Controls` (5), `Forms` (4), `Props` (4), `Calibration` (3), `Help` (2).

Title conventions are loose: `Prop/PropSheet` and `Props/PropList` are different groups; the admin competition row and status badge are filed under `Competition/`, not `Admin/`; `Forms/` holds only the options editor while the competition form is under `Competition/`.

Fixtures feed the larger stories, in two naming styles: `components/prop-list/fixtures.ts`, `components/prop-sheet/fixtures.ts`, `components/competition-view/fixtures.ts`, and `components/dashboard/dashboard-view.fixtures.ts`, `components/forecast-stats/forecast-stats.fixtures.ts`, `components/standings/standings.fixtures.ts`, `components/user-scores/user-scores.fixtures.ts`. Dates in them are pinned (`NOW = new Date("2026-09-02T12:00:00Z")`, `Date.UTC(2026, 8, 2)`), and `CompetitionsList`/`CompetitionOverview` take an injectable `now` so countdowns do not drift.

#### The decorator pattern

A component styled by a string its parent injects (see section 7.5) is unstyled on its own, so its story re-creates the parent: a root with the scope class, a `<style>` with every string the component needs, and whatever structural wrapper its CSS selectors assume. CLAUDE.md states the rule: "A component that is only styled inside a parent (the options editor inside a `Field`, a row inside its table's grid) needs that parent in its decorator or the story shows it unstyled." The twelve files with decorators above are exactly those cases, plus the one form that lives in a dialog.

### 9.6 Notable components with no story

| Component | File | Why (where it is evident) |
|---|---|---|
| `NavBar` | `components/navbar/navbar.tsx` | Imports `@/lib/db_actions/competitions` (un-mocked subpath) and depends on SWR hooks |
| `UserStatus` (avatar menu, "Sign in") | `components/navbar/user-status.tsx` | `useCurrentUser`, `useLogout` → `@/lib/auth` |
| `DropdownNavbarItem`, `MobileDropdownItem` | `components/navbar/` | Only meaningful inside the navbar |
| `BugReportButton` | `components/bug-report/bug-report-button.tsx` | `@sentry/nextjs`; its dialog is storied instead |
| `StatusIndicator`, `EnvironmentIndicator`, `ImpersonationIndicator`, `AdminPanelIndicator` (the banners) | `components/status-indicators/` | `stopImpersonation` missing from the mock; wrappers read cookies |
| `SignedOutLanding`, `LandingThemeToggle` | `components/signed-out-landing.tsx`, `components/landing-theme-toggle.tsx` | `next/font/google` |
| `Haruspecs` (the mark, on its own) | `components/brand/haruspecs.tsx` | Seen only through `Wordmark` |
| `NewPropForm` | `components/forms/new-prop-form.tsx` | `createProp` is not in the barrel mock |
| `SuggestPropForm` | `app/props/suggest/suggest-prop-form.tsx` | `createSuggestedProp` not mocked |
| `AnnouncementForm` | `app/admin/announcements/announcement-form.tsx` | Its actions are not mocked |
| `SendEmailForm` | `app/admin/users/[userId]/email/send-email-form.tsx` | `@/lib/db_actions/admin-email` not mocked |
| `SuggestedPropsReview` | `app/admin/suggested-props/suggested-props-review.tsx` | Fetches through un-mocked actions |
| `UserDetailCard`, `UserActionsCell` | `app/admin/users/` | (`UserActionsCell` appears inside the `UsersTable` story) |
| `AccountDetails`, `NotificationSettings` (the stateful wrapper) | `app/account/` | Only `NotificationList` is storied |
| `MembersPanel`, `CreateCompetitionButton`, `CompetitionPicker`, the forecast-progress page body | route-level orchestrators | Router- or fetch-coupled |
| `DatePicker`, `DateTimePicker`, `Calendar` | `components/ui/` | Seen only inside the competition form story (`DatePicker`); **`DateTimePicker` and `.riso-clock` appear in no story** |
| `Dialog`, `AlertDialog`, `DropdownMenu`, `Popover`, `Select`, `Sheet` (drawer), `Command`, `NavigationMenu`, `Spinner`, `Toast`/`Toaster` | `components/ui/` | Of the vendored primitives **only `Button` has a story** — and it shows the stock shadcn button, which the app never presents unstyled |
| `LocalDate`, `MarkdownRenderer` | `components/local-date.tsx`, `components/markdown.tsx` | Seen only inside other stories |
| `BucketPicker`, `SeasonFilter`, `ActiveUsersChart`, `BarChart`, `Gauge`, `PercentField`, `Penalty`, `Field`, `Refusal` | various | Seen only inside their parents' stories |
| `ErrorPage`, `InaccessiblePage`, `PageLoading` | `components/pages/error-page.tsx`, `components/inaccessible-page.tsx`, `components/ui/page-loading.tsx` | Thin wrappers over `StopSheet`/`LoadingSheet`, which are storied |
| `RisoDashboard`, every `page.tsx`, `layout.tsx`, `error.tsx`, `global-error.tsx`, `not-found.tsx` | `app/`, `components/dashboard/riso-dashboard.tsx` | Server components / route files |

### 9.7 The two prose documents

#### `.storybook/README.md` (135 lines) — "Storybook Setup for Next.js with React Server Components"

Summary: states the Storybook version; lists what works (client components, UI components, theme switching, HMR, TypeScript) and the limits with server components (async components, server actions, data fetching, dynamic imports); advises storying client and presentational components; records that a `ServerComponentWrapper` for async components "was removed along with its example story" and that the answer is to "split the fetching from the rendering and story the renderer"; shows passing mock data as `args`; lists the three story locations; gives the two npm scripts, an example story skeleton, troubleshooting notes (make sure `@/app/globals.css` is imported in preview, clear `node_modules/.cache/storybook`), and a "Future Improvements" section about RSC support.

#### `STORYBOOK_SETUP.md` (99 lines, repo root) — "Storybook Setup Summary"

Summary: a first-person hand-off note ("I've successfully set up Storybook 10.0.8 for your Next.js project…"). Lists what was configured (`main.ts` story paths, Vite alias resolution, the theme addon, `@storybook/react-vite`; `preview.ts` theme switching, "Next.js app directory support", global styles; the mocks directory; the README); restates the RSC limits; gives best practices ("Co-locate a `*.fixtures.ts` beside the component and share it between the story and any unit test"; "Don't story a component that fetches"); and ends with "Next Steps" and "Recommendations".

#### What is stale against the config

| Claim | Where | Reality |
|---|---|---|
| "This project uses Storybook 10.0.8" / "set up Storybook 10.0.8" | `.storybook/README.md:3`; `STORYBOOK_SETUP.md:5` | `package.json` pins `^10.6.8` and 10.6.8 is installed |
| "As of 2025…" / "Current State (2025)" | `README.md:7`; `STORYBOOK_SETUP.md:30` | Undated snapshot; the story tree has moved on a long way |
| "Storybook 10 provides improved support for React Server Components (RSC) through the `@storybook/react-vite` framework" | `README.md:7` | `@storybook/react-vite` has no RSC or Next support; that is the `@storybook/nextjs` family. The repo's actual practice (and the README's own section 2) is "server components are not storied" |
| "Basic RSC rendering — The framework can handle some server component scenarios" | `STORYBOOK_SETUP.md:35` | Same; nothing here renders an async server component |
| "Added Next.js app directory support" | `STORYBOOK_SETUP.md:17` | This refers to `parameters.nextjs.appDirectory` in `preview.ts:13-15`, which is ignored by the react-vite framework |
| The example story imports `from "@storybook/react"` | `README.md:78` | All 38 story files import from `@storybook/react-vite`, which is also what CLAUDE.md prescribes |
| "`@/lib/db_actions*` and `next/navigation` are aliased to inert stand-ins" | `STORYBOOK_SETUP.md:21-22` | Incomplete and partly wrong: `next/link`, `next/image` and `@/lib/auth/impersonation` are aliased too, and the navigation mock is deliberately *not* inert (it keeps a URL) |
| "Server Actions … don't work in Storybook environment" / "need to be mocked" | `README.md:20`; `STORYBOOK_SETUP.md:36` | True in spirit, but the docs never say that the mocks exist only for a hand-picked subset of exports (9.4) |
| "Next Steps: … Focus on components in `/components/ui/`" | `STORYBOOK_SETUP.md:66-69` | The opposite happened: one `components/ui` story (`Button`), 37 stories for sheets and leaves |
| "Test Interactions … Use Storybook's play functions" | `STORYBOOK_SETUP.md:71-73` | No story has a `play` function; `addon-vitest` is not wired to Vitest |
| "Visual regression testing" among the reasons to use it | `STORYBOOK_SETUP.md:86` | `@chromatic-com/storybook` is installed but nothing runs it |
| "Co-locate a `*.fixtures.ts`" | `STORYBOOK_SETUP.md:47` | Four fixture files follow that pattern; three are plain `fixtures.ts` |
| Story locations given with a leading slash (`/stories/**/*.stories.tsx`) and only `.tsx` | `README.md:61-63` | Globs are relative to `.storybook/` and accept `js\|jsx\|mjs\|ts\|tsx`, plus `stories/**/*.mdx` |
| Neither document mentions | — | the `.hxp`/`<style>` decorator pattern, the font variables being absent, the missing `Toaster`/`ThemeProvider`, or `global: "globalThis"` |

Also stale inside the config itself: the comment "Ensure React is available globally" over `define: { global: "globalThis" }` (`.storybook/main.ts:60-64`); the comment "Ensure proper alias resolution" over a block that mostly installs mocks (`:22`); `parameters.nextjs` (`preview.ts:13-15`); and three addons (`addon-onboarding`, `@chromatic-com/storybook`, `addon-vitest`) that are registered but do nothing in this repo's workflow.

CLAUDE.md's own Storybook paragraph is the accurate one: "when restyling a notable component, add a story beside it (`*.stories.tsx`, `title: "<Group>/…"`, `@storybook/react-vite`, `tags: ["autodocs"]`). Story presentational leaf components (plain props); skip router-coupled orchestrators. … Verify with `npm run build-storybook`." Its only omission is that the alias list is longer than the two it names.


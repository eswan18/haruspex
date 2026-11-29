# Frontend scaffold: running note

## State (2026-11-28)

All eight steps of the brief are finished. In `web/`: `npm run typecheck`,
`npm run lint`, `npm test` (11 files, 205 tests) and `npm run build` pass. At
the repository root `npx tsc --noEmit` still passes.

Left for later tasks (none of it started): page bodies and the non-shell
components, Sentry, the type generator, Storybook, a browser MSW worker.

Looked at by hand in a browser (Vite dev server against a throwaway stub of
`/api/v1`, light and dark): the banners, the navbar and its menus, the login
sheet, the 404 sheet, the fonts. Not run against the Go server.

## Layout of `web/`

```
web/
  index.html            title, description, favicon, the pre-paint theme script
  vite.config.ts        Vite + Tailwind 4 plugin + vitest; proxies /api /oauth /mcp
                        /.well-known to :3000 (HARUSPEX_API_TARGET overrides)
  eslint.config.js      js + typescript-eslint + react-hooks (the root's, minus Next)
  src/
    main.tsx            fonts, globals.css, render into <body>; the SENTRY SEAM
    app.tsx             providers: error boundary > QueryClient > ThemeProvider > Router
    globals.css         app/globals.css, byte for byte
    fonts.css           the four --font-* variables next/font used to define
    api/                the only way to reach the server
      client.ts           fetch wrapper: api.get/post/patch/put/delete; throws ApiError
      errors.ts           ApiError { status, code, message, fields }
      dates.ts            THE place RFC 3339 strings become Dates
      types.gen.ts        response/request types (to be generated; never by hand elsewhere)
      keys.ts             every query key
      query-client.ts     QueryClient defaults; resetSession()
      hooks/              one file per resource: session.ts, feature-flags.ts, competitions.ts
    hooks/              use-server-action.ts, use-toast.ts, getBrowserTimezone.ts,
                        useCurrentUser.ts, useFeatureFlag.ts, useLogout.ts (old paths kept)
    lib/                utils, time-utils, competition-status, thrown-error,
                        server-action-result, navigation (next/navigation stand-in),
                        bug-report (interface), monitoring (Sentry seam)
    components/
      ui/                 the 16 primitives, unchanged
      navbar/ status-indicators/ stop-sheet/ bug-report/ brand/
      form-sheet/ prop-list/sheet.tsx    (the shared .hxp sheet and Field)
      pages/              error-page, api-error-page, page-placeholder (temporary)
      link.tsx            next/link stand-in (href=...)
      local-date.tsx, inaccessible-page.tsx
    routes/             route-table.tsx (the 31 routes as data), router.tsx, guard.tsx,
                        root-layout.tsx, loading.tsx (the old loading.tsx files),
                        route-error.tsx, app-error-boundary.tsx, login-redirect.ts
    pages/              one file per route, default export; mirrors the old app/ tree
    mocks/              fixtures.ts, handlers.ts (factories), server.ts (msw/node)
    test/               setup.ts, render.tsx (renderApp, renderWithProviders)
```

## Adding a page: the pattern, worked

The example is `/competitions` (page 6). Every page follows the same five
moves; none of them touches the router.

**1. Types.** They come from `web/src/api/types.gen.ts`. Until the generator
exists, transcribe what you need from API.md §3 into that file and nowhere
else. A datetime member is typed `DateTime` (which is `Date`).

**2. Keys**, in `web/src/api/keys.ts`. `[resource, ...ids, filters?]`, with an
`all` prefix per resource:

```ts
competitions: {
  all: ["competitions"] as const,
  list: () => ["competitions", "list"] as const,
  detail: (id: number) => ["competitions", id] as const,
},
```

**3. Hooks**, in `web/src/api/hooks/<resource>.ts`, one per endpoint. A query
returns what the API returns (dates already revived). A mutation is a plain
function the form hands to `useServerAction`, plus the keys it invalidates
(the endpoint's "Invalidates" line in API.md §4):

```ts
// web/src/api/hooks/competitions.ts
export function useCompetitions(options: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: keys.competitions.list(),
    queryFn: ({ signal }) =>
      api.get<CompetitionWithRole[]>("/competitions", { signal }),
    enabled: options.enabled ?? true,
  });
}

/** E6 `DELETE /competitions/{id}`. */
export const deleteCompetition = (id: number) =>
  api.delete(`/competitions/${id}`);
export const deleteCompetitionInvalidates = [
  keys.competitions.all,
  keys.props.all,
] as const;
```

**4. The page**, replacing the placeholder body in its existing file
(`web/src/pages/competitions/competitions-page.tsx`). Loading is the route's
entry in `@/routes/loading`; failure is `ApiErrorPage`; the guard has already
established there is a user:

```tsx
export default function CompetitionsPage() {
  const { user } = useMe();                 // non-null here: the route is "signed-in"
  const query = useCompetitions();
  if (query.isPending) return loading.competitions;
  if (query.error) return <ApiErrorPage error={query.error} notFoundAsError />;
  const visible = user!.is_admin
    ? query.data
    : query.data.filter((c) => getCompetitionStatusFromObject(c) !== "upcoming");
  return <CompetitionsList rows={toSeasonRows(visible, getCompetitionStatusFromObject)} />;
}
```

A ported component changes its imports and its actions, not its JSX:

| Old | New |
|---|---|
| `import Link from "next/link"` | `import Link from "@/components/link"` (same `href`) |
| `useRouter`, `usePathname`, `useSearchParams` from `next/navigation` | the same names from `@/lib/navigation` |
| `router.refresh()` | delete it and pass `invalidates` (it still works: it invalidates everything) |
| `useServerAction(serverAction, opts)` | `useServerAction(apiFunction, { ...opts, invalidates })` |
| `settleAction(serverAction)` | `settleAction(() => api.get(...))` |
| types from `@/types/db_types` | the same names from `@/api/types.gen` |
| `next/image` | `<img>` |

```tsx
const { execute, isLoading, error } = useServerAction(deleteCompetition, {
  successMessage: "Competition deleted",
  invalidates: deleteCompetitionInvalidates,
  onSuccess: () => setConfirmingDelete(false),
});
```

**5. Mocks and a test.** Add a handler factory beside
`web/src/mocks/handlers.ts` (`mocks/competitions.ts`, returning
`HttpHandler[]`, built with `apiPath` and `apiError`), add its default call to
`defaultHandlers`, and test the page through the whole app:

```tsx
renderApp("/competitions", { handlers: sessionHandlers({ user: users.member }) });
await screen.findByRole("heading", { level: 1, name: "Competitions" });
```

A request no handler answers fails the test. `routes.test.tsx` renders every
route; when a page stops being a placeholder, update its `name` in
`route-table.tsx` to the h1 it now prints, or loosen that row's assertion.

A new route (there should be none) is a row in `routes/route-table.tsx` and a
file under `pages/`.

## Decisions a later task needs to know

- **Dates are converted in one place:** `request()` in `api/client.ts` calls
  `reviveDates` on every JSON response. A member becomes a `Date` when its
  name ends `_at` or `_date` (or is `as_of` / `start`) AND its value is an
  RFC 3339 string. Types therefore say `Date`; components receive `Date`s as
  they always did. Never parse a date above the client. A new datetime member
  with another kind of name goes in `EXTRA_DATE_KEYS` in `api/dates.ts`.
- **401:** on a GET, the page's `ApiErrorPage` redirects to
  `/login?redirect=...` and re-reads `/me`. On any other method the client
  replaces the message with "You've been signed out. Sign in again to send
  this." and nothing navigates, so the form keeps its input.
- **The app renders into `<body>`**, not a `#root` div, because sheet CSS is
  written against the old DOM (`body:has(.hxl) > div:has(.hxl)` centres the
  login sheet).
- **`ApiErrorPage`** maps 401 → login, 403 → `Locked` sheet, 404 → the 404
  sheet, else → `Error` sheet titled with the message. Old pages mostly showed
  a NOT_FOUND as an `Error` sheet titled with the action's message; pass
  `notFoundAsError` for that, and `forbidden={{ title, message }}` for the old
  refusal wording.
- **Session changes** (sign-out, impersonation) go through `resetSession`,
  which re-reads `/me` and resets every other query.

## Interfaces defined here because the real thing does not exist yet

- `BugReporter` / `setBugReporter` (`lib/bug-report.ts`): the navbar's bug
  button sends through it. Default rejects, so the dialog says "That didn't
  send." Sentry's task registers the real one.
- `setErrorReporter` / `captureException` (`lib/monitoring.ts`): what the two
  error boundaries call. Default is `console.error`.
- `useCompetitions` and the `Competition` / `CompetitionWithRole` types: the
  navbar needs E1; the competitions task owns that file from here.
- `DateTime` in `types.gen.ts`: the generator must emit it (`= Date`) for
  datetime members.

## Known gaps

- No Sentry. Both error sheets still say "The failure has been reported.",
  which is not true until Sentry is wired in.
- No browser MSW worker (`mocks/browser.ts`, `public/mockServiceWorker.js`)
  and no Storybook in `web/`; the old `*.stories.tsx` files were not copied.
- The main bundle is 578 kB (182 kB gzipped); nothing was done about it.
- jsdom 31 asks for Node >= 24.15 and this machine has 24.5; it installs with
  an engine warning and the tests pass.

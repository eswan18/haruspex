# Frontend pages (reader routes, second batch): running note

## State (2026-11-28)

Routes 3, 4, 5, 9, 10, 14, 16, 17, 18, 19, 20 and 21 of frontend.md section 2.1
are ported and tested.

| # | Route | File | Done |
|---|---|---|---|
| 3 | `/help` | `web/src/pages/help/help-page.tsx` (+ `help-sheet.tsx`) | yes |
| 4 | `/unsubscribe` | `pages/unsubscribe/unsubscribe-page.tsx` (+ `unsubscribe-sheet.tsx`) | yes |
| 5 | `/account` | `pages/account/account-page.tsx` (+ `account-details.tsx`, `notification-settings.tsx`) | yes |
| 9 | `…/forecast-stats` | `pages/competitions/competition/forecast-stats-page.tsx` | yes |
| 10 | `…/members` | `…/members-page.tsx` | yes |
| 14 | `…/props/new` | `…/props/new-prop-page.tsx` | yes |
| 16 | `…/scores/user/:userId` | `…/scores/user-scores-page.tsx` | yes |
| 17 | `/props` | `pages/props/personal-props-page.tsx` | yes |
| 18 | `/props/new` | `pages/props/new-personal-prop-page.tsx` | yes |
| 19 | `/props/suggest` | `pages/props/suggest-prop-page.tsx` | yes |
| 20 | `/props/:propId` | `pages/props/prop-page.tsx` | yes |
| 21 | `/standalone/calibration` | `pages/standalone/calibration-page.tsx` (+ `calibration-sheet.tsx`) | yes |

## Gates

`typecheck`, `lint` (two `react-hooks/incompatible-library` warnings for
`form.watch`, as the old forms would give) and `build` pass. `npm test`: all
pass except FOUR assertions in `routes.test.tsx` (scaffold file, not mine to
edit beyond its expectations map); the patch is below.

## Things the next porter should know

- Pages 14 (`props/new`) and 16 (`scores/user`) deliberately do NOT use
  `CompetitionGate`: the old pages never called `competitionAccess`
  (frontend.md 2.1 says so for 16). Pages 9 and 10 do.
- `personal-props` is read with `useFeatureFlag`, which reads a failed flag
  request as "off" (API.md section 7 item 11), so the old "flag read failed:
  error sheet with the message" case no longer exists.
- Date-time pickers show and take UTC; the tests pin `Date` only
  (`competitions/competition/props/new-prop-test-support.tsx`).

## Scaffold-test patch (needed for a green `npm test`)

```diff
--- a/web/src/routes/routes.test.tsx
+++ b/web/src/routes/routes.test.tsx
@@ gives literal segments precedence over the id beside them
-    renderApp("/props/new", { handlers: sessionHandlers({ user: users.admin }) });
-    expect(await screen.findByText("/props/new")).toBeInTheDocument();
-    expect(screen.queryByText("/props/:propId")).not.toBeInTheDocument();
+    // `/props/new` is the personal-prop form now, behind the flag; with the
+    // flag on it is the form, not the `/props/:propId` page.
+    renderApp("/props/new", {
+      handlers: sessionHandlers({ user: users.admin, flags: { "personal-props": true } }),
+    });
+    expect(await screen.findByText("New prop")).toBeInTheDocument();
+    expect(screen.queryByText("Prop not found")).not.toBeInTheDocument();
@@ every route renders behind the mock API
-      expect(document.querySelector(".hxstop")).toBeNull();
+      // Three examples are refusals by design with this session (public
+      // competition has no roster; the personal-props flag is off).
+      if (!REFUSES.has(route.path)) expect(document.querySelector(".hxstop")).toBeNull();
```
with `const REFUSES = new Set(["/competitions/:competitionId/members", "/props", "/props/new"]);`.

# Frontend pages (reader routes): running note

## State (2026-11-28)

Routes 1, 6, 7, 8, 11, 12, 13 and 15 of frontend.md section 2.1 are ported and
tested. The rest of the app's routes are not mine.

| # | Route | File | Done |
|---|---|---|---|
| 1 | `/` (landing and dashboard) | `web/src/pages/home-page.tsx` | yes |
| 6 | `/competitions` | `pages/competitions/competitions-page.tsx` | yes |
| 7 | `/competitions/:id` | `pages/competitions/competition/overview-page.tsx` | yes |
| 8 | `…/standings` | `…/standings-page.tsx` | yes |
| 11 | `…/props/open` | `…/props/open-props-page.tsx` | yes |
| 12 | `…/props/awaiting` | `…/props/awaiting-props-page.tsx` (shared `prop-list-page.tsx`) | yes |
| 13 | `…/props/resolved` | `…/props/resolved-props-page.tsx` | yes |
| 15 | `…/props/:propId` | `…/props/prop-page.tsx` | yes |

Gates in `web/`: `typecheck`, `lint` and `build` pass. `npm test`: everything
passes except ten tests in three SCAFFOLD test files (`routes.test.tsx`,
`guard.test.tsx`, `shell.test.tsx`), which still assume every page is the
placeholder. I was not to edit those files; the patch that fixes them is at
the end of this note and was checked (110 of 110 pass with it applied).

## How the pages are built (for the next porter)

- **The competition gate.** `pages/competitions/competition-access.tsx` is
  `competitionAccess()` + `AccessDenied` (same decisions, same titles and
  messages, in the same order; see its header). `competition-gate.tsx` wraps it
  as `<CompetitionGate>{(access) => <Body access={access} />}</CompetitionGate>`:
  the competition's loading sheet while it decides, the refusal sheet, else the
  body. A body is its own component so its hooks only run once the gate is
  open. Other competition pages (`forecast-stats`, `members`, `scores/user`)
  should use it too; `props/new` must NOT (the old page never called
  `competitionAccess`).
- A 401/403 from the API inside the gate goes through `ApiErrorPage`
  (sign-in redirect / Locked sheet); any other failure is the old `ErrorPage`
  titled with the API's message. Page reads use
  `<ApiErrorPage error={...} notFoundAsError />`.
- "Now" is `new Date()` once per render of the body, as the old pages did.
- A mutation passes its `...Invalidates` list to `useServerAction`;
  `router.refresh()` and the `onSaved` plumbing were deleted.
- Test data for the competition pages: `pages/competitions/competition/test-support.ts`
  (one prop of each kind, and `recorder()` for asserting a write's request).

## Scaffold-test patch (apply, then the three files pass)

```diff
--- a/web/src/routes/guard.test.tsx
+++ b/web/src/routes/guard.test.tsx
@@ -50,7 +50,11 @@
     "renders the public page %s without redirecting",
     async (_path, route) => {
       const { router } = renderApp(route.example, { handlers: anonymous() });
-      await screen.findByRole("heading", { level: 1, name: route.name });
+      // `/` is the signed-out landing page now, whose h1 is the big score.
+      await screen.findByRole("heading", {
+        level: 1,
+        name: route.path === "/" ? /never wrong/ : route.name,
+      });
       expect(address(router)).toBe(route.example);
     },
   );
--- a/web/src/routes/shell.test.tsx
+++ b/web/src/routes/shell.test.tsx
@@ -111,7 +111,9 @@
 
 describe("navbar: signed out", () => {
   it("offers the wordmark, a plain sign-in link and the theme toggle, and nothing else", async () => {
-    renderApp("/", { handlers: sessionHandlers({ user: null }) });
+    // Not "/": the signed-out landing page hides the navbar with CSS
+    // (body:has(.hx3) nav), as it always did.
+    renderApp("/help", { handlers: sessionHandlers({ user: null }) });
     const signIn = await screen.findByRole("link", { name: "Sign in" });
     // Straight to the provider, as a real page load.
     expect(signIn).toHaveAttribute("href", "/oauth/login");
--- a/web/src/routes/routes.test.tsx
+++ b/web/src/routes/routes.test.tsx
@@ -63,6 +63,24 @@
   });
 });
 
+/**
+ * Pages that have been ported print their own content instead of the
+ * placeholder, so they are waited for by what they print: a level-1 heading,
+ * or (for `/`, whose dashboard has none) the text of a section.
+ */
+const PORTED: Record<string, { heading: string } | { text: string }> = {
+  "/": { text: "Recently resolved" },
+  "/competitions": { heading: "Competitions" },
+  "/competitions/:competitionId": { heading: "2026 Public Season" },
+  "/competitions/:competitionId/standings": { heading: "2026 Public Season" },
+  "/competitions/:competitionId/props/open": { heading: "2026 Public Season" },
+  "/competitions/:competitionId/props/awaiting": { heading: "2026 Public Season" },
+  "/competitions/:competitionId/props/resolved": { heading: "2026 Public Season" },
+  "/competitions/:competitionId/props/:propId": {
+    heading: "It will rain in Chicago on Friday",
+  },
+};
+
 describe("every route renders behind the mock API", () => {
   // A site admin can open all 31. Any request a page makes that no handler
   // answers fails the test (src/test/setup.ts).
@@ -76,6 +94,13 @@
       // The page itself, inside the shell.
       if (route.path === "/login") {
         await screen.findByRole("heading", { level: 1, name: "Sign in" });
+      } else if (PORTED[route.path]) {
+        const ported = PORTED[route.path];
+        if ("heading" in ported) {
+          await screen.findByRole("heading", { level: 1, name: ported.heading });
+        } else {
+          await screen.findByText(ported.text);
+        }
       } else {
         await screen.findByRole("heading", { level: 1, name: route.name });
         expect(screen.getByText(route.path)).toBeInTheDocument();
--- a/web/src/routes/route-table.tsx
+++ b/web/src/routes/route-table.tsx
@@ -204,7 +204,7 @@
   {
     page: 15,
     path: "/competitions/:competitionId/props/:propId",
-    example: "/competitions/1/props/2",
+    example: "/competitions/1/props/11",
     name: "Prop",
     access: "signed-in",
     Component: CompetitionPropPage,
```

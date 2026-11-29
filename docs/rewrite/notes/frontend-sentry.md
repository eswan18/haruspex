# Frontend Sentry: running note

Browser Sentry for the React app. Code: `web/src/lib/sentry.ts` (init, the
error reporter, the bug reporter, the router wrapper), `lib/monitoring.ts`
(`captureException`, `isReportingEnabled`), `lib/bug-report.ts`,
`lib/sentry-utils.ts` (copied unchanged from the old app, with its test).
`main.tsx` calls `initSentry()` before the first render.

## What the image build must set

Vite inlines `VITE_*` variables at `vite build` time, so these must be in the
environment of the build stage (the Dockerfile `ENV`/`ARG`, as
`NEXT_PUBLIC_SENTRY_DSN` was):

| Variable | Value | Effect when unset |
|---|---|---|
| `VITE_SENTRY_DSN` | the public DSN the old Dockerfile hard-codes (`NEXT_PUBLIC_SENTRY_DSN`) | Sentry is NOT initialised at all: no client, error sheets omit "The failure has been reported.", the bug dialog says "That didn't send." |
| `VITE_SENTRY_RELEASE` | the commit SHA (Cloud Build `$SHORT_SHA`, what `SENTRY_RELEASE` was) | events carry no release |

Optional, and in the old browser bundle effectively always their defaults
(`SENTRY_*` without `NEXT_PUBLIC_` was never inlined): `VITE_SENTRY_TRACES_SAMPLE_RATE`
(default 0.2 in production builds, else 1), `VITE_SENTRY_REPLAYS_SESSION_SAMPLE_RATE`
(0.1), `VITE_SENTRY_REPLAYS_ON_ERROR_SAMPLE_RATE` (1.0). Same parsing as before
(`parseSampleRate`: finite, within 0 to 1, else the default). Leave them unset
to match the old behaviour.

The environment tag is not a build variable: `sentryEnvironment(window.location.hostname)`
at run time, as before.

## Behaviour

- Options as the old `instrumentation-client.ts`: replay integration, same
  three rates, `debug` on outside production builds. Added: React Router
  tracing (`reactRouterBrowserTracingIntegration` with the router's own hooks,
  and `wrapCreateBrowserRouter` around `createBrowserRouter`), the equivalent
  of the old `onRouterTransitionStart` hook. `@sentry/react` 11.20 declares
  support for react-router 8.x.
- Both boundaries call `captureException(error)` (no extra data, as before).
- Bug button: `Sentry.sendFeedback({message, name, email, url, source:
  "navbar-bug-button", tags: {user_id}}, {includeReplay: true})`; a rejection
  shows the dialog's failure message.
- No user is identified: the old app never called `Sentry.setUser`, nor did
  anything differ under impersonation.

## Deviations

1. No `/monitoring` tunnel; events go straight to Sentry (ad blockers may drop
   them; the old tunnel also sat behind login for signed-out visitors).
2. Without a DSN the two error sheets omit the sentence "The failure has been
   reported." (the old app always said it, true or not).
3. `VITE_*` names replace `NEXT_PUBLIC_SENTRY_DSN` / `SENTRY_RELEASE` (the
   release is now also set on the browser client by the build, not by the
   Next plugin).
4. Source maps: the old build uploaded them with the Sentry webpack plugin.
   Nothing uploads them for Vite yet (`build.sourcemap` is on, but no upload
   step), so browser stack traces will not symbolicate until `@sentry/vite-plugin`
   or `sentry-cli sourcemaps upload --release $VITE_SENTRY_RELEASE` is added to
   the image build.

## To check after deploy (nothing here ran against real Sentry)

- An event arrives from the browser with the right environment and release.
- A navigation produces a transaction named by route pattern (the router
  wrapper under react-router 8 is untested against the real SDK).
- A bug report arrives as feedback with name, email, URL, `user_id` tag and a
  replay.
- Replay recording works under the app's CSP, if any.

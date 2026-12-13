import {
  createBrowserRouter,
  createRoutesFromChildren,
  matchRoutes,
  useLocation,
  useNavigationType,
} from "react-router";
import * as Sentry from "@sentry/react";

import { setBugReporter } from "./bug-report";
import { setErrorReporter } from "./monitoring";
import { parseSampleRate, sentryEnvironment } from "./sentry-utils";

/**
 * Browser Sentry, the port of the old `instrumentation-client.ts`.
 *
 * Differences that are not options: the SDK is `@sentry/react` (not
 * `@sentry/nextjs`), events go straight to Sentry (the `/monitoring` tunnel
 * was a Next.js feature and is gone), and the DSN and release come from
 * `VITE_SENTRY_DSN` / `VITE_SENTRY_RELEASE`, inlined at build time (see
 * docs/rewrite/notes/frontend-sentry.md).
 */

/** The slice of `import.meta.env` this reads, so tests can pass their own. */
export interface SentryEnv {
  VITE_SENTRY_DSN?: string;
  VITE_SENTRY_RELEASE?: string;
  VITE_SENTRY_TRACES_SAMPLE_RATE?: string;
  VITE_SENTRY_REPLAYS_SESSION_SAMPLE_RATE?: string;
  VITE_SENTRY_REPLAYS_ON_ERROR_SAMPLE_RATE?: string;
  PROD?: boolean;
}

let initialised = false;

/** True once `initSentry` has started the client. */
export function isSentryInitialised(): boolean {
  return initialised;
}

/**
 * Starts Sentry if, and only if, a DSN was built in. Without one (local
 * development, tests) it does nothing at all: no client, no reporter
 * registered, so the error sheets stop claiming a report and the bug dialog
 * says it did not send. Returns whether Sentry is now running.
 */
export function initSentry(
  env: SentryEnv = import.meta.env,
  hostname: string = window.location.hostname,
): boolean {
  const dsn = env.VITE_SENTRY_DSN;
  if (!dsn) return false;

  const production = env.PROD === true;
  Sentry.init({
    dsn,
    // From the page's own address: one build serves every environment.
    environment: sentryEnvironment(hostname),
    // The old config took this from the commit SHA at build time.
    ...(env.VITE_SENTRY_RELEASE && { release: env.VITE_SENTRY_RELEASE }),
    integrations: [
      Sentry.reactRouterBrowserTracingIntegration({
        useLocation,
        useNavigationType,
        createRoutesFromChildren,
        matchRoutes,
      }),
    ],
    tracesSampleRate: parseSampleRate(
      env.VITE_SENTRY_TRACES_SAMPLE_RATE,
      production ? 0.2 : 1,
    ),
    replaysSessionSampleRate: parseSampleRate(
      env.VITE_SENTRY_REPLAYS_SESSION_SAMPLE_RATE,
      0.1,
    ),
    replaysOnErrorSampleRate: parseSampleRate(
      env.VITE_SENTRY_REPLAYS_ON_ERROR_SAMPLE_RATE,
      1.0,
    ),
    debug: !production,
  });
  initialised = true;

  setErrorReporter((error) => {
    Sentry.captureException(error);
  });
  setBugReporter({
    // sendFeedback, not captureFeedback: it waits for Sentry to accept the
    // report and rejects otherwise, so the dialog can say so.
    send: async (report) => {
      await Sentry.sendFeedback(
        {
          message: report.message,
          name: report.name,
          email: report.email,
          url: report.url,
          source: report.source,
          tags: { user_id: report.userId },
        },
        { includeReplay: true },
      );
    },
  });
  return true;
}

/**
 * `createBrowserRouter`, instrumented so navigations become Sentry
 * transactions when Sentry is running; the plain one otherwise.
 */
export function browserRouterFactory(): typeof createBrowserRouter {
  return initialised
    ? Sentry.wrapCreateBrowserRouter(createBrowserRouter)
    : createBrowserRouter;
}

/**
 * Adds session replay to the running client, from a chunk of its own
 * (`lib/late-integrations.ts`). `main.tsx` calls it once the app has started
 * rendering, rather than `initSentry` taking it in: replay is the largest part
 * of the SDK and the first paint does not need it. The sample rates it reads
 * were given to `Sentry.init`, so this changes when replay starts, not how it
 * samples. An error thrown before it arrives is still reported, just without
 * a replay. It is an import of our own chunk, never Sentry's CDN loader
 * (`lazyLoadIntegration`), which the page's script policy would refuse.
 *
 * Never rejects. If the chunk does not arrive (a deploy replaced it), Vite
 * has already raised `vite:preloadError`, so `lib/stale-bundle.ts` reloads
 * the page once as it does for a page's chunk; if it stays, the app runs on
 * without replay and the failure is reported.
 */
export async function loadReplay(): Promise<void> {
  if (!initialised) return;
  let replayIntegration: typeof Sentry.replayIntegration;
  try {
    ({ replayIntegration } = await import("./late-integrations"));
  } catch (error) {
    Sentry.captureException(error);
    return;
  }
  Sentry.addIntegration(replayIntegration());
}

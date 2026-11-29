/**
 * `test` and `expect` for every smoke spec. Import these, not
 * `@playwright/test`'s: this `page` fails the test after it finishes, even
 * when the check itself passed, if
 *
 * - the page threw an uncaught error;
 * - the server answered any request with a 5xx;
 * - any `/api/v1` request failed (a 4xx, or no answer at all) that the spec
 *   did not declare with `apiErrors.allow(...)` first. This is what turns a
 *   frontend and a backend that disagree (a renamed member, a path that moved,
 *   a request the server now refuses) into a failure even where the screen
 *   happens to look fine;
 * - the page tried to reach any host but the app and the IdP stub (fonts are
 *   self-hosted; Sentry must be off). Such a request is also aborted.
 *
 * `pageAs(who)` opens a page in a second browser, signed in as another seeded
 * user, held to the same checks: for flows where one person's action changes
 * what another sees.
 */
import {
  test as base,
  expect,
  type BrowserContext,
  type Page,
} from "@playwright/test";

import { APP_URL, IDP_URL, STATE, type SessionUser } from "./harness";

/** A failed `/api/v1` request a spec expects. */
export interface ExpectedApiError {
  /** e.g. "POST". Any method when absent. */
  method?: string;
  /** The path after the origin, e.g. "/api/v1/forecasts"; a RegExp matches the path and query. */
  path: string | RegExp;
  status: number;
}

export interface ApiErrors {
  /** Declares that a request matching `expected` may fail during this test. */
  allow(...expected: ExpectedApiError[]): void;
  /** Everything declared so far. */
  readonly expected: readonly ExpectedApiError[];
}

const ALLOWED_ORIGINS = new Set([
  new URL(APP_URL).origin,
  new URL(IDP_URL).origin,
]);

function matches(
  expected: ExpectedApiError,
  method: string,
  url: URL,
  status: number,
): boolean {
  if (expected.status !== status) return false;
  if (expected.method && expected.method.toUpperCase() !== method) return false;
  return typeof expected.path === "string"
    ? expected.path === url.pathname
    : expected.path.test(url.pathname + url.search);
}

/**
 * Watches `page` and returns the problems found so far. Pages opened from
 * the same context (a second tab) are watched by calling this again.
 */
function watch(
  page: Page,
  allowed: readonly ExpectedApiError[],
  problems: string[],
) {
  page.on("pageerror", (error) => {
    problems.push(`uncaught error in the page: ${error.message}`);
  });
  // The server's content security policy (api/internal/web) is the wall
  // behind frontend changes merging unread. A page that trips it is either
  // broken by it or doing something it should not; both fail the test.
  page.on("console", (message) => {
    const text = message.text();
    if (/Content Security Policy|Content-Security-Policy/i.test(text)) {
      problems.push(`the page broke the content security policy: ${text}`);
    }
  });
  page.on("response", (response) => {
    const status = response.status();
    const method = response.request().method();
    const url = new URL(response.url());
    if (status >= 500) {
      problems.push(`${status} for ${method} ${response.url()}`);
      return;
    }
    if (
      status >= 400 &&
      url.origin === new URL(APP_URL).origin &&
      url.pathname.startsWith("/api/v1/") &&
      !allowed.some((expected) => matches(expected, method, url, status))
    ) {
      problems.push(
        `unexpected ${status} for ${method} ${url.pathname}${url.search} (declare it with apiErrors.allow if the spec means it)`,
      );
    }
  });
  page.on("requestfailed", (request) => {
    const url = new URL(request.url());
    const failure = request.failure()?.errorText ?? "";
    // A navigation or reload cancels what the old page still had in flight.
    if (failure.includes("ERR_ABORTED")) return;
    if (
      url.origin === new URL(APP_URL).origin &&
      url.pathname.startsWith("/api/v1/")
    ) {
      problems.push(
        `${request.method()} ${url.pathname} got no answer: ${failure}`,
      );
    }
  });
}

/** Aborts, and records, any request for a host outside the test network. */
async function fence(context: BrowserContext, problems: string[]) {
  await context.route(
    (url) => !ALLOWED_ORIGINS.has(url.origin) && url.protocol.startsWith("http"),
    async (route) => {
      problems.push(`request left the test network: ${route.request().url()}`);
      await route.abort("blockedbyclient");
    },
  );
}

export const test = base.extend<{
  apiErrors: ApiErrors;
  /** Problems found on any watched page during the test. */
  problems: string[];
  /** A fresh, watched page signed in as `who` (its own browser context). */
  pageAs: (who: SessionUser) => Promise<Page>;
}>({
  // Playwright calls the second argument `use`; named otherwise here because
  // the React hooks lint rule takes any call to `use` for React's hook.
  apiErrors: async ({}, provide) => {
    const expected: ExpectedApiError[] = [];
    await provide({ allow: (...more) => void expected.push(...more), expected });
  },

  // Checked after the test, once every page it opened is done with.
  problems: async ({}, provide) => {
    const problems: string[] = [];
    await provide(problems);
    expect(problems, "page errors, 5xx responses and unexpected API failures").toEqual([]);
  },

  page: async ({ page, context, apiErrors, problems }, provide) => {
    await fence(context, problems);
    watch(page, apiErrors.expected, problems);
    context.on("page", (opened) => {
      if (opened !== page) watch(opened, apiErrors.expected, problems);
    });
    await provide(page);
  },

  pageAs: async ({ browser, apiErrors, problems }, provide) => {
    const contexts: BrowserContext[] = [];
    await provide(async (who) => {
      const context = await browser.newContext({
        storageState: STATE.session(who),
        baseURL: APP_URL,
      });
      contexts.push(context);
      await fence(context, problems);
      const page = await context.newPage();
      watch(page, apiErrors.expected, problems);
      return page;
    });
    for (const context of contexts) await context.close();
  },
});

export { expect };

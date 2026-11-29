import fs from "node:fs";

import { test, expect } from "./support/fixtures";
import { APP_HOST, IDP_URL, STATE } from "./support/harness";

test.describe("signed out", () => {
  test("/ shows signed-out visitors the landing page in place, not a redirect to /login", async ({
    page,
  }) => {
    await page.goto("/");
    // "/" is a public route (web/src/routes/route-table.tsx): visitors get the
    // signed-out landing page in place, as the old proxy served it.
    await expect(page).toHaveURL(/\/$/);
    await expect(
      page.getByRole("link", { name: "Sign in to forecast" }),
    ).toBeVisible();
  });

  test("/login renders the sign-in sheet", async ({ page }) => {
    await page.goto("/login");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    await expect(page.getByRole("button", { name: /Continue/ })).toBeEnabled();
  });

  test("a page behind login redirects to /login with the way back", async ({
    page,
  }) => {
    await page.goto("/account");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    // Where it leads back to, however it is encoded.
    const url = new URL(page.url());
    expect(url.pathname).toBe("/login");
    expect(url.searchParams.get("redirect")).toContain("account");
  });

  test("GET /oauth/login redirects to the IdP with a PKCE S256 challenge", async ({
    request,
  }) => {
    const response = await request.get("/oauth/login", { maxRedirects: 0 });
    expect(response.status()).toBeGreaterThanOrEqual(300);
    expect(response.status()).toBeLessThan(400);
    const location = new URL(response.headers()["location"]);
    expect(location.origin).toBe(IDP_URL);
    expect(location.pathname).toBe("/oauth/authorize");
    expect(location.searchParams.get("code_challenge")).toMatch(/^[\w-]{43}$/);
    expect(location.searchParams.get("code_challenge_method")).toBe("S256");
  });

  // FINDING F1 (docs/rewrite/notes/smoke.md): the new app redirects to /login, as DECISIONS.md 31 intends.
  test.fixme("SURPRISE: rejects a token with the wrong audience by treating it as signed out, not by redirecting", async ({
    page,
    context,
  }) => {
    const token = fs.readFileSync(STATE.wrongAudienceToken, "utf8");
    // A well-formed token, correctly signed by the IdP the app trusts, for
    // another app's audience. Without the audience check the app would sign
    // this browser in as the seeded reader (reader.e2e.ts shows what that
    // looks like with the right audience).
    await context.addCookies([
      {
        name: "token",
        value: token,
        domain: APP_HOST,
        path: "/",
        httpOnly: true,
        sameSite: "Lax",
      },
    ]);
    // The old proxy only checked that a token existed and had not expired; the
    // page was what refused it, so there was no redirect to /login.
    await page.goto("/account");
    await expect(page.getByText("You are not signed in.")).toBeVisible();
    await expect(page.getByText("E2E Reader")).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
    // "/" shows the landing page, not the reader's dashboard.
    await page.goto("/");
    await expect(
      page.getByRole("link", { name: "Sign in to forecast" }),
    ).toBeVisible();
    await expect(page.getByText("Public competitions")).toHaveCount(0);
  });

  test("a token with the wrong audience is refused: the visitor is signed out", async ({
    page,
    context,
  }) => {
    const token = fs.readFileSync(STATE.wrongAudienceToken, "utf8");
    // The same well-formed, correctly signed token for another app's
    // audience as the SURPRISE check above. Whatever the page then does
    // (DECISIONS.md 31: the guard sends a signed-out reader to /login), the
    // server must not take it for the seeded reader.
    await context.addCookies([
      {
        name: "token",
        value: token,
        domain: APP_HOST,
        path: "/",
        httpOnly: true,
        sameSite: "Lax",
      },
    ]);
    const me = await page.request.get("/api/v1/me");
    expect(await me.json()).toEqual({ user: null, impersonating: false });

    await page.goto("/account");
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe("/login");
    await expect(page.getByText("E2E Reader")).toHaveCount(0);
    await page.goto("/");
    await expect(
      page.getByRole("link", { name: "Sign in to forecast" }),
    ).toBeVisible();
    await expect(page.getByText("Public competitions")).toHaveCount(0);
  });

  test("/help is served to signed-out visitors", async ({ page }) => {
    await page.goto("/help");
    // A public route, as the old proxy's servesAnonymous() made it.
    await expect(page).toHaveURL(/\/help$/);
    await expect(
      page.getByRole("heading", { name: "Help", level: 1 }),
    ).toBeVisible();
  });
});

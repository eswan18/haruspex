/**
 * A session whose access token is about to expire is refreshed by the server
 * at the IdP, once, however many requests the page makes at the same moment
 * (DECISIONS.md 34: identity's refresh tokens are single use, and spending
 * one twice would end the sign-in). Not covered by the old suite.
 */
import type { APIRequestContext } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { APP_HOST, IDP_URL, LOOPBACK, readSeed } from "./support/harness";
import {
  SIGN_IN_AS_COOKIE,
  TOKEN_TTL_COOKIE,
  type TokenRequest,
} from "./support/idp-stub";

const seed = readSeed();

async function tokenRequests(request: APIRequestContext): Promise<TokenRequest[]> {
  const response = await request.get(`${IDP_URL}/_stub/token-requests`);
  return (await response.json()) as TokenRequest[];
}

test("a token in its last minute is refreshed at the IdP, once, and the reader stays signed in", async ({
  page,
  context,
  request,
}) => {
  // Sign in through the real flow as the reader, with a token that lasts 30
  // seconds: inside the server's one-minute refresh window from the start.
  await context.addCookies(
    [
      [SIGN_IN_AS_COOKIE, seed.user.idp_user_id!],
      [TOKEN_TTL_COOKIE, "30"],
    ].map(([name, value]) => ({ name, value, domain: LOOPBACK, path: "/" })),
  );
  const before = (await tokenRequests(request)).length;
  await page.goto("/login?redirect=%2Faccount");
  await page.getByRole("button", { name: /Continue/ }).click();
  await expect(page.getByText(seed.user.email)).toBeVisible();

  // The account page's burst of API requests all carried the expiring token.
  // One of them refreshed it; the rest shared the result.
  await expect
    .poll(async () => (await tokenRequests(request)).slice(before))
    .toEqual([
      { grant_type: "authorization_code", pkce: "verified", outcome: "issued" },
      { grant_type: "refresh_token", pkce: "not checked", outcome: "issued" },
    ]);
  const token = (await context.cookies()).find(
    (cookie) => cookie.name === "token" && cookie.domain === APP_HOST,
  );
  // The refreshed token's cookie lives as long as the new token: an hour.
  expect(token?.expires ?? 0).toBeGreaterThan(Date.now() / 1000 + 3000);

  // Still signed in, on the refreshed session, after a reload.
  await page.reload();
  await expect(page.getByText(seed.user.email)).toBeVisible();
  const me = await page.request.get("/api/v1/me");
  expect(((await me.json()) as { user: { id: number } }).user.id).toBe(seed.user.id);
  expect((await tokenRequests(request)).slice(before)).toHaveLength(2);
});

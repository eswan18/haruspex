/**
 * Signs a seeded user in the way a browser does, through the app's real
 * routes and the IdP stub, and saves the cookies the app set as a Playwright
 * storage state. There is no app-side bypass: the session is whatever
 * `/oauth/callback` issued after trading the code (with its PKCE verifier) at
 * the stub's token endpoint, validating the token against the stub's keys
 * and syncing the user from userinfo.
 *
 * Done with plain HTTP rather than a browser because it is the same exchange
 * of redirects and cookies, a few times faster; `sign-in.e2e.ts` walks it in
 * a real browser as the newcomer.
 */
import fs from "node:fs";

import {
  APP_HOST,
  APP_PORT,
  APP_URL,
  IDP_URL,
  LOOPBACK,
  whoIs,
} from "./harness";
import { SIGN_IN_AS_COOKIE } from "./idp-stub";

/** One cookie as a Playwright storage state holds it. */
export interface StorageCookie {
  name: string;
  value: string;
  domain: string;
  path: string;
  expires: number;
  httpOnly: boolean;
  secure: boolean;
  sameSite: "Strict" | "Lax" | "None";
}

/** A `Set-Cookie` header, parsed as a browser would store it for `domain`. */
function parseSetCookie(header: string, domain: string): StorageCookie {
  const [pair, ...attributes] = header.split(";").map((part) => part.trim());
  const eq = pair.indexOf("=");
  const cookie: StorageCookie = {
    name: pair.slice(0, eq),
    value: pair.slice(eq + 1),
    domain,
    path: "/",
    expires: -1,
    httpOnly: false,
    secure: false,
    sameSite: "Lax",
  };
  for (const attribute of attributes) {
    const [rawKey, ...rest] = attribute.split("=");
    const key = rawKey.toLowerCase();
    const value = rest.join("=");
    if (key === "path") cookie.path = value;
    else if (key === "max-age") {
      const seconds = Number(value);
      cookie.expires = seconds <= 0 ? 0 : Math.floor(Date.now() / 1000) + seconds;
    } else if (key === "httponly") cookie.httpOnly = true;
    else if (key === "secure") cookie.secure = true;
    else if (key === "samesite") {
      cookie.sameSite = (value.charAt(0).toUpperCase() +
        value.slice(1).toLowerCase()) as StorageCookie["sameSite"];
    }
  }
  return cookie;
}

/** A jar for one origin: what a browser would send back. */
class Jar {
  private cookies = new Map<string, StorageCookie>();
  constructor(private domain: string) {}

  take(response: Response): void {
    for (const header of response.headers.getSetCookie()) {
      const cookie = parseSetCookie(header, this.domain);
      if (cookie.expires === 0) this.cookies.delete(cookie.name);
      else this.cookies.set(cookie.name, cookie);
    }
  }

  header(): string {
    return [...this.cookies.values()]
      .map((cookie) => `${cookie.name}=${cookie.value}`)
      .join("; ");
  }

  all(): StorageCookie[] {
    return [...this.cookies.values()];
  }
}

/**
 * The app is addressed as `localhost` (its `APP_BASE_URL`, so its redirects
 * name it), but listens on `LOOPBACK` only; fetch it there so Node never
 * tries ::1 first.
 */
function onLoopback(url: string): string {
  const parsed = new URL(url);
  if (parsed.origin === APP_URL) parsed.host = `${LOOPBACK}:${APP_PORT}`;
  return parsed.toString();
}

async function get(
  url: string,
  cookie: string,
): Promise<{ response: Response; location: string | null }> {
  const response = await fetch(onLoopback(url), {
    headers: cookie ? { cookie } : {},
    redirect: "manual",
    signal: AbortSignal.timeout(15_000),
  });
  await response.body?.cancel();
  return { response, location: response.headers.get("location") };
}

function expectRedirect(
  step: string,
  response: Response,
  location: string | null,
  to: string,
): string {
  if (response.status < 300 || response.status >= 400 || !location) {
    throw new Error(
      `Signing in: ${step} answered ${response.status}, not a redirect (location: ${location})`,
    );
  }
  const absolute = new URL(location, APP_URL).toString();
  if (!absolute.startsWith(to)) {
    throw new Error(`Signing in: ${step} redirected to ${absolute}, not ${to}`);
  }
  return absolute;
}

/**
 * Walks `/oauth/login` → the stub's `/oauth/authorize` (as `sub`) →
 * `/oauth/callback`, checks `/api/v1/me` then names the expected user, and
 * writes the app's cookies to `file` as a Playwright storage state. Returns
 * the session token.
 */
export async function signIn(
  file: string,
  who: { id: number; sub: string; email: string },
): Promise<string> {
  const app = new Jar(APP_HOST);

  const login = await get(`${APP_URL}/oauth/login?returnUrl=%2F`, "");
  app.take(login.response);
  const authorizeUrl = expectRedirect(
    "/oauth/login",
    login.response,
    login.location,
    `${IDP_URL}/oauth/authorize?`,
  );

  // The stub's stand-in for identity's own session: who is signing in.
  const authorize = await get(
    authorizeUrl,
    `${SIGN_IN_AS_COOKIE}=${encodeURIComponent(who.sub)}`,
  );
  const callbackUrl = expectRedirect(
    "the stub's /oauth/authorize",
    authorize.response,
    authorize.location,
    `${APP_URL}/oauth/callback?`,
  );

  const callback = await get(callbackUrl, app.header());
  app.take(callback.response);
  expectRedirect(
    "/oauth/callback",
    callback.response,
    callback.location,
    `${APP_URL}/`,
  );

  const cookies = app.all();
  const token = cookies.find((cookie) => cookie.name === "token");
  if (!token) {
    throw new Error(
      `Signing in ${who.email}: /oauth/callback set no token cookie (it set ${cookies.map((c) => c.name).join(", ") || "nothing"})`,
    );
  }
  const me = await whoIs(app.header());
  if (typeof me === "string" || me?.id !== who.id || me.email !== who.email) {
    throw new Error(
      `Signing in ${who.email}: /api/v1/me then answered ${JSON.stringify(me)}`,
    );
  }

  fs.writeFileSync(file, JSON.stringify({ cookies, origins: [] }, null, 2));
  return decodeURIComponent(token.value);
}

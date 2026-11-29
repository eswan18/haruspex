/**
 * A stand-in for the identity IdP. A test double, nothing more: it signs in
 * whoever the browser's own stub session names, without asking, keeps
 * everything in memory, and dies with the run.
 *
 * It serves what the Go server calls (api/internal/auth/idp.go, jwks.go), at
 * the same paths, and holds itself to what that server demands of identity
 * (docs/rewrite/notes/auth.md):
 *
 * - `GET /.well-known/jwks.json`: the keys session tokens are verified with.
 *   The server requires ES256, `exp`, a non-empty `sub`, `iss` equal to
 *   `IDP_PUBLIC_URL` exactly and `aud` containing `IDP_AUDIENCE`. With both
 *   IdP URLs pointed here, a token minted below is verified exactly as one
 *   from identity would be. There is no test-only path in the app.
 * - `GET /oauth/authorize`: checks the request as identity does (client,
 *   redirect URI, a PKCE S256 challenge), then at once sends the browser back
 *   to the app with a one-time code. WHO it signs in is the stub's stand-in
 *   for identity's own session cookie: the `e2e_sign_in_as` cookie on the
 *   stub's origin names a registered subject. Without one it signs in
 *   `NEWCOMER`, a person the seed never created.
 * - `POST /oauth/token`: `authorization_code` (refused unless the
 *   `code_verifier` hashes to the challenge the authorize request carried)
 *   and `refresh_token` (single use: a spent refresh token is refused, as
 *   identity refuses one).
 * - `GET /oauth/userinfo`: the profile behind an access token it issued.
 *
 * And one thing identity has not: `GET /_stub/token-requests`, what the token
 * endpoint was asked and what it made of the PKCE verifier, so a spec can see
 * the check happened.
 */
import { createHash, randomBytes, randomUUID } from "node:crypto";
import http from "node:http";

import * as jose from "jose";

import { APP_URL, LOOPBACK } from "./harness";

/** The haruspex client's audience in identity, and the app's `IDP_AUDIENCE`. */
export const AUDIENCE = "ethanswan:haruspex";
/** The app's `IDP_CLIENT_ID` and `IDP_CLIENT_SECRET`. */
export const CLIENT_ID = "e2e";
export const CLIENT_SECRET = "e2e";
/** Where the app asks to be sent back to; identity holds it per client. */
export const REDIRECT_URI = `${APP_URL}/oauth/callback`;
/**
 * The cookie, on the stub's own origin, that says who `/oauth/authorize`
 * signs in: a subject registered with `addUser`.
 */
export const SIGN_IN_AS_COOKIE = "e2e_sign_in_as";
/**
 * The cookie, on the stub's own origin, that shortens the lifetime of the
 * access token the next sign-in is issued, in seconds. Tokens issued by a
 * refresh last the usual hour, so one refresh settles the session. For the
 * refresh check; absent means an hour, as identity.
 */
export const TOKEN_TTL_COOKIE = "e2e_token_ttl";

/** Someone the stub can sign in, with the profile identity would hold. */
export interface StubUser {
  sub: string;
  email: string;
  username?: string;
  given_name?: string;
  family_name?: string;
}

/**
 * Who the authorize step signs in when the browser names nobody: a person
 * the seed never created, so the app meets them for the first time. The app
 * names a new user from userinfo's `given_name` and `family_name`.
 */
export const NEWCOMER = {
  email: "newcomer@example.com",
  username: "e2e-newcomer",
  given_name: "E2E",
  family_name: "Newcomer",
} as const;
export const NEWCOMER_NAME = `${NEWCOMER.given_name} ${NEWCOMER.family_name}`;

/** One call to the token endpoint, as `/_stub/token-requests` lists it. */
export interface TokenRequest {
  grant_type: string | null;
  /** How the `code_verifier` compared with the code's `code_challenge`. */
  pkce: "verified" | "mismatch" | "missing" | "not checked";
  /** "issued", or the OAuth error the stub answered with. */
  outcome: string;
}

const KEY_ID = "e2e";
const DEFAULT_TTL_SECONDS = 3600;

export interface IdpStub {
  url: string;
  /** Makes `user` someone `/oauth/authorize` can sign in. */
  addUser(user: StubUser): void;
  /** A session token as identity would issue one, signed with this run's key. */
  mintToken(claims: {
    sub: string;
    email: string;
    username?: string;
    aud?: string | string[];
    ttlSeconds?: number;
  }): Promise<string>;
  stop(): Promise<void>;
}

/** What an authorization code stands for until it is traded in. */
interface Grant {
  challenge: string;
  redirectUri: string;
  sub: string;
  ttl: number;
}

/** What a refresh token stands for until it is spent. */
interface RefreshGrant {
  sub: string;
}

/** base64url(SHA-256(verifier)): RFC 7636's S256. */
function s256(verifier: string): string {
  return createHash("sha256").update(verifier).digest("base64url");
}

function send(
  response: http.ServerResponse,
  status: number,
  body: unknown,
  headers: http.OutgoingHttpHeaders = {},
): void {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  response.writeHead(status, {
    "content-type":
      typeof body === "string" ? "text/plain" : "application/json",
    ...headers,
  });
  response.end(text);
}

async function readForm(
  request: http.IncomingMessage,
): Promise<URLSearchParams> {
  const chunks: Buffer[] = [];
  for await (const chunk of request) chunks.push(chunk as Buffer);
  return new URLSearchParams(Buffer.concat(chunks).toString("utf8"));
}

function cookie(request: http.IncomingMessage, name: string): string | null {
  for (const part of (request.headers.cookie ?? "").split(";")) {
    const [key, ...rest] = part.trim().split("=");
    if (key === name) return decodeURIComponent(rest.join("="));
  }
  return null;
}

export async function startIdpStub(port: number): Promise<IdpStub> {
  const { publicKey, privateKey } = await jose.generateKeyPair("ES256");
  const jwks = {
    keys: [
      {
        ...(await jose.exportJWK(publicKey)),
        kid: KEY_ID,
        alg: "ES256",
        use: "sig",
      },
    ],
  };
  // The loopback address rather than localhost, so the app's server-side
  // fetch of the keys cannot wander off to ::1 and find nothing there.
  const url = `http://${LOOPBACK}:${port}`;

  // Shaped like identity's access tokens: `typ` at+jwt, `aud` an array,
  // `client_id`, `scope` and `jti`. The app's session check reads only
  // `iss`, `sub`, `aud`, `exp`, `email` and `username`.
  const mintToken: IdpStub["mintToken"] = ({
    sub,
    email,
    username,
    aud = [AUDIENCE],
    ttlSeconds = DEFAULT_TTL_SECONDS,
  }) =>
    new jose.SignJWT({
      email,
      ...(username ? { username } : {}),
      client_id: CLIENT_ID,
      scope: "openid profile email",
    })
      .setProtectedHeader({ alg: "ES256", kid: KEY_ID, typ: "at+jwt" })
      .setIssuer(url)
      .setSubject(sub)
      .setAudience(aud)
      .setIssuedAt()
      .setJti(randomUUID())
      .setExpirationTime(Math.floor(Date.now() / 1000) + ttlSeconds)
      .sign(privateKey);

  // A fresh subject every run, so the app has never seen this person.
  const newcomer: StubUser = { sub: randomUUID(), ...NEWCOMER };
  const users = new Map<string, StubUser>([[newcomer.sub, newcomer]]);
  const grants = new Map<string, Grant>();
  const refreshGrants = new Map<string, RefreshGrant>();
  const tokenRequests: TokenRequest[] = [];

  const authorize = (
    request: http.IncomingMessage,
    query: URLSearchParams,
    response: http.ServerResponse,
  ) => {
    const refuse = (why: string) => send(response, 400, `IdP stub: ${why}`);
    if (query.get("response_type") !== "code") {
      return refuse("response_type must be code");
    }
    if (query.get("client_id") !== CLIENT_ID) return refuse("unknown client");
    const redirectUri = query.get("redirect_uri");
    if (redirectUri !== REDIRECT_URI) {
      return refuse(`redirect_uri is not registered: ${redirectUri}`);
    }
    const challenge = query.get("code_challenge");
    if (!challenge || query.get("code_challenge_method") !== "S256") {
      return refuse("Code challenge and code challenge method are required");
    }
    const named = cookie(request, SIGN_IN_AS_COOKIE);
    const who = named === null ? newcomer : users.get(named);
    if (!who) return refuse(`no such user: ${named}`);
    const ttlRaw = cookie(request, TOKEN_TTL_COOKIE);
    const ttl = ttlRaw === null ? DEFAULT_TTL_SECONDS : Number(ttlRaw);
    if (!Number.isInteger(ttl) || ttl < 1) {
      return refuse(`${TOKEN_TTL_COOKIE} must be a whole number of seconds`);
    }
    const code = randomBytes(16).toString("hex");
    grants.set(code, { challenge, redirectUri, sub: who.sub, ttl });
    const back = new URL(redirectUri);
    back.searchParams.set("code", code);
    const state = query.get("state");
    if (state !== null) back.searchParams.set("state", state);
    back.searchParams.set("iss", url); // identity appends it; the app ignores it
    send(response, 302, "", { location: back.toString() });
  };

  const issue = async (sub: string, ttl: number): Promise<unknown> => {
    const who = users.get(sub);
    if (!who) throw new Error(`issuing for an unknown subject ${sub}`);
    const refreshToken = randomBytes(16).toString("hex");
    refreshGrants.set(refreshToken, { sub });
    return {
      access_token: await mintToken({
        sub,
        email: who.email,
        username: who.username,
        ttlSeconds: ttl,
      }),
      token_type: "Bearer",
      expires_in: ttl,
      refresh_token: refreshToken,
      scope: "openid profile email",
    };
  };

  const token = async (form: URLSearchParams): Promise<[number, unknown]> => {
    const entry: TokenRequest = {
      grant_type: form.get("grant_type"),
      pkce: "not checked",
      outcome: "",
    };
    tokenRequests.push(entry);
    const refuse = (error: string): [number, unknown] => {
      entry.outcome = error;
      return [error === "invalid_client" ? 401 : 400, { error }];
    };
    if (
      form.get("client_id") !== CLIENT_ID ||
      form.get("client_secret") !== CLIENT_SECRET
    ) {
      return refuse("invalid_client");
    }

    if (entry.grant_type === "refresh_token") {
      const presented = form.get("refresh_token") ?? "";
      const grant = refreshGrants.get(presented);
      refreshGrants.delete(presented); // Rotated on every use, as identity does.
      if (!grant) return refuse("invalid_grant");
      entry.outcome = "issued";
      return [200, await issue(grant.sub, DEFAULT_TTL_SECONDS)];
    }

    if (entry.grant_type !== "authorization_code") {
      return refuse("unsupported_grant_type");
    }
    const code = form.get("code") ?? "";
    const grant = grants.get(code);
    grants.delete(code); // One try per code, right or wrong.
    if (!grant || form.get("redirect_uri") !== grant.redirectUri) {
      return refuse("invalid_grant");
    }
    const verifier = form.get("code_verifier");
    if (!verifier) {
      entry.pkce = "missing";
      return refuse("invalid_grant");
    }
    if (s256(verifier) !== grant.challenge) {
      entry.pkce = "mismatch";
      return refuse("invalid_grant");
    }
    entry.pkce = "verified";
    entry.outcome = "issued";
    return [200, await issue(grant.sub, grant.ttl)];
  };

  const userinfo = async (authorization: string | undefined) => {
    const bearer = authorization?.match(/^Bearer (.+)$/)?.[1];
    if (!bearer) return null;
    try {
      const { payload } = await jose.jwtVerify(bearer, publicKey, {
        issuer: url,
        algorithms: ["ES256"],
      });
      const who = payload.sub ? users.get(payload.sub) : undefined;
      return who ? { ...who, email_verified: true } : null;
    } catch {
      return null;
    }
  };

  const server = http.createServer((request, response) => {
    const { pathname, searchParams } = new URL(request.url ?? "/", url);
    const route = `${request.method} ${pathname}`;
    const handle = async () => {
      switch (route) {
        case "GET /.well-known/jwks.json":
          return send(response, 200, jwks);
        case "GET /oauth/authorize":
          return authorize(request, searchParams, response);
        case "POST /oauth/token": {
          const [status, body] = await token(await readForm(request));
          return send(response, status, body);
        }
        case "GET /oauth/userinfo": {
          const profile = await userinfo(request.headers.authorization);
          return profile
            ? send(response, 200, profile)
            : send(response, 401, { error: "invalid_token" });
        }
        case "GET /_stub/token-requests":
          return send(response, 200, tokenRequests);
        default:
          return send(response, 404, "Not found");
      }
    };
    handle().catch((error: unknown) => {
      send(response, 500, `IdP stub: ${String(error)}`);
    });
  });

  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(port, LOOPBACK, () => {
      server.off("error", reject);
      resolve();
    });
  });

  return {
    url,
    addUser(user) {
      users.set(user.sub, user);
    },
    mintToken,
    stop() {
      return new Promise<void>((resolve, reject) => {
        server.close((error) => (error ? reject(error) : resolve()));
        // The app's keep-alive connections would otherwise hold close() open.
        server.closeAllConnections();
      });
    },
  };
}

/**
 * Whether a connection made with node-postgres uses TLS: the migration runner
 * (`runner.ts`, the `migrate` initContainer in staging, prod and previews) and
 * kysely-ctl (`.config/kysely.config.ts`) both ask here. The Go server applies
 * the same rule in `api/internal/db` (`withSSLMode`); keep the two in step.
 *
 * - A connection string whose host is `localhost`, `127.0.0.1` or `::1` gets no
 *   TLS: a developer's database or a test container.
 * - Any other gets TLS with the server's certificate verified against Node's
 *   own bundled CAs and its name checked against the host. Neon's certificates
 *   are publicly trusted, on the pooled host and the direct one alike.
 *
 * The host is the one node-postgres itself will connect to, read by its own
 * parser, and is compared whole: a password or database called "localhost"
 * changes nothing, `localhost.example.com` is remote, and of several `?host=`
 * parameters the last counts, as it does when pg connects. A string pg cannot
 * parse is not local.
 *
 * node-postgres lets the connection string's own TLS parameters override the
 * `ssl` option given here, so `checkedSsl` asks pg what it ended up with and
 * fails closed, as the Go server does: a remote host without TLS, or without
 * verification, is refused unless the string's `sslmode` asks for exactly
 * that. So the way out is `sslmode=disable` (no TLS) or `sslmode=no-verify`
 * (TLS, unverified); `sslrootcert` verifies against a CA of your own. Note
 * that `sslmode=require` does NOT turn verification off in pg 8, which treats
 * it as `verify-full` (and warns that pg 9 will not); in Go it does.
 * `ssl.test.ts` pins pg's reading, so a pg upgrade that changes it fails there
 * first.
 */

import { Client } from "pg";

/** The hosts that get no TLS. `api/internal/db` keeps the same list. */
export const LOCAL_HOSTS: ReadonlySet<string> = new Set([
  "localhost",
  "127.0.0.1",
  "::1",
]);

/** Whether `connectionString` names a loopback host (see the module comment). */
export function isLocalDatabase(connectionString: string): boolean {
  let host: string;
  try {
    // A Client's host is what pg's connection-string parser made of the
    // string: the URL's host, or the last ?host=, decoded once, brackets
    // gone. Constructing one does not connect. pg does not export the
    // parser itself, and importing pg-connection-string directly would use
    // whatever copy npm hoisted, not necessarily pg's own.
    host = new Client({ connectionString }).host;
  } catch {
    return false;
  }
  return typeof host === "string" && LOCAL_HOSTS.has(host.toLowerCase());
}

/** The `ssl` option for a node-postgres `Pool` connecting to `connectionString`. */
export function sslFor(
  connectionString: string,
): false | { rejectUnauthorized: true } {
  return isLocalDatabase(connectionString)
    ? false
    : { rejectUnauthorized: true };
}

/**
 * The values of pg's `ssl` parameter that it turns into a setting: `true` and
 * `1` (TLS, verified), `0` (no TLS) and `no-verify`. Anything else it keeps
 * as a string: `ssl=` is then no TLS, and `ssl=false` TLS by accident.
 */
const RECOGNISED_SSL_VALUES: ReadonlySet<string> = new Set([
  "true",
  "1",
  "0",
  "no-verify",
]);

/**
 * The `ssl` option to give a node-postgres `Pool` for `connectionString`:
 * `sslFor`'s, after asking pg what it makes of it together with the string's
 * own TLS parameters, which override it. Throws, without quoting the string
 * (it holds the password):
 *
 * - for an `ssl` parameter pg does not recognise, or an empty one, whatever
 *   the host (as the Go server refuses one);
 * - for a remote host, when pg would use no TLS and the string's `sslmode` is
 *   not `disable`, or TLS without verification and it is not `no-verify`.
 *
 * The migration runner and kysely-ctl both build their pool with this.
 */
export function checkedSsl(
  connectionString: string,
): false | { rejectUnauthorized: true } {
  const ssl = sslFor(connectionString);

  const sslParameter = lastQueryParameter(connectionString, "ssl");
  if (sslParameter !== undefined && !RECOGNISED_SSL_VALUES.has(sslParameter)) {
    throw new Error(
      "The database connection string has an empty or unrecognised ssl " +
        "parameter, which node-postgres may read as no TLS. Use sslmode " +
        "instead: sslmode=disable or sslmode=no-verify, if that is meant.",
    );
  }
  if (ssl === false) {
    return ssl; // a local host
  }

  let resolved: unknown;
  try {
    // What the connection will use: pg keeps it as the client's ssl.
    resolved = new Client({ connectionString, ssl }).ssl;
  } catch {
    return ssl; // pg cannot parse the string, and refuses it when connecting
  }
  const sslmode = lastQueryParameter(connectionString, "sslmode");
  const tls = resolvedTls(resolved);
  if (tls === "off" && sslmode !== "disable") {
    throw new Error(
      "Refusing to connect to a remote database without TLS: the connection " +
        "string's own TLS parameters turn it off. Say sslmode=disable if that " +
        "is meant.",
    );
  }
  if (tls === "unverified" && sslmode !== "no-verify") {
    throw new Error(
      "Refusing to connect to a remote database without verifying its " +
        "certificate: the connection string's own TLS parameters turn " +
        "verification off. Say sslmode=no-verify if that is meant.",
    );
  }
  return ssl;
}

/** How pg will connect, given the ssl setting it resolved. */
function resolvedTls(ssl: unknown): "off" | "verified" | "unverified" {
  if (!ssl) return "off";
  if (ssl === true) return "verified"; // tls.connect's defaults verify
  if (typeof ssl === "object") {
    const options = ssl as Record<string, unknown>;
    const skipsCheck =
      ("rejectUnauthorized" in options && options.rejectUnauthorized !== true) ||
      // pg's libpq mode replaces it to skip the host name check.
      "checkServerIdentity" in options;
    return skipsCheck ? "unverified" : "verified";
  }
  return "unverified"; // not a setting pg documents
}

/**
 * The last value of a URL query parameter, which is the one pg uses when it
 * is repeated, or undefined.
 */
function lastQueryParameter(
  connectionString: string,
  name: string,
): string | undefined {
  try {
    return new URL(connectionString).searchParams.getAll(name).at(-1);
  } catch {
    return undefined;
  }
}

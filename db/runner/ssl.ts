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
 * `ssl` option given here, and that is the way out: `sslmode=disable` turns TLS
 * off, `sslmode=no-verify` keeps it without verification, and `sslrootcert`
 * verifies against a CA of your own. Note that `sslmode=require` does NOT turn
 * verification off in pg 8, which treats it as `verify-full` (and warns that
 * pg 9 will not); in Go it does. `ssl.test.ts` pins pg's reading, so a pg
 * upgrade that changes it fails there first.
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

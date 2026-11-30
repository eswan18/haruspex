import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import * as net from "node:net";
import * as os from "node:os";
import * as path from "node:path";
import * as tls from "node:tls";

import { Client } from "pg";
import { afterAll, describe, expect, it } from "vitest";

import { migrationPoolConfig, runMigrationCli, type RunnerIo } from "./runner";
import { LOCAL_HOSTS, checkedSsl, isLocalDatabase, sslFor } from "./ssl";

const REMOTE = "postgresql://u:hunter2@db.example.test:5432/d";

describe("which hosts are local", () => {
  const cases: Array<[name: string, connectionString: string, local: boolean]> = [
    ["localhost", "postgresql://u:p@localhost:5432/db", true],
    ["localhost in capitals", "postgresql://u:p@LocalHost/db", true],
    ["IPv4 loopback", "postgresql://u:p@127.0.0.1:5432/db", true],
    ["IPv6 loopback", "postgresql://u:p@[::1]:5432/db", true],
    ["a ?host= naming a local host", "postgresql://u:p@db.example.com/db?host=localhost", true],
    ["Neon's direct host", "postgresql://u:p@ep-quiet-sky-123456.us-east-2.aws.neon.tech/neondb", false],
    ["Neon's pooled host", "postgresql://u:p@ep-quiet-sky-123456-pooler.us-east-2.aws.neon.tech/neondb", false],
    // The traps of a substring test: "localhost" anywhere but the host.
    ["password is localhost", "postgresql://u:localhost@db.example.com/db", false],
    ["user is localhost", "postgresql://localhost:p@db.example.com/db", false],
    ["database is localhost", "postgresql://u:p@db.example.com/localhost", false],
    ["a parameter says localhost", "postgresql://u:p@db.example.com/db?application_name=localhost", false],
    ["host begins with localhost", "postgresql://u:p@localhost.evil.example/db", false],
    ["host ends with localhost", "postgresql://u:p@notlocalhost/db", false],
    // pg connects to ?host=, not to the URL's host, and to the last of several.
    ["a ?host= overriding a local URL host", "postgresql://u:p@localhost/db?host=db.example.com", false],
    ["repeated ?host=, the remote one last", "postgresql://u:p@db.example.com/db?host=localhost&host=db.example.com", false],
    ["repeated ?host=, the local one last", "postgresql://u:p@db.example.com/db?host=db.example.com&host=localhost", true],
    // Decoded once, as pg does: this host is the literal "%6Cocalhost".
    ["a ?host= encoded twice", "postgresql://u:p@db.example.com/db?host=%256Cocalhost", false],
    ["a ?host= encoded once", "postgresql://u:p@db.example.com/db?host=%6Cocalhost", true],
  ];

  it.each(cases)("%s", (_name, connectionString, local) => {
    expect(isLocalDatabase(connectionString)).toBe(local);
    expect(sslFor(connectionString)).toEqual(
      local ? false : { rejectUnauthorized: true },
    );
    // The host decided on is the one pg itself connects to.
    const pgHost = new Client({ connectionString }).host;
    expect(LOCAL_HOSTS.has(pgHost.toLowerCase())).toBe(local);
  });

  it.each([
    ["not a URL", "not a url"],
    ["an unparseable URL naming localhost", "postgresql://u:p@localhost:notaport/db"],
  ])("%s is not local", (_name, connectionString) => {
    expect(isLocalDatabase(connectionString)).toBe(false);
    expect(sslFor(connectionString)).toEqual({ rejectUnauthorized: true });
  });
});

describe("what pg does with the runner's settings", () => {
  // pg lets the connection string's own TLS parameters override the ssl
  // option. checkedSsl lets that through only for sslmode=disable and
  // sslmode=no-verify; these pin what pg then does.
  const ssl = (connectionString: string): unknown =>
    new Client(migrationPoolConfig(connectionString)).ssl;

  it("verifies a remote host", () => {
    expect(ssl(REMOTE)).toEqual({ rejectUnauthorized: true });
  });

  it("uses no TLS for a local host", () => {
    expect(ssl("postgresql://u:p@127.0.0.1:5432/d")).toBe(false);
  });

  it("takes sslmode=disable and sslmode=no-verify from the URL", () => {
    expect(ssl(`${REMOTE}?sslmode=disable`)).toBe(false);
    expect(ssl(`${REMOTE}?sslmode=no-verify`)).toEqual({
      rejectUnauthorized: false,
    });
  });

  it("verifies under sslmode=require and sslmode=verify-full (pg 8)", () => {
    // pg replaces the option with {} for both: TLS with Node's defaults,
    // which verify the certificate and the host name.
    expect(ssl(`${REMOTE}?sslmode=require`)).toEqual({});
    expect(ssl(`${REMOTE}?sslmode=verify-full`)).toEqual({});
  });
});

describe("what the runner refuses", () => {
  // pg reads these from the URL over the runner's ssl option. Each one would
  // leave a remote connection without TLS or without verification, or means
  // nothing pg recognises, and none of them says sslmode=disable or
  // sslmode=no-verify.
  const refused: Array<[name: string, query: string, pgWouldUse: unknown]> = [
    ["an empty ssl", "?ssl=", false],
    ["an empty sslmode and an empty ssl", "?sslmode=&ssl=", false],
    ["ssl=0", "?ssl=0", false],
    ["ssl=false, which pg keeps as a string", "?ssl=false", "false"],
    ["ssl=no-verify, not sslmode=no-verify", "?ssl=no-verify", { rejectUnauthorized: false }],
    ["libpq's require, which does not verify", "?uselibpqcompat=true&sslmode=require", { rejectUnauthorized: false }],
  ];

  it.each(refused)("refuses %s on a remote host", (_name, query, pgWouldUse) => {
    // What pg alone would have done with the runner's option.
    expect(
      new Client({ connectionString: REMOTE + query, ssl: sslFor(REMOTE) }).ssl,
    ).toEqual(pgWouldUse);

    expect(() => checkedSsl(REMOTE + query)).toThrow();
    expect(() => migrationPoolConfig(REMOTE + query)).toThrow();
    try {
      checkedSsl(REMOTE + query);
    } catch (error) {
      expect(String(error)).not.toContain("hunter2");
      expect(String(error)).not.toContain("db.example.test");
    }
  });

  it("refuses an empty or unrecognised ssl for a local host too", () => {
    expect(() => checkedSsl("postgresql://u:p@localhost/d?ssl=")).toThrow(/ssl/);
    expect(() => checkedSsl("postgresql://u:p@localhost/d?ssl=false")).toThrow(/ssl/);
  });

  it.each([
    ["sslmode=disable", "?sslmode=disable"],
    ["sslmode=no-verify", "?sslmode=no-verify"],
    ["sslmode=disable, even after ssl=true", "?ssl=true&sslmode=disable"],
    ["sslmode=require", "?sslmode=require"],
    ["sslmode=verify-full", "?sslmode=verify-full"],
    ["an empty sslmode, so the rule's", "?sslmode="],
    ["ssl=true", "?ssl=true"],
    ["ssl=1", "?ssl=1"],
  ])("lets %s through on a remote host", (_name, query) => {
    expect(checkedSsl(REMOTE + query)).toEqual({ rejectUnauthorized: true });
  });

  it("lets a local host through, ssl=0 included", () => {
    expect(checkedSsl("postgresql://u:p@localhost:5432/d")).toBe(false);
    expect(checkedSsl("postgresql://u:p@127.0.0.1:5432/d?ssl=0")).toBe(false);
  });

  it("makes the compiled runner's entry point fail before connecting", async () => {
    const previous = process.env.DATABASE_URL;
    process.env.DATABASE_URL = `${REMOTE}?ssl=`;
    const error: string[] = [];
    const io: RunnerIo = { info: () => {}, error: (line) => error.push(line) };
    try {
      expect(await runMigrationCli({}, io)).toBe(1);
      expect(error.join("\n")).toContain("ssl");
      expect(error.join("\n")).not.toContain("hunter2");
    } finally {
      if (previous === undefined) delete process.env.DATABASE_URL;
      else process.env.DATABASE_URL = previous;
    }
  });
});

// The handshake itself, against a stand-in for Postgres on loopback that
// answers the SSLRequest and then presents a self-signed certificate. pg is
// handed a socket that always connects there, so the host name it verifies
// is the one in the connection string.

const SSL_REQUEST_CODE = 80877103;

type Attempt = { plaintext: true } | { handshake: "completed" | Error };

const certDir = mkdtempSync(path.join(os.tmpdir(), "haruspex-ssl-test-"));
afterAll(() => rmSync(certDir, { recursive: true, force: true }));

/** A self-signed certificate for `name`, made by the system's openssl. */
function selfSigned(name: string): { key: Buffer; cert: Buffer; certFile: string } {
  const keyFile = path.join(certDir, `${name}.key`);
  const certFile = path.join(certDir, `${name}.pem`);
  try {
    execFileSync(
      "openssl",
      ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
        "-subj", `/CN=${name}`, "-keyout", keyFile, "-out", certFile],
      { stdio: "pipe" },
    );
  } catch (error) {
    throw new Error(`openssl is needed to make this test's certificate: ${error}`);
  }
  return { key: readFileSync(keyFile), cert: readFileSync(certFile), certFile };
}

async function startServer(
  identity: { key: Buffer; cert: Buffer },
): Promise<{ port: number; next: () => Promise<Attempt>; close: () => void }> {
  const seen: Attempt[] = [];
  const waiting: Array<(attempt: Attempt) => void> = [];
  const record = (attempt: Attempt) => {
    const waiter = waiting.shift();
    if (waiter) waiter(attempt);
    else seen.push(attempt);
  };

  const server = net.createServer((socket) => {
    socket.on("error", () => {});
    let received = Buffer.alloc(0);
    const onData = (chunk: Buffer) => {
      received = Buffer.concat([received, chunk]);
      if (received.length < 8) return;
      socket.off("data", onData);
      if (received.readInt32BE(4) !== SSL_REQUEST_CODE) {
        record({ plaintext: true });
        socket.destroy();
        return;
      }
      socket.write("S");
      const secure = new tls.TLSSocket(socket, { isServer: true, ...identity });
      let done = false;
      const finish = (attempt: Attempt) => {
        if (done) return;
        done = true;
        record(attempt);
        secure.destroy();
      };
      secure.once("secure", () => finish({ handshake: "completed" }));
      secure.once("error", (error) => finish({ handshake: error }));
      // A client that rejects the certificate may just hang up.
      secure.once("close", () =>
        finish({ handshake: new Error("closed before the handshake completed") }),
      );
      secure.resume();
    };
    socket.on("data", onData);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address() as net.AddressInfo;

  return {
    port,
    next: () =>
      new Promise<Attempt>((resolve, reject) => {
        const attempt = seen.shift();
        if (attempt) return resolve(attempt);
        const timer = setTimeout(() => reject(new Error("the server saw no connection")), 10000);
        waiting.push((a) => {
          clearTimeout(timer);
          resolve(a);
        });
      }),
    close: () => server.close(),
  };
}

/** Connects with the runner's pool settings; resolves to the error, if any. */
async function connect(connectionString: string, port: number): Promise<Error | null> {
  const client = new Client({
    ...migrationPoolConfig(connectionString),
    connectionTimeoutMillis: 10000,
    stream: () => {
      const socket = new net.Socket();
      const connectTo = socket.connect.bind(socket);
      socket.connect = (() => connectTo(port, "127.0.0.1")) as typeof socket.connect;
      return socket;
    },
  });
  client.on("error", () => {});
  try {
    await client.connect();
    await client.end();
    return null;
  } catch (error) {
    return error as Error;
  }
}

describe("the runner's TLS against a server", () => {
  const trusted = { name: "db.example.test", ...selfSigned("db.example.test") };
  const otherHost = selfSigned("other.example.test");

  it("refuses a remote server whose certificate nobody trusts", async () => {
    const server = await startServer(trusted);
    try {
      const error = await connect(REMOTE, server.port);

      expect(error).not.toBeNull();
      expect((error as NodeJS.ErrnoException).code).toBe("DEPTH_ZERO_SELF_SIGNED_CERT");
      expect(String(error)).not.toContain("hunter2");
      const attempt = await server.next();
      expect(attempt).not.toHaveProperty("plaintext");
      expect(attempt).not.toEqual({ handshake: "completed" });
    } finally {
      server.close();
    }
  });

  it("completes the handshake with the same server once its certificate is trusted", async () => {
    // The control for the test above: only the trust differs.
    const server = await startServer(trusted);
    try {
      await connect(`${REMOTE}?sslrootcert=${trusted.certFile}`, server.port);

      expect(await server.next()).toEqual({ handshake: "completed" });
    } finally {
      server.close();
    }
  });

  it("refuses a trusted certificate that names another host", async () => {
    const server = await startServer(otherHost);
    try {
      const error = await connect(`${REMOTE}?sslrootcert=${otherHost.certFile}`, server.port);

      expect((error as NodeJS.ErrnoException | null)?.code).toBe("ERR_TLS_CERT_ALTNAME_INVALID");
      expect(await server.next()).not.toEqual({ handshake: "completed" });
    } finally {
      server.close();
    }
  });

  it("still verifies under sslmode=require, which pg 8 reads as verify-full", async () => {
    // If a pg upgrade makes require mean "no verification", as libpq and
    // pg 9 do, this fails: decide then what a URL saying require should get.
    const server = await startServer(trusted);
    try {
      const error = await connect(`${REMOTE}?sslmode=require`, server.port);

      expect((error as NodeJS.ErrnoException | null)?.code).toBe("DEPTH_ZERO_SELF_SIGNED_CERT");
    } finally {
      server.close();
    }
  });

  it("does without verification under sslmode=no-verify", async () => {
    const server = await startServer(trusted);
    try {
      await connect(`${REMOTE}?sslmode=no-verify`, server.port);

      expect(await server.next()).toEqual({ handshake: "completed" });
    } finally {
      server.close();
    }
  });

  it("speaks plaintext to a local host", async () => {
    const server = await startServer(trusted);
    try {
      await connect("postgresql://u:p@127.0.0.1:5432/d", server.port);

      expect(await server.next()).toEqual({ plaintext: true });
    } finally {
      server.close();
    }
  });
});

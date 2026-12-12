/**
 * app_user's privileges are written in one place, the migrations. Two things
 * outside them rely on that and are pinned here:
 *
 *   - `create_app_user.sql` creates the role and grants nothing.
 *   - `local-pg-container.yaml` restores prod with `--no-acl` and replays the
 *     GRANT lines of `api/internal/testdb/schema.sql` (the dump of a database
 *     the migrations built). That replay is a grep for single-line
 *     `GRANT ... TO app_user;` statements, so it is complete only while every
 *     privilege-bearing statement about app_user in the snapshot is one: a
 *     REVOKE, a default privilege or a statement spread over lines would be
 *     silently dropped from the local copy.
 */
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";
import { parse } from "yaml";

const root = (path: string) => fileURLToPath(new URL(`../../${path}`, import.meta.url));

/** The pattern the compose file greps with, before compose unescapes `$$`. */
const GRANT_LINE = /^GRANT .* TO app_user;$/;

describe("app_user's grants outside the migrations", () => {
  const snapshot = readFileSync(root("api/internal/testdb/schema.sql"), "utf8");
  const lines = snapshot.split("\n");

  it("the snapshot states every app_user privilege as one GRANT line", () => {
    const grants = lines.filter((line) => GRANT_LINE.test(line));
    expect(grants.length).toBeGreaterThan(20);
    expect(grants.some((line) => line.includes("public.users"))).toBe(true);

    // Outside its header comment and the guarded CREATE ROLE, a line that
    // names app_user is a GRANT line or a comment.
    const header = snapshot.indexOf("\n\n", snapshot.indexOf("CREATE ROLE app_user"));
    const others = snapshot
      .slice(header)
      .split("\n")
      .filter((line) => line.includes("app_user") && !line.startsWith("--") && !GRANT_LINE.test(line));
    expect(others).toEqual([]);
    expect(snapshot).not.toMatch(/ALTER DEFAULT PRIVILEGES/);
    expect(snapshot).not.toMatch(/^REVOKE /m);
  });

  it("create_app_user.sql only creates the role", () => {
    const script = readFileSync(root("db/sql_scripts/create_app_user.sql"), "utf8");
    const statements = script
      .split("\n")
      .filter((line) => line.trim() !== "" && !line.startsWith("--"));
    expect(statements).toHaveLength(1);
    expect(statements[0]).toMatch(/^CREATE ROLE app_user WITH LOGIN PASSWORD '.*';$/);
  });

  it("the local copy replays the snapshot's GRANT lines and nothing else", () => {
    const compose = parse(readFileSync(root("local-pg-container.yaml"), "utf8"));
    const cloner = compose.services.cloner;
    expect(cloner.volumes).toContain("./api/internal/testdb/schema.sql:/grants/schema.sql:ro");
    const command: string = cloner.command;
    expect(command).toContain(`grep -E '^GRANT .* TO app_user;$$' /grants/schema.sql`);
    expect(command).toContain("--no-acl");
    expect(command).not.toMatch(/\bGRANT (SELECT|USAGE|ALL|INSERT|UPDATE|DELETE)\b/);
    expect(command).not.toMatch(/DEFAULT PRIVILEGES/);
  });

  it("the local copy of prod listens on this machine only, and stays down when stopped", () => {
    const compose = parse(readFileSync(root("local-pg-container.yaml"), "utf8"));
    const postgres = compose.services.postgres;
    expect(postgres.ports).toEqual(["127.0.0.1:2345:5432"]);
    expect(postgres.restart).toBeUndefined();
  });
});

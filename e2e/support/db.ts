/**
 * The database as its owner, for the few checks that must change or read it
 * behind the app's back: a deadline passing while a page is open, or proving
 * that a page wrote nothing. Everything else goes through the browser.
 *
 * The URL is the throwaway container's, written by global setup.
 */
import fs from "node:fs";

import pg from "pg";

import { STATE } from "./harness";

/** Runs one parameterised statement as the owner and returns its rows. */
export async function ownerQuery<Row extends Record<string, unknown>>(
  text: string,
  values: unknown[] = [],
): Promise<Row[]> {
  const client = new pg.Client({
    connectionString: fs.readFileSync(STATE.ownerDatabaseUrl, "utf8"),
  });
  await client.connect();
  try {
    return (await client.query<Row>(text, values)).rows;
  } finally {
    await client.end();
  }
}

/** A prop's own deadline passes, which also lets everyone see its field. */
export async function closeProp(propId: number): Promise<void> {
  await ownerQuery(
    "UPDATE props SET forecasts_due_date = now() - interval '1 minute' WHERE id = $1",
    [propId],
  );
}

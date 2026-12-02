import type { Kysely } from "kysely";
import { sql } from "kysely";

/**
 * Pins search_path on the six SECURITY DEFINER functions that still take the
 * caller's: the row-level-security helpers from 1742987477096 and
 * 1769364781813 (current_user_id, is_current_user_admin,
 * is_competition_member, is_competition_admin) and the kind rule's pieces
 * from 1788220800000 (prop_kind_of, check_forecast_matches_prop_kind).
 *
 * A SECURITY DEFINER function runs with its owner's rights but resolves
 * unqualified names through the caller's search_path, and pg_temp is searched
 * first unless named. A session able to create a temporary table called
 * users, props or competition_members could have these functions read it.
 * That needs arbitrary SQL as app_user, so this is hardening, and it brings
 * them in line with check_resolution_matches_prop_kind and
 * check_voided_resolution_has_no_outcomes (1795721754183), which already pin
 * it the same way, with pg_temp last.
 *
 * A SET clause makes Postgres set and restore the setting on every call, and
 * four of these run per row inside the policies behind every v_forecasts
 * read. Measured on Postgres 17 with 5,000 forecasts, the cost was about
 * 0.1-0.2 microseconds a call, against about 10 for the call itself, and no
 * difference beyond noise on whole-table v_forecasts reads (see the pull
 * request). So ALTER rather than rewriting the bodies with every name
 * schema-qualified.
 */
const functions = [
  "current_user_id()",
  "is_current_user_admin()",
  "is_competition_member(integer)",
  "is_competition_admin(integer)",
  "prop_kind_of(integer)",
  "check_forecast_matches_prop_kind()",
];

export async function up(db: Kysely<any>): Promise<void> {
  for (const fn of functions) {
    await sql`ALTER FUNCTION ${sql.raw(fn)} SET search_path = public, pg_temp`.execute(
      db,
    );
  }
}

export async function down(db: Kysely<any>): Promise<void> {
  for (const fn of functions) {
    await sql`ALTER FUNCTION ${sql.raw(fn)} RESET search_path`.execute(db);
  }
}

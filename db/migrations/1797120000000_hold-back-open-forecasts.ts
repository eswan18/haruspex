import type { Kysely } from "kysely";
import { sql, type RawBuilder } from "kysely";

// Holds back everyone else's forecasts on a prop until its forecasting closes
// or the prop is settled (docs/rewrite/DECISIONS.md, 87). Until now anyone who
// could see a prop could read every forecast on it, so a reader could look
// before committing to their own.
//
// Four policies let app_user read the two forecast tables. Two go on letting
// the same people in: admin_all_access (forecasts: site admins) and
// manage_forecast_options (forecast_options: one's own, and site admins). The
// other two, view_forecasts and view_forecast_options, keep every condition
// they had, and for another person's forecast now also ask that the prop is
// released.
//
// released_prop_ids() is the one definition of released: settled in any way,
// or past the effective deadline (the prop's own, else the competition's), the
// same as benchmark_released(). A prop with no deadline is held back until it
// is settled. It returns the whole set, with no argument, so a policy's
// "prop_id IN (SELECT released_prop_ids())" is answered once per statement
// and hashed, however many forecasts the statement reads. It is SECURITY
// DEFINER so that it does not go back through the policies on props,
// competitions and resolutions, and returns ids alone.
//
// A held-back row falls through to the site-admin checks, which a readable one
// never reached, so those are written "(SELECT is_current_user_admin())",
// asked once per statement and not once per row (about 8 microseconds each).
// That is the only change to admin_all_access.
//
// The other two functions are for what is not secret, who has forecast and how
// many, which the server used to count from rows it can no longer see: the
// leaderboard's completeness and the props a user still owes. They skip the
// policies too, so they check for themselves that the current user may see
// the competition, and return no forecast's value.
//
// EXECUTE is PUBLIC's by default and stays so, as for every other function
// here. Rolling deploys: every statement the previous image runs still works.
// Until it is gone its averages cover only the caller's own forecast on an
// open prop, and its leaderboard calls other people incomplete.

/** Who could read a forecast before: its author, whoever may see its prop, a site admin. */
const visible = (forecast: RawBuilder<unknown>, released: RawBuilder<unknown>) => sql`
  ${forecast}.user_id = current_user_id()
  OR (${released} EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = ${forecast}.prop_id
      AND (
        -- Personal props: their owner
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        -- Public props
        OR (
          p.user_id IS NULL
          AND (
            p.competition_id IS NULL
            OR EXISTS (
              SELECT 1 FROM competitions c
              WHERE c.id = p.competition_id AND c.is_private = FALSE
            )
          )
        )
        -- Private competition props: members
        OR (p.competition_id IS NOT NULL AND is_competition_member(p.competition_id))
      )
  ))`;

const forecastsPolicy = (released: RawBuilder<unknown>, admin: RawBuilder<unknown>) => sql`
  ALTER POLICY view_forecasts ON forecasts
  USING (${visible(sql`forecasts`, released)} OR ${admin})`;

const optionsPolicy = (released: RawBuilder<unknown>, admin: RawBuilder<unknown>) => sql`
  ALTER POLICY view_forecast_options ON forecast_options
  USING (
    EXISTS (
      SELECT 1 FROM forecasts f
      WHERE f.id = forecast_options.forecast_id AND (${visible(sql`f`, released)})
    )
    OR ${admin}
  )`;

const adminPolicy = (admin: RawBuilder<unknown>) =>
  sql`ALTER POLICY admin_all_access ON forecasts USING (${admin})`;

export async function up(db: Kysely<any>): Promise<void> {
  await sql`
    CREATE FUNCTION released_prop_ids() RETURNS SETOF integer
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp
    AS $$
      SELECT p.id FROM props p
      LEFT JOIN competitions c ON c.id = p.competition_id
      LEFT JOIN resolutions r ON r.prop_id = p.id
      WHERE r.id IS NOT NULL OR COALESCE(p.forecasts_due_date, c.forecasts_close_date) <= now()
    $$`.execute(db);

  await sql`
    CREATE FUNCTION unvoided_forecast_counts(cid integer)
    RETURNS TABLE (user_id integer, forecasts bigint)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp
    AS $$
      SELECT f.user_id, COUNT(*) FROM forecasts f
      JOIN props p ON p.id = f.prop_id
      JOIN competitions c ON c.id = p.competition_id
      LEFT JOIN resolutions r ON r.prop_id = p.id
      WHERE c.id = cid AND r.voided IS NOT TRUE
        AND (NOT c.is_private OR is_competition_member(c.id) OR is_current_user_admin())
      GROUP BY f.user_id
    $$`.execute(db);

  await sql`
    CREATE FUNCTION forecasted_prop_ids(cid integer, uid integer) RETURNS SETOF integer
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp
    AS $$
      SELECT f.prop_id FROM forecasts f
      JOIN props p ON p.id = f.prop_id
      JOIN competitions c ON c.id = p.competition_id
      WHERE c.id = cid AND f.user_id = uid
        AND (NOT c.is_private OR is_competition_member(c.id) OR is_current_user_admin())
    $$`.execute(db);

  const admin = sql`(SELECT is_current_user_admin())`;
  await forecastsPolicy(
    sql`forecasts.prop_id IN (SELECT released_prop_ids()) AND`,
    admin,
  ).execute(db);
  await optionsPolicy(
    sql`f.prop_id IN (SELECT released_prop_ids()) AND`,
    admin,
  ).execute(db);
  await adminPolicy(admin).execute(db);
}

export async function down(db: Kysely<any>): Promise<void> {
  const admin = sql`is_current_user_admin()`;
  await forecastsPolicy(sql``, admin).execute(db);
  await optionsPolicy(sql``, admin).execute(db);
  await adminPolicy(admin).execute(db);
  await sql`
    DROP FUNCTION forecasted_prop_ids(integer, integer);
    DROP FUNCTION unvoided_forecast_counts(integer);
    DROP FUNCTION released_prop_ids()`.execute(db);
}

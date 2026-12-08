import type { Kysely } from "kysely";
import { sql } from "kysely";

// Both views compile the same expression against their own probability rows.
function brierScore(benchmark: boolean) {
  const options = benchmark ? sql`benchmark_probabilities` : sql`forecast_options`;
  const owner = benchmark
    ? sql`fo.benchmark_id = forecasts.benchmark_id AND fo.prop_id = forecasts.prop_id`
    : sql`fo.forecast_id = forecasts.id`;
  return sql`CASE WHEN resolutions.voided THEN NULL
    WHEN props.kind = 'binary' THEN power(resolutions.resolution::integer::double precision - forecasts.forecast, 2::double precision)
    ELSE (SELECT SUM(power(ro.outcome::integer::double precision - fo.probability, 2::double precision))
            * CASE props.kind WHEN 'one_of' THEN 0.5 ELSE 1.0 / NULLIF(COUNT(*), 0) END
          FROM ${options} fo JOIN resolution_options ro ON ro.option_id = fo.option_id AND ro.resolution_id = resolutions.id
          WHERE ${owner}) END`;
}

export async function up(db: Kysely<any>): Promise<void> {
  await sql`
    ALTER TABLE props ADD CONSTRAINT props_id_competition_unique UNIQUE(id, competition_id);
    CREATE TABLE benchmarks (
      id serial PRIMARY KEY,
      competition_id integer NOT NULL REFERENCES competitions ON DELETE CASCADE,
      name text NOT NULL CHECK (btrim(name) <> ''),
      description text NOT NULL DEFAULT '',
      UNIQUE(id, competition_id),
      UNIQUE(competition_id, name)
    );
    CREATE TABLE benchmark_forecasts (
      benchmark_id integer NOT NULL,
      competition_id integer NOT NULL,
      prop_id integer NOT NULL,
      forecast double precision CHECK (forecast BETWEEN 0 AND 1),
      notes text NOT NULL DEFAULT '',
      updated_by integer REFERENCES users ON DELETE SET NULL,
      updated_at timestamptz NOT NULL DEFAULT now(),
      PRIMARY KEY (benchmark_id, prop_id),
      FOREIGN KEY (benchmark_id, competition_id) REFERENCES benchmarks(id, competition_id) ON DELETE CASCADE,
      FOREIGN KEY (prop_id, competition_id) REFERENCES props(id, competition_id) ON DELETE CASCADE
    );
    CREATE TABLE benchmark_probabilities (
      benchmark_id integer NOT NULL,
      prop_id integer NOT NULL,
      option_id integer NOT NULL,
      probability double precision NOT NULL CHECK (probability BETWEEN 0 AND 1),
      PRIMARY KEY (benchmark_id, prop_id, option_id),
      FOREIGN KEY (benchmark_id, prop_id) REFERENCES benchmark_forecasts ON DELETE CASCADE,
      FOREIGN KEY (option_id, prop_id) REFERENCES prop_options(id, prop_id) ON DELETE CASCADE
    );
    CREATE FUNCTION manages_benchmarks(cid integer) RETURNS boolean LANGUAGE sql STABLE AS $$
      SELECT EXISTS (SELECT FROM competitions WHERE id = cid AND
        CASE WHEN is_private THEN is_competition_admin(id) ELSE is_current_user_admin() END)
    $$;
    CREATE FUNCTION benchmark_released(pid integer) RETURNS boolean LANGUAGE sql STABLE AS $$
      SELECT EXISTS (SELECT FROM v_props WHERE prop_id = pid AND
        (resolution_id IS NOT NULL OR competition_forecasts_close_date <= now()))
    $$;
    ALTER TABLE benchmarks ENABLE ROW LEVEL SECURITY;
    ALTER TABLE benchmark_forecasts ENABLE ROW LEVEL SECURITY;
    ALTER TABLE benchmark_probabilities ENABLE ROW LEVEL SECURITY;
    CREATE POLICY benchmark_read ON benchmarks FOR SELECT USING (
      EXISTS (SELECT FROM competitions c WHERE c.id = benchmarks.competition_id)
    );
    CREATE POLICY benchmark_manage ON benchmarks FOR ALL USING (manages_benchmarks(competition_id));
    CREATE POLICY benchmark_forecast_read ON benchmark_forecasts FOR SELECT USING (benchmark_released(prop_id));
    CREATE POLICY benchmark_forecast_manage ON benchmark_forecasts FOR ALL USING (manages_benchmarks(competition_id));
    CREATE POLICY benchmark_probability_read ON benchmark_probabilities FOR SELECT USING (
      EXISTS (SELECT FROM benchmark_forecasts f WHERE f.benchmark_id = benchmark_probabilities.benchmark_id
        AND f.prop_id = benchmark_probabilities.prop_id)
    );
    CREATE POLICY benchmark_probability_manage ON benchmark_probabilities FOR ALL USING (
      EXISTS (SELECT FROM benchmarks b WHERE b.id = benchmark_probabilities.benchmark_id
        AND manages_benchmarks(b.competition_id))
    );
    DO $$ BEGIN
      IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_user') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON benchmarks, benchmark_forecasts, benchmark_probabilities TO app_user;
        GRANT USAGE, SELECT ON SEQUENCE benchmarks_id_seq TO app_user;
      END IF;
    END $$;
  `.execute(db);
  const score = brierScore(false);
  await sql`CREATE OR REPLACE VIEW v_forecasts WITH (security_barrier, security_invoker) AS
    SELECT users.id AS user_id, users.name AS user_name,
      categories.id AS category_id, categories.name AS category_name,
      COALESCE(props.forecasts_due_date, competitions.forecasts_close_date) AS competition_forecasts_close_date,
      COALESCE(props.forecasts_due_date, competitions.forecasts_open_date) AS competition_forecasts_open_date,
      props.id AS prop_id, props.text AS prop_text, props.notes AS prop_notes,
      props.kind AS prop_kind,
      props.user_id AS prop_user_id, props.competition_id,
      props.forecasts_due_date AS prop_forecasts_due_date,
      props.resolution_due_date AS prop_resolution_due_date,
      props.created_by_user_id AS prop_created_by_user_id,
      competitions.name AS competition_name, competitions.is_private AS competition_is_private,
      forecasts.id AS forecast_id, forecasts.forecast,
      forecasts.created_at AS forecast_created_at, forecasts.updated_at AS forecast_updated_at,
      resolutions.id AS resolution_id, resolutions.resolution,
      resolutions.notes AS resolution_notes,
      resolutions.created_at AS resolution_created_at, resolutions.updated_at AS resolution_updated_at,
      resolutions.user_id AS resolution_user_id, resolutions.voided AS resolution_voided,
      ${score} AS score
    FROM users
      JOIN forecasts ON users.id = forecasts.user_id
      JOIN props ON forecasts.prop_id = props.id
      LEFT JOIN categories ON props.category_id = categories.id
      LEFT JOIN resolutions ON props.id = resolutions.prop_id
      LEFT JOIN competitions ON props.competition_id = competitions.id`.execute(db);
  await sql`
    CREATE VIEW v_benchmark_forecasts WITH (security_invoker, security_barrier) AS
    SELECT forecasts.*, props.text AS prop_text, ${brierScore(true)} AS score
    FROM benchmark_forecasts forecasts
    JOIN props ON props.id = forecasts.prop_id
    LEFT JOIN resolutions ON resolutions.prop_id = props.id
  `.execute(db);
  await sql`DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_user') THEN
      GRANT SELECT ON v_benchmark_forecasts TO app_user;
    END IF;
  END $$`.execute(db);
}

export async function down(db: Kysely<any>): Promise<void> {
  await sql`
    DROP VIEW v_benchmark_forecasts;
    DROP TABLE benchmark_probabilities, benchmark_forecasts, benchmarks;
    DROP FUNCTION benchmark_released(integer), manages_benchmarks(integer);
    ALTER TABLE props DROP CONSTRAINT props_id_competition_unique;
  `.execute(db);
}

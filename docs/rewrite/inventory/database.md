# Database inventory (haruspex)

Scope: the PostgreSQL database as the application depends on it, at the end state of the 47 migrations in
`migrations/` (last: `1795721754183_add-voided-resolutions`). Paths are relative to the repo root; `M:` is
short for `migrations/`. Line numbers are those of the file on the `go-rewrite` branch.

Conventions used below: "site admin" = `users.is_admin`; "competition admin" = a `competition_members` row
with `role = 'admin'`; "anonymous" = a query run with no current user set.

---

## 1. Summary: what a reimplementer most needs to know

1. **Authorization lives in the database.** 12 tables have row-level security; the app connects as one
   non-owner role (`app_user`) and tells Postgres who is acting with a transaction-local setting,
   `app.current_user_id`. Connect as the table owner, or as a `BYPASSRLS` role, and every policy is silently off.
2. **"Who is the current user" is one statement**: `SELECT set_config('app.current_user_id', $1, true)` as the
   first statement of a transaction (`lib/db-helpers.ts:26-30`). `true` = transaction-local. No `SET ROLE`.
3. **A query outside such a transaction is anonymous** (`current_user_id()` is NULL), not an error. Anonymous
   can still read public competitions, public props, their forecasts and all notification preferences.
4. **`users`, `categories`, `feature_flags` have no RLS at all.** Everything about users (email, `is_admin`,
   `idp_user_id`) is readable and writable by `app_user`; the protection is application code only.
5. **The policies depend on helper functions being `SECURITY DEFINER` and owned by the table owner**, so they
   read `users`/`competition_members` unfiltered. Policy sub-selects that are *not* inside such a function are
   themselves RLS-filtered; one migration exists solely because that failed open (`M:1788307200000`, section 5.4).
6. **The migrations cannot build a database from nothing.** The baseline tables (`users`, `categories`, `props`,
   `forecasts`, `resolutions`) predate the migrations. The only copy in the repo is a *test approximation*
   (`tests/helpers/000000000000_create-initial-schema.ts`) which is known to differ from production.
7. **"Settled" = a `resolutions` row exists** (one per prop, `UNIQUE (prop_id)`). `resolution` is the yes/no
   value for binary props only; choice props keep it NULL and use `resolution_options`; a void keeps it NULL
   with `voided = true` and no option rows. Never test `resolution IS NOT NULL` to mean "settled".
8. **"Open" is never stored.** It is computed in the app from deadlines plus the absence of a resolution.
9. **Scores are computed by the view `v_forecasts`**, not stored: a per-prop Brier score on a 0-1 scale, lower
   is better, NULL when unresolved or voided. Leaderboards are `AVG(score)` over that view.
10. **Whose deadline applies** is a `COALESCE(props.forecasts_due_date, competitions.forecasts_close_date)`
    in the views, exposed under the misleading name `competition_forecasts_close_date`. Forecast writes are
    refused by app code against that value; nothing in the database enforces a deadline.
11. **Public competitions must have all three dates; private ones must have none** (two CHECKs). Private
    competitions put deadlines on each prop. Members exist only on private competitions (trigger).
12. **A prop is personal (`user_id` set) or in a competition (`competition_id` set), never both** (CHECK).
    Neither set = a public standalone prop, which then needs a category.
13. **`props.kind` (`binary` / `one_of` / `any_of`) is immutable** (trigger) and drives two more triggers that
    force the header value to be set for binary and NULL for choice kinds.
14. **Two constraints are deferred to commit**: option-label uniqueness and "a void has no outcome rows". A
    port that checks them per statement will reject legal transactions the app issues.
15. **`updated_at` is trigger-maintained on 11 tables and fires on INSERT too**; two tables with an
    `updated_at` column have no trigger and rely on the app.
16. **All instants are `timestamptz`.** The single `date` column (`user_active_days.day`) is a UTC calendar day
    computed in the app. There is no per-user time zone anywhere.
17. **Deactivation is `users.deactivated_at IS NOT NULL`**, checked only in app code. No policy or helper
    function looks at it. There are no other soft deletes; everything else is a hard `DELETE`.
18. **Most foreign keys do not cascade.** A prop with forecasts or a resolution, a competition with props, and
    a user with almost anything cannot be deleted; the database refuses.
19. **Feature flags**: rows of `(name, user_id NULL-able, enabled)`; a user row beats the NULL "everyone" row;
    no row means off.
20. **Notification preferences store only explicit choices**; absence means "follow the default in code", and
    all three optional defaults are currently `true`.
21. **Two database roles matter**: the owner (`neondb_owner` on Neon) runs migrations; `app_user` (DML only)
    runs the app. They use different connection strings, on different Neon hosts.
22. **The app refuses to boot unless `kysely_migration.name` is exactly the set of names compiled into the
    build**, in either direction, and it exits the process rather than throwing.
23. **Migrations run on deploy in an initContainer** from a bundle baked into the image
    (`node /app/migrate/index.js`), as the owner, on Neon's direct host; a `-pooler` host is refused.
24. **A whole migration run is one transaction** and holds a session advisory lock; `lock_timeout` is 5 s.
25. **The tracking table's migration names are file names without `.ts`** and must sort after everything
    already applied, or kysely refuses to run.
26. **Trap**: `00000000_bootstrap` is a test-only pseudo-migration. It must never appear in production's
    tracking table or in the image.
27. **Trap**: `competitions.forecasts_open_date` still has `DEFAULT to_timestamp(0)`, so inserting a private
    competition without explicitly passing NULL dates violates a CHECK.
28. **Trap**: numeric values (`AVG`, `COUNT`, and `score`/`forecast` where the column is `numeric`) reach the
    app as strings from the `pg` driver; the app wraps them in `Number()`.
29. **Trap**: `resolution_voided` in the views is three-valued (NULL = unresolved). The app uses both
    `IS NOT TRUE` and `= false` deliberately, with different meanings.
30. **Trap**: an RLS `USING` failure on UPDATE/DELETE is not an error; it affects zero rows. Only `WITH CHECK`
    failures raise (`new row violates row-level security policy`, SQLSTATE 42501).

---

## 2. Tables

### 2.0 Provenance and the baseline caveat

`users`, `categories`, `props`, `forecasts`, `resolutions` (and the since-dropped `logins`) existed before the
first migration (`M:1731802396765` creates `suggested_props` and references `users.id`). Their original DDL is
not in the repo. Three sources describe them, and they disagree:

| Source | What it is | Trust |
|---|---|---|
| `tests/helpers/000000000000_create-initial-schema.ts` | Test-harness recreation of the baseline | Known to be inexact: it creates `resolutions.resolved_at`, which production does not have (`M:1788220800000:76-81`) |
| `docs/schema.png` | dbdiagram export of production, roughly March 2025 (still shows `logins`, `invite_tokens`) | Stale but taken from the real database |
| `types/db_types.ts` | Hand-written TypeScript types | Current column list and nullability; no SQL types |

Where they disagree, both are given and marked **[baseline uncertain]**. Before porting, dump the real schema
(`pg_dump --schema-only`) and reconcile these rows.

Every `serial` column is an `integer` with an owned sequence `<table>_<col>_seq`; `app_user` needs
`USAGE, SELECT` on those sequences (`sql_scripts/create_app_user.sql:12`).

### 2.1 `users` (no RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `name` | varchar | no | | `M:1732848043401:7` sets NOT NULL |
| `email` | varchar | **[baseline uncertain]** | | Test baseline: `NOT NULL UNIQUE` (`tests/helpers/000000000000_create-initial-schema.ts:25`). `docs/schema.png`: nullable, no unique shown. Type says `string` (`types/db_types.ts:34`). App filters `email != ''` when mailing (`lib/notifications/announcement.ts:29`) |
| `is_admin` | boolean | no | `false` (test baseline) | Site admin |
| `deactivated_at` | timestamptz | yes | | `M:1757857228511:7-10`. NULL = active |
| `idp_user_id` | uuid | yes | | `M:1768298817000:9-12`. The IdP `sub`. NULL for users that predate the IdP |
| `username` | varchar | yes | | `M:1768587655070:16-19`. Copied from IdP on each login |
| `picture_url` | varchar | yes | | `M:1768992592533:16-19`. Copied from IdP on each login |
| `created_at` | timestamptz | no | `now()` | `M:1743559965925:32-40` |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

- Index: `idx_users_idp_user_id` **UNIQUE** on `(idp_user_id)` (`M:1788393600000:39-42`). NULLs are distinct,
  so many users may have none. Violation: SQLSTATE 23505 naming `idx_users_idp_user_id`
  (`tests/integration/user-identity.integration.test.ts:40`).
- `login_id` and the `logins` table were dropped (`M:1768376738912:20-27`); the app stores no passwords.
- Rows are created on first IdP login with `is_admin = false` (`lib/db_actions/identity-login-flag.ts:63-74`)
  and `email`/`username`/`picture_url` (and `name` when the IdP supplies one) are overwritten on every login
  (`lib/db_actions/identity-login-flag.ts:110-131`).

### 2.2 `categories` (no RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `name` | varchar | no | | UNIQUE in the test baseline (`tests/helpers/000000000000_create-initial-schema.ts:9`) **[baseline uncertain]** |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

Rows are data, not schema. The test baseline seeds `politics, technology, economics, sports, science`
(`tests/helpers/000000000000_create-initial-schema.ts:63-72`); production's set is not in the repo.

### 2.3 `props` (RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `text` | text (test baseline) / varchar (`docs/schema.png`) **[baseline uncertain]** | no | | The claim |
| `kind` | text | no | `'binary'` | `M:1788220800000:15`. Immutable (trigger) |
| `category_id` | integer | yes | | FK `categories(id)`, no cascade. Nullable since `M:1743531229852:5-8` |
| `notes` | text | yes | | `M:1732464326543:5`. Resolution criteria |
| `user_id` | integer | yes | | FK `users(id)`. Set = personal prop owned by that user (`M:1742986338172:4-7`) |
| `competition_id` | integer | yes | | FK `competitions(id)`, no cascade (`M:1743287501033:44-49`) |
| `forecasts_due_date` | timestamptz | yes | | `M:1769364781813:168-171`. Per-prop forecast deadline |
| `resolution_due_date` | timestamptz | yes | | `M:1769364781813:173-176`. Informational |
| `created_by_user_id` | integer | yes | | FK `users(id)` (`M:1769364781813:178-183`) |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

CHECK constraints:

```sql
-- M:1788220800000:18
CONSTRAINT props_kind_check CHECK (kind IN ('binary', 'one_of', 'any_of'))
-- M:1743287501033:114-120
CONSTRAINT never_both_competition_id_and_user_id_set CHECK (competition_id IS NULL OR user_id IS NULL)
-- M:1773712944723:12-18 (replaced at_least_one_of_user_id_and_category_id)
CONSTRAINT at_least_one_of_user_id_category_id_competition_id
  CHECK (user_id IS NOT NULL OR category_id IS NOT NULL OR competition_id IS NOT NULL)
```

Triggers: `set_updated_at`, `enforce_prop_kind_immutable` (section 4). The old `year` column is gone
(`M:1743287501033:111`).

### 2.4 `forecasts` (RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `user_id` | integer | no | | FK `users(id)`, no cascade |
| `prop_id` | integer | no | | FK `props(id)`, no cascade |
| `forecast` | float8 (`docs/schema.png`) / decimal (test baseline, `tests/helpers/000000000000_create-initial-schema.ts:49`) **[baseline uncertain]** | **yes** | | Probability for a binary prop; NULL for choice props. NOT NULL dropped at `M:1788220800000:46` |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

- `prop_user_unique UNIQUE NULLS NOT DISTINCT (prop_id, user_id)` (`M:1734929073136:4-11`): one forecast per
  user per prop. The app upserts on it (`lib/db_actions/forecasts.ts:391-397`).
- `forecasts_id_prop_unique UNIQUE (id, prop_id)` (`M:1788220800000:49`): exists only as the target of
  `forecast_options`' composite FK.
- **No CHECK on the range of `forecast`.** 0..1 is enforced only in app code.
- Triggers: `set_updated_at`, `enforce_forecast_kind`.
- The view expression `resolutions.resolution::integer::double precision - forecasts.forecast` in the
  migrations is `pg_get_viewdef`-style output and is consistent with production's column being `float8`. In
  the test database it is `numeric`, which is why tests normalise scores with `Number()`
  (`tests/integration/choice-props-scoring.integration.test.ts:22`).

### 2.5 `resolutions` (RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `prop_id` | integer | no | | FK `props(id)`, no cascade |
| `resolution` | boolean | **yes** | | Yes/no for binary; NULL for choice kinds and for a void (`M:1788220800000:82`) |
| `voided` | boolean | no | `false` | `M:1795721754183:30` |
| `notes` | text | yes | | `M:1742860456350:6-9` |
| `user_id` | integer | yes | | FK `users(id)`. Who settled it (`M:1743086893944:5-8`); always the session user (`lib/core/props.ts:489-492`) |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

```sql
-- M:1788220800000:85-90
CONSTRAINT resolutions_prop_unique    UNIQUE (prop_id)        -- one resolution per prop
CONSTRAINT resolutions_id_prop_unique UNIQUE (id, prop_id)    -- FK target for resolution_options
-- M:1795721754183:33
CONSTRAINT resolutions_voided_has_no_value CHECK (NOT voided OR resolution IS NULL)
```

- `resolved_at` does not exist in production; `M:1788220800000:79` drops it `IF EXISTS` for the test baseline.
- Triggers: `set_updated_at`, `enforce_resolution_kind`, constraint trigger `enforce_voided_no_outcomes`.

### 2.6 `competitions` (RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `name` | varchar | no | | `name_unique UNIQUE NULLS NOT DISTINCT (name)` (`M:1743287501033:23-25`) |
| `forecasts_open_date` | timestamptz | yes | **`to_timestamp(0)`** | Added NOT NULL with that default (`M:1761789015144:16-21`); NOT NULL dropped later (`M:1769364781813:32`), default never removed |
| `forecasts_close_date` | timestamptz | yes | | Renamed from `forecasts_due_date` (`M:1761789015144:10-13`) |
| `end_date` | timestamptz | yes | | |
| `is_private` | boolean | no | `false` | `M:1769364781813:18-21` |
| `created_by_user_id` | integer | yes | | FK `users(id)` (`M:1769364781813:24-29`) |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

```sql
-- M:1769364781813:43-58
CONSTRAINT public_competitions_require_dates CHECK (
  is_private = TRUE OR (forecasts_open_date IS NOT NULL AND forecasts_close_date IS NOT NULL AND end_date IS NOT NULL))
CONSTRAINT private_competitions_no_dates CHECK (
  is_private = FALSE OR (forecasts_open_date IS NULL AND forecasts_close_date IS NULL AND end_date IS NULL))
```

The `visible` column was added and removed again (`M:1757770670355`, `M:1764132153397`). No ordering between
the three dates is enforced by the database.

Rows inserted by migrations (they exist in any database built by them):

| name | forecasts close | end | source |
|---|---|---|---|
| `2024 Public Competition` | 2024-01-01T00:00:00Z | 2025-01-01T00:00:00Z | `M:1743287501033:28-42` |
| `2025 Public Competition` | 2025-01-01T00:00:00Z | 2026-01-01T00:00:00Z | same |
| `2026 Public Competition` | 2026-01-01T00:00:00Z | 2027-01-01T00:00:00Z | `M:1757770670355:16-25` |

All three got `forecasts_open_date = to_timestamp(0)` (1970-01-01T00:00:00Z) from the column default. That
migration also mapped legacy `props.year` 2024 to competition id 1 and 2025 to id 2 (`M:1743287501033:52-61`).

### 2.7 `competition_members` (RLS)

```sql
-- M:1769364781813:64-111
CREATE TABLE competition_members (
  id             serial PRIMARY KEY,
  competition_id integer NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
  user_id        integer NOT NULL REFERENCES users(id)        ON DELETE CASCADE,
  role           varchar(20) NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT competition_members_unique     UNIQUE (competition_id, user_id),
  CONSTRAINT competition_members_role_check CHECK (role IN ('admin', 'forecaster'))
);
CREATE INDEX idx_competition_members_competition_id ON competition_members (competition_id);
CREATE INDEX idx_competition_members_user_id        ON competition_members (user_id);
```

- Trigger `enforce_private_competition_members` (BEFORE INSERT): the competition must be private.
- **No `set_updated_at` trigger.** The app sets `updated_at` itself on a role change
  (`lib/db_actions/competition-members.ts:335-337`).

### 2.8 `prop_options`, `forecast_options`, `resolution_options` (RLS)

Literal DDL from `M:1788220800000:29-106`:

```sql
CREATE TABLE prop_options (
  id serial PRIMARY KEY,
  prop_id integer NOT NULL REFERENCES props(id) ON DELETE CASCADE,
  text text NOT NULL,
  position integer NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT prop_options_prop_position_unique UNIQUE (prop_id, position),
  CONSTRAINT prop_options_prop_text_unique UNIQUE (prop_id, text) DEFERRABLE INITIALLY DEFERRED,
  CONSTRAINT prop_options_id_prop_unique UNIQUE (id, prop_id)
);

CREATE TABLE forecast_options (
  forecast_id integer NOT NULL,
  prop_id integer NOT NULL,
  option_id integer NOT NULL,
  probability double precision NOT NULL CHECK (probability >= 0 AND probability <= 1),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (forecast_id, option_id),
  CONSTRAINT forecast_options_forecast_fk FOREIGN KEY (forecast_id, prop_id) REFERENCES forecasts(id, prop_id) ON DELETE CASCADE,
  CONSTRAINT forecast_options_option_fk FOREIGN KEY (option_id, prop_id) REFERENCES prop_options(id, prop_id)
);
CREATE INDEX forecast_options_prop_id_idx ON forecast_options (prop_id);

CREATE TABLE resolution_options (
  resolution_id integer NOT NULL,
  prop_id integer NOT NULL,
  option_id integer NOT NULL,
  outcome boolean NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (resolution_id, option_id),
  CONSTRAINT resolution_options_resolution_fk FOREIGN KEY (resolution_id, prop_id) REFERENCES resolutions(id, prop_id) ON DELETE CASCADE,
  CONSTRAINT resolution_options_option_fk FOREIGN KEY (option_id, prop_id) REFERENCES prop_options(id, prop_id)
);
```

- `position` is 0-based display order (`types/db_types.ts:226`).
- The composite FKs guarantee that an option row, its header and its option all belong to the same prop.
- `forecast_options_option_fk` and `resolution_options_option_fk` do **not** cascade.
- The unnamed probability CHECK gets Postgres's default name `forecast_options_probability_check`.
- All three have a `set_updated_at` trigger; `resolution_options` also has the constraint trigger
  `enforce_no_outcomes_when_voided`.
- The database does **not** enforce: that a `one_of` forecast sums to 1, that exactly one `one_of` option
  resolves true, that every option has a row, or the 2..20 option count. Those are app rules
  (`lib/prop-kind.ts:23-25`, `lib/choice-forecast.ts:85-88`).

### 2.9 `suggested_props` (RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `suggester_user_id` | integer | no | | FK `users(id)` (`M:1731802396765:7-9`) |
| `prop` | text | no | | The suggested claim |
| `notes` | text | yes | | `M:1788480000000:74-77`; earlier rows were back-filled by splitting a `"\n\nNotes: "` suffix off `prop` (`M:1788480000000:63-71`) |
| `status` | text | yes | | NULL = pending |
| `decided_by` | integer | yes | | FK `users(id)` (`M:1788566400000:64`) |
| `decided_at` | timestamptz | yes | | |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

```sql
-- M:1788566400000:72-81
CONSTRAINT suggested_props_status_check   CHECK (status IN ('accepted', 'rejected'))
CONSTRAINT suggested_props_decision_check CHECK ((status IS NULL) = (decided_at IS NULL))
```

`decided_by` is deliberately outside the invariant: a decision with no recorded actor is legal
(`M:1788566400000:12-13`).

### 2.10 `feature_flags` (no RLS)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | serial | no | sequence | PK |
| `name` | text | no | | |
| `user_id` | integer | yes | | FK `users(id)`. NULL = applies to everyone |
| `enabled` | boolean | no | `false` | |
| `created_at` | timestamptz | no | `now()` | |
| `updated_at` | timestamptz | no | `now()` | trigger `set_updated_at` |

`feature_name_user_id_unique UNIQUE NULLS NOT DISTINCT (name, user_id)` (`M:1732111393592:11-15`): at most one
blanket row and one row per user for each flag name.

Migration-inserted row: `('personal-props', user_id 1, enabled true)` (`M:1742986038982:4-7`). It requires a
user with id 1 to exist, which is why the test baseline seeds one
(`tests/helpers/000000000000_create-initial-schema.ts:74-88`).

### 2.11 `notification_preferences` (RLS)

```sql
-- M:1789775726531:27-44 (kysely builder; equivalent SQL)
CREATE TABLE notification_preferences (
  user_id           integer NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  notification_type text    NOT NULL,
  enabled           boolean NOT NULL,
  updated_at        timestamptz NOT NULL DEFAULT now(),
  created_at        timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT notification_preferences_pkey PRIMARY KEY (user_id, notification_type)
);
```

No CHECK on `notification_type`, no `set_updated_at` trigger (the upsert sets `updated_at = now()` itself,
`lib/notifications/preferences.ts:86-90`).

### 2.12 `user_active_days` (RLS)

```sql
-- M:1793420000000:25-43
CREATE TABLE user_active_days (
  user_id    integer NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  day        date    NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT user_active_days_pkey PRIMARY KEY (user_id, day)
);
CREATE INDEX user_active_days_day_idx ON user_active_days (day);
```

### 2.13 Tables that no longer exist

`logins`, `password_reset_tokens`, `invite_tokens` and the view `v_password_reset_tokens` were dropped by
`M:1768376738912:13-27`. They still appear in `docs/schema.png`. Do not port them.

### 2.14 Enum-like value sets (all are `text`/`varchar` + CHECK or app registry; there are no Postgres enums)

| Where | Allowed values | Enforced by |
|---|---|---|
| `props.kind` | `binary`, `one_of`, `any_of` | CHECK `props_kind_check`; app list `lib/prop-kind.ts:13` |
| `competition_members.role` | `admin`, `forecaster` | CHECK `competition_members_role_check` |
| `suggested_props.status` | NULL (pending), `accepted`, `rejected` | CHECK `suggested_props_status_check` |
| `notification_preferences.notification_type` | `competition.member_added`, `competition.prop_added`, `admin.announcement` | App only (`lib/notifications/types.ts:32-60`). `admin.manual_email` is a notification type but not optional, so it never appears in this table |
| `feature_flags.name` | free text; the one the code names is `personal-props` | none |

Derived, never stored: `PropStatus` = `open | unresolved | resolved-yes | resolved-no | resolved | voided`
(`lib/prop-status.ts:8-14`); `CompetitionStatus` = `upcoming | forecasts-open | forecasts-closed | ended |
private` (`lib/competition-status.ts:8-13`).

### 2.15 Foreign-key delete behaviour, in one place

| Child -> parent | ON DELETE |
|---|---|
| `competition_members` -> `competitions`, `users` | CASCADE |
| `prop_options` -> `props` | CASCADE |
| `forecast_options` -> `forecasts(id, prop_id)` | CASCADE |
| `resolution_options` -> `resolutions(id, prop_id)` | CASCADE |
| `notification_preferences` -> `users`; `user_active_days` -> `users` | CASCADE |
| `forecast_options`, `resolution_options` -> `prop_options(id, prop_id)` | NO ACTION |
| `forecasts` -> `props`, `users` | NO ACTION |
| `resolutions` -> `props`, `users` | NO ACTION |
| `props` -> `categories`, `users` (`user_id`, `created_by_user_id`), `competitions` | NO ACTION |
| `competitions.created_by_user_id`, `suggested_props.suggester_user_id` / `decided_by`, `feature_flags.user_id` -> `users` | NO ACTION |

Consequences: deleting a resolution removes its option outcomes; deleting a forecast removes its option
probabilities; deleting a prop that has any forecast or resolution fails with SQLSTATE 23503 (the app's
`deleteProp` issues a bare `DELETE FROM props WHERE id = $1`, `lib/db_actions/props.ts:313`); deleting a
competition that has props fails the same way.

---

## 3. Views

All seven are plain (non-materialised) views. Six carry `security_barrier = true, security_invoker = true`,
so the underlying tables' RLS is evaluated as the querying role. `v_feature_flags` carries neither (section 9).

### 3.1 `v_props`

Latest definition: `M:1795721754183:149-168` (with `withVoided: true`).

```sql
CREATE VIEW v_props WITH (security_barrier, security_invoker) AS
SELECT categories.id AS category_id, categories.name AS category_name,
  props.id AS prop_id, props.text AS prop_text, props.notes AS prop_notes,
  props.kind AS prop_kind,
  props.user_id AS prop_user_id, props.competition_id,
  props.forecasts_due_date AS prop_forecasts_due_date,
  props.resolution_due_date AS prop_resolution_due_date,
  props.created_by_user_id AS prop_created_by_user_id,
  competitions.name AS competition_name, competitions.is_private AS competition_is_private,
  COALESCE(props.forecasts_due_date, competitions.forecasts_close_date) AS competition_forecasts_close_date,
  COALESCE(props.forecasts_due_date, competitions.forecasts_open_date) AS competition_forecasts_open_date,
  resolutions.id AS resolution_id, resolutions.resolution,
  resolutions.notes AS resolution_notes, resolutions.user_id AS resolution_user_id,
  resolutions.voided AS resolution_voided
FROM props
  LEFT JOIN categories ON props.category_id = categories.id
  LEFT JOIN resolutions ON props.id = resolutions.prop_id
  LEFT JOIN competitions ON props.competition_id = competitions.id
```

In words: one row per prop the caller may see, with its category, competition and resolution flattened in.

- `competition_forecasts_close_date` is **the effective forecast deadline**, not the competition's column: the
  prop's own `forecasts_due_date` wins whenever it is set, in any kind of competition; otherwise the
  competition's `forecasts_close_date`. For a personal prop it is the prop's own date or NULL.
- `competition_forecasts_open_date` is `COALESCE(props.forecasts_due_date, competitions.forecasts_open_date)`:
  for any prop that has its own due date, the "open date" reported is that due date. This looks like a
  copy-paste of the line above (section 9); it has been that way since `M:1769364811701:375`.
- `resolution_id IS NOT NULL` = settled. `resolution_voided` is NULL (unresolved), false (answered) or true
  (voided). `resolution` is non-NULL only for an answered binary prop.
- Because the joins are LEFT joins evaluated under the caller's RLS, a prop whose competition or resolution
  the caller cannot see would show NULLs for those columns rather than disappear. In practice the policies
  make a visible prop's competition and resolution visible too.

Read by: `lib/core/props.ts:53,117,170,181,216,252,262,378`; `lib/db_actions/forecasts.ts:139,342,464,484,495,
532,541,569,580`; `lib/db_actions/competition-scores.ts:114`; `lib/db_actions/props.ts:90`.

### 3.2 `v_forecasts`

Latest definition: `M:1795721754183:176-219`.

```sql
CREATE VIEW v_forecasts WITH (security_barrier, security_invoker) AS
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
  CASE WHEN resolutions.voided THEN NULL ELSE CASE props.kind
        WHEN 'binary' THEN power(resolutions.resolution::integer::double precision - forecasts.forecast, 2::double precision)
        ELSE (
          SELECT SUM(power(ro.outcome::integer::double precision - fo.probability, 2::double precision))
                 * CASE props.kind WHEN 'one_of' THEN 0.5 ELSE 1.0 / NULLIF(COUNT(*), 0) END
          FROM forecast_options fo
          JOIN resolution_options ro
            ON ro.option_id = fo.option_id AND ro.resolution_id = resolutions.id
          WHERE fo.forecast_id = forecasts.id
        )
      END END AS score
FROM users
  JOIN forecasts ON users.id = forecasts.user_id
  JOIN props ON forecasts.prop_id = props.id
  LEFT JOIN categories ON props.category_id = categories.id
  LEFT JOIN resolutions ON props.id = resolutions.prop_id
  LEFT JOIN competitions ON props.competition_id = competitions.id
```

In words: one row per forecast header (one per user per prop) the caller may see, with the prop, category,
competition and resolution flattened in, plus the forecaster's name and a computed `score`.

**How `score` is computed** (lower is better; 0 = perfect; 1 = worst; always on a 0-1 scale):

| Prop state / kind | `score` |
|---|---|
| Unresolved, any kind | NULL (binary: `resolution` is NULL through the LEFT JOIN; choice: the sub-select joins no rows, `SUM` of nothing is NULL) |
| Voided, any kind | NULL, by the outer `CASE WHEN resolutions.voided` |
| `binary` | `(o - p)^2` where `o` is 1 for yes, 0 for no, and `p` is `forecasts.forecast`. The plain Brier score |
| `one_of` | `0.5 * SUM over options (o_i - p_i)^2`. Half the multi-category Brier, so a two-option prop scores exactly like a binary one |
| `any_of` | `SUM over options (o_i - p_i)^2 / COUNT(*)`. The mean of the per-option Brier scores |

Details that are easy to get wrong:

- The option sum runs over the **inner join** of this forecast's `forecast_options` with this resolution's
  `resolution_options` on `option_id`. An option missing from either side is silently left out; for `any_of`
  the divisor is the number of joined rows, not the number of options on the prop. The app writes full sets on
  both sides, and the tests only pin the fully covered case
  (`tests/integration/choice-props-scoring.integration.test.ts:15-20`).
- `NULLIF(COUNT(*), 0)` is load-bearing: without it an unresolved `any_of` prop with a forecast would raise
  division by zero on every read of the view (`M:1795721754183:170-175`).
- Under `security_invoker`, the sub-select's rows are filtered by the caller's RLS on `forecast_options` and
  `resolution_options`. For rows of `v_forecasts` the caller can see, the option rows are visible under the
  same rules.
- The TypeScript twin is `scoreChoiceForecast` / `scoreWeight` (`lib/choice-forecast.ts:120-128`,
  `lib/prop-kind.ts:43-52`); the two are pinned together by the scoring integration test.
- `AVG(score)` over this view is "average over props", because each row is one prop for one user
  (`M:1788220800000:8-11`). The leaderboard is exactly that, filtered `score IS NOT NULL`, grouped by user and
  optionally by category (`lib/db_actions/competition-scores.ts:86-106`).
- The inner join to `users` means a forecast row whose user is missing cannot appear (cannot happen: FK).

Read by: `lib/db_actions/competition-scores.ts:86,95,120,147,196,235,249,265,305,363`;
`lib/db_actions/forecasts.ts:32,65,102,113,237,615,633,644`.

### 3.3 `v_prop_options`

Definition: `M:1788220800000:389-397` (unchanged since).

```sql
CREATE VIEW v_prop_options WITH (security_barrier, security_invoker) AS
SELECT po.id AS option_id, po.prop_id, po.text AS option_text, po.position,
       ro.outcome
FROM prop_options po
LEFT JOIN resolutions r ON r.prop_id = po.prop_id
LEFT JOIN resolution_options ro ON ro.resolution_id = r.id AND ro.option_id = po.id
```

One row per option of a choice prop, with its resolved `outcome` (NULL while unresolved and when voided).
Read by `lib/attach-options.ts:29`, which also computes per-option community averages as
`AVG(probability)` over `forecast_options` (so the average covers only rows the caller's RLS allows).

### 3.4 `v_users`

Latest definition: `M:1768992592533:22-43` (kysely builder followed by `ALTER VIEW`). Equivalent SQL:

```sql
CREATE VIEW v_users AS
SELECT users.id, users.name, users.email, users.is_admin, users.deactivated_at,
       users.created_at, users.updated_at, users.idp_user_id, users.username, users.picture_url
FROM users;
ALTER VIEW v_users SET (security_barrier = true, security_invoker = true);
```

A straight projection of `users`. Since `users` has no RLS it returns every user to every caller, including
email, `is_admin` and `idp_user_id`. Which columns may be shown to another user is a type-level convention
only (`PublicUser`, `types/db_types.ts:47-65`).

Read by: `lib/get-user.ts:100,168` (session lookup by `idp_user_id`, impersonation target);
`lib/mcp/auth.ts:136`; `lib/auth/impersonation.ts:58`; `lib/db_actions/users.ts:17,45,54,63,95,104,111,122`;
`lib/db_actions/identity-login-flag.ts:18,78`; `lib/db_actions/admin-email.ts:92`. All of these use the bare
`db`, outside `withRLS`.

### 3.5 `v_suggested_props`

Latest definition: `M:1788566400000:21-58` (kysely builder). Equivalent SQL:

```sql
CREATE VIEW v_suggested_props AS
SELECT suggested_props.id,
       prop AS prop_text,
       suggested_props.notes,
       suggested_props.created_at,
       suggester_user_id AS user_id,
       v_users.name  AS user_name,
       v_users.email AS user_email,
       suggested_props.status,
       suggested_props.decided_at,
       decider.name AS decided_by_name
FROM suggested_props
  INNER JOIN v_users ON suggested_props.suggester_user_id = v_users.id
  LEFT JOIN v_users AS decider ON suggested_props.decided_by = decider.id;
ALTER VIEW v_suggested_props SET (security_barrier = true, security_invoker = true);
```

One row per suggestion with the suggester's name and email and the decider's name. The decider join is LEFT
on purpose: an inner join would hide every pending row (`M:1788566400000:28-29`). Because of
`security_invoker`, only site admins get rows (the table's only SELECT-capable policy is `admin_all_access`).
`decided_by` itself is not exposed, only the name.

Read by: `lib/core/suggested-props.ts:37,43,52`; `lib/db_actions/suggested-props.ts:52,62`.

### 3.6 `v_feature_flags`

Latest definition: `M:1768376738912:68-85` (kysely builder; **no** `ALTER VIEW ... SET`). Equivalent SQL:

```sql
CREATE VIEW v_feature_flags AS
SELECT feature_flags.id, feature_flags.name, feature_flags.user_id, feature_flags.enabled,
       users.name AS user_name, users.email AS user_email, users.is_admin AS user_is_admin
FROM feature_flags
  LEFT JOIN users ON feature_flags.user_id = users.id
```

Every flag row with the targeted user's name/email/admin bit (NULL for blanket rows). Read by the admin
feature-flag page (`lib/db_actions/feature_flags.ts:75`). The runtime flag check does **not** use the view; it
reads `feature_flags` directly (`lib/core/feature-flags.ts:16-23`).

### 3.7 `v_competition_members`

Latest definition: `M:1773516227456:6-24`.

```sql
CREATE VIEW v_competition_members WITH (security_barrier, security_invoker) AS
SELECT
  cm.id AS membership_id,
  cm.competition_id,
  cm.user_id,
  cm.role,
  cm.created_at AS membership_created_at,
  cm.updated_at AS membership_updated_at,
  c.name AS competition_name,
  c.is_private AS competition_is_private,
  u.name AS user_name,
  u.email AS user_email,
  u.username AS user_username,
  u.picture_url AS user_picture_url
FROM competition_members cm
  JOIN competitions c ON cm.competition_id = c.id
  JOIN users u ON cm.user_id = u.id
```

One row per membership the caller may see (members of the same competition, or a site admin), with the
member's name, **email**, username and avatar. Read by `lib/db_actions/competition-members.ts:54,75,85`.

---

## 4. Functions, triggers and deferred constraints

Errors raised with `RAISE EXCEPTION` carry SQLSTATE `P0001` and the quoted message. The app does not map
these to friendly text; they surface as a generic `DATABASE_ERROR` result from the server action.

### 4.1 Session helpers (used by policies)

```sql
-- M:1742987477096:6-22
CREATE FUNCTION is_current_user_admin() RETURNS BOOLEAN AS $$
SELECT COALESCE(
  (
    SELECT is_admin
    FROM users
    WHERE id = NULLIF(current_setting('app.current_user_id', true), '')::INTEGER
  ),
  false
)
$$ LANGUAGE sql STABLE SECURITY DEFINER;

CREATE FUNCTION current_user_id() RETURNS INTEGER AS $$
  SELECT NULLIF(current_setting('app.current_user_id', true), '')::INTEGER;
$$ LANGUAGE sql STABLE SECURITY DEFINER;

-- M:1769364781813:118-137
CREATE FUNCTION is_competition_member(comp_id INTEGER) RETURNS BOOLEAN AS $$
  SELECT EXISTS (
    SELECT 1 FROM competition_members
    WHERE competition_id = comp_id AND user_id = current_user_id()
  );
$$ LANGUAGE sql STABLE SECURITY DEFINER;

CREATE FUNCTION is_competition_admin(comp_id INTEGER) RETURNS BOOLEAN AS $$
  SELECT EXISTS (
    SELECT 1 FROM competition_members
    WHERE competition_id = comp_id
      AND user_id = current_user_id()
      AND role = 'admin'
  );
$$ LANGUAGE sql STABLE SECURITY DEFINER;
```

- `current_setting(name, true)` returns NULL when the setting was never set in the session; `NULLIF(..., '')`
  also maps the empty string to NULL. So "unset", "reset" and `''` all mean "no user".
- A non-numeric value makes the `::INTEGER` cast raise `invalid input syntax for type integer` (22P02).
- A user id that does not exist: `current_user_id()` returns it, `is_current_user_admin()` returns false.
- **Neither function looks at `users.deactivated_at`.**
- All four are `SECURITY DEFINER` with no pinned `search_path`. They run as their owner (the role that ran
  the migration, i.e. the table owner), which is exempt from RLS because no table is `FORCE`d. That exemption
  is what lets `is_competition_member` read `competition_members` without recursing into its own policy.
- `EXECUTE` is granted to `PUBLIC` by Postgres's default, which is how `app_user` can call them
  (`tests/globalSetup.ts:79-81`). Nothing in the repo grants or revokes it explicitly.

### 4.2 `set_updated_at`

```sql
-- M:1743559965925:20-28
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- one per table
CREATE TRIGGER set_updated_at
BEFORE INSERT OR UPDATE ON <table>
FOR EACH ROW
EXECUTE FUNCTION set_updated_at();
```

Present on: `categories`, `competitions`, `feature_flags`, `forecasts`, `props`, `resolutions`,
`suggested_props`, `users` (`M:1743559965925:6-16,42-47`; `logins` had one until the table was dropped),
`prop_options`, `forecast_options`, `resolution_options` (`M:1788220800000:41,71,104`).
**Absent** on `competition_members`, `notification_preferences` (both have the column) and `user_active_days`
(no column).

Behaviour to preserve: it fires on INSERT as well, so a caller-supplied `updated_at` is always overwritten;
it fires on every UPDATE including ones that change nothing; `now()` is the transaction start time, so every
row touched in one transaction gets the same instant. The app relies on the no-op case: re-saving a choice
forecast does `ON CONFLICT (prop_id, user_id) DO UPDATE SET forecast = NULL` purely to bump the header's
`updated_at` (`lib/db_actions/forecasts.ts:389-397`).

### 4.3 Members only on private competitions

```sql
-- M:1769364781813:143-162
CREATE FUNCTION check_competition_is_private() RETURNS TRIGGER AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM competitions
    WHERE id = NEW.competition_id AND is_private = TRUE
  ) THEN
    RAISE EXCEPTION 'Cannot add members to public competitions';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER enforce_private_competition_members
BEFORE INSERT ON competition_members
FOR EACH ROW
EXECUTE FUNCTION check_competition_is_private();
```

Error: `Cannot add members to public competitions`. Notes: INSERT only (an UPDATE moving a row to another
competition is unchecked); not `SECURITY DEFINER`, so its `SELECT` on `competitions` is RLS-filtered as the
caller, which means a caller who cannot see the competition also gets this error; nothing stops a private
competition with members from later being flipped to public at the database level.

### 4.4 Prop kind rules

```sql
-- M:1788220800000:109-151
CREATE FUNCTION prop_kind_of(p_id integer) RETURNS text AS $$
  SELECT kind FROM props WHERE id = p_id
$$ LANGUAGE sql STABLE SECURITY DEFINER;

CREATE FUNCTION check_forecast_matches_prop_kind() RETURNS trigger AS $$
BEGIN
  IF (prop_kind_of(NEW.prop_id) = 'binary') <> (NEW.forecast IS NOT NULL) THEN
    RAISE EXCEPTION 'forecasts.forecast must be set for binary props and null for choice props (prop %)', NEW.prop_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql SECURITY DEFINER;
CREATE TRIGGER enforce_forecast_kind BEFORE INSERT OR UPDATE ON forecasts
  FOR EACH ROW EXECUTE FUNCTION check_forecast_matches_prop_kind();

CREATE TRIGGER enforce_resolution_kind BEFORE INSERT OR UPDATE ON resolutions
  FOR EACH ROW EXECUTE FUNCTION check_resolution_matches_prop_kind();

CREATE FUNCTION forbid_prop_kind_change() RETURNS trigger AS $$
BEGIN
  IF NEW.kind IS DISTINCT FROM OLD.kind THEN
    RAISE EXCEPTION 'props.kind cannot be changed after creation (prop %)', OLD.id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER enforce_prop_kind_immutable BEFORE UPDATE ON props
  FOR EACH ROW EXECUTE FUNCTION forbid_prop_kind_change();
```

The resolution check was replaced by the voided migration; this is the current body:

```sql
-- M:1795721754183:39-47
CREATE OR REPLACE FUNCTION check_resolution_matches_prop_kind() RETURNS trigger AS $$
BEGIN
  IF NOT NEW.voided AND ((prop_kind_of(NEW.prop_id) = 'binary') <> (NEW.resolution IS NOT NULL)) THEN
    RAISE EXCEPTION 'resolutions.resolution must be set for binary props and null for choice props (prop %)', NEW.prop_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp;
```

| Rule | Error message (tests match on the phrases) |
|---|---|
| Binary prop's forecast header must have a value; choice prop's must be NULL | `forecasts.forecast must be set for binary props and null for choice props (prop N)` (`tests/integration/choice-props-schema.integration.test.ts:59,66`) |
| Same for a non-voided resolution header | `resolutions.resolution must be set for binary props and null for choice props (prop N)` (`...:79,86`; `tests/integration/voided-props-schema.integration.test.ts:60`) |
| `props.kind` never changes | `props.kind cannot be changed after creation (prop N)` (`...choice-props-schema...:46`) |

`prop_kind_of` is `SECURITY DEFINER` so RLS cannot hide the prop from the check. If the prop does not exist
the comparison is NULL, the `IF` does not fire, and the foreign key reports the problem instead.

### 4.5 A void has no outcome rows (deferred constraint triggers)

```sql
-- M:1795721754183:54-86
CREATE FUNCTION check_voided_resolution_has_no_outcomes() RETURNS trigger AS $$
DECLARE
  r_id integer;
BEGIN
  IF TG_TABLE_NAME = 'resolutions' THEN
    r_id := NEW.id;
  ELSE
    r_id := NEW.resolution_id;
  END IF;
  IF EXISTS (SELECT 1 FROM resolutions WHERE id = r_id AND voided)
     AND EXISTS (SELECT 1 FROM resolution_options WHERE resolution_id = r_id) THEN
    RAISE EXCEPTION 'a voided resolution has no option outcomes (resolution %)', r_id;
  END IF;
  RETURN NULL;
END;
$$ LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp;

CREATE CONSTRAINT TRIGGER enforce_voided_no_outcomes
AFTER INSERT OR UPDATE ON resolutions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_voided_resolution_has_no_outcomes();

CREATE CONSTRAINT TRIGGER enforce_no_outcomes_when_voided
AFTER INSERT OR UPDATE ON resolution_options
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_voided_resolution_has_no_outcomes();
```

- Error, raised **at COMMIT**: `a voided resolution has no option outcomes (resolution N)`
  (`tests/integration/voided-props-schema.integration.test.ts:88,115`).
- Why deferred: `resolveProp` overwrites a resolution by updating the header (setting `voided`), then deleting
  the old outcome rows, then inserting new ones (`lib/core/props.ts:469-524`). Mid-transaction, a void with
  outcome rows exists; at commit it does not (`M:1795721754183:17-23`).
- It checks the state at commit by re-reading both tables, so it holds for one writer at a time. Two
  concurrent transactions (one voiding, one inserting outcomes) could each pass. The type comment says
  `resolveProp` serialises on the header row (`types/db_types.ts:114-118`); in the code that serialisation is
  the row lock taken by the header `UPDATE`/the unique `INSERT`, not an explicit `SELECT ... FOR UPDATE`
  (`lib/core/props.ts:443-501`).
- Together with the CHECK `resolutions_voided_has_no_value` (immediate; error names the constraint,
  `...voided-props-schema...:38`) and the kind trigger's `NOT NEW.voided` escape, these are the three rules
  that keep a void free of any outcome.

### 4.6 Deferred unique: option labels

`prop_options_prop_text_unique UNIQUE (prop_id, text) DEFERRABLE INITIALLY DEFERRED`
(`M:1788220800000:38`). Checked at commit so that swapping two options' labels row by row is legal
(`M:1788220800000:23-28`; the app's relabel is one `UPDATE` per option, `lib/db_actions/prop-options.ts:85`).
Violation at commit: SQLSTATE 23505 naming the constraint. `prop_options_prop_position_unique` is **not**
deferred.

### 4.7 Complete trigger list (end state)

| Table | Trigger | Timing | Function |
|---|---|---|---|
| 11 tables (4.2) | `set_updated_at` | BEFORE INSERT OR UPDATE, row | `set_updated_at()` |
| `competition_members` | `enforce_private_competition_members` | BEFORE INSERT, row | `check_competition_is_private()` |
| `forecasts` | `enforce_forecast_kind` | BEFORE INSERT OR UPDATE, row | `check_forecast_matches_prop_kind()` |
| `resolutions` | `enforce_resolution_kind` | BEFORE INSERT OR UPDATE, row | `check_resolution_matches_prop_kind()` |
| `props` | `enforce_prop_kind_immutable` | BEFORE UPDATE, row | `forbid_prop_kind_change()` |
| `resolutions` | `enforce_voided_no_outcomes` | AFTER INSERT OR UPDATE, row, constraint, deferred | `check_voided_resolution_has_no_outcomes()` |
| `resolution_options` | `enforce_no_outcomes_when_voided` | same | same |

On `forecasts` and `resolutions` two BEFORE row triggers exist; Postgres fires them in name order
(`enforce_*` before `set_updated_at`).

---

## 5. Row-level security

### 5.1 Which tables

| Table | RLS enabled | FORCE | Enabled in |
|---|---|---|---|
| `props` | yes | no | `M:1742987477096:24` |
| `resolutions` | yes | no | `M:1743087634287:5` |
| `forecasts` | yes | no | `M:1743562246323:6` |
| `suggested_props` | yes | no | `M:1768466662120:16` |
| `competitions` | yes | no | `M:1769364811701:17` |
| `competition_members` | yes | no | `M:1769364811701:70` |
| `prop_options`, `forecast_options`, `resolution_options` | yes | no | `M:1788220800000:154,205,249` |
| `notification_preferences` | yes | no | `M:1789775726531:46` |
| `user_active_days` | yes | no | `M:1793420000000:45` |
| `users`, `categories`, `feature_flags`, `kysely_migration`, `kysely_migration_lock` | **no** | | |

No statement in any migration uses `FORCE ROW LEVEL SECURITY`, `GRANT`, `REVOKE` or `OWNER TO`. So:

- the table owner (and any superuser / `BYPASSRLS` role) is exempt from every policy;
- all policies are `PERMISSIVE` (the default) and have no `TO` clause, so they apply to `PUBLIC`, i.e. to any
  non-exempt role. Multiple policies for the same command are OR-ed;
- a table with RLS enabled and no applicable policy for a command denies that command.

### 5.2 Roles

| Role | Used by | Privileges | RLS |
|---|---|---|---|
| Database owner: `neondb_owner` in staging/prod/previews (`README.md:457-459`); `admin` in the local compose copy (`local-pg-container.yaml:5`); `test_user` in the test container (`tests/globalSetup.ts:26-29`) | The `migrate` initContainer, `npm exec kysely migrate up` when given an owner URL, `scripts/merge-duplicate-user.ts` (`ADMIN_DATABASE_URL`), the `sql_scripts/`, and most container tests (`getTestDb`) | Owns every table, view, function, sequence | **Bypasses** (owner, nothing forced) |
| `app_user` | The running app's `DATABASE_URL` (`README.md:457`, `k8s/haruspex-staging/deployment-patch.yaml:19-20`) | DML only, below | **Subject to** |
| `app_user` in tests ("non-owner test role") | `TEST_RLS_DATABASE_URL`, password `app_password` (`tests/globalSetup.ts:83-96`); `getRlsTestDb()` (`tests/helpers/testDatabase.ts:60-92`); container tests that mock `@/lib/database` to connect as it | Same grants minus the default-privilege statements | Subject to. One test asserts the role is neither superuser nor `rolbypassrls` (`tests/integration/choice-props-rls.integration.test.ts:126-133`) |

`app_user`'s grants, the only place they are written down (`sql_scripts/create_app_user.sql`, repeated in
`local-pg-container.yaml:33-38`):

```sql
CREATE ROLE app_user WITH LOGIN PASSWORD '<redacted>';
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO app_user;
```

This is a script run by hand, not a migration. `app_user` has no DDL rights ("cannot create or alter
anything", `README.md:457`). It has `SELECT` on `kysely_migration` through the blanket grant, which the
startup check needs. Note (Postgres behaviour, not stated in the repo): `ALTER DEFAULT PRIVILEGES` without
`FOR ROLE` only covers objects later created by the role that ran it, so tables created by a migration run
as a different role would not be granted automatically.

There is no per-user database role and no `SET ROLE` in application code. The only `SET LOCAL ROLE app_user`
is in one test that needs to seed as owner and read as `app_user` inside a single snapshot
(`lib/admin-stats.container.test.ts:223`).

### 5.3 How the app says who the current user is (`withRLS`)

Source: `lib/db-helpers.ts:21-33` (`withRLS`) and `:68-91` (`withRLSAction`).

```ts
return db.transaction().execute(async (trx) => {
  await trx.executeQuery(
    sql`SELECT set_config('app.current_user_id', ${userId}, true);`.compile(db),
  );
  return fn(trx);
});
```

Exactly what happens, in order:

1. A connection is taken from the pool and `BEGIN` is issued (kysely default; no isolation level is set, so
   Postgres's default READ COMMITTED applies).
2. `SELECT set_config('app.current_user_id', $1, true);` with `$1` bound to the user's numeric id (the driver
   sends it as text, e.g. `'42'`). The third argument `true` makes it **transaction-local**: it vanishes at
   COMMIT/ROLLBACK and cannot leak to the next user of the pooled connection.
3. When `userId` is `undefined` (signed-out caller; many actions pass `currentUser?.id`), the driver binds SQL
   NULL. The helpers then see no user (4.1). The test helper models the same case by binding the empty
   string (`tests/helpers/testDatabase.ts:106-108`).
4. The callback runs every query on that transaction handle. Queries it issues in parallel
   (`Promise.all`, e.g. `lib/db_actions/competition-scores.ts:83`) are still serialised on the one connection.
5. Callback returns: `COMMIT`, value returned. Deferred constraints (4.5, 4.6) fire here, so a commit can fail.
6. Callback throws, or any query fails: `ROLLBACK`, and the error propagates to the caller unchanged
   (`lib/db-helpers.test.ts:41,77`). There are no savepoints and no retries.

`withRLSAction` is the same, for callbacks that return a `ServerActionResult`: if the callback *returns*
`{ success: false }`, it throws an internal sentinel to force a `ROLLBACK` and then returns that failure
result to the caller (`lib/db-helpers.ts:79-88`). So "returned an error" also means "nothing was written".

Other facts:

- The id passed is the **effective** user: during admin impersonation `getUserFromCookies` returns the
  impersonated user (`lib/get-user.ts:94-111`), so RLS sees the impersonated id. The one exception is the
  active-day recorder, which always uses the real user (`lib/get-user.ts:86-90`).
- No role is switched and no other setting is set. `app.current_user_id` is the entire session context.
- The setting is trusted completely: anything that can run SQL as `app_user` can claim any user id. The
  security boundary is the app server, not the database.
- A consequence of step 2 being transaction-local: the app is compatible with a transaction-mode pooler.

### 5.4 Policies (end state, verbatim)

Reminder on semantics: `USING` filters which existing rows a command can see/affect (silently);
`WITH CHECK` validates new row versions and raises 42501 `new row violates row-level security policy for
table "<t>"` on failure (the phrase the tests match, e.g.
`tests/integration/choice-props-rls.integration.test.ts:209`). `FOR ALL` applies to SELECT, INSERT, UPDATE and
DELETE. `INSERT ... RETURNING` and `ON CONFLICT` also require the row to pass a SELECT policy.

#### `props`

```sql
-- M:1788307200000:55-78
CREATE POLICY view_props ON props
FOR SELECT
USING (
  -- Personal props: owner only
  (user_id IS NOT NULL AND user_id = current_user_id())
  -- Public props (no user, and a competition everyone can see)
  OR (
    user_id IS NULL
    AND (
      competition_id IS NULL
      OR EXISTS (
        SELECT 1 FROM competitions c
        WHERE c.id = props.competition_id AND c.is_private = FALSE
      )
    )
  )
  -- Private competition props: members only
  OR (
    competition_id IS NOT NULL
    AND is_competition_member(competition_id)
  )
  -- System admins see all
  OR is_current_user_admin()
);

-- M:1788307200000:82-104
CREATE POLICY create_props ON props
FOR INSERT
WITH CHECK (
  -- Personal props
  (user_id IS NOT NULL AND user_id = current_user_id())
  -- Public competition props (system admin only for now)
  OR (
    user_id IS NULL
    AND competition_id IS NOT NULL
    AND EXISTS (
      SELECT 1 FROM competitions c
      WHERE c.id = props.competition_id AND c.is_private = FALSE
    )
    AND is_current_user_admin()
  )
  -- Private competition props: competition admins only
  OR (
    competition_id IS NOT NULL
    AND is_competition_admin(competition_id)
  )
  -- System admins
  OR is_current_user_admin()
);

-- M:1769364811701:163-175
CREATE POLICY update_props ON props
FOR UPDATE
USING (
  (user_id IS NOT NULL AND user_id = current_user_id())
  OR (competition_id IS NOT NULL AND is_competition_admin(competition_id))
  OR is_current_user_admin()
)
WITH CHECK (
  (user_id IS NOT NULL AND user_id = current_user_id())
  OR (competition_id IS NOT NULL AND is_competition_admin(competition_id))
  OR is_current_user_admin()
);

-- M:1769364811701:179-186
CREATE POLICY delete_props ON props
FOR DELETE
USING (
  (user_id IS NOT NULL AND user_id = current_user_id())
  OR (competition_id IS NOT NULL AND is_competition_admin(competition_id))
  OR is_current_user_admin()
);
```

Effect: anyone, including anonymous, reads props of public competitions and standalone public props. A
personal prop is visible only to its owner and site admins. Private-competition props are visible to members
and site admins. Site admins see **other people's personal props** at this layer; the MCP tools and
"member"-view reads narrow that in app code (`lib/core/views.ts:1-10`).

#### `resolutions`

```sql
-- M:1788307200000:109-136
CREATE POLICY view_resolutions ON resolutions
FOR SELECT
USING (
  -- Personal prop resolutions
  (resolutions.user_id IS NOT NULL AND resolutions.user_id = current_user_id())
  -- Public resolutions (via prop visibility)
  OR EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolutions.prop_id
      AND p.user_id IS NULL
      AND (
        p.competition_id IS NULL
        OR EXISTS (
          SELECT 1 FROM competitions c
          WHERE c.id = p.competition_id AND c.is_private = FALSE
        )
      )
  )
  -- Private competition resolutions: must be a member
  OR EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolutions.prop_id
      AND p.competition_id IS NOT NULL
      AND is_competition_member(p.competition_id)
  )
  -- System admins
  OR is_current_user_admin()
);

-- M:1795095727135:31-64
CREATE POLICY manage_resolutions ON resolutions
FOR ALL
USING (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolutions.prop_id
      AND (
        -- Personal prop owner
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        -- Competition admin
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_admin(p.competition_id)
        )
      )
  )
  -- System admins
  OR is_current_user_admin()
)
WITH CHECK (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolutions.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_admin(p.competition_id)
        )
      )
  )
  OR is_current_user_admin()
);
```

Effect: a resolution may be written by the owner of a personal prop, an admin of the prop's competition, or a
site admin. A public competition has no members, so only site admins resolve its props. Ownership is read
from the **prop**, not from `resolutions.user_id`; the earlier form let anyone who could see a prop resolve it
because the app stamps the writer's own id (`M:1795095727135:8-19`). `view_resolutions` still has a
"resolution's own `user_id` is you" branch (the person who settled a row can read it back).

#### `forecasts`

```sql
-- M:1788307200000:141-173
CREATE POLICY view_forecasts ON forecasts
FOR SELECT
USING (
  -- Own forecasts
  forecasts.user_id = current_user_id()
  -- Forecasts on visible props
  OR EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = forecasts.prop_id
      AND (
        -- Personal prop
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        -- Public prop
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
        -- Private competition member
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_member(p.competition_id)
        )
      )
  )
  -- System admins
  OR is_current_user_admin()
);

-- M:1788307200000:177-205
CREATE POLICY create_forecasts ON forecasts
FOR INSERT
WITH CHECK (
  forecasts.user_id = current_user_id()
  AND EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = forecasts.prop_id
      AND (
        -- Personal prop owner
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        -- Public prop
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
        -- Private competition member (any role can forecast)
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_member(p.competition_id)
        )
      )
  )
);

-- M:1769364811701:337-341
CREATE POLICY update_own_forecasts ON forecasts
FOR UPDATE
USING (forecasts.user_id = current_user_id())
WITH CHECK (forecasts.user_id = current_user_id());

-- M:1769364811701:345-348  (no FOR clause = FOR ALL)
CREATE POLICY admin_all_access ON forecasts
USING (is_current_user_admin())
WITH CHECK (is_current_user_admin());
```

Effect: everyone (including anonymous) can read **every individual forecast on a public prop**, at any time,
before or after the deadline. Members read each other's forecasts in a private competition. A user inserts
and updates only their own forecast. **There is no DELETE policy for ordinary users**: only a site admin can
delete a forecast row. A site admin can insert/update forecasts for anyone. No policy mentions deadlines.

#### `suggested_props`

```sql
-- M:1793418140100:18-27
CREATE POLICY "users_insert_own" ON suggested_props
FOR INSERT
WITH CHECK (
  current_user_id() = suggester_user_id
  AND status IS NULL
  AND decided_by IS NULL
  AND decided_at IS NULL
);

-- M:1768466662120:28-32  (FOR ALL)
CREATE POLICY "admin_all_access" ON suggested_props
USING (is_current_user_admin())
WITH CHECK (is_current_user_admin());
```

Effect: any signed-in user may insert an undecided suggestion as themselves and can never read it back (so
the insert must not use `RETURNING` for a non-admin). Only site admins read, decide or delete.

#### `competitions`

```sql
-- M:1769364811701:24-64
CREATE POLICY view_competitions ON competitions
FOR SELECT
USING (
  is_private = FALSE
  OR is_competition_member(id)
  OR is_current_user_admin()
);

CREATE POLICY create_competitions ON competitions
FOR INSERT
WITH CHECK (current_user_id() IS NOT NULL);

CREATE POLICY update_competitions ON competitions
FOR UPDATE
USING (
  (is_private = TRUE AND is_competition_admin(id))
  OR is_current_user_admin()
)
WITH CHECK (
  (is_private = TRUE AND is_competition_admin(id))
  OR is_current_user_admin()
);

CREATE POLICY delete_competitions ON competitions
FOR DELETE
USING (
  (is_private = TRUE AND is_competition_admin(id))
  OR is_current_user_admin()
);
```

Effect: public competitions are world-readable, anonymous included; this is what the "public" branches of the
other policies rely on. Any signed-in user passes the INSERT check at the database; the app restricts
creation to site admins (`lib/db_actions/competitions.ts:270-274`) and overwrites `created_by_user_id` with
the caller (`:292-294`).

#### `competition_members`

```sql
-- M:1769364811701:76-96
CREATE POLICY view_competition_members ON competition_members
FOR SELECT
USING (
  is_competition_member(competition_id)
  OR is_current_user_admin()
);

CREATE POLICY manage_competition_members ON competition_members
FOR ALL
USING (
  is_competition_admin(competition_id)
  OR is_current_user_admin()
)
WITH CHECK (
  is_competition_admin(competition_id)
  OR is_current_user_admin()
);
```

Effect: members see the roster of their own competitions; competition admins and site admins add, change and
remove members. The database does not stop the last admin being removed or demoted; whatever protection
exists is in the app (and one test pins that an admin can remove the only other admin,
`lib/db_actions/competition-members.container.test.ts:514`).

#### `prop_options`

```sql
-- M:1788307200000:210-232
CREATE POLICY view_prop_options ON prop_options
FOR SELECT
USING (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = prop_options.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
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
        OR (p.competition_id IS NOT NULL AND is_competition_member(p.competition_id))
        OR is_current_user_admin()
      )
  )
);

-- M:1788220800000:180-203
CREATE POLICY manage_prop_options ON prop_options
FOR ALL
USING (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = prop_options.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        OR (p.competition_id IS NOT NULL AND is_competition_admin(p.competition_id))
      )
  )
  OR is_current_user_admin()
)
WITH CHECK (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = prop_options.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        OR (p.competition_id IS NOT NULL AND is_competition_admin(p.competition_id))
      )
  )
  OR is_current_user_admin()
);
```

#### `forecast_options`

```sql
-- M:1788307200000:237-266
CREATE POLICY view_forecast_options ON forecast_options
FOR SELECT
USING (
  EXISTS (
    SELECT 1 FROM forecasts f
    WHERE f.id = forecast_options.forecast_id
      AND (
        f.user_id = current_user_id()
        OR EXISTS (
          SELECT 1 FROM props p
          WHERE p.id = f.prop_id
            AND (
              (p.user_id IS NOT NULL AND p.user_id = current_user_id())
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
              OR (p.competition_id IS NOT NULL AND is_competition_member(p.competition_id))
            )
        )
      )
  )
  OR is_current_user_admin()
);

-- M:1788220800000:238-247
CREATE POLICY manage_forecast_options ON forecast_options
FOR ALL
USING (
  EXISTS (SELECT 1 FROM forecasts f WHERE f.id = forecast_options.forecast_id AND f.user_id = current_user_id())
  OR is_current_user_admin()
)
WITH CHECK (
  EXISTS (SELECT 1 FROM forecasts f WHERE f.id = forecast_options.forecast_id AND f.user_id = current_user_id())
  OR is_current_user_admin()
);
```

Effect: unlike the header row, a user **can** delete their own option rows (FOR ALL), which the app does on
every re-save (`lib/db_actions/forecasts.ts:398-401`).

#### `resolution_options`

```sql
-- M:1788307200000:273-302
CREATE POLICY view_resolution_options ON resolution_options
FOR SELECT
USING (
  EXISTS (
    SELECT 1 FROM resolutions r
    WHERE r.id = resolution_options.resolution_id
      AND (
        (r.user_id IS NOT NULL AND r.user_id = current_user_id())
        OR EXISTS (
          SELECT 1 FROM props p
          WHERE p.id = r.prop_id
            AND p.user_id IS NULL
            AND (
              p.competition_id IS NULL
              OR EXISTS (
                SELECT 1 FROM competitions c
                WHERE c.id = p.competition_id AND c.is_private = FALSE
              )
            )
        )
        OR EXISTS (
          SELECT 1 FROM props p
          WHERE p.id = r.prop_id
            AND p.competition_id IS NOT NULL
            AND is_competition_member(p.competition_id)
        )
        OR is_current_user_admin()
      )
  )
);

-- M:1795095727135:69-99
CREATE POLICY manage_resolution_options ON resolution_options
FOR ALL
USING (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolution_options.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_admin(p.competition_id)
        )
      )
  )
  OR is_current_user_admin()
)
WITH CHECK (
  EXISTS (
    SELECT 1 FROM props p
    WHERE p.id = resolution_options.prop_id
      AND (
        (p.user_id IS NOT NULL AND p.user_id = current_user_id())
        OR (
          p.competition_id IS NOT NULL
          AND is_competition_admin(p.competition_id)
        )
      )
  )
  OR is_current_user_admin()
);
```

#### `notification_preferences`

```sql
-- M:1789775726531:50-61
CREATE POLICY read_all_notification_preferences ON notification_preferences
FOR SELECT
USING (true);

CREATE POLICY write_own_notification_preferences ON notification_preferences
FOR ALL
USING (user_id = current_user_id())
WITH CHECK (user_id = current_user_id());
```

Effect: anyone, anonymous included, can read everyone's preferences. That is deliberate: a prop's author
resolves the audience for a new-prop email and must see that another member opted out
(`M:1789775726531:19-25`). Writes are own rows only.

#### `user_active_days`

```sql
-- M:1793420000000:49-59
CREATE POLICY record_own_active_day ON user_active_days
FOR INSERT
WITH CHECK (user_id = current_user_id());

CREATE POLICY read_own_or_admin_active_days ON user_active_days
FOR SELECT
USING (user_id = current_user_id() OR is_current_user_admin());
```

Effect: insert-only for the user themselves; no UPDATE or DELETE policy exists, so rows only disappear by the
cascade from deleting the user. Reading own rows is required, not a feature: the recorder's
`INSERT ... ON CONFLICT DO NOTHING` is checked against SELECT policies (`M:1793420000000:16-22`).

#### The fail-open lesson (must survive the port)

Sub-selects written directly in a policy are evaluated as the querying role and are themselves RLS-filtered.
The original "is this competition private?" test was `NOT EXISTS (... c.is_private = TRUE)`; a non-member
cannot see a private competition row, so the `NOT EXISTS` was true and every private competition's props,
forecasts, resolutions and option rows were readable by anyone. The fix is the positive form
`EXISTS (... c.is_private = FALSE)` in eight policies (`M:1788307200000:4-49`). Any reimplementation of these
rules outside Postgres must keep "private unless provably public".

### 5.5 Where RLS is deliberately not in play

There is no `BYPASSRLS` role, no `SET ROLE`, and no second "admin" connection in application code. RLS is
avoided only in these ways:

| Mechanism | Where | Why it sees everything |
|---|---|---|
| Tables with no RLS, read/written through the bare `db` (no transaction, no `set_config`) | `users`/`v_users`: `lib/get-user.ts:99,167`, `lib/mcp/auth.ts:135`, `lib/auth/impersonation.ts:57`, `lib/db_actions/users.ts:45,94,169,250`, `lib/db_actions/identity-login-flag.ts:17,63,77,127`, `lib/db_actions/admin-email.ts:91`. `feature_flags`: `lib/core/feature-flags.ts:16`, `lib/db_actions/feature_flags.ts:74,124,180`. `categories`: `lib/core/categories.ts:24` | The session lookup must run before any user is known, so it cannot be behind a user-keyed policy (`types/db_types.ts:55-60`). Authorization for these is application code |
| `SECURITY DEFINER` functions and triggers | 4.1, 4.4, 4.5 | Run as the owner, who is exempt |
| Site-admin branch `is_current_user_admin()` in policies | every RLS table except `notification_preferences` (and `user_active_days` for SELECT only) | Not a bypass but the reason admin pages can read everything through `withRLS`; the admin Stats page depends on it (`lib/admin-stats.ts:126-132`) |
| Owner connections | migrations; `scripts/merge-duplicate-user.ts:33-45` (`ADMIN_DATABASE_URL`); `sql_scripts/*.sql` run by hand; tests' `getTestDb()` | Owner is exempt |

Everything else goes through `withRLS`/`withRLSAction`: `lib/core/{competitions,props,suggested-props}.ts`,
`lib/db_actions/{admin-announcement,admin-stats,competition-members,competition-scores,competitions,
forecasts,notification-preferences,prop-options,props,suggested-props}.ts`, `lib/active-days.ts`,
`lib/admin-stats.ts`, `lib/notifications/prop-added.ts`, and `app/api/unsubscribe/route.ts:43` (which acts as
the user named in a signed link, with no session).

---

## 6. Connection handling

Source: `lib/database-factory.ts`, `lib/database.ts`.

| Aspect | Value |
|---|---|
| Driver / builder | `pg` ^8.23.1 `Pool` under kysely ^0.29.9 `PostgresDialect` (`package.json:45,51`) |
| Instance | One module-level singleton, created at import (`lib/database.ts:3`). Importing it without a URL throws |
| Pool size | `max: 10` (`lib/database-factory.ts:41`). Nothing else is set, so `pg` defaults apply: connections are opened lazily, idle ones close after 10 s, there is no connect timeout and no statement timeout |
| URL selection | `NODE_ENV === "test"` and `TEST_USE_CONTAINERS === "true"`: `TEST_DATABASE_URL` (error if unset, `:15-22`). Otherwise `DATABASE_URL` (error `DATABASE_URL environment variable is required. Please set it in your .env.local file.`, `:24-30`) |
| SSL | `false` when the connection string **contains the substring `localhost`**; otherwise `{ rejectUnauthorized: false }` (TLS on, certificate not verified) (`:33-36`) |
| Per-connection setup | None for the app. (The migration runner sets `lock_timeout`; section 7.) |
| Transactions | Only via `withRLS`/`withRLSAction`; default isolation; one connection per call |
| Shutdown | The app never calls `db.destroy()` |

Environment variables that name a database:

| Variable | Used by | Role |
|---|---|---|
| `DATABASE_URL` (app container) | the app | `app_user`. From secret `haruspex_{env}_database_url` (`k8s/haruspex-staging/secret-provider-class.yaml:9-10`, `deployment-patch.yaml:56-60`) |
| `DATABASE_URL` (initContainer) | the migration runner | owner, Neon direct host. From secret `haruspex_{env}_migrate_database_url` via `haruspex-{env}-migrate-secrets` (`k8s/haruspex-staging/secret-provider-class-migrate.yaml`, `deployment-patch.yaml:42-47`). Same variable name, different value, different container |
| `DATABASE_URL` (build) | `next build` | Dummy `postgresql://dummy:dummy@localhost:5432/dummy` so the import does not throw; never connected (`Dockerfile:39-41`) |
| `DATABASE_URL` (laptop) | `npm exec kysely migrate up`, `ENV=... npm run dev` | whatever the developer supplies; migrations need an owner |
| `ADMIN_DATABASE_URL` | `local-pg-container.yaml:31` (source of the `pg_dump`), `scripts/merge-duplicate-user.ts:33` | owner of the source database |
| `TEST_DATABASE_URL`, `TEST_RLS_DATABASE_URL` | tests | owner / `app_user`, set by `tests/globalSetup.ts:95-96` |

Outside Kubernetes (`K8S !== "1"`) env files are loaded by `instrumentation.ts:5-9` before anything touches the
database; in Kubernetes the values come from the configmap (`K8S: "1"`, `k8s/haruspex-base/configmap.yaml:6`)
and secrets.

Neon specifics:

- Databases are external Neon Postgres; the cluster holds no state.
- Neon's pooled host (hostname containing `-pooler`) is PgBouncer in transaction mode. The **migration
  runner refuses it** (`lib/migrations/runner.ts:238-251`) because kysely's session-level advisory lock would
  not survive. The app's own URL is not constrained by any code; the repo does not say which host it uses.
  The app's design (transaction-local `set_config`, no session state, no named prepared statements issued by
  app code) is compatible with either.
- TLS is required by Neon and is on for any non-`localhost` URL, without certificate verification.
- Preview environments get their own Neon branch cut from staging's schema (`README.md:364-366`).
- Test and local Postgres versions differ: tests use `postgres:16-alpine` (`tests/globalSetup.ts:26`), the
  local copy uses `postgres:17` (`local-pg-container.yaml:3`). The schema uses `UNIQUE NULLS NOT DISTINCT`
  and `security_invoker` views, which need PostgreSQL 15 or later.

Driver type mapping the app relies on: `timestamptz` to JS `Date`; `date` to a JS `Date` at *local* midnight
(hence "never read it raw", `types/db_types.ts:175-178`); `numeric` and `bigint` (so `AVG(...)`, `COUNT(*)`,
and `score`/`forecast` wherever the column is `numeric`) arrive as **strings** and are converted with
`Number()` (`lib/db_actions/competition-scores.ts:127-128,166,332`); `float8` arrives as a number.

---

## 7. Migrations as a system

### 7.1 Authoring

- Files live in `migrations/` as `<epoch-ms>_<description>.ts`, each exporting `up(db)` and `down(db)` taking
  a `Kysely<any>`. Created with `npm exec kysely migrate make <description>` (`README.md:325-332`); kysely-ctl
  is configured with the app's own `db` and no overrides (`.config/kysely.config.ts:1-4`), so it connects with
  `DATABASE_URL` and uses kysely's default table names.
- **The migration's name is the file name without `.ts`** and is what is stored in the tracking table
  (`scripts/generate-migration-manifest.ts:37-43`). Only `.ts` files count.
- Order is plain string sort of the names. Several recent prefixes are hand-picked round numbers
  (`1788220800000`, `1788307200000`, ...), not real creation times; only sort order matters.
- After adding one, regenerate the manifest: `npx tsx scripts/generate-migration-manifest.ts`, and commit it
  (`README.md:334-341`). `lib/migrations/manifest.test.ts` re-renders it and compares byte for byte.
- Migrations contain data changes as well as DDL (seed competitions, a feature-flag row, a notes back-fill).
- Bot pull requests may not touch migrations (`CLAUDE.md`, "Software factory").

### 7.2 The tracking tables (kysely defaults)

Created by kysely's `Migrator` on first run; shapes from `node_modules/kysely/dist/migration/migrator.js:324-350`:

```sql
CREATE TABLE kysely_migration (
  name      varchar(255) NOT NULL PRIMARY KEY,   -- file name without ".ts"
  timestamp varchar(255) NOT NULL                -- ISO-8601 string of when it was applied
);
CREATE TABLE kysely_migration_lock (
  id        varchar(255) NOT NULL PRIMARY KEY,
  is_locked integer NOT NULL DEFAULT 0
);
INSERT INTO kysely_migration_lock (id, is_locked) VALUES ('migration_lock', 0);
```

- The name `kysely_migration` is pinned as `MIGRATION_TABLE` (`lib/migrations/check.ts:39`) and asserted
  against a real migrated database (`lib/migrations/check.integration.test.ts:46`).
- On Postgres kysely serialises runs with `pg_advisory_lock(3853314791062309107)` taken on the session
  (`node_modules/kysely/dist/dialect/postgres/postgres-adapter.js:4-27`), not with `is_locked`.
- kysely refuses to run when the table lists a name the provider does not have (`corrupted migrations:
  previously executed migration X is missing`) or when a new name would sort before an applied one
  (`migrator.js:525-533`).
- Production's table holds exactly the 47 names in `lib/migrations/manifest.ts:12-60` and has never held
  `00000000_bootstrap` (`README.md:509-513`).
- A reimplementation that keeps this database must either keep writing this table in this shape or migrate
  the tracking data deliberately; while the Next.js app is still deployed against the same database, any
  extra or missing name stops it from booting.

### 7.3 The startup migration check

Sources: `instrumentation.ts:11-18`, `lib/migrations/startup.ts`, `lib/migrations/check.ts`.

- Runs once per server boot from `register()`, only when `NEXT_RUNTIME === "nodejs"`, after env loading. Runs
  in every environment including local `next dev` (`README.md:380-390`).
- Uses the app's own connection (`app_user`): `select name from "kysely_migration"`
  (`lib/migrations/check.ts:46-53`).
- Compares the **set of names** with `MIGRATION_MANIFEST`. Timestamps and order are ignored. Names in the
  manifest but not the table = "database is behind"; names in the table but not the manifest = "database is
  ahead". Either is a failure (`lib/migrations/check.ts:67-118`).
- If the table cannot be read at all (does not exist, no privilege, database down) that is also a failure,
  with a message that says so and includes the driver's error (`lib/migrations/check.ts:131-152`).
- On failure it writes the message to file descriptor 2 with a synchronous write and calls
  `process.exit(1)`. It does not throw, because Next.js swallows a throw from `register()` and would keep
  serving 500s, including on `/api/health` (`lib/migrations/startup.ts:17-41`).
- It never applies migrations.

Failure message shape (`lib/migrations/check.ts:83-115`):

```
Database schema does not match the migrations this build was compiled with.

  This build expects N migration(s), newest: <name>
  The database has  M migration(s), newest: <name>

  Missing from the database — the database is behind this build (k):
    - <name>
  Applied in the database but unknown to this build — the database is ahead of this build (k):
    - <name>

  Fix: migrate this database. ...
```

The manifest (`lib/migrations/manifest.ts`) is a generated, committed TypeScript array of names. It exists
because the runtime image has no `migrations/` directory and no kysely-ctl; it is committed rather than
built so that `next dev`, vitest, eslint and `tsc` work on a fresh checkout (`README.md:392-402`).

### 7.4 The migration runner (what the initContainer runs)

Sources: `scripts/build-migration-runner.ts`, `lib/migrations/runner.ts`, `Dockerfile:59-69`, `package.json:8-9`.

Build:

- `npm run build` = `npm run build:migrate && next build`. `build:migrate` generates an entry file with one
  static import per file in `migrations/`, asserts that set equals the manifest (build fails otherwise,
  `scripts/build-migration-runner.ts:82-102`), and bundles it with `lib/migrations/runner.ts`, `kysely` and
  `pg` using esbuild (ESM, `platform: node`, `target: node24`, `pg-native` external, a `createRequire` banner)
  into `dist/migrate/index.js`, plus a `dist/migrate/package.json` containing `"type": "module"` (`:119-153`).
- The Dockerfile copies `dist/migrate` to `/app/migrate` (`Dockerfile:69`).

What the initContainer relies on being in the image: `node` (image is `node:24-alpine`),
`/app/migrate/index.js`, `/app/migrate/package.json`, a non-root user with uid 1001 (`Dockerfile:50,71`,
matching `runAsUser: 1001`), and nothing from `node_modules`. Command: `["node", "/app/migrate/index.js"]`.
Input: the `DATABASE_URL` environment variable only.

Run (`runMigrationCli`, `runMigrations`):

1. `DATABASE_URL` unset: message, exit 1 (`runner.ts:375-387`).
2. Hostname contains `-pooler`: refuse, exit 1 (`runner.ts:389-393`).
3. Log `Migrating <database> on <host>` with credentials stripped (`runner.ts:79-87,395`).
4. Open a pool with `max: 1`; SSL off when the URL contains `localhost` or `127.0.0.1`, else
   `{ rejectUnauthorized: false }`; every new connection runs `set lock_timeout = 5000`
   (`runner.ts:132-151`, `LOCK_WAIT_MS` at `:102`).
5. Refuse unless the compiled migration names are exactly the manifest (`checkCompiledSet`, `:169-214`).
6. `Migrator.migrateToLatest()` with the compiled set. On Postgres the whole batch is one transaction, so a
   failure rolls back every migration of that run; this is also why `CREATE INDEX CONCURRENTLY` cannot be
   used in a migration (`README.md:468-472`).
7. Print one line per migration (`  Success     <name>`), then classify any error:
   database ahead of the build (kysely's "previously executed migration ... is missing"), lock timeout
   (SQLSTATE `55P03`, with a hint query against `pg_stat_activity`), or anything else (stack trace)
   (`runner.ts:291-339`). All exit 1.
8. Post-condition: run the app's own `verifyMigrations`; if it fails, exit 1 (`runner.ts:341-355`).
9. Exit 0 with `Already up to date (47 migrations).` or `Applied k migration(s); database is at 47 migrations.`

Exit codes are the entire contract: 0 means "migrated and the app will boot"; 1 means anything else
(`README.md:436-444`). Waiting for another runner is not cut short by the 5 s `lock_timeout`: kysely sets
its own one-hour timeout for the advisory-lock statement, so a second pod waits for the first
(`runner.ts:126-130`, `postgres-adapter.js:5,20`).

### 7.5 How migrations are applied, by environment

| Environment | Who applies | As which role | How |
|---|---|---|---|
| Local copy | developer | whatever `DATABASE_URL` is | `DATABASE_URL='...' npm exec kysely migrate up` (`README.md:349-353`). The local copy is made by `pg_dump --no-owner --no-acl` from `ADMIN_DATABASE_URL` into a `postgres:17` container on port 2345, then `app_user` is created (`local-pg-container.yaml:27-39`); since it is a dump of an already-migrated database it arrives with its `kysely_migration` rows |
| Staging | `migrate` initContainer on every pod start | `neondb_owner`, Neon direct host, secret `haruspex_staging_migrate_database_url` | Same image as the app container (the ArgoCD image override rewrites both because the image name matches, `k8s/haruspex-staging/deployment-patch.yaml:17-26`). Staging deploys automatically on every push to `main` |
| Prod | same, from `k8s/haruspex-prod/deployment-patch.yaml` | `neondb_owner`, secret `haruspex_prod_migrate_database_url` | A build migrates prod when its first pod starts after `bif promote haruspex` |
| Preview (bifrost) | an initContainer bifrost adds itself; the base manifest has none (`README.md:448-450`) | the migrate role bifrost supplies (`neondb_owner`, per `docs/superpowers/specs/2026-11-26-deploy-time-migrations-design.md:81-83`) on the preview's own Neon branch cut from staging | Same command. Image built by `cloudbuild-preview.yaml` and tagged `preview-<sha>` |
| Tests | `tests/globalSetup.ts:51-58` | container superuser `test_user` | kysely `Migrator` with the bootstrap-prepending provider (7.6), then `app_user` is created and granted |

Operational rules that follow (`README.md:446-488`): the owner credential is mounted only into the
initContainer (separate SecretProviderClass and volume) but shares the pod's service account, so it is not a
hard boundary; a failed migration leaves the new pod in `Init` while old pods keep serving; once a new build
has migrated, a restarted old pod cannot start (its runner sees the database ahead); rolling back the image
after its successor migrated is not possible without migrating down by hand; do not migrate staging or prod
by hand. `k8s/manifests.test.ts` pins the wiring.

### 7.6 The `00000000_bootstrap` trap

`tests/helpers/migrator.ts:44-59` builds a provider that prepends a migration named `00000000_bootstrap`,
loaded from `tests/helpers/000000000000_create-initial-schema.ts`, in front of the real files. It recreates
the pre-migration baseline (plus seed categories and a `System Admin` user with id 1) so the real migrations
have something to alter. It is not a migration: it lives outside `migrations/`, is absent from the manifest,
and production's tracking table has never contained it.

If it were ever bundled into the image, the runner would apply it and the startup check would then reject
the database the runner had just produced. Three guards: the build reads only `migrations/`; the build and
the compiled runner both assert the compiled set equals the manifest; and `lib/migrations/runner.test.ts`
greps the built bundle for seed rows that exist only in the bootstrap file (`README.md:507-518`).

For a rewrite this has a second meaning: **there is no faithful "migration zero"**. A new empty database
cannot be produced from `migrations/` alone, and the test bootstrap is not the production baseline.

---

## 8. Data semantics a reimplementer could get wrong

### 8.1 Timestamps and time zones

- Every instant is `timestamptz`. The server never formats dates in a user's zone; rendering is in the
  browser's zone and there is deliberately no per-user time-zone column (`CLAUDE.md`, "Dates & Timezones").
- `created_at`/`updated_at` default to `now()` (transaction start). See 4.2 for trigger behaviour and the two
  tables without one.
- Deadline comparisons are made in the app against `new Date()` on the app server, not with SQL `now()`:
  a forecast is refused when `closeDate <= now` (`lib/db_actions/forecasts.ts:143-144,247,358-359`); a prop is
  "open" when `closeDate - now > 0` (`lib/prop-status.ts:74-81`). At the exact deadline instant the prop is
  closed.
- `user_active_days.day` is a UTC calendar day, computed as `now.toISOString().slice(0, 10)`
  (`lib/active-days.ts:24-26`) and written as a `'YYYY-MM-DD'` string. Stats queries do their date arithmetic
  in SQL on UTC timestamps, never on the raw `date` (`lib/admin-stats.ts:96-123`).
- Admin statistics bucket by UTC month and by ISO week starting Monday (`lib/admin-stats.ts:60-87`).
- `competitions.forecasts_open_date` defaults to the Unix epoch. The three seeded public competitions carry
  that value.

### 8.2 Deactivation and deletes

- `users.deactivated_at IS NULL` = active. A deactivated user's session lookup returns "no user"
  (`lib/get-user.ts:173-180`), an admin cannot impersonate one (`lib/get-user.ts:105`), and they are left out
  of new-prop and announcement mailings (`lib/notifications/prop-added.ts:44`,
  `lib/notifications/announcement.ts:28`).
- Their rows stay: forecasts still appear in views and leaderboards, memberships remain, and no policy or
  helper function treats them differently. In particular `is_current_user_admin()` would still say yes for a
  deactivated admin; only the app-level session gate stops them.
- No other table has a soft-delete flag. Unresolving a prop deletes the `resolutions` row
  (`lib/db_actions/props.ts:267-270`), which cascades to `resolution_options`.
- Hard-deleting a user is blocked by the non-cascading foreign keys unless every reference is repointed
  first; `scripts/merge-duplicate-user.ts:77-117` does that for `forecasts`, `props`, `resolutions`,
  `suggested_props` and `feature_flags` only.

### 8.3 Settled, voided, open

| Concept | Representation |
|---|---|
| Unresolved | no `resolutions` row for the prop; in views `resolution_id`, `resolution`, `resolution_voided` are all NULL |
| Settled (any way) | a `resolutions` row exists; `resolution_id IS NOT NULL` |
| Answered, binary | `resolution` = true/false, `voided` = false, no option rows |
| Answered, choice (`one_of`/`any_of`) | `resolution` IS NULL, `voided` = false, one `resolution_options` row per option with `outcome` |
| Voided, any kind | `resolution` IS NULL, `voided` = true, no option rows; `score` NULL for everyone |
| Open / past deadline | not stored; derived from the effective deadline and the absence of a resolution |

- Status precedence in the app: voided, then yes/no, then "resolved" (settled with no boolean), then
  deadline (`lib/prop-status.ts:47-82`). A prop settled before its deadline is no longer open
  (`lib/prop-status.ts:124-138`).
- Re-resolving is an UPDATE of the one row (the app requires an explicit `overwrite` flag, otherwise
  `Proposition N already has a resolution`, `lib/core/props.ts:447-457`). Switching between a void and an
  answer replaces `notes` (NULL unless new ones are given) and re-stamps `user_id`
  (`lib/core/props.ts:465-482`).
- The two spellings of the void filter are different on purpose: `resolution_voided IS NOT TRUE` keeps
  unresolved props (used for "props you still owe a forecast on" and for the completeness count,
  `lib/db_actions/forecasts.ts:467`, `lib/db_actions/competition-scores.ts:117,123`);
  `resolution_voided = false` keeps only answered props (`lib/db_actions/forecasts.ts:619`).
- Leaderboard completeness: a user is "complete" when their count of distinct non-voided props forecast is
  at least the competition's count of non-voided props (`lib/db_actions/competition-scores.ts:110-131`).

### 8.4 Personal props

- `props.user_id` set, `competition_id` NULL (CHECK). Category optional. Visible only to the owner and to
  site admins at the database layer.
- The deadline is the prop's own `forecasts_due_date`. Because there is no competition, every
  `competition_*` view column is NULL except `competition_forecasts_close_date`/`_open_date`, which the
  COALESCE fills with the prop's own date. `getPropStatusFromProp` also falls back explicitly
  (`lib/prop-status.ts:99-109`).
- The feature is gated by the `personal-props` flag in app code (`CLAUDE.md`, "Personal Props"); the database
  knows nothing about the flag.
- Forecasts on a personal prop can be created only by its owner (`create_forecasts`).

### 8.5 Public and private competitions, and whose deadline applies

| | Public (`is_private = false`) | Private (`is_private = true`) |
|---|---|---|
| Competition dates | all three required | all three must be NULL |
| Members | none; the trigger rejects them | explicit rows, roles `admin`/`forecaster`; creator is inserted as `admin` in the same transaction (`lib/db_actions/competitions.ts:298-307`) |
| Who can see it and its props | everyone, anonymous included | members and site admins |
| Who can add/edit props | site admins | competition admins, site admins |
| Who can forecast | any signed-in user | members (either role) |
| Who can resolve | site admins | competition admins, site admins |
| Forecast deadline | `COALESCE(props.forecasts_due_date, competitions.forecasts_close_date)`: the prop's own date wins if set, else the season's | the prop's `forecasts_due_date`; NULL means no deadline (always open until settled) |
| Competition status | `upcoming` / `forecasts-open` / `forecasts-closed` / `ended` from the three dates | always `private` (`lib/competition-status.ts:21-45`) |

- The app decides "schedules by prop" from the dates being NULL, not from `is_private`
  (`lib/competition-status.ts:61-67`); today the CHECKs make those identical.
- The app's status helper for a *private* competition reads `prop_forecasts_due_date`; for a public one it
  reads `competition_forecasts_close_date` (already the COALESCE) and then the prop's date
  (`lib/prop-status.ts:105-109`). The write paths check only the view's COALESCE column. For a public
  competition's opening date nothing in the forecast write path checks `forecasts_open_date`
  (`lib/db_actions/forecasts.ts:137-153`).
- `is_private` cannot be changed through the app's update action (silently ignored,
  `lib/db_actions/competitions.container.test.ts:837`); the database would allow it subject to the CHECKs.
- Emailing members about a new prop applies only to private competitions
  (`lib/competition-status.ts:96-102`).

### 8.6 Feature flags

- Storage: `feature_flags(name, user_id, enabled)`, unique on `(name, user_id)` with NULLs not distinct.
- Lookup (`lib/core/feature-flags.ts:16-26`):

```sql
SELECT enabled FROM feature_flags
WHERE name = $1 AND (user_id = $2 OR user_id IS NULL)
ORDER BY user_id NULLS LAST
LIMIT 1   -- kysely executeTakeFirst takes the first row
```

  The user's own row beats the blanket row; no row at all means **disabled**. A database error propagates.
- No RLS; any query as `app_user` can read or change flags. Admin-only access is app code.

### 8.7 `user_active_days`

- One row per user per UTC day on which they made a signed-in request. Written with
  `INSERT ... ON CONFLICT (user_id, day) DO NOTHING` inside `withRLS(userId)` (`lib/active-days.ts:41-46`).
- Each server process keeps an in-memory map of the last day recorded per user, so the database sees at most
  one write per user per day per process; a failed write clears the entry so a later request retries
  (`lib/active-days.ts:21,38-39,47-48`). The write is scheduled after the response and never fails a request.
- Always the real user, never an impersonated one (`lib/get-user.ts:86-90`).
- Insert-only through the app; read by the admin Stats page only. No history exists before the migration.

### 8.8 Notification preferences

- A row means the reader made an explicit choice; no row means "follow the default".
- Defaults live in code (`lib/notifications/types.ts:32-60`): `competition.member_added` = on,
  `competition.prop_added` = on, `admin.announcement` = on. `admin.manual_email` is not optional and can
  never be turned off.
- The effective value inside a recipient query is a correlated sub-select
  (`lib/notifications/preferences.ts:34-38`):

```sql
coalesce((
  select np.enabled
  from notification_preferences np
  where np.user_id = users.id and np.notification_type = $type
), $default)
```

- Changing a default silently moves everyone without a row. The stated procedure is to ship a migration that
  first writes the old value as an explicit row for every user without one
  (`M:1789775726531:9-13`; tripwire in `lib/notifications/types.test.ts`).
- Writing is an upsert that stores the choice even when it equals the default
  (`lib/notifications/preferences.ts:77-93`).
- The unsubscribe link writes through the same function with `withRLS(<user id from the signed token>)`, no
  session (`app/api/unsubscribe/route.ts:43`).

### 8.9 Users and identity

- The join key to the identity provider is `users.idp_user_id` = the token's `sub` (a UUID), unique.
- A user row is created the first time someone signs in to the site; an API token for a person with no row
  is rejected (`CLAUDE.md`, MCP section). `is_admin` is only ever set to false by the app on creation.
- `name`, `email`, `username`, `picture_url` are copies refreshed at each login; `name` is kept when the IdP
  sends none (`lib/db_actions/identity-login-flag.ts:118-124`).

---

## 9. Surprises, quirks and apparent bugs

Schema and migrations

1. **The baseline schema is not in the repo.** The first migration already references `users`
   (`migrations/1731802396765_create-table-suggested-props.ts:7-9`), and
   `migrations/1742986038982_add-flag-personal-props.ts:6` needs a user with id 1. `migrations/` alone cannot
   build a database.
2. **The test baseline differs from production**: it creates `resolutions.resolved_at`, dropped `IF EXISTS`
   by `migrations/1788220800000_add-choice-props.ts:76-81`; it declares `forecasts.forecast` as `decimal`
   (`tests/helpers/000000000000_create-initial-schema.ts:49`) where `docs/schema.png` shows `float8`; it
   makes `users.email` `NOT NULL UNIQUE` (`:25`) where the diagram shows it nullable. Container tests
   therefore run against a slightly different schema from production.
3. **`competitions.forecasts_open_date` keeps `DEFAULT to_timestamp(0)`** after becoming nullable
   (`migrations/1761789015144_alter-table-competitions-rename-forecast-date-columns.ts:18-19`,
   `migrations/1769364781813_private_competitions_schema.ts:32`). Inserting a private competition without
   explicitly passing NULL gets the epoch and violates `private_competitions_no_dates`; pinned as a SURPRISE
   at `lib/db_actions/competitions.container.test.ts:639`.
4. **`competition_forecasts_open_date` is coalesced with the prop's *due* date**
   (`migrations/1795721754183_add-voided-resolutions.ts:160,197`). Looks like a copy of the line above it.
5. **`competition_forecasts_close_date` is misnamed**: it is the effective deadline, prop first
   (`migrations/1795721754183_add-voided-resolutions.ts:159`).
6. **`v_feature_flags` has no `security_invoker`/`security_barrier`**: it was dropped and recreated without
   them (`migrations/1768376738912_complete-idp-migration.ts:68-85`) and never fixed, unlike
   `v_suggested_props` (`migrations/1788480000000_add-notes-to-suggested-props.ts:12-18`). Harmless today
   only because neither underlying table has RLS.
7. **The migration named `enable-rls-on-users-and-suggested-props` does not touch `users`**
   (`migrations/1768466662120_enable-rls-on-users-and-suggested-props.ts:16`). `users` has never had RLS.
8. **`competition_members` and `notification_preferences` have `updated_at` but no trigger**
   (`migrations/1769364781813_private_competitions_schema.ts:77-79`,
   `migrations/1789775726531_notification-preferences.ts:34-36`); correctness depends on
   `lib/db_actions/competition-members.ts:337` and `lib/notifications/preferences.ts:89`.
9. **`set_updated_at` fires on INSERT** and on no-op updates
   (`migrations/1743559965925_alter-tables-add-updated-at-and-created-at-columns.ts:42-47`); the choice
   forecast save depends on the no-op case (`lib/db_actions/forecasts.ts:389-396`).
10. **`SECURITY DEFINER` functions without a pinned `search_path`**: `is_current_user_admin`,
    `current_user_id` (`migrations/1742987477096_enable-rls-on-props-table.ts:7-21`), `is_competition_member`,
    `is_competition_admin` (`migrations/1769364781813_private_competitions_schema.ts:118-137`), `prop_kind_of`,
    `check_forecast_matches_prop_kind` (`migrations/1788220800000_add-choice-props.ts:110-122`). Only the two
    functions touched by the voided migration pin it.
11. **No range check on `forecasts.forecast`**; only `forecast_options.probability` has one
    (`migrations/1788220800000_add-choice-props.ts:58`).
12. **`prop_user_unique` and `name_unique` are declared `NULLS NOT DISTINCT` on NOT NULL columns**
    (`migrations/1734929073136_alter-forecasts-table-make-uniq-constraint.ts:6-10`,
    `migrations/1743287501033_create-table-competitions.ts:23-25`). No effect; needs PG 15+ to replay.
13. **`enforce_private_competition_members` is INSERT-only and RLS-filtered**
    (`migrations/1769364781813_private_competitions_schema.ts:143-162`): updates are unchecked, and a caller
    who cannot see the competition gets the "public competitions" error.
14. **`suggested_props_decision_check` ignores `decided_by`** by design
    (`migrations/1788566400000_add-review-status-to-suggested-props.ts:12-13`).
15. **The score sub-select inner-joins options**, so a partially covered forecast or resolution is scored on
    the overlap only, and `any_of` divides by the overlap count
    (`migrations/1795721754183_add-voided-resolutions.ts:176-186`).
16. **`down()` of the voided migration refuses to run while any void exists**
    (`migrations/1795721754183_add-voided-resolutions.ts:98-105`).
17. **Deleting a prop with forecasts or a resolution, or a competition with props, fails on a foreign key**;
    `deleteProp` does not delete dependants first (`lib/db_actions/props.ts:313`).

Row-level security

18. **Individual forecasts on public props are readable by everyone, anonymous included, at any time**
    (`migrations/1788307200000_fail-closed-private-competition-rls.ts:141-173`).
19. **All notification preferences are readable by everyone, anonymous included**
    (`migrations/1789775726531_notification-preferences.ts:50-54`).
20. **Users cannot delete their own forecast header row**; no DELETE policy besides the admin one
    (`migrations/1769364811701_private_competitions_rls_views.ts:337-348`).
21. **Any signed-in user passes the database INSERT check on `competitions`**
    (`migrations/1769364811701_private_competitions_rls_views.ts:35-38`); only app code limits creation to
    site admins.
22. **Site admins can read every personal prop and its forecasts at the database layer**
    (`migrations/1788307200000_fail-closed-private-competition-rls.ts:76-77`); narrowing is app code
    (`lib/core/views.ts:1-10`).
23. **`is_current_user_admin()` ignores `deactivated_at`**
    (`migrations/1742987477096_enable-rls-on-props-table.ts:7-16`).
24. **Nothing is `FORCE ROW LEVEL SECURITY`**, so any code path that connects as the owner has no policies at
    all. The whole container test suite except the files that opt into `app_user` runs that way
    (`tests/helpers/testDatabase.ts:55-58`).
25. **`withRLS(undefined)` is a normal, supported call** meaning "anonymous" (`lib/db-helpers.ts:22,27`); it
    binds NULL rather than failing.
26. **`types/db_types.ts:114-118` says `resolveProp` serialises on the resolution row**, but there is no
    explicit row lock in `lib/core/props.ts:443-501`; the existence check at `:443-447` and the insert at
    `:495-499` are separated, so two concurrent first-time resolutions race and the loser fails on
    `resolutions_prop_unique` as a generic database error.

Connections, tooling, docs

27. **SSL is decided by a substring test for `localhost`** anywhere in the URL
    (`lib/database-factory.ts:34`); `127.0.0.1` gets TLS in the app but plaintext in the migration runner
    (`lib/migrations/runner.ts:133-135`).
28. **The README's local `DATABASE_URL` (`ethan:ethan`, `README.md:176`) matches no role the compose file
    creates** (`admin`/`admin_pw` and `app_user`/`app_user_pw`, `local-pg-container.yaml:5-6,33`), and the
    README says the copy needs `DATABASE_URL` in `.env.prod` (`README.md:167`) while the compose file reads
    `ADMIN_DATABASE_URL` (`local-pg-container.yaml:31`).
29. **`scripts/merge-duplicate-user.ts:33-34` checks `ADMIN_DATABASE_URL` but its error says `DATABASE_URL`**,
    it uses no SSL options, and it repoints only five tables (`:77-117`), so a user referenced by
    `competitions.created_by_user_id`, `props.created_by_user_id` or `suggested_props.decided_by` would still
    block the final delete.
30. **`npm run test:containers:quick` names a file that does not exist**
    (`package.json:14`, `tests/integration/users.integration.test.ts`).
31. **`README.md:244-249` still advertises "PostgreSQL 16 (matches production)" and "password hashing"
    tests**; the app stores no passwords, and the local copy uses Postgres 17.
32. **Stale comments about the image**: `lib/migrations/check.ts:20-22` and
    `scripts/generate-migration-manifest.ts:5-7` say the runtime image contains only `.next/standalone` and
    `.next/static`; it also contains `/app/migrate` (`Dockerfile:69`). `Dockerfile:66` says only previews run
    the initContainer; staging and prod do too.
33. **`docs/schema.png` is roughly a year and a half out of date** (shows `logins`, `invite_tokens`,
    `password_reset_tokens`, `competitions.forecasts_due_date`) yet is the README's schema diagram
    (`README.md:157-159`).
34. **Server actions surface database rule violations as a generic `DATABASE_ERROR`**: several CHECKs are the
    only validation for some inputs, pinned as SURPRISE tests at
    `lib/db_actions/competitions.container.test.ts:619,659,969`.
35. **Sorting and counting in JS of values the driver returns as strings**: aggregates are wrapped in
    `Number()` at each call site (`lib/db_actions/competition-scores.ts:127-128,166`); a port with typed
    scanning must not carry the string handling over, and must not lose it where the column is `numeric`.

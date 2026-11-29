/**
 * The rows every smoke check starts from. Written through the owner
 * connection, so row-level security does not get in the way of seeding.
 */
import type { Kysely } from "kysely";

import type { Database, PropOption } from "@/types/db_types";
import {
  TestDataFactory,
  type TestCompetition,
  type TestProp,
  type TestUser,
} from "../../tests/helpers/testFactories";

export type { TestCompetition, TestProp, TestUser };

/** A choice prop and its options, in position order. */
export interface ChoiceProp {
  prop: TestProp;
  options: PropOption[];
}

export interface Seed {
  user: TestUser;
  /** A site admin (`users.is_admin`). */
  admin: TestUser;
  /**
   * Public and open for forecasting. It has no members: the schema refuses
   * members on a public competition (trigger check_competition_is_private), and
   * every user may see and forecast in one.
   */
  competition: TestCompetition;
  /** Binary, in `competition`, unresolved, with no forecasts. */
  openProp: TestProp;
  /** Binary, in `competition`, resolved yes, with an 80% forecast from `user`. */
  resolvedProp: TestProp;
  /**
   * A second public competition for the standings check, so that check does
   * not depend on whether the forecast check has run. Its one prop is
   * resolved yes with an 80% forecast from `user`: `user` has forecast every
   * prop in it, so they are ranked there, with a Brier score of 0.040.
   */
  standingsCompetition: TestCompetition;
  /** A third public competition for the resolve check, which changes it. */
  resolveCompetition: TestCompetition;
  /** Binary, unresolved, in `resolveCompetition`. */
  resolvableProp: TestProp;
  /**
   * Private, with `user` as its one member (a forecaster). Private
   * competitions keep their deadlines on each prop, so its dates are null.
   */
  privateCompetition: TestCompetition;
  /** Binary, unresolved, in `privateCompetition`, due in the future. */
  privateProp: TestProp;
  /**
   * `user`'s own prop, in no competition. The `personal-props` feature flag is
   * on for `user`, so their personal-props pages render.
   */
  personalProp: TestProp;

  // --- people with their own session, one per spec that changes them -----

  /** Deactivated and reactivated by an admin in `deactivate-user.e2e.ts`. */
  deactivatable: TestUser;
  /** Has no feature flag at all: `/props` is "Not available" to them. */
  flagless: TestUser;
  /** Given the `personal-props` flag by an admin in `feature-flags.e2e.ts`. */
  flagTarget: TestUser;
  /** Turns a notification off through an unsubscribe link. */
  unsubscriber: TestUser;
  /** Viewed as by the admin in `impersonation.e2e.ts`. */
  impersonationTarget: TestUser;
  /** No session: added to, re-roled in and removed from a competition. */
  memberCandidate: TestUser;

  // --- rows the write checks change, each used by one spec ----------------

  /** Public, open; its props are forecast in `forecast-*.e2e.ts`. */
  forecastCompetition: TestCompetition;
  /** Binary, unresolved, no forecasts: forecast, then changed. */
  binaryForecastProp: TestProp;
  /** one_of with options Red, Green, Blue; no forecasts. */
  oneOfProp: ChoiceProp;
  /** any_of with options Rain, Snow, Sun; no forecasts. */
  anyOfProp: ChoiceProp;

  /** Public, open; its props are edited and settled in the admin specs. */
  adminCompetition: TestCompetition;
  /** Binary, unresolved: its claim is edited. */
  editableProp: TestProp;
  /** Binary, unresolved: resolved true. */
  resolveTrueProp: TestProp;
  /** one_of (North, South, East), unresolved: resolved with a winner. */
  resolveChoiceProp: ChoiceProp;
  /** Binary, unresolved: voided. */
  voidProp: TestProp;
  /** Binary, resolved true: unresolved. */
  unresolveProp: TestProp;

  /**
   * Private, `user` a forecaster. Its props' deadlines are their own, so one
   * prop's deadline can pass while the others stay open.
   */
  refusalCompetition: TestCompetition;
  /** Binary, open: its deadline is moved into the past while the page is open. */
  deadlineProp: TestProp;
  /** Binary, open: it is resolved while the page is open. */
  settledProp: TestProp;

  /** Private, `user` its admin: props of each kind are created in it. */
  readerAdminCompetition: TestCompetition;
}

const DAY_MS = 24 * 60 * 60 * 1000;

export async function seed(db: Kysely<Database>): Promise<Seed> {
  const factory = new TestDataFactory(db);
  // The factory records each row it creates for vitest's per-test cleanup, and
  // asks vitest which test is running to do it. There is no vitest here, and
  // no cleanup to do: the database goes away with its container. getTracker()
  // is private, so check it is still there rather than patch nothing.
  const patchable = factory as unknown as { getTracker?: unknown };
  if (typeof patchable.getTracker !== "function") {
    throw new Error(
      "TestDataFactory has no getTracker() to replace; update e2e/support/seed.ts",
    );
  }
  patchable.getTracker = () => ({ trackId() {} });

  // createUser gives each a random UUID as idp_user_id; the minted tokens'
  // `sub` is that value.
  const user = await factory.createUser({
    name: "E2E Reader",
    email: "reader@example.com",
  });
  const admin = await factory.createAdminUser({
    name: "E2E Admin",
    email: "admin@example.com",
  });

  const now = Date.now();
  const competition = await factory.createCompetition({
    name: "E2E Competition",
    is_private: false,
    forecasts_open_date: new Date(now - 7 * DAY_MS),
    forecasts_close_date: new Date(now + 30 * DAY_MS),
    end_date: new Date(now + 60 * DAY_MS),
  });

  const openProp = await factory.createCompetitionProp(competition.id, {
    text: "E2E open prop",
    kind: "binary",
  });

  const resolvedProp = await factory.createCompetitionProp(competition.id, {
    text: "E2E resolved prop",
    kind: "binary",
  });
  await factory.createForecast(user.id, resolvedProp.id, { forecast: 0.8 });
  await factory.createResolution(resolvedProp.id, { resolution: true });

  const standingsCompetition = await factory.createCompetition({
    name: "E2E Standings Competition",
    is_private: false,
    forecasts_open_date: new Date(now - 7 * DAY_MS),
    forecasts_close_date: new Date(now + 30 * DAY_MS),
    end_date: new Date(now + 60 * DAY_MS),
  });
  const standingsProp = await factory.createCompetitionProp(
    standingsCompetition.id,
    { text: "E2E standings prop", kind: "binary" },
  );
  await factory.createForecast(user.id, standingsProp.id, { forecast: 0.8 });
  await factory.createResolution(standingsProp.id, { resolution: true });

  const resolveCompetition = await factory.createCompetition({
    name: "E2E Resolve Competition",
    is_private: false,
    forecasts_open_date: new Date(now - 7 * DAY_MS),
    forecasts_close_date: new Date(now + 30 * DAY_MS),
    end_date: new Date(now + 60 * DAY_MS),
  });
  const resolvableProp = await factory.createCompetitionProp(
    resolveCompetition.id,
    { text: "E2E prop to resolve", kind: "binary" },
  );

  const privateCompetition = await factory.createCompetition({
    name: "E2E Private Competition",
    is_private: true,
    forecasts_open_date: null,
    forecasts_close_date: null,
    end_date: null,
  });
  await db
    .insertInto("competition_members")
    .values({
      competition_id: privateCompetition.id,
      user_id: user.id,
      role: "forecaster",
    })
    .execute();
  const privateProp = await factory.createCompetitionProp(
    privateCompetition.id,
    {
      text: "E2E private prop",
      kind: "binary",
      forecasts_due_date: new Date(now + 7 * DAY_MS),
      resolution_due_date: new Date(now + 30 * DAY_MS),
    },
  );

  await db
    .insertInto("feature_flags")
    .values({ name: "personal-props", user_id: user.id, enabled: true })
    .execute();
  const personalProp = await factory.createPersonalProp(user.id, {
    text: "E2E personal prop",
    kind: "binary",
    forecasts_due_date: new Date(now + 7 * DAY_MS),
    resolution_due_date: new Date(now + 30 * DAY_MS),
  });

  const memberCandidate = await factory.createUser({
    name: "E2E Member Candidate",
    email: "member-candidate@example.com",
  });

  const openSeason = {
    is_private: false,
    forecasts_open_date: new Date(now - 7 * DAY_MS),
    forecasts_close_date: new Date(now + 30 * DAY_MS),
    end_date: new Date(now + 60 * DAY_MS),
  };

  const forecastCompetition = await factory.createCompetition({
    name: "E2E Forecast Competition",
    ...openSeason,
  });
  const binaryForecastProp = await factory.createCompetitionProp(
    forecastCompetition.id,
    { text: "E2E binary prop to forecast", kind: "binary" },
  );
  const oneOfProp = await factory.createChoiceProp(
    "one_of",
    ["Red", "Green", "Blue"],
    { text: "E2E pick-one prop to forecast", competition_id: forecastCompetition.id },
  );
  const anyOfProp = await factory.createChoiceProp(
    "any_of",
    ["Rain", "Snow", "Sun"],
    { text: "E2E pick-any prop to forecast", competition_id: forecastCompetition.id },
  );

  const adminCompetition = await factory.createCompetition({
    name: "E2E Admin Competition",
    ...openSeason,
  });
  const inAdminCompetition = (text: string) =>
    factory.createCompetitionProp(adminCompetition.id, { text, kind: "binary" });
  const editableProp = await inAdminCompetition("E2E prop to edit");
  const resolveTrueProp = await inAdminCompetition("E2E prop to resolve true");
  const resolveChoiceProp = await factory.createChoiceProp(
    "one_of",
    ["North", "South", "East"],
    { text: "E2E pick-one prop to resolve", competition_id: adminCompetition.id },
  );
  const voidProp = await inAdminCompetition("E2E prop to void");
  const unresolveProp = await inAdminCompetition("E2E prop to unresolve");
  await factory.createResolution(unresolveProp.id, { resolution: true });

  const refusalCompetition = await factory.createCompetition({
    name: "E2E Refusal Competition",
    is_private: true,
    forecasts_open_date: null,
    forecasts_close_date: null,
    end_date: null,
  });
  await db
    .insertInto("competition_members")
    .values({
      competition_id: refusalCompetition.id,
      user_id: user.id,
      role: "forecaster",
    })
    .execute();
  const dueLater = {
    kind: "binary" as const,
    forecasts_due_date: new Date(now + 7 * DAY_MS),
    resolution_due_date: new Date(now + 30 * DAY_MS),
  };
  const deadlineProp = await factory.createCompetitionProp(
    refusalCompetition.id,
    { text: "E2E prop whose deadline passes", ...dueLater },
  );
  const settledProp = await factory.createCompetitionProp(
    refusalCompetition.id,
    { text: "E2E prop settled while open", ...dueLater },
  );

  const readerAdminCompetition = await factory.createCompetition({
    name: "E2E Reader-Admin Competition",
    is_private: true,
    forecasts_open_date: null,
    forecasts_close_date: null,
    end_date: null,
  });
  await db
    .insertInto("competition_members")
    .values({
      competition_id: readerAdminCompetition.id,
      user_id: user.id,
      role: "admin",
    })
    .execute();

  const deactivatable = await factory.createUser({
    name: "E2E Deactivatable",
    email: "deactivatable@example.com",
  });
  const flagless = await factory.createUser({
    name: "E2E Flagless",
    email: "flagless@example.com",
  });
  const flagTarget = await factory.createUser({
    name: "E2E Flag Target",
    email: "flag-target@example.com",
  });
  const unsubscriber = await factory.createUser({
    name: "E2E Unsubscriber",
    email: "unsubscriber@example.com",
  });
  const impersonationTarget = await factory.createUser({
    name: "E2E Impersonated",
    email: "impersonated@example.com",
  });

  return {
    memberCandidate,
    forecastCompetition,
    binaryForecastProp,
    oneOfProp,
    anyOfProp,
    adminCompetition,
    editableProp,
    resolveTrueProp,
    resolveChoiceProp,
    voidProp,
    unresolveProp,
    refusalCompetition,
    deadlineProp,
    settledProp,
    readerAdminCompetition,
    deactivatable,
    flagless,
    flagTarget,
    unsubscriber,
    impersonationTarget,
    user,
    admin,
    competition,
    openProp,
    resolvedProp,
    standingsCompetition,
    resolveCompetition,
    resolvableProp,
    privateCompetition,
    privateProp,
    personalProp,
  };
}

/**
 * The rows every smoke check starts from. Written through the owner
 * connection, so row-level security does not get in the way of seeding.
 */
import type { Kysely } from "kysely";

import {
  TestDataFactory,
  type TestCompetition,
  type TestProp,
  type TestUser,
} from "../../db/testing/testFactories";
import type { Database, PropOption } from "../../db/types";
import { IDP_URL } from "./harness";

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

  // --- the mock-truth check (mock-truth.e2e.ts) ---------------------------

  /**
   * Has a session. The admin of `mockTruthRows.competition`, and the
   * forecaster whose forecasts the check reads, so its reads and writes see
   * only rows seeded for it.
   */
  mockTruth: TestUser;
  /** Everything else the mock-truth check reads or writes; nothing else touches these. */
  mockTruthRows: MockTruthRows;
}

/**
 * The rows `mock-truth.e2e.ts` asks the real server about. Each write it
 * makes has a row of its own here, so the order its requests run in never
 * matters, and no other spec sees any of it: the competitions are private
 * and nobody else is a member.
 */
export interface MockTruthRows {
  /** In `competition` as a forecaster: removed from it (E12). */
  memberToRemove: TestUser;
  /** In `competition` as a forecaster: made an admin (E13). */
  memberToPromote: TestUser;
  /** Not in `competition`: added to it (E11); viewed as (E52); emailed (E50). */
  candidate: TestUser;
  /** Deactivated, then marked as a test account, by the admin (E33, E57). */
  deactivatable: TestUser;

  /**
   * Private, `mockTruth` its admin, `memberToRemove` and `memberToPromote`
   * forecasters. Its props each have their own deadline, a week out.
   */
  competition: TestCompetition;
  benchmarkId: number;
  /** Binary, open, forecast by `mockTruth` at 0.3: that forecast is changed (E22). */
  forecastToChange: { prop: TestProp; forecastId: number };
  /** Binary, open, no forecasts: forecast (E21). */
  binaryToForecast: TestProp;
  /** one_of (Yes, No), open, no forecasts: forecast per option (E23). */
  choiceToForecast: ChoiceProp;
  /** one_of (Red, Green, Blue), open, forecast by `mockTruth`: read (E15). */
  openChoice: ChoiceProp;
  /** Binary, resolved true, forecast by `mockTruth` at 0.8, with notes. */
  resolvedBinary: TestProp;
  /** one_of (North, South), resolved North, forecast by `mockTruth`. */
  resolvedChoice: ChoiceProp;
  /** Binary, its text edited (E17). */
  propToEdit: TestProp;
  /** Binary, no forecasts: deleted (E18). */
  propToDelete: TestProp;
  /** any_of (Sun, Rain): its options renamed (E19). */
  optionsToRename: ChoiceProp;
  /** Binary, unresolved: resolved (E27). */
  propToResolve: TestProp;
  /** Binary, resolved: unresolved (E28). */
  propToUnresolve: TestProp;
  /** Binary, resolved: its resolution deleted by id (E29). */
  resolutionToDelete: { prop: TestProp; resolutionId: number };

  /** Private, no members: renamed by the admin (E5). */
  competitionToRename: TestCompetition;
  /** Private, no members, no props: deleted by the admin (E6). */
  competitionToDelete: TestCompetition;

  /**
   * By `mockTruth`, accepted by the admin, with notes: read (E37). (No
   * suggestion here is pending: suggest-prop.e2e.ts expects its own to be
   * the only one left to review.)
   */
  decidedSuggestion: number;
  /** By `mockTruth`, accepted: rejected instead (E39). */
  suggestionToDecide: number;

  /** A per-user flag row (`memberToRemove`), on: turned off (E43). */
  flagToToggle: number;
}

const DAY_MS = 24 * 60 * 60 * 1000;

export async function seed(db: Kysely<Database>): Promise<Seed> {
  const factory = new TestDataFactory(db);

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

  const { mockTruth, mockTruthRows } = await seedMockTruth(db, factory, admin, now);

  return {
    mockTruth,
    mockTruthRows,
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

/** The mock-truth check's rows (see `MockTruthRows`). */
async function seedMockTruth(
  db: Kysely<Database>,
  factory: TestDataFactory,
  admin: TestUser,
  now: number,
): Promise<{ mockTruth: TestUser; mockTruthRows: MockTruthRows }> {
  const mockTruth = await factory.createUser({
    name: "E2E Mock Truth",
    email: "mock-truth@example.com",
  });
  const memberToRemove = await factory.createUser({
    name: "E2E Mock Truth Member",
    email: "mock-truth-member@example.com",
  });
  const memberToPromote = await factory.createUser({
    name: "E2E Mock Truth Promotee",
    email: "mock-truth-promotee@example.com",
  });
  // A username and a picture, so the rosters and user lists carry strings
  // there as well as nulls.
  await db
    .updateTable("users")
    .set({ username: "mock-truth-promotee", picture_url: `${IDP_URL}/avatars/promotee.png` })
    .where("id", "=", memberToPromote.id)
    .execute();
  const candidate = await factory.createUser({
    name: "E2E Mock Truth Candidate",
    email: "mock-truth-candidate@example.com",
  });
  const deactivatable = await factory.createUser({
    name: "E2E Mock Truth Deactivatable",
    email: "mock-truth-deactivatable@example.com",
  });

  // Authors on every row, so `created_by_user_id` and
  // `prop_created_by_user_id` carry numbers here (the older seed rows leave
  // them null).
  const privateSeason = {
    is_private: true,
    forecasts_open_date: null,
    forecasts_close_date: null,
    end_date: null,
    created_by_user_id: admin.id,
  };
  const competition = await factory.createCompetition({
    name: "E2E Mock Truth Competition",
    ...privateSeason,
  });
  await db
    .insertInto("competition_members")
    .values([
      { competition_id: competition.id, user_id: mockTruth.id, role: "admin" },
      { competition_id: competition.id, user_id: memberToRemove.id, role: "forecaster" },
      { competition_id: competition.id, user_id: memberToPromote.id, role: "forecaster" },
    ])
    .execute();

  const due = {
    forecasts_due_date: new Date(now + 7 * DAY_MS),
    resolution_due_date: new Date(now + 30 * DAY_MS),
    created_by_user_id: mockTruth.id,
  };
  const binary = (text: string) =>
    factory.createCompetitionProp(competition.id, { text, kind: "binary", ...due });
  const choice = (kind: "one_of" | "any_of", labels: string[], text: string) =>
    factory.createChoiceProp(kind, labels, { text, competition_id: competition.id, ...due });

  const forecastToChangeProp = await binary("E2E mock-truth forecast to change");
  const forecastToChange = await factory.createForecast(mockTruth.id, forecastToChangeProp.id, {
    forecast: 0.3,
  });
  const benchmark = await db.insertInto("benchmarks").values({ competition_id: competition.id, name: "E2E baseline" }).returning("id").executeTakeFirstOrThrow();
  const binaryToForecast = await binary("E2E mock-truth binary to forecast");
  const choiceToForecast = await choice("one_of", ["Yes", "No"], "E2E mock-truth choice to forecast");
  const openChoice = await choice("one_of", ["Red", "Green", "Blue"], "E2E mock-truth open choice");
  await factory.createChoiceForecast(mockTruth.id, openChoice.prop.id, [
    { optionId: openChoice.options[0].id, probability: 0.5 },
    { optionId: openChoice.options[1].id, probability: 0.3 },
    { optionId: openChoice.options[2].id, probability: 0.2 },
  ]);
  // Somebody else's forecasts, one on a prop still open and one on a settled
  // prop: the first is held back from `mockTruth`, the second is not.
  await factory.createChoiceForecast(memberToPromote.id, openChoice.prop.id, [
    { optionId: openChoice.options[0].id, probability: 0.1 },
    { optionId: openChoice.options[1].id, probability: 0.1 },
    { optionId: openChoice.options[2].id, probability: 0.8 },
  ]);

  const resolvedBinary = await factory.createCompetitionProp(competition.id, {
    text: "E2E mock-truth resolved binary",
    kind: "binary",
    notes: "How it settles: the seed says so.",
    ...due,
  });
  await factory.createForecast(mockTruth.id, resolvedBinary.id, { forecast: 0.8 });
  await factory.createForecast(memberToPromote.id, resolvedBinary.id, { forecast: 0.4 });
  await factory.createResolution(resolvedBinary.id, {
    resolution: true,
    user_id: admin.id,
    notes: "Settled by the seed.",
  });

  const resolvedChoice = await choice("one_of", ["North", "South"], "E2E mock-truth resolved choice");
  await factory.createChoiceForecast(mockTruth.id, resolvedChoice.prop.id, [
    { optionId: resolvedChoice.options[0].id, probability: 0.7 },
    { optionId: resolvedChoice.options[1].id, probability: 0.3 },
  ]);
  await factory.createChoiceResolution(
    resolvedChoice.prop.id,
    [
      { optionId: resolvedChoice.options[0].id, outcome: true },
      { optionId: resolvedChoice.options[1].id, outcome: false },
    ],
    { user_id: admin.id },
  );

  const reference = { benchmark_id: benchmark.id, competition_id: competition.id, updated_by: mockTruth.id };
  await db.insertInto("benchmark_forecasts").values([
    { ...reference, prop_id: resolvedChoice.prop.id, forecast: null },
    { ...reference, prop_id: resolvedBinary.id, forecast: 0.5 },
  ]).execute();
  await db.insertInto("benchmark_probabilities").values(resolvedChoice.options.map((o) => ({
    benchmark_id: benchmark.id, prop_id: resolvedChoice.prop.id, option_id: o.id, probability: 0.5,
  }))).execute();

  const propToEdit = await binary("E2E mock-truth prop to edit");
  const propToDelete = await binary("E2E mock-truth prop to delete");
  const optionsToRename = await choice("any_of", ["Sun", "Rain"], "E2E mock-truth options to rename");
  const propToResolve = await binary("E2E mock-truth prop to resolve");
  const propToUnresolve = await binary("E2E mock-truth prop to unresolve");
  await factory.createResolution(propToUnresolve.id, { resolution: false, user_id: admin.id });
  const resolutionToDeleteProp = await binary("E2E mock-truth resolution to delete");
  const resolutionToDelete = await factory.createResolution(resolutionToDeleteProp.id, {
    resolution: true,
    user_id: admin.id,
  });

  // `mockTruth`'s own prop, so prop lists carry a personal prop
  // (`prop_user_id` set, no competition) as the mocks' do.
  await factory.createPersonalProp(mockTruth.id, {
    text: "E2E mock-truth personal prop",
    kind: "binary",
    ...due,
  });

  const competitionToRename = await factory.createCompetition({
    name: "E2E Mock Truth Competition To Rename",
    ...privateSeason,
  });
  const competitionToDelete = await factory.createCompetition({
    name: "E2E Mock Truth Competition To Delete",
    ...privateSeason,
  });

  const suggest = async (values: {
    prop: string;
    notes?: string;
    status?: "accepted" | "rejected";
  }) =>
    (
      await db
        .insertInto("suggested_props")
        .values({
          suggester_user_id: mockTruth.id,
          prop: values.prop,
          notes: values.notes ?? null,
          status: values.status ?? null,
          decided_by: values.status ? admin.id : null,
          decided_at: values.status ? new Date(now - DAY_MS) : null,
        })
        .returning("id")
        .executeTakeFirstOrThrow()
    ).id;
  const decidedSuggestion = await suggest({
    prop: "E2E mock-truth accepted suggestion",
    notes: "Settle it from the league's own table.",
    status: "accepted",
  });
  const suggestionToDecide = await suggest({
    prop: "E2E mock-truth suggestion to reject",
    status: "accepted",
  });

  // A default row (no user) beside a per-user one, so the flag list has
  // both forms; neither name is one the app reads.
  await db
    .insertInto("feature_flags")
    .values({ name: "mock-truth-default", user_id: null, enabled: false })
    .execute();
  const flagToToggle = (
    await db
      .insertInto("feature_flags")
      .values({ name: "mock-truth-flag", user_id: memberToRemove.id, enabled: true })
      .returning("id")
      .executeTakeFirstOrThrow()
  ).id;

  return {
    mockTruth,
    mockTruthRows: {
      memberToRemove,
      memberToPromote,
      candidate,
      deactivatable,
      competition,
      forecastToChange: { prop: forecastToChangeProp, forecastId: forecastToChange.id },
      benchmarkId: benchmark.id,
      binaryToForecast,
      choiceToForecast,
      openChoice,
      resolvedBinary,
      resolvedChoice,
      propToEdit,
      propToDelete,
      optionsToRename,
      propToResolve,
      propToUnresolve,
      resolutionToDelete: { prop: resolutionToDeleteProp, resolutionId: resolutionToDelete.id },
      competitionToRename,
      competitionToDelete,
      decidedSuggestion,
      suggestionToDecide,
      flagToToggle,
    },
  };
}

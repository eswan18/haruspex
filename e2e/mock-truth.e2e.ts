/**
 * The mock-truth check: the frontend's mock API (the MSW handlers in
 * web/src/mocks, which every frontend test runs against) may not say
 * anything the real server does not.
 *
 * No browser. For every route the Go server registers under /api/v1
 * (api/internal/api/testdata/routes.json, kept current by a Go test), each
 * case below makes one request of the real server, with a seeded session
 * where it needs one, and the same request of every mock handler for that
 * route, invoked directly; then compares status and JSON shape (rules in
 * e2e/support/mock-truth/shape.ts; the reasoning in
 * docs/rewrite/notes/mock-truth.md). It also fails when a mock handler has
 * no real route, when a real route has no mock handler, and when a refusal
 * a mock models (an `apiError(...)` in web/src/mocks) is never exercised.
 *
 * The handlers are imported, not listed: every `*Handlers` factory exported
 * from web/src/mocks is called with its defaults, so a new handler is
 * checked the day it is written. What is listed here is how to ask each
 * real route (CASES, keyed by route) and the deliberate exceptions
 * (EXCLUSIONS). Writes touch only rows seeded for this check
 * (`Seed.mockTruthRows`), so the order of requests never matters.
 *
 * Set MOCK_TRUTH_NOTES=1 to print the notes too: what could not be
 * compared but does not fail (a primitive that is only ever null on one
 * side, a list the mock leaves empty).
 */
import crypto from "node:crypto";

import { ownerQuery } from "./support/db";
import { test } from "./support/fixtures";
import { APP_JWT_SECRET, readSeed, type SeedFile } from "./support/harness";
import {
  askMock,
  askReal,
  compareAnswers,
  describeRequest,
  formatReport,
  handlersFor,
  prepare,
  routeShapeOfHandler,
  routeShapeOfRoute,
  routerRefusal,
  split,
  type Case,
  type Exclusion,
  type Problem,
} from "./support/mock-truth/check";
import { readDeclarations, type Declarations } from "./support/mock-truth/declared";
import { loadMocks, type Mocks, type TaggedHandler } from "./support/mock-truth/mocks";
import { API_PREFIX, mswPathToApiPath, readRealRoutes } from "./support/mock-truth/routes";
import type { Finding, GapCandidate } from "./support/mock-truth/shape";

const seed = readSeed();
const routes = readRealRoutes();

/** What E38's case suggests; its `after` finds the row by it. */
const SUGGESTION_TEXT = "E2E mock-truth suggestion sent by the check";

/** An id no table reaches (int4, so the server takes it as an id). */
const UNKNOWN_ID = 2147483000;

// --- the one list of exceptions ---------------------------------------------

const EXCLUSIONS: Exclusion[] = [
  // E49 and E50 publish to Pub/Sub, which the harness does not configure (no
  // PUBSUB_TOPIC, by design: nothing may reach real infrastructure), so the
  // real server can only answer 500 "Failed to queue the announcement" /
  // "Failed to send email" here, while the mocks model the success. The
  // request is still made, so a missing route still fails. Their success
  // types (AnnouncementResult, ManualEmailResult) are checked against the
  // handlers by api/internal/api/wire_shapes_test.go with a recording
  // publisher.
  {
    route: "POST /announcements",
    what: "response",
    why: "no Pub/Sub in the harness: the real server can only answer 500 here",
  },
  {
    route: "POST /users/{user_id}/email",
    what: "response",
    why: "no Pub/Sub in the harness: the real server can only answer 500 here",
  },
];

// --- how to ask each route ----------------------------------------------------

/**
 * A number from the mock fixtures by its path in the module exports
 * ("fixtures.competitions.open.id"), so a renamed fixture fails loudly here
 * instead of quietly sending some other id.
 */
function mockNumber(mocks: Mocks, path: string): number {
  let value: unknown = mocks.modules;
  for (const part of path.split(".")) {
    value = (value as Record<string, unknown> | undefined)?.[part];
  }
  if (typeof value !== "number") {
    throw new Error(`web/src/mocks has no number at ${path} (the mock-truth cases use it)`);
  }
  return value;
}

/** A prop as far as the averages on it go. */
interface AveragedProp {
  resolution_id: number | null;
  community_average: number | null;
  options: { community_average: number | null }[];
}

/** The mock fixtures' own builders, as far as these cases use them. */
interface Builders {
  propWithOptionsFor: (propId: number) => object;
  choiceOptions: object[];
  vForecast: (overrides: object) => { forecast_id: number };
  forecasts: { open: object; scored: object };
}
const builders = (mocks: Mocks) => mocks.modules.builders as unknown as Builders;

/** The reader's forecast and somebody else's, on an open and on a settled prop. */
function forecastsOfTwo(mocks: Mocks): object[] {
  const { vForecast, forecasts } = builders(mocks);
  const theirs = { user_id: mockNumber(mocks, "fixtures.users.other.id"), user_name: "Olu Other" };
  return [
    forecasts.open,
    vForecast({ ...forecasts.open, ...theirs, forecast_id: 901 }),
    forecasts.scored,
    vForecast({ ...forecasts.scored, ...theirs, forecast_id: 902 }),
  ];
}

/** An unsubscribe token as the app signs one (integrations.md §5). */
function unsubscribeToken(userId: number, type: string): string {
  const data = `${userId}:${type}`;
  return `${data}:${crypto.createHmac("sha256", APP_JWT_SECRET).update(data).digest("hex")}`;
}

function buildCases(seed: SeedFile, mocks: Mocks): Record<string, Case[]> {
  const mock = (path: string) => mockNumber(mocks, path);
  const rows = seed.mockTruthRows;
  const me = seed.mockTruth.id;
  const competition = rows.competition.id;
  const later = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString();
  const signedOut = (m: Mocks) => m.call("sessionHandlers", { user: null });

  const mockUser = {
    admin: mock("fixtures.users.admin.id"),
    member: mock("fixtures.users.member.id"),
    other: mock("fixtures.users.other.id"),
  };
  const mockCompetition = {
    open: mock("fixtures.competitions.open.id"),
    private: mock("fixtures.competitions.private.id"),
    upcoming: mock("fixtures.competitions.upcoming.id"),
  };
  const mockProp = {
    open: mock("builders.props.open.prop_id"),
    resolved: mock("builders.props.resolved.prop_id"),
    choice: mock("builders.props.choice.prop_id"),
  };
  const mockOption = (i: number) => mock(`builders.choiceOptions.${i}.option_id`);

  return {
    "GET /competitions/{competition_id}/benchmarks": [{
      name: "released benchmarks with binary and choice predictions", as: "mockTruth",
      params: { competition_id: split(competition, mockCompetition.private) },
      world: (m) => m.call("benchmarksHandlers", [m.modules.benchmarks.sampleBenchmark]),
    }],
    "POST /competitions/{competition_id}/benchmarks": [{
      name: "competition admin creates a benchmark with supplied predictions", as: "mockTruth",
      params: { competition_id: split(competition, mockCompetition.private) },
      body: { name: "Mock truth benchmark import", forecasts: [{ prop_id: split(rows.binaryToForecast.id, mockProp.open), forecast: 0.5 }] },
    }],
    "PATCH /competitions/{competition_id}/benchmarks/{benchmark_id}": [{
      name: "competition admin edits benchmark setup", as: "mockTruth",
      params: { competition_id: split(competition, mockCompetition.private), benchmark_id: split(rows.benchmarkId, 1) },
      body: { description: "Updated benchmark setup" },
    }],
    "PUT /competitions/{competition_id}/benchmarks/{benchmark_id}/forecasts": [{
      name: "bulk benchmark correction", as: "mockTruth",
      params: { competition_id: split(competition, mockCompetition.private), benchmark_id: split(rows.benchmarkId, 1) },
      body: { forecasts: [{ prop_id: split(rows.binaryToForecast.id, mockProp.open), forecast: 0.4, notes: "Corrected" }] },
    }],
    // E1
    "GET /competitions": [
      { name: "every competition the reader can see", as: "mockTruth" },
      { name: "signed out: public competitions only", as: "anonymous", world: signedOut },
    ],
    // E2
    "GET /competitions/writable": [
      { name: "competitions the reader may add props to", as: "mockTruth" },
      // A site admin also gets every public competition, dates and all.
      { name: "competitions a site admin may add props to", as: "admin" },
    ],
    // E3
    "GET /competitions/{competition_id}": [
      {
        name: "a private competition the reader is in",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
      {
        name: "a public competition",
        as: "mockTruth",
        params: { competition_id: split(seed.competition.id, mockCompetition.open) },
      },
      {
        name: "no such competition (the mock's modelled 404)",
        as: "mockTruth",
        params: { competition_id: UNKNOWN_ID },
      },
    ],
    // E4
    "POST /competitions": [
      {
        name: "a site admin creates a private competition",
        as: "admin",
        body: {
          name: "E2E Mock Truth Created Competition",
          is_private: true,
          forecasts_open_date: null,
          forecasts_close_date: null,
          end_date: null,
        },
      },
    ],
    // E5
    "PATCH /competitions/{competition_id}": [
      {
        name: "a site admin renames a competition",
        as: "admin",
        params: { competition_id: split(rows.competitionToRename.id, mockCompetition.private) },
        body: { name: "E2E Mock Truth Competition Renamed" },
      },
    ],
    // E6
    "DELETE /competitions/{competition_id}": [
      {
        name: "a site admin deletes an empty competition",
        as: "admin",
        params: { competition_id: split(rows.competitionToDelete.id, mockCompetition.upcoming) },
      },
    ],
    // E7
    "GET /competitions/{competition_id}/members": [
      {
        name: "the roster, as the competition's admin",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
    ],
    // E8
    "GET /competitions/{competition_id}/role": [
      {
        name: "the reader's role",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
    ],
    // E9
    "GET /competitions/{competition_id}/member-count": [
      {
        name: "the member count",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
    ],
    // E10
    "GET /competitions/{competition_id}/eligible-members": [
      {
        name: "who could be added, as the competition's admin",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
    ],
    // E11
    "POST /competitions/{competition_id}/members": [
      {
        name: "the competition's admin adds a member",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
        body: { user_id: split(rows.candidate.id, mockUser.other), role: "forecaster" },
      },
    ],
    // E12
    "DELETE /competitions/{competition_id}/members/{user_id}": [
      {
        name: "the competition's admin removes a member",
        as: "mockTruth",
        params: {
          competition_id: split(competition, mockCompetition.private),
          user_id: split(rows.memberToRemove.id, mockUser.member),
        },
      },
    ],
    // E13
    "PATCH /competitions/{competition_id}/members/{user_id}": [
      {
        name: "the competition's admin promotes a member",
        as: "mockTruth",
        params: {
          competition_id: split(competition, mockCompetition.private),
          user_id: split(rows.memberToPromote.id, mockUser.member),
        },
        body: { role: "admin" },
      },
    ],
    // E14
    "GET /props": [
      { name: "every prop the reader can see", as: "mockTruth" },
      {
        name: "one competition's props",
        as: "mockTruth",
        query: { competition_id: split(competition, mockCompetition.private) },
      },
    ],
    // E15
    "GET /props/{prop_id}": [
      {
        name: "a resolved binary prop with notes",
        as: "mockTruth",
        params: { prop_id: split(rows.resolvedBinary.id, mockProp.resolved) },
      },
      {
        // Others have forecast it too; their average is held back (DECISIONS
        // 87), from a competition admin as well.
        name: "an open choice prop the reader forecast",
        as: "mockTruth",
        params: { prop_id: split(rows.openChoice.prop.id, mockProp.choice) },
        world: (m) =>
          m.call("propsHandlers", {
            byId: () => ({
              ...builders(m).propWithOptionsFor(mockProp.choice),
              options: builders(m).choiceOptions.map((o) => ({ ...o, community_average: 0.4 })),
            }),
          }),
        same: {
          what: "which options have an average",
          of: (prop: AveragedProp) => prop.options.map((o) => o.community_average !== null),
        },
      },
      { name: "no such prop (null)", as: "mockTruth", params: { prop_id: UNKNOWN_ID } },
    ],
    // E16
    "POST /props": [
      {
        name: "the competition's admin creates a binary prop",
        as: "mockTruth",
        body: {
          text: "E2E mock-truth prop created by the check",
          kind: "binary",
          competition_id: split(competition, mockCompetition.private),
          forecasts_due_date: later(7),
          resolution_due_date: later(30),
          notify_members: false,
        },
      },
    ],
    // E17
    "PATCH /props/{prop_id}": [
      {
        name: "the competition's admin edits a prop's text",
        as: "mockTruth",
        params: { prop_id: split(rows.propToEdit.id, mockProp.open) },
        body: { text: "E2E mock-truth prop to edit, edited" },
      },
    ],
    // E18
    "DELETE /props/{prop_id}": [
      {
        name: "the competition's admin deletes a prop",
        as: "mockTruth",
        params: { prop_id: split(rows.propToDelete.id, mockProp.open) },
      },
    ],
    // E19
    "PUT /props/{prop_id}/options": [
      {
        name: "the competition's admin renames a choice prop's options",
        as: "mockTruth",
        params: { prop_id: split(rows.optionsToRename.prop.id, mockProp.choice) },
        body: {
          options: [
            { id: split(rows.optionsToRename.options[0].id, mockOption(0)), text: "Sunshine" },
            { id: split(rows.optionsToRename.options[1].id, mockOption(1)), text: "Showers" },
          ],
        },
      },
    ],
    // E20
    "GET /forecasts": [
      {
        name: "one forecaster's forecasts",
        as: "mockTruth",
        query: { user_id: split(me, mockUser.member) },
      },
      {
        name: "everyone's forecasts on an open prop: only the reader's own",
        as: "mockTruth",
        query: { prop_id: split(rows.openChoice.prop.id, mockProp.open) },
        world: (m) => m.call("forecastsHandlers", { list: forecastsOfTwo(m) }),
        same: { what: "how many forecasts", of: (list: unknown[]) => list.length },
      },
      {
        name: "everyone's forecasts on a settled prop",
        as: "mockTruth",
        query: { prop_id: split(rows.resolvedBinary.id, mockProp.resolved) },
        world: (m) => m.call("forecastsHandlers", { list: forecastsOfTwo(m) }),
        same: { what: "how many forecasts", of: (list: unknown[]) => list.length },
      },
      {
        name: "none of user_id, competition_id and prop_id (the mock's modelled 400)",
        as: "mockTruth",
        query: { sort: "forecast_id" },
      },
    ],
    // E21
    "POST /forecasts": [
      {
        name: "the reader forecasts a binary prop",
        as: "mockTruth",
        body: { prop_id: split(rows.binaryToForecast.id, mockProp.open), forecast: 0.4 },
      },
    ],
    // E22
    "PATCH /forecasts/{forecast_id}": [
      {
        name: "the reader changes a binary forecast",
        as: "mockTruth",
        params: {
          forecast_id: split(rows.forecastToChange.forecastId, mock("builders.forecasts.open.forecast_id")),
        },
        body: { forecast: 0.6 },
      },
    ],
    // E23
    "PUT /props/{prop_id}/choice-forecast": [
      {
        name: "the reader forecasts a choice prop",
        as: "mockTruth",
        params: { prop_id: split(rows.choiceToForecast.prop.id, mockProp.choice) },
        body: {
          probabilities: [
            { option_id: split(rows.choiceToForecast.options[0].id, mockOption(0)), probability: 0.6 },
            { option_id: split(rows.choiceToForecast.options[1].id, mockOption(1)), probability: 0.4 },
          ],
        },
      },
      {
        // API.md §1.4: a nested required member is required too. Refused
        // by the decoder, so nothing is written.
        name: "an item without its probability (the mock's modelled 400)",
        as: "mockTruth",
        params: { prop_id: split(rows.choiceToForecast.prop.id, mockProp.choice) },
        body: {
          probabilities: [
            { option_id: split(rows.choiceToForecast.options[0].id, mockOption(0)), probability: 1 },
            { option_id: split(rows.choiceToForecast.options[1].id, mockOption(1)) },
          ],
        },
      },
    ],
    // E24
    "GET /competitions/{competition_id}/unforecasted-props": [
      {
        name: "props the reader has not forecast",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
        query: { user_id: split(me, mockUser.member) },
      },
    ],
    // E25
    "GET /props/with-forecasts": [
      {
        name: "a competition's props with the reader's forecasts",
        as: "mockTruth",
        query: {
          user_id: split(me, mockUser.member),
          competition_id: split(competition, mockCompetition.private),
        },
        same: {
          what: "whether any open prop has an average",
          of: (props: AveragedProp[]) =>
            props
              .filter((p) => p.resolution_id === null)
              .some((p) => [p, ...p.options].some((x) => x.community_average !== null)),
        },
      },
    ],
    // E26
    "GET /forecasts/recently-resolved": [
      {
        name: "the reader's settled forecasts",
        as: "mockTruth",
        query: { user_id: split(me, mockUser.member), limit: 10 },
      },
      {
        name: "a limit over the maximum (the mock's modelled 400)",
        as: "mockTruth",
        query: { user_id: split(me, mockUser.member), limit: 101 },
      },
    ],
    // E27
    "PUT /props/{prop_id}/resolution": [
      {
        name: "the competition's admin resolves a binary prop",
        as: "mockTruth",
        params: { prop_id: split(rows.propToResolve.id, mockProp.open) },
        body: { resolution: true },
      },
      {
        // API.md §1.4, as for E23. Refused by the decoder, so nothing is
        // resolved.
        name: "an outcome without its value (the mock's modelled 400)",
        as: "mockTruth",
        params: { prop_id: split(rows.choiceToForecast.prop.id, mockProp.choice) },
        body: {
          outcomes: [
            { option_id: split(rows.choiceToForecast.options[0].id, mockOption(0)), outcome: true },
            { option_id: split(rows.choiceToForecast.options[1].id, mockOption(1)) },
          ],
        },
      },
    ],
    // E28
    "DELETE /props/{prop_id}/resolution": [
      {
        name: "the competition's admin unresolves a prop",
        as: "mockTruth",
        params: { prop_id: split(rows.propToUnresolve.id, mockProp.resolved) },
      },
    ],
    // E29
    "DELETE /resolutions/{resolution_id}": [
      {
        name: "the competition's admin deletes a resolution by its id",
        as: "mockTruth",
        params: {
          resolution_id: split(rows.resolutionToDelete.resolutionId, mock("builders.props.resolved.resolution_id")),
        },
      },
    ],
    // E30
    "GET /categories": [{ name: "the categories", as: "mockTruth" }],
    // E31
    "GET /users": [{ name: "the user directory", as: "admin" }],
    // E32
    "GET /users/{user_id}": [
      { name: "one user", as: "admin", params: { user_id: split(me, mockUser.member) } },
      { name: "no such user (null)", as: "admin", params: { user_id: UNKNOWN_ID } },
    ],
    // E33
    "PUT /users/{user_id}/active": [
      {
        name: "a site admin deactivates a user",
        as: "admin",
        params: { user_id: split(rows.deactivatable.id, mockUser.other) },
        body: { active: false },
      },
      {
        name: "no such user (null)",
        as: "admin",
        params: { user_id: UNKNOWN_ID },
        body: { active: true },
      },
    ],
    // E57
    "PUT /users/{user_id}/test": [
      {
        name: "a site admin marks a test account",
        as: "admin",
        params: { user_id: split(rows.deactivatable.id, mockUser.other) },
        body: { is_test: true },
      },
      {
        name: "no such user",
        as: "admin",
        params: { user_id: UNKNOWN_ID },
        body: { is_test: true },
      },
    ],
    // E34
    "PATCH /users/{user_id}": [
      {
        name: "the reader renames themself",
        as: "mockTruth",
        params: { user_id: split(me, mockUser.member) },
        body: { name: "E2E Mock Truth" },
      },
    ],
    // E35
    "GET /stats": [{ name: "the admin stats", as: "admin" }],
    // E36
    "GET /suggested-props": [{ name: "every suggestion", as: "admin" }],
    // E37
    "GET /suggested-props/{suggested_prop_id}": [
      {
        name: "an accepted suggestion with notes",
        as: "admin",
        params: { suggested_prop_id: split(rows.decidedSuggestion, mock("builders.suggestedPropList.1.id")) },
      },
      { name: "no such suggestion (null)", as: "admin", params: { suggested_prop_id: UNKNOWN_ID } },
    ],
    // E38
    "POST /suggested-props": [
      {
        name: "the reader suggests a prop",
        as: "mockTruth",
        body: { prop: SUGGESTION_TEXT, notes: null },
        // suggest-prop.e2e.ts expects its own suggestion to be the only one
        // waiting for review, so this one is marked decided straight away.
        after: () =>
          ownerQuery(
            "update suggested_props set status = 'rejected', decided_at = now() where prop = $1 and status is null",
            [SUGGESTION_TEXT],
          ).then(() => undefined),
      },
    ],
    // E39
    "PUT /suggested-props/{suggested_prop_id}/status": [
      {
        name: "a site admin rejects a suggestion",
        as: "admin",
        params: { suggested_prop_id: split(rows.suggestionToDecide, mock("builders.suggestedPropList.0.id")) },
        body: { status: "rejected" },
      },
    ],
    // E40
    "GET /me/feature-flags/{feature_name}": [
      { name: "a flag, signed in", as: "mockTruth", params: { feature_name: "personal-props" } },
      {
        name: "a flag, signed out (the mock's modelled 401)",
        as: "anonymous",
        params: { feature_name: "personal-props" },
        world: signedOut,
      },
    ],
    // E41
    "GET /feature-flags": [{ name: "every flag row", as: "admin" }],
    // E42
    "POST /feature-flags": [
      {
        name: "a site admin creates a flag row",
        as: "admin",
        body: { name: "mock-truth-created", user_id: split(rows.memberToPromote.id, mockUser.member), enabled: true },
      },
    ],
    // E43
    "PATCH /feature-flags/{feature_flag_id}": [
      {
        name: "a site admin turns a flag row off",
        as: "admin",
        params: { feature_flag_id: split(rows.flagToToggle, mock("builders.featureFlagList.1.id")) },
        body: { enabled: false },
      },
    ],
    // E44
    "GET /me/notification-preferences": [{ name: "the reader's preferences", as: "mockTruth" }],
    // E45
    "PUT /me/notification-preferences/{notification_type}": [
      {
        name: "the reader turns new-prop mail off",
        as: "mockTruth",
        params: { notification_type: "competition.prop_added" },
        body: { enabled: false },
      },
    ],
    // E46
    "GET /competitions/{competition_id}/scores": [
      {
        name: "a competition's scores",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
      },
      {
        name: "complete forecasters only",
        as: "mockTruth",
        params: { competition_id: split(competition, mockCompetition.private) },
        query: { exclude_incomplete: "true" },
      },
    ],
    // E47
    "GET /competitions/{competition_id}/scores/users/{user_id}": [
      {
        name: "one forecaster's breakdown",
        as: "mockTruth",
        params: {
          competition_id: split(competition, mockCompetition.private),
          user_id: split(me, mockUser.member),
        },
      },
    ],
    // E48
    "GET /announcements/audience-size": [{ name: "the audience size", as: "admin" }],
    // E49 (excluded above: the answer is not compared)
    "POST /announcements": [
      {
        name: "a test announcement",
        as: "admin",
        body: { subject: "Mock truth", body: "A test copy.", test: true },
      },
    ],
    // E50 (excluded above: the answer is not compared)
    "POST /users/{user_id}/email": [
      {
        name: "a site admin emails a user",
        as: "admin",
        params: { user_id: split(rows.candidate.id, mockUser.other) },
        body: { subject: "Mock truth", body: "A note." },
      },
    ],
    // E51
    "GET /me": [
      { name: "signed in", as: "mockTruth" },
      { name: "signed out", as: "anonymous", world: signedOut },
    ],
    // E52
    "POST /impersonation": [
      {
        name: "a site admin starts viewing as a user",
        as: "admin",
        body: { user_id: split(rows.candidate.id, mockUser.other) },
      },
    ],
    // E53
    "DELETE /impersonation": [{ name: "stop viewing as (always 204)", as: "admin" }],
    // E54
    "POST /session/renew": [{ name: "check a current browser session", as: "mockTruth" }],
    "POST /logout": [{ name: "sign out (always 204)", as: "mockTruth" }],
    // E55
    "GET /config": [{ name: "the shell's configuration", as: "anonymous" }],
    // E56
    "GET /unsubscribe-preview": [
      {
        name: "a valid link",
        as: "anonymous",
        query: { t: unsubscribeToken(rows.candidate.id, "competition.prop_added") },
      },
      {
        name: "a malformed link (the mock's modelled 400)",
        as: "anonymous",
        query: { t: "not-a-token" },
      },
    ],
  };
}

// --- loading, once per run ----------------------------------------------------

interface Context {
  mocks: Mocks;
  declarations: Declarations;
  cases: Record<string, Case[]>;
}

let loading: Promise<Context> | undefined;
function context(): Promise<Context> {
  loading ??= (async () => {
    const mocks = await loadMocks();
    return { mocks, declarations: readDeclarations(), cases: buildCases(seed, mocks) };
  })();
  return loading;
}

const handlerLine = (handler: TaggedHandler) =>
  `mock handler ${handler.method} ${handler.path}, from ${handler.origin}`;

function fail(title: string, lines: string[]): never {
  throw new Error([`MOCK TRUTH: ${title}`, ...lines.map((line) => `  ${line}`)].join("\n"));
}

// --- the checks ----------------------------------------------------------------

test("the mocks answer exactly the real server's /api/v1 routes", async () => {
  const { mocks, cases } = await context();
  const lines: string[] = [];
  const routeKeys = new Set(routes.map((route) => route.key));
  const realShapes = new Map(routes.map((route) => [routeShapeOfRoute(route), route]));

  for (const handler of mocks.handlers) {
    const apiPath = mswPathToApiPath(handler.path);
    if (apiPath === null) {
      lines.push(
        `${handlerLine(handler)}: not an /api/v1 pattern, so this check cannot compare it with the real server; extend e2e/support/mock-truth before adding one`,
      );
      continue;
    }
    if (realShapes.has(routeShapeOfHandler(handler) ?? "")) continue;
    // No real route has this pattern: show what the real server answers.
    const url = API_PREFIX + apiPath.replace(/:[^/]+/g, String(UNKNOWN_ID));
    const real = await askReal({
      method: handler.method,
      realUrl: url,
      mockUrl: url,
      realBody: handler.method === "GET" ? undefined : "{}",
      as: "admin",
    });
    lines.push(
      `${handlerLine(handler)}: the real server registers no ${handler.method} route with this path (api/internal/api/testdata/routes.json); asked ${handler.method} ${url} as a site admin, it answered ${routerRefusal(real) ?? `${real.status} ${JSON.stringify(real.body)}`}`,
    );
  }

  for (const route of routes) {
    const excluded = EXCLUSIONS.find((e) => e.route === route.key && e.what === "no mock");
    const mocked = handlersFor(route, mocks.handlers).length > 0;
    if (!mocked && !excluded) {
      lines.push(
        `${route.method} ${API_PREFIX}${route.path} (registered in ${route.source}) has no mock handler: add one to the matching factory in web/src/mocks (and to defaultHandlers), or a "no mock" exclusion with the reason`,
      );
    }
    if (mocked && excluded) {
      lines.push(`EXCLUSIONS says ${route.key} has no mock handler, but it has one: remove the exclusion`);
    }
    if (!cases[route.key]?.length) {
      lines.push(`${route.key} has no case: add one to CASES in e2e/mock-truth.e2e.ts`);
    }
  }
  for (const exclusion of EXCLUSIONS) {
    if (!routeKeys.has(exclusion.route)) {
      lines.push(`EXCLUSIONS names ${exclusion.route}, which is not a real route: remove it`);
    }
  }
  for (const key of Object.keys(cases)) {
    if (!routeKeys.has(key)) lines.push(`CASES has ${key}, which is not a real route: remove or rename it`);
  }
  if (lines.length) fail("the mock routes and the real routes differ", lines);
});

for (const route of routes) {
  test(`${route.method} ${API_PREFIX}${route.path}`, async () => {
    const { mocks, declarations, cases } = await context();
    const exclusions = EXCLUSIONS.filter((e) => e.route === route.key);
    const responseExcluded = exclusions.some((e) => e.what === "response");
    const pathExclusions = exclusions.flatMap((e) => (e.what === "path" ? [e.path] : []));
    const usedExclusions = new Set<string>();
    const ignore = (path: string) => {
      if (!pathExclusions.includes(path)) return false;
      usedExclusions.add(path);
      return true;
    };

    const routeCases = cases[route.key] ?? [];
    if (!routeCases.length) {
      fail(route.key, [`no case: add one to CASES in e2e/mock-truth.e2e.ts`]);
    }

    const problems: Problem[] = [];
    const notes: string[] = [];
    const perHandler = new Map<
      string,
      { handler: TaggedHandler; compared: Set<string>; gaps: GapCandidate[] }
    >();

    for (const kase of routeCases) {
      const prepared = prepare(route, kase);
      const request = describeRequest(prepared, kase);
      const real = await askReal(prepared);
      await kase.after?.();
      const refusal = routerRefusal(real);
      if (refusal) {
        problems.push({
          context: [`the real server has no such route`, ...request],
          findings: [{ path: "status", message: refusal }],
        });
        continue;
      }
      if (responseExcluded) {
        notes.push(`case "${kase.name}": answers not compared (excluded); the real server answered ${real.status}`);
        continue;
      }

      const handlers = handlersFor(route, kase.world ? kase.world(mocks) : mocks.handlers);
      if (!handlers.length) {
        problems.push({
          context: [`no mock handler answers this route${kase.world ? " in this case's world" : ""}`, ...request],
          findings: [],
        });
        continue;
      }

      if (!kase.world) {
        // What a frontend test gets: the first of defaultHandlers to answer.
        let first: TaggedHandler | undefined;
        for (const candidate of mocks.defaultHandlers) {
          if (await askMock(mocks, [candidate], prepared)) {
            first = candidate;
            break;
          }
        }
        if (!first) {
          problems.push({
            context: ["no handler in defaultHandlers answers this request", ...request],
            findings: [],
          });
        } else if (routeShapeOfHandler(first) !== routeShapeOfRoute(route)) {
          problems.push({
            context: [`in defaultHandlers this request is answered first by ${handlerLine(first)}, a handler for another route`, ...request],
            findings: [],
          });
        }
      }

      for (const handler of handlers) {
        const mockAnswer = await askMock(mocks, [handler], prepared);
        if (!mockAnswer) {
          problems.push({
            context: [`${handlerLine(handler)} did not answer this request`, ...request],
            findings: [],
          });
          continue;
        }
        const result = compareAnswers(real, mockAnswer, declarations, ignore, kase.same);
        const state = perHandler.get(handler.id) ?? { handler, compared: new Set<string>(), gaps: [] };
        perHandler.set(handler.id, state);
        result.compared.forEach((path) => state.compared.add(path));
        state.gaps.push(...result.gaps);
        for (const note of result.notes) {
          notes.push(`case "${kase.name}", ${handler.origin}: at ${note.path}: ${note.message}`);
        }
        if (result.mismatches.length) {
          problems.push({ context: [handlerLine(handler), ...request], findings: result.mismatches });
        }
      }
    }

    // A gap is real only if no case of this route compared that position.
    for (const { handler, compared, gaps } of perHandler.values()) {
      const open = new Map<string, Finding>();
      for (const gap of gaps) {
        if (!compared.has(gap.closedBy) && !open.has(gap.path)) open.set(gap.path, gap);
      }
      if (open.size) {
        problems.push({
          context: [
            `${handlerLine(handler)}: shapes no case compared (a gap; give the real server rows that fill them, or add a "path" exclusion with the reason)`,
          ],
          findings: [...open.values()],
        });
      }
    }
    for (const path of pathExclusions) {
      if (!usedExclusions.has(path)) {
        problems.push({
          context: [`EXCLUSIONS skips ${path} of ${route.key}, but no answer has that position: remove the exclusion`],
          findings: [],
        });
      }
    }

    test.info().annotations.push(...notes.map((description) => ({ type: "mock-truth note", description })));
    if (process.env.MOCK_TRUTH_NOTES === "1" && notes.length) {
      console.log([`notes for ${route.key}:`, ...notes.map((n) => `  ${n}`)].join("\n"));
    }
    if (problems.length) throw new Error(formatReport(route, problems));
  });
}

test("every refusal the mocks model is exercised by a case", async () => {
  const { mocks, cases } = await context();
  const seen = new Set<string>();
  for (const route of routes) {
    for (const kase of cases[route.key] ?? []) {
      const prepared = prepare(route, kase);
      for (const handler of handlersFor(route, kase.world ? kase.world(mocks) : mocks.handlers)) {
        const answer = await askMock(mocks, [handler], prepared);
        if (answer && answer.status >= 400 && answer.body.kind === "json") {
          const error = (answer.body.value as { error?: { code?: string; message?: string } } | null)?.error;
          seen.add(`${answer.status} ${error?.code} ${error?.message}`);
        }
      }
    }
  }
  const missing = mocks.refusals.filter(
    (refusal) => !seen.has(`${refusal.status} ${refusal.code} ${refusal.message}`),
  );
  if (missing.length) {
    fail(
      "refusals the mocks model that no case asks for",
      missing.map(
        (r) =>
          `${r.at}: ${r.status} ${r.code} ${JSON.stringify(r.message)}: add a case to CASES in e2e/mock-truth.e2e.ts whose request makes the mock answer this, so it is compared with the real server`,
      ),
    );
  }
});

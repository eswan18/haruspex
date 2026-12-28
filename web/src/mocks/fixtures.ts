import type {
  AppConfig,
  CompetitionWithRole,
  Me,
  VUser,
} from "@/api/types.gen";

/*
 * Fixture data for the mock API, typed with the API's own types so a change
 * to the contract breaks them at compile time. Dates are real `Date`s here;
 * `HttpResponse.json` writes them as the RFC 3339 strings the server sends.
 *
 * Later tasks: add your resource's fixtures to this file (or one beside it)
 * and keep ids stable, so handlers for different resources agree about who
 * user 1 is and which competition is private.
 */

const created = new Date("2026-01-05T12:00:00Z");

function user(overrides: Partial<VUser> & Pick<VUser, "id" | "name">): VUser {
  return {
    email: `${overrides.name.toLowerCase().replace(/\s+/g, ".")}@example.com`,
    is_admin: false,
    deactivated_at: null,
    idp_user_id: `idp-${overrides.id}`,
    username: null,
    picture_url: null,
    is_test: false,
    created_at: created,
    updated_at: created,
    ...overrides,
  };
}

export const users = {
  /** A site admin. */
  admin: user({ id: 1, name: "Ada Admin", is_admin: true }),
  /** An ordinary signed-in reader. */
  member: user({ id: 2, name: "Mel Member" }),
  /** Someone else, for rosters and for impersonating. */
  other: user({ id: 3, name: "Olu Other" }),
} as const;

export const anonymous: Me = { user: null, impersonating: false };

export function meFor(user: VUser | null, impersonating = false): Me {
  return { user, impersonating };
}

function competition(
  overrides: Partial<CompetitionWithRole> &
    Pick<CompetitionWithRole, "id" | "name">,
): CompetitionWithRole {
  return {
    forecasts_open_date: null,
    forecasts_close_date: null,
    end_date: null,
    is_private: false,
    created_by_user_id: users.admin.id,
    created_at: created,
    updated_at: created,
    role: null,
    can_add_props: false,
    ...overrides,
  };
}

/** Far enough either side of "now" that the fixtures do not go stale. */
const PAST = new Date("2020-01-01T00:00:00Z");
const FUTURE = new Date("2999-01-01T00:00:00Z");
const FAR_FUTURE = new Date("2999-06-01T00:00:00Z");
const FURTHEST = new Date("2999-12-31T00:00:00Z");

export const competitions = {
  /** Public, taking forecasts now. */
  open: competition({
    id: 1,
    name: "2026 Public Season",
    forecasts_open_date: PAST,
    forecasts_close_date: FUTURE,
    end_date: FAR_FUTURE,
  }),
  /** Private (no season dates); the reader is a forecaster in it. */
  private: competition({
    id: 2,
    name: "Office Pool",
    is_private: true,
    role: "forecaster",
  }),
  /** Public, not yet open: hidden from non-admins by the frontend. */
  upcoming: competition({
    id: 3,
    name: "2999 Future Season",
    forecasts_open_date: FUTURE,
    forecasts_close_date: FAR_FUTURE,
    end_date: FURTHEST,
  }),
} as const;

/** E1's order: name descending. */
export const competitionList: CompetitionWithRole[] = [
  competitions.private,
  competitions.upcoming,
  competitions.open,
];

export const config: AppConfig = {
  environment: "local",
  idp_public_url: "https://identity.example.test",
  mcp_url: "https://haruspex.example.test/mcp",
};

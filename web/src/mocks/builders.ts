import type {
  ActiveUserStats,
  AdminStats,
  Category,
  CompetitionMember,
  CompetitionScore,
  EligibleMember,
  ForecastWithOptions,
  NotificationPreferences,
  PeriodCount,
  PropOptionSummary,
  PropWithOptions,
  PropWithUserForecast,
  UserScoreBreakdown,
  VCompetitionMember,
  VFeatureFlag,
  VForecast,
  VProp,
  VSuggestedProp,
} from "@/api/types.gen";

import { competitions, users } from "./fixtures";

/*
 * Builders and sample data for every response type in API.md §3. A builder
 * takes `overrides` and returns a complete, valid value, so a test says only
 * what it cares about. Timestamps are `Date`s in the types; `HttpResponse.json`
 * writes them as the RFC 3339 strings the server sends (`2026-03-01T09:30:00.000Z`),
 * and the client revives them again, so a handler's data and a hook's result
 * compare equal.
 *
 * Ids agree with `fixtures.ts`: users 1 (admin), 2 (member), 3 (other);
 * competitions 1 (public, open), 2 (private), 3 (public, upcoming).
 */

const CREATED = new Date("2026-01-05T12:00:00Z");
const DUE = new Date("2999-03-01T09:30:00Z");

// --- Props ---------------------------------------------------------------

export function vProp(
  overrides: Partial<VProp> & Pick<VProp, "prop_id">,
): VProp {
  return {
    prop_text: `Proposition number ${overrides.prop_id}`,
    prop_notes: null,
    prop_kind: "binary",
    prop_user_id: null,
    prop_forecasts_due_date: null,
    prop_resolution_due_date: null,
    prop_created_by_user_id: users.admin.id,
    category_id: 1,
    category_name: "Politics",
    competition_id: competitions.open.id,
    competition_name: competitions.open.name,
    competition_is_private: false,
    competition_forecasts_close_date: DUE,
    competition_forecasts_open_date: new Date("2020-01-01T00:00:00Z"),
    resolution_id: null,
    resolution: null,
    resolution_user_id: null,
    resolution_notes: null,
    resolution_voided: null,
    ...overrides,
  };
}

export function propOptionSummary(
  overrides: Partial<PropOptionSummary> &
    Pick<PropOptionSummary, "option_id" | "text" | "position">,
): PropOptionSummary {
  return {
    outcome: null,
    user_forecast: null,
    community_average: null,
    ...overrides,
  };
}

export function propWithOptions(
  overrides: Partial<PropWithOptions> & Pick<PropWithOptions, "prop_id">,
): PropWithOptions {
  return { ...vProp(overrides), options: [], ...overrides };
}

export function propWithUserForecast(
  overrides: Partial<PropWithUserForecast> &
    Pick<PropWithUserForecast, "prop_id">,
): PropWithUserForecast {
  return {
    ...vProp(overrides),
    user_forecast: null,
    user_forecast_id: null,
    community_average: null,
    options: [],
    ...overrides,
  };
}

export const choiceOptions: PropOptionSummary[] = [
  propOptionSummary({ option_id: 101, text: "Red", position: 0 }),
  propOptionSummary({ option_id: 102, text: "Green", position: 1 }),
  propOptionSummary({ option_id: 103, text: "Blue", position: 2 }),
];

export const props = {
  /** Binary, open, in the public competition; not yet forecasted. */
  open: vProp({ prop_id: 11, prop_text: "It will rain in Chicago on Friday" }),
  /** Binary, resolved true, in the public competition. */
  resolved: vProp({
    prop_id: 12,
    prop_text: "The bridge reopens before June",
    competition_forecasts_close_date: new Date("2026-02-01T00:00:00Z"),
    resolution_id: 31,
    resolution: true,
    resolution_user_id: users.admin.id,
    resolution_voided: false,
  }),
  /** Pick-one, in the private competition. */
  choice: vProp({
    prop_id: 13,
    prop_text: "Which colour wins the logo vote",
    prop_kind: "one_of",
    competition_id: competitions.private.id,
    competition_name: competitions.private.name,
    competition_is_private: true,
    competition_forecasts_close_date: null,
    competition_forecasts_open_date: null,
  }),
  /** A personal prop of the ordinary member. */
  personal: vProp({
    prop_id: 14,
    prop_text: "I will finish the draft this month",
    prop_user_id: users.member.id,
    prop_created_by_user_id: users.member.id,
    category_id: null,
    category_name: null,
    competition_id: null,
    competition_name: null,
    competition_is_private: null,
    prop_forecasts_due_date: DUE,
    competition_forecasts_close_date: DUE,
    competition_forecasts_open_date: null,
  }),
} as const;

/** E14's order: `prop_id` ascending. */
export const propList: VProp[] = [
  props.open,
  props.resolved,
  props.choice,
  props.personal,
];

/** What E15 returns for a prop id: the row plus its options, or `null`. */
export function propWithOptionsFor(propId: number): PropWithOptions | null {
  const row = propList.find((p) => p.prop_id === propId);
  if (!row) return null;
  return {
    ...row,
    options: row.prop_kind === "binary" ? [] : choiceOptions,
  };
}

// --- Forecasts -----------------------------------------------------------

export function vForecast(
  overrides: Partial<VForecast> & Pick<VForecast, "forecast_id">,
): VForecast {
  const prop = vProp({ prop_id: overrides.prop_id ?? props.open.prop_id });
  return {
    forecast: 0.7,
    forecast_created_at: new Date("2026-02-10T08:00:00Z"),
    forecast_updated_at: new Date("2026-02-10T08:00:00Z"),
    user_id: users.member.id,
    user_name: users.member.name,
    prop_id: prop.prop_id,
    prop_text: prop.prop_text,
    prop_notes: prop.prop_notes,
    prop_kind: prop.prop_kind,
    prop_user_id: prop.prop_user_id,
    prop_forecasts_due_date: prop.prop_forecasts_due_date,
    prop_resolution_due_date: prop.prop_resolution_due_date,
    prop_created_by_user_id: prop.prop_created_by_user_id,
    category_id: prop.category_id,
    category_name: prop.category_name,
    competition_id: prop.competition_id,
    competition_name: prop.competition_name,
    competition_is_private: prop.competition_is_private,
    competition_forecasts_close_date: prop.competition_forecasts_close_date,
    competition_forecasts_open_date: prop.competition_forecasts_open_date,
    resolution_id: null,
    resolution: null,
    resolution_user_id: null,
    resolution_notes: null,
    resolution_created_at: null,
    resolution_updated_at: null,
    resolution_voided: null,
    score: null,
    ...overrides,
  };
}

export function forecastWithOptions(
  overrides: Partial<ForecastWithOptions> &
    Pick<ForecastWithOptions, "forecast_id">,
): ForecastWithOptions {
  return { ...vForecast(overrides), options: [], ...overrides };
}

export const forecasts = {
  /** The member's forecast on the open prop. */
  open: vForecast({ forecast_id: 21, prop_id: props.open.prop_id }),
  /** The member's scored forecast on the resolved prop. */
  scored: vForecast({
    forecast_id: 22,
    prop_id: props.resolved.prop_id,
    forecast: 0.9,
    resolution_id: 31,
    resolution: true,
    resolution_user_id: users.admin.id,
    resolution_created_at: new Date("2026-03-01T10:00:00Z"),
    resolution_updated_at: new Date("2026-03-01T10:00:00Z"),
    resolution_voided: false,
    score: 0.01,
  }),
} as const;

export const forecastList: VForecast[] = [forecasts.open, forecasts.scored];

// --- Competitions' members, scores ---------------------------------------

export function vCompetitionMember(
  overrides: Partial<VCompetitionMember> &
    Pick<VCompetitionMember, "user_id" | "user_name">,
): VCompetitionMember {
  return {
    membership_id: 40 + overrides.user_id,
    competition_id: competitions.private.id,
    role: "forecaster",
    membership_created_at: CREATED,
    membership_updated_at: CREATED,
    competition_name: competitions.private.name,
    competition_is_private: true,
    user_email: `${overrides.user_name.toLowerCase().replace(/\s+/g, ".")}@example.com`,
    user_username: null,
    user_picture_url: null,
    ...overrides,
  };
}

/** E7's order: admins first, then by name. */
export const memberList: VCompetitionMember[] = [
  vCompetitionMember({
    user_id: users.admin.id,
    user_name: users.admin.name,
    role: "admin",
  }),
  vCompetitionMember({ user_id: users.member.id, user_name: users.member.name }),
];

export const eligibleMembers: EligibleMember[] = [
  { id: users.other.id, name: users.other.name, username: null },
];

export function competitionMember(
  overrides: Partial<CompetitionMember> = {},
): CompetitionMember {
  return {
    id: 52,
    competition_id: competitions.private.id,
    user_id: users.other.id,
    role: "forecaster",
    created_at: CREATED,
    updated_at: CREATED,
    ...overrides,
  };
}

export const competitionScore: CompetitionScore = {
  overall_scores: [
    { user_id: users.member.id, user_name: users.member.name, score: 0.12 },
    { user_id: users.admin.id, user_name: users.admin.name, score: 0.21 },
  ],
  category_scores: [
    {
      user_id: users.member.id,
      user_name: users.member.name,
      category_id: 1,
      score: 0.12,
    },
    {
      user_id: users.admin.id,
      user_name: users.admin.name,
      category_id: 1,
      score: 0.21,
    },
  ],
  incomplete_user_ids: [users.admin.id],
};

export function userScoreBreakdown(
  overrides: Partial<UserScoreBreakdown> = {},
): UserScoreBreakdown {
  return {
    user_id: users.member.id,
    user_name: users.member.name,
    overall_score: 0.12,
    category_scores: [
      {
        user_id: users.member.id,
        user_name: users.member.name,
        category_id: 1,
        score: 0.12,
      },
    ],
    forecast_scores: [
      {
        forecast_id: forecasts.scored.forecast_id,
        prop_id: props.resolved.prop_id,
        prop_text: props.resolved.prop_text,
        category_id: 1,
        category_name: "Politics",
        kind: "binary",
        forecast: 0.9,
        resolution: true,
        score: 0.01,
        options: [],
      },
    ],
    ...overrides,
  };
}

// --- Categories, suggestions, flags, preferences -------------------------

export const categoryList: Category[] = [
  { id: 1, name: "Politics", created_at: CREATED, updated_at: CREATED },
  { id: 2, name: "Sports", created_at: CREATED, updated_at: CREATED },
];

export function vSuggestedProp(
  overrides: Partial<VSuggestedProp> & Pick<VSuggestedProp, "id">,
): VSuggestedProp {
  return {
    prop_text: "The city will approve the new bike lane",
    notes: null,
    created_at: new Date("2026-02-20T15:00:00Z"),
    user_id: users.member.id,
    user_name: users.member.name,
    user_email: users.member.email,
    status: null,
    decided_at: null,
    decided_by_name: null,
    ...overrides,
  };
}

export const suggestedPropList: VSuggestedProp[] = [
  vSuggestedProp({ id: 1 }),
  vSuggestedProp({
    id: 2,
    prop_text: "The league will expand by two teams",
    notes: "Heard it on the radio",
    status: "accepted",
    decided_at: new Date("2026-02-22T09:00:00Z"),
    decided_by_name: users.admin.name,
  }),
];

export function vFeatureFlag(
  overrides: Partial<VFeatureFlag> & Pick<VFeatureFlag, "id" | "name">,
): VFeatureFlag {
  return {
    user_id: null,
    enabled: false,
    user_name: null,
    user_email: null,
    user_is_admin: null,
    ...overrides,
  };
}

export const featureFlagList: VFeatureFlag[] = [
  vFeatureFlag({ id: 1, name: "personal-props" }),
  vFeatureFlag({
    id: 2,
    name: "personal-props",
    user_id: users.member.id,
    enabled: true,
    user_name: users.member.name,
    user_email: users.member.email,
    user_is_admin: false,
  }),
];

export const notificationPreferences: NotificationPreferences = {
  "competition.member_added": true,
  "competition.prop_added": true,
  "admin.announcement": false,
};

// --- Stats ---------------------------------------------------------------

function periods(count: number, startsAt: Date, stepDays: number): PeriodCount[] {
  return Array.from({ length: count }, (_, i) => ({
    start: new Date(startsAt.getTime() + i * stepDays * 86_400_000),
    count: i + 1,
  }));
}

export function activeUserStats(): ActiveUserStats {
  return {
    today: 2,
    last_7_days: 5,
    last_30_days: 9,
    last_30_days_still_active: 4,
    daily: periods(30, new Date("2026-10-30T00:00:00Z"), 1),
    weekly: periods(26, new Date("2026-06-01T00:00:00Z"), 7),
    monthly: periods(12, new Date("2025-12-01T00:00:00Z"), 30),
  };
}

export function adminStats(overrides: Partial<AdminStats> = {}): AdminStats {
  return {
    as_of: new Date("2026-11-28T12:00:00Z"),
    users: { active: 9, deactivated: 1, new_this_month: 2, new_last_month: 3 },
    forecasts: { total: 120, last_7_days: 14 },
    props: { in_competitions: 30, personal: 6 },
    competitions: {
      total: 2,
      taking_forecasts: 1,
      rows: [
        {
          id: competitions.open.id,
          name: competitions.open.name,
          state: "open",
          members: null,
          forecasters: 7,
          props: 20,
          forecasts: 90,
          complete: 0.6,
        },
        {
          id: competitions.private.id,
          name: competitions.private.name,
          state: "open",
          members: 4,
          forecasters: 3,
          props: 10,
          forecasts: 30,
          complete: null,
        },
      ],
    },
    suggestions: { pending: 1, accepted: 1, rejected: 0 },
    notifications: [
      {
        type: "competition.member_added",
        label: "Added to a competition",
        description: "When someone adds you to a private competition",
        off: 0,
      },
      {
        type: "competition.prop_added",
        label: "New propositions",
        description: "When a proposition is added to a private competition",
        off: 1,
      },
      {
        type: "admin.announcement",
        label: "Announcements",
        description: "Messages from the site's administrators",
        off: 2,
      },
    ],
    active_users: activeUserStats(),
    signups_by_month: periods(12, new Date("2025-12-01T00:00:00Z"), 30),
    forecasters_by_week: periods(12, new Date("2026-09-07T00:00:00Z"), 7),
    ...overrides,
  };
}

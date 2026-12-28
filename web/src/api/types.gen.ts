/*
 * GENERATED FILE. Do not edit it by hand.
 *
 * Written by cmd/gentypes from the Go types in api/internal/ops/types_*.go,
 * which implement docs/rewrite/API.md section 3 (the contract decides every
 * disagreement). To change a type, change the Go struct, its tags or its doc
 * comment, and regenerate:
 *
 *     make types                        (from the repository root), or
 *     go run ./cmd/gentypes -o ../web/src/api/types.gen.ts   (from api/)
 *
 * `make types-check` (`go run ./cmd/gentypes -check ../web/src/api/types.gen.ts`)
 * fails, with a diff, when this file is stale. Never declare a request or
 * response type anywhere else in web/src.
 *
 * A timestamp is a `DateTime`, which is a real `Date`: these types describe
 * values as components receive them, not the raw JSON. On the wire it is an
 * RFC 3339 string (API.md §1.7); the client (./client.ts, via ./dates.ts)
 * revives every response by member name, and `JSON.stringify` writes a
 * `Date` back out as one. The generator refuses a DateTime member whose name
 * the revival rule would miss.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a `Date` everywhere in the
 * frontend: see ./dates.ts for the one place the conversion happens.
 */
export type DateTime = Date;

// --- §3.1 Enums and the envelope ------------------------------------------

/**
 * ErrorCode is one of the five error codes the old application returned
 * (lib/server-action-result.ts). There is deliberately no FORBIDDEN:
 * CodeUnauthorized covers both "not signed in" and "signed in but not
 * allowed", and the HTTP layer tells them apart by whether there is a caller.
 */
export type ErrorCode =
  | "UNAUTHORIZED"
  | "NOT_FOUND"
  | "VALIDATION_ERROR"
  | "DATABASE_ERROR"
  | "UNKNOWN_ERROR";

/**
 * PropKind is how a prop is forecast and settled. The values are
 * rules.PropKind's.
 */
export type PropKind = "binary" | "one_of" | "any_of";

/** CompetitionRole is a member's role in a private competition. */
export type CompetitionRole = "admin" | "forecaster";

/**
 * SuggestedPropStatus is a decided suggestion's status. A pending suggestion
 * has none (null on the wire); there is no "pending" value.
 */
export type SuggestedPropStatus = "accepted" | "rejected";

/**
 * OptionalNotificationType is a notification a reader may turn off. The
 * values are notify's registry, in its order (which is the order the account
 * page and the stats page list them in).
 */
export type OptionalNotificationType =
  | "competition.member_added"
  | "competition.prop_added"
  | "admin.announcement";

/**
 * SeasonState is where a competition is in its life, as the admin stats and
 * the UI stamp show it (rules.SeasonState). A private competition reads
 * "open".
 */
export type SeasonState = "upcoming" | "open" | "scoring" | "final";

/** ErrorResponse is the body of every non-2xx response from /api/v1. */
export interface ErrorResponse {
  error: ErrorBody;
}

/**
 * ErrorBody is the inside of the error envelope. httpx writes the envelope;
 * these two types exist so the generator can describe it.
 */
export interface ErrorBody {
  code: ErrorCode;
  /** `message` is shown to the user verbatim. */
  message: string;
  /**
   * `fields` is absent unless the endpoint says the error carries field
   * errors: the one response member that may be left out.
   */
  fields?: { [field: string]: string[] };
}

// --- §3.2 Small shared shapes ---------------------------------------------

/**
 * IdResponse wraps a new row's id (E21, E23, E42). The name is the
 * contract's, hence not "IDResponse".
 */
export interface IdResponse {
  id: number;
}

/**
 * CountResponse wraps a count (E9, E48): every response is an object, an
 * array or null, never a bare number.
 */
export interface CountResponse {
  count: number;
}

/**
 * RoleResponse wraps the caller's role in a competition (E8); null for a
 * non-member.
 */
export interface RoleResponse {
  role: CompetitionRole | null;
}

/** EnabledResponse wraps whether a feature flag is on for the caller (E40). */
export interface EnabledResponse {
  enabled: boolean;
}

/** PropCreated is E16's result: the new prop's id. */
export interface PropCreated {
  prop_id: number;
}

// --- §3.3 Competitions and members ----------------------------------------

/** Competition is a competitions row. */
export interface Competition {
  id: number;
  name: string;
  /**
   * All three dates are null for a private competition, set for a public
   * one.
   */
  forecasts_open_date: DateTime | null;
  forecasts_close_date: DateTime | null;
  end_date: DateTime | null;
  is_private: boolean;
  created_by_user_id: number | null;
  created_at: DateTime;
  updated_at: DateTime;
}

/** CompetitionWithRole is a competition plus what the caller is in it. */
export interface CompetitionWithRole extends Competition {
  /**
   * `role` is the caller's membership role; null for non-members, for
   * anonymous, and for every public competition.
   */
  role: CompetitionRole | null;
  /** `can_add_props` is rules.CanCreateProps for the caller. */
  can_add_props: boolean;
}

/**
 * CompetitionCreate is the body of E4. `name` is not validated on the server.
 * The three dates tell absent from null: an absent date is left out of the
 * INSERT so the column default applies, and forecasts_open_date defaults to
 * the Unix epoch, so a private competition must send all three as null.
 */
export interface CompetitionCreate {
  name: string;
  is_private?: boolean;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

/**
 * CompetitionUpdate is the body of E5, with PATCH semantics: absent leaves
 * the column alone, null sets it to NULL. is_private is deliberately not a
 * member, so it is ignored when sent. A null name is not in the contract's
 * type, and the decoder refuses it with the generic 400.
 */
export interface CompetitionUpdate {
  name?: string;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

/** CompetitionMember is a competition_members row (E11's result). */
export interface CompetitionMember {
  id: number;
  competition_id: number;
  user_id: number;
  role: CompetitionRole;
  created_at: DateTime;
  updated_at: DateTime;
}

/** VCompetitionMember is a v_competition_members row (E7). */
export interface VCompetitionMember {
  membership_id: number;
  competition_id: number;
  user_id: number;
  role: CompetitionRole;
  membership_created_at: DateTime;
  membership_updated_at: DateTime;
  competition_name: string;
  competition_is_private: boolean;
  user_name: string;
  /**
   * `user_email` is null on every row unless the caller is a site admin or an
   * admin of this competition.
   */
  user_email: string | null;
  user_username: string | null;
  user_picture_url: string | null;
}

/** EligibleMember is a user who could be added to a competition (E10). */
export interface EligibleMember {
  id: number;
  name: string;
  username: string | null;
}

/**
 * MemberAdd is the body of E11. `role` is not validated here: a value outside
 * the enum is refused by the database.
 */
export interface MemberAdd {
  user_id: number;
  role: CompetitionRole;
}

/** MemberRoleUpdate is the body of E13. `role` is not validated here either. */
export interface MemberRoleUpdate {
  role: CompetitionRole;
}

// --- §3.4 Props and options -----------------------------------------------

/** VProp is a v_props row. */
export interface VProp {
  prop_id: number;
  prop_text: string;
  prop_notes: string | null;
  prop_kind: PropKind;
  /** `prop_user_id` is set for a personal prop: its owner. */
  prop_user_id: number | null;
  prop_forecasts_due_date: DateTime | null;
  prop_resolution_due_date: DateTime | null;
  prop_created_by_user_id: number | null;
  category_id: number | null;
  category_name: string | null;
  competition_id: number | null;
  competition_name: string | null;
  competition_is_private: boolean | null;
  /**
   * `competition_forecasts_close_date` is the EFFECTIVE forecast deadline:
   * COALESCE(the prop's own, the competition's), despite the name.
   */
  competition_forecasts_close_date: DateTime | null;
  competition_forecasts_open_date: DateTime | null;
  /**
   * `resolution_id` is non-null once the prop is settled, by an answer or a
   * void.
   */
  resolution_id: number | null;
  resolution: boolean | null;
  resolution_user_id: number | null;
  resolution_notes: string | null;
  resolution_voided: boolean | null;
}

/**
 * PropOptionSummary is one option of a choice prop. Which user
 * `user_forecast` belongs to is stated per endpoint.
 */
export interface PropOptionSummary {
  option_id: number;
  text: string;
  position: number;
  /** `outcome` is null until the prop is resolved, and for a void. */
  outcome: boolean | null;
  user_forecast: number | null;
  /**
   * `community_average` is the mean over everyone's forecasts. Except for a
   * site admin it is null until forecasting closes or the prop is settled.
   */
  community_average: number | null;
}

/** PropWithOptions is a prop with its options (E15); [] for a binary prop. */
export interface PropWithOptions extends VProp {
  options: PropOptionSummary[];
}

/**
 * PropWithUserForecast is a prop with one user's forecast and the community
 * average (E25).
 */
export interface PropWithUserForecast extends VProp {
  /** `user_forecast` is null for a choice prop and when not forecast. */
  user_forecast: number | null;
  /**
   * `user_forecast_id` is set for both kinds: the "has forecast" test. For
   * another user both are null while their forecast is held back.
   */
  user_forecast_id: number | null;
  /**
   * `community_average` is null for a choice prop, and held back as the
   * options' averages are.
   */
  community_average: number | null;
  options: PropOptionSummary[];
}

/**
 * PropCreate is the body of E16. There is no owner or author member: a
 * personal prop is the caller's, and the author is always the caller.
 *
 * `text` is required of a client, but the decoder lets it be absent, because
 * a missing text is the field error "Proposition text must be at least 8
 * characters long", as it always was, and not a malformed body. `kind` tells
 * absent (binary) from present, so that any present value outside the
 * enum, the empty string included, is the field error.
 */
export interface PropCreate {
  text: string;
  kind?: PropKind;
  category_id?: number | null;
  notes?: string | null;
  competition_id?: number | null;
  personal?: boolean;
  forecasts_due_date?: DateTime | null;
  resolution_due_date?: DateTime | null;
  /** `options` are a choice prop's labels in display order. */
  options?: string[];
  notify_members?: boolean;
}

/**
 * PropUpdate is the body of E17, with PATCH semantics: absent leaves the
 * column alone, null writes NULL. kind is deliberately not a member; a body
 * that has one is refused (the operation is told the body's member names).
 */
export interface PropUpdate {
  text?: string;
  notes?: string | null;
  category_id?: number | null;
  competition_id?: number | null;
  forecasts_due_date?: DateTime | null;
  resolution_due_date?: DateTime | null;
}

/** PropOptionsUpdate is the body of E19. */
export interface PropOptionsUpdate {
  options: PropOptionLabel[];
}

/** PropOptionLabel is one option's new label (E19). */
export interface PropOptionLabel {
  id: number;
  text: string;
}

// --- §3.5 Forecasts -------------------------------------------------------

/** VForecast is a v_forecasts row. */
export interface VForecast {
  forecast_id: number;
  /** `forecast` is null for a choice prop. */
  forecast: number | null;
  forecast_created_at: DateTime;
  forecast_updated_at: DateTime;
  user_id: number;
  user_name: string;
  prop_id: number;
  prop_text: string;
  prop_notes: string | null;
  prop_kind: PropKind;
  prop_user_id: number | null;
  prop_forecasts_due_date: DateTime | null;
  prop_resolution_due_date: DateTime | null;
  prop_created_by_user_id: number | null;
  category_id: number | null;
  category_name: string | null;
  competition_id: number | null;
  competition_name: string | null;
  competition_is_private: boolean | null;
  /**
   * `competition_forecasts_close_date` is the EFFECTIVE forecast deadline, as
   * on VProp.
   */
  competition_forecasts_close_date: DateTime | null;
  competition_forecasts_open_date: DateTime | null;
  resolution_id: number | null;
  resolution: boolean | null;
  resolution_user_id: number | null;
  resolution_notes: string | null;
  resolution_created_at: DateTime | null;
  resolution_updated_at: DateTime | null;
  resolution_voided: boolean | null;
  /**
   * `score` is the view's: 0 to 1, lower is better; null while unresolved
   * and for a void.
   */
  score: number | null;
}

/** ForecastWithOptions is a forecast with its prop's options (E26). */
export interface ForecastWithOptions extends VForecast {
  options: PropOptionSummary[];
}

/**
 * ForecastCreate is the body of E21. There is no user member: the forecast
 * is the caller's. The value is not range-checked here; the database
 * decides.
 */
export interface ForecastCreate {
  prop_id: number;
  forecast: number;
}

/**
 * ForecastUpdate is the body of E22, which must have exactly this one
 * member (the operation is told the body's member names): a client must
 * send it, although {} is let through the decoder so that the operation
 * refuses it as before ("Unauthorized"). A null reaches the database as
 * NULL and is refused there, as before.
 */
export interface ForecastUpdate {
  forecast: number;
}

/** ChoiceForecastSave is the body of E23. */
export interface ChoiceForecastSave {
  probabilities: OptionProbability[];
}

/** OptionProbability is one option's probability in a choice forecast. */
export interface OptionProbability {
  option_id: number;
  probability: number;
}

// --- §3.6 Resolutions -----------------------------------------------------

/**
 * ResolveRequest is the body of E27.
 *
 * `resolution` and `outcomes` are "supplied" when non-nil: null and absent are
 * the same, and an empty outcomes array is supplied. `notes` tells absent from
 * null, which matters when overwriting. `voided` is decoded by hand (see
 * VoidedFlag).
 */
export interface ResolveRequest {
  /** `resolution` is the answer of a yes/no prop. */
  resolution?: boolean | null;
  /**
   * `outcomes` are a choice prop's outcome per option; null is the same as
   * absent.
   */
  outcomes?: OptionOutcome[] | null;
  /**
   * `voided` settles the prop with no outcome. A null is not in the
   * contract's type, but the server lets it through to the operation,
   * which answers it with "voided must be true or false".
   */
  voided?: boolean;
  /**
   * `notes`: absent is "not supplied" and null is "clear" (E27 says what
   * each does when overwriting).
   */
  notes?: string | null;
  /** `overwrite` allows replacing an existing resolution or void. */
  overwrite?: boolean;
}

/** OptionOutcome is one option's outcome in a choice resolution. */
export interface OptionOutcome {
  option_id: number;
  outcome: boolean;
}

// --- §3.7 Categories ------------------------------------------------------

/** Category is a categories row. */
export interface Category {
  id: number;
  name: string;
  created_at: DateTime;
  updated_at: DateTime;
}

// --- §3.8 Users and stats -------------------------------------------------

/**
 * VUser is a v_users row (E31, E32, E33, E57; and E51's user, which auth writes
 * with the same members). Returned only to the user themself and to site
 * admins.
 */
export interface VUser {
  id: number;
  name: string;
  email: string;
  is_admin: boolean;
  deactivated_at: DateTime | null;
  idp_user_id: string | null;
  username: string | null;
  picture_url: string | null;
  /**
   * `is_test` marks a test account: left out of forecast progress, the Stats
   * page and announcements, and otherwise like any other.
   */
  is_test: boolean;
  created_at: DateTime;
  updated_at: DateTime;
}

/** UserActiveUpdate is E33's body. */
export interface UserActiveUpdate {
  active: boolean;
}

/** UserTestUpdate is E57's body. */
export interface UserTestUpdate {
  is_test: boolean;
}

/**
 * UserUpdate is E34's body: the caller's own name, optional and not
 * validated. Any other member refuses the whole update, email included (it
 * is set only from the identity provider's verified claims); that check
 * needs the raw member names, which the handler passes alongside. A null
 * name reaches the database as NULL (the column refuses it: DATABASE_ERROR),
 * as before.
 */
export interface UserUpdate {
  name?: string;
}

/**
 * AdminStats is E35's result (the old loadAdminStats, renamed to
 * snake_case). Every month, week and day is UTC. Test accounts are in none of
 * the figures; the competition props and suggestions they wrote are counted.
 */
export interface AdminStats {
  as_of: DateTime;
  users: UserCounts;
  forecasts: ForecastCounts;
  props: PropCounts;
  competitions: CompetitionsStats;
  suggestions: SuggestionCounts;
  /**
   * `notifications` has one row per OptionalNotificationType, in the
   * registry's order.
   */
  notifications: NotificationOptOut[];
  active_users: ActiveUserStats;
  /** `signups_by_month` is 12 UTC months, oldest first. */
  signups_by_month: PeriodCount[];
  /**
   * `forecasters_by_week` is 12 UTC weeks (Monday start), oldest first:
   * distinct people with a forecast created or last changed that week.
   */
  forecasters_by_week: PeriodCount[];
}

/** UserCounts are E35's user figures. */
export interface UserCounts {
  active: number;
  deactivated: number;
  new_this_month: number;
  new_last_month: number;
}

/** ForecastCounts are E35's forecast figures. */
export interface ForecastCounts {
  total: number;
  last_7_days: number;
}

/**
 * PropCounts are E35's prop figures. `personal` counts every prop with no
 * competition, ownerless ones included (a quirk kept).
 */
export interface PropCounts {
  in_competitions: number;
  personal: number;
}

/**
 * CompetitionsStats are E35's competition figures. `taking_forecasts` counts
 * the rows in the "open" state, which includes every private competition.
 */
export interface CompetitionsStats {
  total: number;
  taking_forecasts: number;
  /** `rows` is ordered created_at DESC, id DESC. */
  rows: CompetitionStats[];
}

/**
 * CompetitionStats is one competition on the Stats page (rules'
 * BuildCompetitionStats).
 */
export interface CompetitionStats {
  id: number;
  name: string;
  state: SeasonState;
  /** `members` is null for a public competition, which has none. */
  members: number | null;
  forecasters: number;
  props: number;
  forecasts: number;
  /** `complete` is null when the denominator is zero; it is not capped at 1. */
  complete: number | null;
}

/** SuggestionCounts count suggestions by status. */
export interface SuggestionCounts {
  pending: number;
  accepted: number;
  rejected: number;
}

/**
 * NotificationOptOut is one optional type with its registry label and
 * description, and how many active users do not get it.
 */
export interface NotificationOptOut {
  type: OptionalNotificationType;
  label: string;
  description: string;
  off: number;
}

/**
 * ActiveUserStats are distinct users with a recorded active day in each
 * window. Every series is oldest first.
 */
export interface ActiveUserStats {
  today: number;
  last_7_days: number;
  /**
   * `last_30_days` keeps everyone active then; `last_30_days_still_active` only
   * accounts not since deactivated.
   */
  last_30_days: number;
  last_30_days_still_active: number;
  /** `daily` is the last 30 UTC days. */
  daily: PeriodCount[];
  /** `weekly` is the last 26 UTC weeks (Monday start). */
  weekly: PeriodCount[];
  /** `monthly` is the last 12 UTC months. */
  monthly: PeriodCount[];
}

/** PeriodCount is one bucket of a series. */
export interface PeriodCount {
  /** `start` is the first instant of the UTC period. */
  start: DateTime;
  count: number;
}

// --- §3.9 Suggested props -------------------------------------------------

/** VSuggestedProp is a v_suggested_props row (E36, E37). */
export interface VSuggestedProp {
  id: number;
  prop_text: string;
  notes: string | null;
  created_at: DateTime;
  /** `user_id` is the suggester. */
  user_id: number;
  user_name: string;
  user_email: string;
  /** `status` is null while the suggestion is pending. */
  status: SuggestedPropStatus | null;
  decided_at: DateTime | null;
  /** `decided_by_name` may be null on a decided suggestion. */
  decided_by_name: string | null;
}

/**
 * SuggestedPropCreate is E38's body. Both are trimmed; blank notes are no
 * notes. The suggester is always the caller.
 */
export interface SuggestedPropCreate {
  prop: string;
  notes?: string | null;
}

/**
 * SuggestedPropStatusUpdate is E39's body. `status` must be present; null
 * reopens the suggestion. It is not validated: a string outside the enum is
 * refused by the table's CHECK.
 */
export interface SuggestedPropStatusUpdate {
  status: SuggestedPropStatus | null;
}

// --- §3.10 Feature flags --------------------------------------------------

/** VFeatureFlag is a v_feature_flags row (E41). */
export interface VFeatureFlag {
  id: number;
  name: string;
  /** `user_id` is null for the default row for everyone. */
  user_id: number | null;
  enabled: boolean;
  user_name: string | null;
  user_email: string | null;
  user_is_admin: boolean | null;
}

/**
 * FeatureFlagCreate is E42's body, inserted as given. `user_id` is the flag's
 * subject (absent or null: the default row), not an owner field.
 */
export interface FeatureFlagCreate {
  name: string;
  user_id?: number | null;
  enabled: boolean;
}

/** FeatureFlagUpdate is E43's body. */
export interface FeatureFlagUpdate {
  enabled: boolean;
}

// --- §3.11 Notification preferences ---------------------------------------

/**
 * NotificationPreferences is E44's result: for each optional notification
 * type, the reader's stored choice or the registry default. Exactly these
 * three members; the names are the type strings themselves, dots included.
 *
 * It is a struct and not a map so the member set is fixed in the type. (The
 * generator writes these names quoted in TypeScript.)
 */
export interface NotificationPreferences {
  "competition.member_added": boolean;
  "competition.prop_added": boolean;
  "admin.announcement": boolean;
}

/** NotificationPreferenceUpdate is E45's body. */
export interface NotificationPreferenceUpdate {
  enabled: boolean;
}

// --- §3.12 Scores ---------------------------------------------------------

/**
 * CompetitionScore is the leaderboard feed (E46). The arrays are in the
 * database's group order; ranking is the frontend's.
 */
export interface CompetitionScore {
  overall_scores: UserScore[];
  category_scores: UserCategoryScore[];
  /**
   * `incomplete_user_ids` lists the scored forecasters who have not forecast
   * every non-voided prop. exclude_incomplete never filters it.
   */
  incomplete_user_ids: number[];
}

/** UserScore is one forecaster's mean per-prop score; lower is better. */
export interface UserScore {
  user_id: number;
  user_name: string;
  score: number;
}

/** UserCategoryScore is one forecaster's mean score in one category. */
export interface UserCategoryScore {
  user_id: number;
  user_name: string;
  category_id: number;
  score: number;
}

/** UserScoreBreakdown is one forecaster's scores in a competition (E47). */
export interface UserScoreBreakdown {
  user_id: number;
  user_name: string;
  overall_score: number;
  category_scores: UserCategoryScore[];
  /** `forecast_scores` is ordered by category id, then prop id. */
  forecast_scores: UserForecastScore[];
}

/** UserForecastScore is one scored forecast in a breakdown. */
export interface UserForecastScore {
  forecast_id: number;
  prop_id: number;
  prop_text: string;
  category_id: number | null;
  category_name: string | null;
  kind: PropKind;
  /**
   * `forecast` and `resolution` are set for a binary prop and null for a
   * choice prop, whose values are per option.
   */
  forecast: number | null;
  resolution: boolean | null;
  score: number | null;
  /** `options` is empty for a binary prop; by position for a choice prop. */
  options: ScoredOption[];
}

/**
 * ScoredOption is one option of a scored choice forecast. A missing
 * probability is 0 and a missing outcome false, never null: the old code
 * defaulted them.
 */
export interface ScoredOption {
  text: string;
  user_forecast: number;
  outcome: boolean;
}

// --- §3.13 Announcements and email ----------------------------------------

/**
 * AnnouncementSend is E49's body. All four strings are trimmed before they
 * are checked; an absent button label or link is "". `test` sends the
 * announcement to the caller alone.
 */
export interface AnnouncementSend {
  subject: string;
  body: string;
  button_label?: string;
  button_link?: string;
  test: boolean;
}

/**
 * AnnouncementResult is how an announcement went: events handed to Pub/Sub
 * (not delivered) and publishes that failed.
 */
export interface AnnouncementResult {
  queued: number;
  failed: number;
}

/** ManualEmailSend is E50's body; the recipient is the path's user. */
export interface ManualEmailSend {
  subject: string;
  body: string;
}

/** ManualEmailResult is the address the one-to-one email was queued for. */
export interface ManualEmailResult {
  email: string;
}

// --- §3.14 Session and shell ----------------------------------------------

/**
 * Me is E51's result: the caller (impersonation applied), or null when
 * anonymous, and whether the real user is a site admin holding a valid
 * impersonation cookie (always false for anonymous and bearer callers).
 */
export interface Me {
  user: VUser | null;
  impersonating: boolean;
}

/** ImpersonationStart is E52's body: the user to view as. */
export interface ImpersonationStart {
  user_id: number;
}

/**
 * AppConfig is E55's result: the values pages used to read from the
 * environment while rendering on the server.
 */
export interface AppConfig {
  /** `environment` is ENV, "local" when unset. */
  environment: string;
  /** `idp_public_url` is IDP_PUBLIC_URL; the account page links to it. */
  idp_public_url: string | null;
  /** `mcp_url` is MCP_RESOURCE_URL, else {APP_BASE_URL}/mcp, else null. */
  mcp_url: string | null;
}

/**
 * UnsubscribePreview is E56's result: the notification type a valid
 * unsubscribe link turns off.
 */
export interface UnsubscribePreview {
  type: OptionalNotificationType;
}

// --- §3.15 Benchmarks -----------------------------------------------------

export interface BenchmarkOption {
  option_id: number;
  text: string;
  probability: number;
}

export interface BenchmarkEntry {
  prop_id: number;
  prop_text: string;
  forecast: number | null;
  notes: string;
  options: BenchmarkOption[];
  score: number | null;
}

export interface Benchmark {
  id: number;
  name: string;
  description: string;
  forecasts: BenchmarkEntry[];
  score: number | null;
  scored: number;
}

export interface BenchmarkInputOption {
  option_id: number;
  /**
   * `probability` may be absent as well as null, so that the operation, not
   * the decoder, refuses it and can name the row ("Row N (prop P): missing
   * option probability"). The client's type still requires it.
   */
  probability: number | null;
}

export interface BenchmarkPrediction {
  prop_id: number;
  forecast?: number | null;
  probabilities?: BenchmarkInputOption[];
  notes?: string;
}

export interface BenchmarkCreate {
  name: string;
  description?: string;
  forecasts?: BenchmarkPrediction[];
}

export interface BenchmarkUpdate {
  name?: string | null;
  description?: string | null;
}

export interface BenchmarkBatch {
  forecasts: BenchmarkPrediction[];
}

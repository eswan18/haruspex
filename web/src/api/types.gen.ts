/*
 * GENERATED FILE — or it will be.
 *
 * The whole of this file is to be replaced by the output of the Go type
 * generator (`go run ./cmd/gentypes`, DESIGN.md "Frontend > Types"), and CI
 * will fail when it is stale. Until that exists it holds a hand transcription
 * of EVERY named type in docs/rewrite/API.md §3, in that section's order.
 *
 * Rules, now and after:
 *   - Do not add a type here by hand for a new page. Ask for the generator
 *     (or, until it lands, transcribe from API.md §3 here and nowhere else).
 *   - Never declare a response type anywhere else in web/src.
 *   - A timestamp is a `DateTime`, which is a real `Date`: these types
 *     describe values as components receive them, not the raw JSON. On the
 *     wire it is an RFC 3339 string (API.md §1.7); the client (./client.ts,
 *     via ./dates.ts) revives every response and `JSON.stringify` writes a
 *     `Date` back out as one. The generator must emit `DateTime`, not
 *     `string`, for datetime members.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a `Date` everywhere in the
 * frontend: see ./dates.ts for the one place the conversion happens.
 */
export type DateTime = Date;

// --- §3.1 Enums and the envelope -----------------------------------------

export type ErrorCode =
  | "UNAUTHORIZED"
  | "NOT_FOUND"
  | "VALIDATION_ERROR"
  | "DATABASE_ERROR"
  | "UNKNOWN_ERROR";

export type PropKind = "binary" | "one_of" | "any_of";

export type CompetitionRole = "admin" | "forecaster";

/** A pending suggestion has `null` instead (see `VSuggestedProp.status`). */
export type SuggestedPropStatus = "accepted" | "rejected";

export type OptionalNotificationType =
  | "competition.member_added"
  | "competition.prop_added"
  | "admin.announcement";

export type SeasonState = "upcoming" | "open" | "scoring" | "final";

export interface ErrorBody {
  code: ErrorCode;
  /** Shown to the user verbatim. */
  message: string;
  /** Absent unless the endpoint says the error carries field errors. */
  fields?: { [field: string]: string[] };
}

export interface ErrorResponse {
  error: ErrorBody;
}

// --- §3.2 Small shared shapes ---------------------------------------------

/** E21, E23, E42. */
export interface IdResponse {
  id: number;
}

/** E9, E48. */
export interface CountResponse {
  count: number;
}

/** E8. */
export interface RoleResponse {
  role: CompetitionRole | null;
}

/** E40. */
export interface EnabledResponse {
  enabled: boolean;
}

/** E16. */
export interface PropCreated {
  prop_id: number;
}

// --- §3.3 Competitions and members ----------------------------------------

export interface Competition {
  id: number;
  name: string;
  forecasts_open_date: DateTime | null;
  forecasts_close_date: DateTime | null;
  end_date: DateTime | null;
  is_private: boolean;
  created_by_user_id: number | null;
  created_at: DateTime;
  updated_at: DateTime;
}

export interface CompetitionWithRole extends Competition {
  role: CompetitionRole | null;
  can_add_props: boolean;
}

/** Request, E4. Absent and `null` differ for the three dates (API.md E4). */
export interface CompetitionCreate {
  name: string;
  is_private?: boolean;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

/** Request, E5. PATCH: absent = unchanged, `null` = set NULL. */
export interface CompetitionUpdate {
  name?: string;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

/** A `competition_members` row (E11's result). */
export interface CompetitionMember {
  id: number;
  competition_id: number;
  user_id: number;
  role: CompetitionRole;
  created_at: DateTime;
  updated_at: DateTime;
}

/** A `v_competition_members` row (E7). */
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
  /** Null unless the caller is a site admin or an admin of this competition. */
  user_email: string | null;
  user_username: string | null;
  user_picture_url: string | null;
}

/** E10. */
export interface EligibleMember {
  id: number;
  name: string;
  username: string | null;
}

/** Request, E11. */
export interface MemberAdd {
  user_id: number;
  role: CompetitionRole;
}

/** Request, E13. */
export interface MemberRoleUpdate {
  role: CompetitionRole;
}

// --- §3.4 Props and options -----------------------------------------------

/** A `v_props` row. */
export interface VProp {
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
  /** The EFFECTIVE forecast deadline (prop's own, else the competition's). */
  competition_forecasts_close_date: DateTime | null;
  competition_forecasts_open_date: DateTime | null;
  resolution_id: number | null;
  resolution: boolean | null;
  resolution_user_id: number | null;
  resolution_notes: string | null;
  resolution_voided: boolean | null;
}

export interface PropOptionSummary {
  option_id: number;
  text: string;
  position: number;
  outcome: boolean | null;
  user_forecast: number | null;
  community_average: number | null;
}

/** E15. */
export interface PropWithOptions extends VProp {
  options: PropOptionSummary[];
}

/** E25. */
export interface PropWithUserForecast extends VProp {
  user_forecast: number | null;
  user_forecast_id: number | null;
  community_average: number | null;
  options: PropOptionSummary[];
}

/** Request, E16. */
export interface PropCreate {
  text: string;
  kind?: PropKind;
  category_id?: number | null;
  notes?: string | null;
  competition_id?: number | null;
  personal?: boolean;
  forecasts_due_date?: DateTime | null;
  resolution_due_date?: DateTime | null;
  options?: string[];
  notify_members?: boolean;
}

/** Request, E17. PATCH: absent = unchanged, `null` = set NULL. */
export interface PropUpdate {
  text?: string;
  notes?: string | null;
  category_id?: number | null;
  competition_id?: number | null;
  forecasts_due_date?: DateTime | null;
  resolution_due_date?: DateTime | null;
}

/** Request, E19. */
export interface PropOptionLabel {
  id: number;
  text: string;
}

/** Request, E19. */
export interface PropOptionsUpdate {
  options: PropOptionLabel[];
}

// --- §3.5 Forecasts -------------------------------------------------------

/** A `v_forecasts` row. */
export interface VForecast {
  forecast_id: number;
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
  /** The EFFECTIVE forecast deadline, as on `VProp`. */
  competition_forecasts_close_date: DateTime | null;
  competition_forecasts_open_date: DateTime | null;
  resolution_id: number | null;
  resolution: boolean | null;
  resolution_user_id: number | null;
  resolution_notes: string | null;
  resolution_created_at: DateTime | null;
  resolution_updated_at: DateTime | null;
  resolution_voided: boolean | null;
  /** Per-prop score 0-1, lower is better; null while unresolved and for a void. */
  score: number | null;
}

/** E26. */
export interface ForecastWithOptions extends VForecast {
  options: PropOptionSummary[];
}

/** Request, E21. */
export interface ForecastCreate {
  prop_id: number;
  forecast: number;
}

/** Request, E22. The body must have exactly this one member. */
export interface ForecastUpdate {
  forecast: number;
}

export interface OptionProbability {
  option_id: number;
  probability: number;
}

/** Request, E23. */
export interface ChoiceForecastSave {
  probabilities: OptionProbability[];
}

// --- §3.6 Resolutions -----------------------------------------------------

export interface OptionOutcome {
  option_id: number;
  outcome: boolean;
}

/** Request, E27. `notes`: absent = not supplied, `null` = clear. */
export interface ResolveRequest {
  resolution?: boolean | null;
  outcomes?: OptionOutcome[] | null;
  voided?: boolean;
  notes?: string | null;
  overwrite?: boolean;
}

// --- §3.7 Categories ------------------------------------------------------

export interface Category {
  id: number;
  name: string;
  created_at: DateTime;
  updated_at: DateTime;
}

// --- §3.8 Users and stats -------------------------------------------------

/** A `v_users` row. */
export interface VUser {
  id: number;
  name: string;
  email: string;
  is_admin: boolean;
  deactivated_at: DateTime | null;
  idp_user_id: string | null;
  username: string | null;
  picture_url: string | null;
  created_at: DateTime;
  updated_at: DateTime;
}

/** Request, E33. */
export interface UserActiveUpdate {
  active: boolean;
}

/** Request, E34. Any other member is an error. */
export interface UserUpdate {
  name?: string;
  email?: string;
}

export interface PeriodCount {
  /** First instant of the UTC period. */
  start: DateTime;
  count: number;
}

export interface UserCounts {
  active: number;
  deactivated: number;
  new_this_month: number;
  new_last_month: number;
}

export interface ForecastCounts {
  total: number;
  last_7_days: number;
}

export interface PropCounts {
  in_competitions: number;
  personal: number;
}

export interface CompetitionStats {
  id: number;
  name: string;
  state: SeasonState;
  /** Null for a public competition. */
  members: number | null;
  forecasters: number;
  props: number;
  forecasts: number;
  /** Null when the denominator is 0. */
  complete: number | null;
}

export interface CompetitionsStats {
  total: number;
  taking_forecasts: number;
  /** Ordered `created_at DESC, id DESC`. */
  rows: CompetitionStats[];
}

export interface SuggestionCounts {
  pending: number;
  accepted: number;
  rejected: number;
}

export interface NotificationOptOut {
  type: OptionalNotificationType;
  label: string;
  description: string;
  off: number;
}

export interface ActiveUserStats {
  today: number;
  last_7_days: number;
  last_30_days: number;
  last_30_days_still_active: number;
  /** 30 days, oldest first. */
  daily: PeriodCount[];
  /** 26 weeks, oldest first. */
  weekly: PeriodCount[];
  /** 12 months, oldest first. */
  monthly: PeriodCount[];
}

/** E35. */
export interface AdminStats {
  as_of: DateTime;
  users: UserCounts;
  forecasts: ForecastCounts;
  props: PropCounts;
  competitions: CompetitionsStats;
  suggestions: SuggestionCounts;
  /** One per `OptionalNotificationType`, registry order. */
  notifications: NotificationOptOut[];
  active_users: ActiveUserStats;
  /** 12 UTC months, oldest first. */
  signups_by_month: PeriodCount[];
  /** 12 UTC weeks (Monday start), oldest first. */
  forecasters_by_week: PeriodCount[];
}

// --- §3.9 Suggested props -------------------------------------------------

/** A `v_suggested_props` row. */
export interface VSuggestedProp {
  id: number;
  prop_text: string;
  notes: string | null;
  created_at: DateTime;
  user_id: number;
  user_name: string;
  user_email: string;
  /** Null = pending. */
  status: SuggestedPropStatus | null;
  decided_at: DateTime | null;
  decided_by_name: string | null;
}

/** Request, E38. */
export interface SuggestedPropCreate {
  prop: string;
  notes?: string | null;
}

/** Request, E39. Required; `null` reopens. */
export interface SuggestedPropStatusUpdate {
  status: SuggestedPropStatus | null;
}

// --- §3.10 Feature flags --------------------------------------------------

/** A `v_feature_flags` row. */
export interface VFeatureFlag {
  id: number;
  name: string;
  /** Null = the default row for everyone. */
  user_id: number | null;
  enabled: boolean;
  user_name: string | null;
  user_email: string | null;
  user_is_admin: boolean | null;
}

/** Request, E42. `user_id` absent = null. */
export interface FeatureFlagCreate {
  name: string;
  user_id?: number | null;
  enabled: boolean;
}

/** Request, E43. */
export interface FeatureFlagUpdate {
  enabled: boolean;
}

// --- §3.11 Notification preferences ---------------------------------------

/** E44: exactly the three `OptionalNotificationType` keys. */
export type NotificationPreferences = {
  [K in OptionalNotificationType]: boolean;
};

/** Request, E45. */
export interface NotificationPreferenceUpdate {
  enabled: boolean;
}

// --- §3.12 Scores ---------------------------------------------------------

export interface UserScore {
  user_id: number;
  user_name: string;
  score: number;
}

export interface UserCategoryScore {
  user_id: number;
  user_name: string;
  category_id: number;
  score: number;
}

/** E46. Arrays are unsorted; ranking is the frontend's. */
export interface CompetitionScore {
  overall_scores: UserScore[];
  category_scores: UserCategoryScore[];
  /** Never filtered by `exclude_incomplete`. */
  incomplete_user_ids: number[];
}

/** A missing per-option forecast is 0 and a missing outcome is false. */
export interface ScoredOption {
  text: string;
  user_forecast: number;
  outcome: boolean;
}

export interface UserForecastScore {
  forecast_id: number;
  prop_id: number;
  prop_text: string;
  category_id: number | null;
  category_name: string | null;
  kind: PropKind;
  forecast: number | null;
  resolution: boolean | null;
  score: number | null;
  options: ScoredOption[];
}

/** E47. */
export interface UserScoreBreakdown {
  user_id: number;
  user_name: string;
  overall_score: number;
  category_scores: UserCategoryScore[];
  /** Ordered `category_id ASC, prop_id ASC`. */
  forecast_scores: UserForecastScore[];
}

// --- §3.13 Announcements and email ----------------------------------------

/** Request, E49. */
export interface AnnouncementSend {
  subject: string;
  body: string;
  button_label?: string;
  button_link?: string;
  test: boolean;
}

export interface AnnouncementResult {
  queued: number;
  failed: number;
}

/** Request, E50. */
export interface ManualEmailSend {
  subject: string;
  body: string;
}

export interface ManualEmailResult {
  email: string;
}

// --- §3.14 Session and shell ----------------------------------------------

/** E51. */
export interface Me {
  user: VUser | null;
  impersonating: boolean;
}

/** Request, E52. */
export interface ImpersonationStart {
  user_id: number;
}

/** E55. */
export interface AppConfig {
  environment: string;
  idp_public_url: string | null;
  mcp_url: string | null;
}

/** E56. */
export interface UnsubscribePreview {
  type: OptionalNotificationType;
}

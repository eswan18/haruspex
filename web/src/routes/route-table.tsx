import { lazy, type ComponentType, type ReactNode } from "react";

import LoginPage from "@/pages/login/login-page";

import { loading } from "./loading";

/**
 * Every page in the app: the route table of frontend.md §2.1, as data.
 *
 * `router.tsx` turns each row into a route wrapped in its guard; the tests
 * walk the same rows. To add a page, add a row here and a file under
 * `@/pages`. `page` is the row number in frontend.md §2.1.
 */

/**
 * Who may see a page (frontend.md §2.0).
 *
 *   public     renders for anyone. In the old proxy only `/` and `/help`
 *              rendered signed out, and `/login` and `/unsubscribe` skipped
 *              the check altogether; all four are "public" here.
 *   signed-in  no session: redirect to `/login?redirect=<path+query>`.
 *   admin      as signed-in, and then the old `app/admin/layout.tsx` gate: a
 *              signed-in non-admin gets the "No access" sheet, not a redirect.
 *
 * Anything finer (a private competition, the personal-props flag, who may
 * write a prop) is the page's own business, decided from what the API says.
 */
export type RouteAccess = "public" | "signed-in" | "admin";

export interface AppRoute {
  /** Row number in frontend.md §2.1. */
  page: number;
  /** React Router path pattern. */
  path: string;
  /** A concrete URL for this pattern, query string included, for tests. */
  example: string;
  name: string;
  access: RouteAccess;
  Component: ComponentType;
  /** The old `loading.tsx` for this route, or null where there was none. */
  loading: ReactNode;
}

// One chunk per page, so a reader never downloads the admin area they cannot
// open. `/login` is not lazy: it is the one page reached with nothing cached.
const HomePage = lazy(() => import("@/pages/home-page"));
const HelpPage = lazy(() => import("@/pages/help/help-page"));
const UnsubscribePage = lazy(() => import("@/pages/unsubscribe/unsubscribe-page"));
const AccountPage = lazy(() => import("@/pages/account/account-page"));
const CompetitionsPage = lazy(() => import("@/pages/competitions/competitions-page"));
const CompetitionOverviewPage = lazy(() => import("@/pages/competitions/competition/overview-page"));
const BenchmarksPage = lazy(() => import("@/pages/competitions/competition/benchmarks-page"));
const BenchmarkPage = lazy(() => import("@/pages/competitions/competition/benchmark-page"));
const StandingsPage = lazy(() => import("@/pages/competitions/competition/standings-page"));
const ForecastStatsPage = lazy(() => import("@/pages/competitions/competition/forecast-stats-page"));
const MembersPage = lazy(() => import("@/pages/competitions/competition/members-page"));
const OpenPropsPage = lazy(() => import("@/pages/competitions/competition/props/open-props-page"));
const AwaitingPropsPage = lazy(() => import("@/pages/competitions/competition/props/awaiting-props-page"));
const ResolvedPropsPage = lazy(() => import("@/pages/competitions/competition/props/resolved-props-page"));
const NewCompetitionPropPage = lazy(() => import("@/pages/competitions/competition/props/new-prop-page"));
const CompetitionPropPage = lazy(() => import("@/pages/competitions/competition/props/prop-page"));
const UserScoresPage = lazy(() => import("@/pages/competitions/competition/scores/user-scores-page"));
const PersonalPropsPage = lazy(() => import("@/pages/props/personal-props-page"));
const NewPersonalPropPage = lazy(() => import("@/pages/props/new-personal-prop-page"));
const SuggestPropPage = lazy(() => import("@/pages/props/suggest-prop-page"));
const PropPage = lazy(() => import("@/pages/props/prop-page"));
const CalibrationPage = lazy(() => import("@/pages/standalone/calibration-page"));
const AdminIndexPage = lazy(() => import("@/pages/admin/admin-index-page"));
const AdminUsersPage = lazy(() => import("@/pages/admin/users/users-page"));
const AdminUserPage = lazy(() => import("@/pages/admin/users/user-page"));
const AdminUserEmailPage = lazy(() => import("@/pages/admin/users/user-email-page"));
const AdminCompetitionsPage = lazy(() => import("@/pages/admin/competitions/admin-competitions-page"));
const AnnouncementsPage = lazy(() => import("@/pages/admin/announcements/announcements-page"));
const FeatureFlagsPage = lazy(() => import("@/pages/admin/feature-flags/feature-flags-page"));
const SuggestedPropsPage = lazy(() => import("@/pages/admin/suggested-props/suggested-props-page"));
const AdminStatsPage = lazy(() => import("@/pages/admin/stats/stats-page"));
const ForecastProgressPage = lazy(() => import("@/pages/admin/forecast-progress/forecast-progress-page"));
const ForecastRunPage = lazy(() => import("@/pages/competitions/competition/forecast-run-page"));

export const routes: readonly AppRoute[] = [
  {
    page: 1,
    path: "/",
    example: "/",
    name: "Home",
    access: "public",
    Component: HomePage,
    loading: null,
  },
  {
    page: 2,
    path: "/login",
    example: "/login?redirect=%2Fcompetitions%2F1",
    name: "Sign in",
    access: "public",
    Component: LoginPage,
    loading: null,
  },
  {
    page: 3,
    path: "/help",
    example: "/help",
    name: "Help",
    access: "public",
    Component: HelpPage,
    loading: null,
  },
  {
    page: 4,
    path: "/unsubscribe",
    example: "/unsubscribe?t=1%3Aadmin.announcement%3Aabc",
    name: "Stop sending announcements?",
    access: "public",
    Component: UnsubscribePage,
    loading: null,
  },
  {
    page: 5,
    path: "/account",
    example: "/account",
    name: "Account",
    access: "signed-in",
    Component: AccountPage,
    loading: loading.account,
  },
  {
    page: 6,
    path: "/competitions",
    example: "/competitions",
    name: "Competitions",
    access: "signed-in",
    Component: CompetitionsPage,
    loading: loading.competitions,
  },
  {
    page: 7,
    path: "/competitions/:competitionId",
    example: "/competitions/1",
    name: "Competition overview",
    access: "signed-in",
    Component: CompetitionOverviewPage,
    loading: loading.competition,
  },
  {
    page: 8,
    path: "/competitions/:competitionId/standings",
    example: "/competitions/1/standings?showIncomplete=1",
    name: "Standings",
    access: "signed-in",
    Component: StandingsPage,
    loading: loading.competition,
  },
  {
    page: 9,
    path: "/competitions/:competitionId/forecast-stats",
    example: "/competitions/1/forecast-stats?view=boldest",
    name: "Forecast stats",
    access: "signed-in",
    Component: ForecastStatsPage,
    loading: loading.competition,
  },
  {
    page: 10,
    path: "/competitions/:competitionId/members",
    example: "/competitions/1/members",
    name: "Members",
    access: "signed-in",
    Component: MembersPage,
    loading: loading.competition,
  },
  {
    page: 11,
    path: "/competitions/:competitionId/props/open",
    example: "/competitions/1/props/open?tab=todo",
    name: "Open props",
    access: "signed-in",
    Component: OpenPropsPage,
    loading: loading.competition,
  },
  {
    page: 12,
    path: "/competitions/:competitionId/props/awaiting",
    example: "/competitions/1/props/awaiting",
    name: "Props awaiting result",
    access: "signed-in",
    Component: AwaitingPropsPage,
    loading: loading.competition,
  },
  {
    page: 13,
    path: "/competitions/:competitionId/props/resolved",
    example: "/competitions/1/props/resolved",
    name: "Resolved props",
    access: "signed-in",
    Component: ResolvedPropsPage,
    loading: loading.competition,
  },
  {
    page: 14,
    path: "/competitions/:competitionId/props/new",
    example: "/competitions/1/props/new?from=7",
    name: "New prop",
    access: "signed-in",
    Component: NewCompetitionPropPage,
    loading: loading.competition,
  },
  {
    page: 15,
    path: "/competitions/:competitionId/props/:propId",
    example: "/competitions/1/props/11",
    name: "Prop",
    access: "signed-in",
    Component: CompetitionPropPage,
    loading: loading.competition,
  },
  {
    page: 16,
    path: "/competitions/:competitionId/scores/user/:userId",
    example: "/competitions/1/scores/user/3?by=all",
    name: "Forecaster scores",
    access: "signed-in",
    Component: UserScoresPage,
    loading: loading.competition,
  },
  {
    page: 17,
    path: "/props",
    example: "/props?tab=open",
    name: "Your props",
    access: "signed-in",
    Component: PersonalPropsPage,
    loading: loading.props,
  },
  {
    page: 18,
    path: "/props/new",
    example: "/props/new",
    name: "New personal prop",
    access: "signed-in",
    Component: NewPersonalPropPage,
    loading: loading.props,
  },
  {
    page: 19,
    path: "/props/suggest",
    example: "/props/suggest",
    name: "Suggest a prop",
    access: "signed-in",
    Component: SuggestPropPage,
    loading: loading.props,
  },
  {
    page: 20,
    path: "/props/:propId",
    example: "/props/14",
    name: "Prop",
    access: "signed-in",
    Component: PropPage,
    loading: loading.props,
  },
  {
    page: 21,
    path: "/standalone/calibration",
    example: "/standalone/calibration",
    name: "Calibration",
    access: "signed-in",
    Component: CalibrationPage,
    loading: loading.calibration,
  },
  {
    page: 22,
    path: "/admin",
    example: "/admin",
    name: "Admin",
    access: "admin",
    Component: AdminIndexPage,
    loading: null,
  },
  {
    page: 23,
    path: "/admin/users",
    example: "/admin/users",
    name: "Users",
    access: "admin",
    Component: AdminUsersPage,
    loading: loading.adminUsers,
  },
  {
    page: 24,
    path: "/admin/users/:userId",
    example: "/admin/users/3",
    name: "User",
    access: "admin",
    Component: AdminUserPage,
    loading: loading.adminUsers,
  },
  {
    page: 25,
    path: "/admin/users/:userId/email",
    example: "/admin/users/3/email",
    name: "Email a user",
    access: "admin",
    Component: AdminUserEmailPage,
    loading: loading.adminUsers,
  },
  {
    page: 26,
    path: "/admin/competitions",
    example: "/admin/competitions",
    name: "Competitions (admin)",
    access: "admin",
    Component: AdminCompetitionsPage,
    loading: loading.adminCompetitions,
  },
  {
    page: 27,
    path: "/admin/announcements",
    example: "/admin/announcements",
    name: "Send an announcement",
    access: "admin",
    Component: AnnouncementsPage,
    loading: null,
  },
  {
    page: 28,
    path: "/admin/feature-flags",
    example: "/admin/feature-flags",
    name: "Feature flags",
    access: "admin",
    Component: FeatureFlagsPage,
    loading: loading.adminFeatureFlags,
  },
  {
    page: 29,
    path: "/admin/suggested-props",
    example: "/admin/suggested-props?reviewed=all",
    name: "Suggested props",
    access: "admin",
    Component: SuggestedPropsPage,
    loading: loading.adminSuggestedProps,
  },
  {
    page: 30,
    path: "/admin/stats",
    example: "/admin/stats",
    name: "Stats",
    access: "admin",
    Component: AdminStatsPage,
    loading: null,
  },
  {
    page: 31,
    path: "/admin/forecast-progress",
    example: "/admin/forecast-progress?competition=1",
    name: "Forecast progress",
    access: "admin",
    Component: ForecastProgressPage,
    loading: loading.adminForecastProgress,
  },
  {
    // Added after the rewrite. frontend.md §2.1 records the old app's 31
    // pages, so it has no row 32 and is not getting one.
    page: 32,
    path: "/competitions/:competitionId/forecast",
    example: "/competitions/1/forecast",
    name: "Forecasting run",
    access: "signed-in",
    Component: ForecastRunPage,
    loading: loading.competition,
  },
  {
    page: 33,
    path: "/competitions/:competitionId/benchmarks/new",
    example: "/competitions/1/benchmarks/new",
    name: "New benchmark",
    access: "signed-in",
    Component: BenchmarkPage,
    loading: loading.competition,
  },
  {
    page: 34,
    path: "/competitions/:competitionId/benchmarks/:benchmarkId/edit",
    example: "/competitions/1/benchmarks/1/edit",
    name: "Edit benchmark",
    access: "signed-in",
    Component: BenchmarkPage,
    loading: loading.competition,
  },
  {
    page: 35,
    path: "/competitions/:competitionId/benchmarks",
    example: "/competitions/1/benchmarks",
    name: "Benchmarks",
    access: "signed-in",
    Component: BenchmarksPage,
    loading: loading.competition,
  },
];

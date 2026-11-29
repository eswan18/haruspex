import { isApiError } from "@/api/errors";
import { useCompetition } from "@/api/hooks/competitions";
import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { useMe } from "@/api/hooks/session";
import type { Competition, VUser } from "@/api/types.gen";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import ErrorPage from "@/components/pages/error-page";
import { getCompetitionStatus } from "@/lib/competition-status";
import { describeThrownError } from "@/lib/thrown-error";

/**
 * The gate every competition route shares (was
 * `app/competitions/[competitionId]/access.ts` and `access-denied.tsx`).
 *
 * Same decisions, in the same order, from the API's answers:
 *
 *   id is not an integer          error      `Invalid competition ID '<raw>'`
 *   E3 fails                      error      the API's message
 *   private, E8 fails             error      the API's message
 *   private, role is null         forbidden  Private Competition / You are not a member of this competition.
 *   private, role present         ok         isAdmin = the membership role is "admin"
 *   public, upcoming, not admin   forbidden  Competition Not Available / This competition is not currently visible to users.
 *   otherwise                     ok         isAdmin = the site admin flag
 *
 * `cause` carries the thrown error when there was one, so a 401 still goes to
 * sign-in and a 403 still prints as a Locked sheet (the API is the authority;
 * `AccessDenied` hands those to `ApiErrorPage`).
 */
export type CompetitionAccess =
  | { ok: true; competition: Competition; user: VUser; isAdmin: boolean }
  | { ok: false; kind: "error"; title: string; cause?: unknown }
  | { ok: false; kind: "forbidden"; title: string; message: string };

/** `{ pending: true }` while the answers are on their way. */
export type CompetitionAccessState = { pending: true } | (CompetitionAccess & { pending?: false });

/**
 * Decide the access for the competition id in the URL. `now` is the page's one
 * clock, so "upcoming" agrees with every other date on the screen.
 *
 * Call it on a signed-in route (the guard guarantees a user); pages that need
 * the reader's membership role ask `useCurrentUserRole` themselves, which
 * shares this hook's cached answer for a private competition.
 */
export function useCompetitionAccess(
  competitionIdString: string | undefined,
  now: Date,
): CompetitionAccessState {
  const raw = competitionIdString ?? "";
  // `parseInt` as the old code had it, so "12abc" is 12.
  const parsed = parseInt(raw, 10);
  const valid = !isNaN(parsed);
  const { user } = useMe();

  const competitionQuery = useCompetition(valid ? parsed : undefined);
  const competition = competitionQuery.data;
  const isPrivate = competition?.is_private === true;
  const roleQuery = useCurrentUserRole(valid ? parsed : undefined, {
    enabled: isPrivate,
  });

  if (!valid) {
    return {
      ok: false,
      kind: "error",
      title: `Invalid competition ID '${raw}'`,
    };
  }
  if (competitionQuery.error) {
    return {
      ok: false,
      kind: "error",
      title: describeThrownError(competitionQuery.error),
      cause: competitionQuery.error,
    };
  }
  if (!competition || user === undefined) return { pending: true };

  if (competition.is_private) {
    if (roleQuery.error) {
      return {
        ok: false,
        kind: "error",
        title: describeThrownError(roleQuery.error),
        cause: roleQuery.error,
      };
    }
    if (!roleQuery.data) return { pending: true };
    if (roleQuery.data.role === null) {
      return {
        ok: false,
        kind: "forbidden",
        title: "Private Competition",
        message: "You are not a member of this competition.",
      };
    }
    return {
      ok: true,
      competition,
      user: user!,
      isAdmin: roleQuery.data.role === "admin",
    };
  }

  const status = getCompetitionStatus(
    competition.forecasts_open_date,
    competition.forecasts_close_date,
    competition.end_date,
    now,
  );
  if (status === "upcoming" && !user!.is_admin) {
    return {
      ok: false,
      kind: "forbidden",
      title: "Competition Not Available",
      message: "This competition is not currently visible to users.",
    };
  }

  return { ok: true, competition, user: user!, isAdmin: user!.is_admin };
}

/** Renders whichever refusal the gate returned. */
export function AccessDenied({
  access,
}: {
  access: Extract<CompetitionAccess, { ok: false }>;
}) {
  if (access.kind === "error") {
    // A 401 means the session is gone (sign in again) and a 403 is a refusal
    // the API made; anything else is the old `ErrorPage` titled with the text.
    if (
      isApiError(access.cause) &&
      (access.cause.status === 401 || access.cause.status === 403)
    ) {
      return <ApiErrorPage error={access.cause} notFoundAsError />;
    }
    return <ErrorPage title={access.title} />;
  }
  return <InaccessiblePage title={access.title} message={access.message} />;
}

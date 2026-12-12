import type { ReactNode } from "react";
import { useParams } from "react-router";

import { loading } from "@/routes/loading";

import {
  AccessDenied,
  useCompetitionAccess,
  type CompetitionAccess,
} from "./competition-access";

/**
 * The competition id in the URL, read as the gate reads it (`parseInt`, so
 * "12abc" is 12), or `undefined` when it is not a number.
 *
 * For a page to start the reads its body will need at the same time as the
 * gate's own, rather than after the gate has decided: none of them depends on
 * the competition row, only on its id. The page hands the results to its body;
 * nothing is drawn from them until the gate lets the reader through, and a
 * read given `undefined` holds back.
 */
export function useCompetitionIdParam(): number | undefined {
  const { competitionId } = useParams();
  const parsed = parseInt(competitionId ?? "", 10);
  return isNaN(parsed) ? undefined : parsed;
}

/** What a page gets once the gate has let it through. */
export type GrantedAccess = Extract<CompetitionAccess, { ok: true }>;

/**
 * `const access = await competitionAccess(id); if (!access.ok) return
 * <AccessDenied access={access} />;` as a component: the competition's
 * loading sheet while the answers arrive, the refusal sheet if there is one,
 * otherwise the page body, called with the granted access. A page body is its
 * own component so its own hooks only run once the gate is open.
 */
export function CompetitionGate({
  children,
}: {
  children: (access: GrantedAccess) => ReactNode;
}) {
  const { competitionId } = useParams();
  // One clock for the gate's decision; a page body takes its own.
  const access = useCompetitionAccess(competitionId, new Date());
  if ("pending" in access && access.pending) return loading.competition;
  if (!access.ok) return <AccessDenied access={access} />;
  return children(access);
}

import { forecastsHeldBack } from "../lib/held-back";
import type { PropOptionSummary, VProp, VUser } from "@/api/types.gen";

/*
 * What the server keeps back while a prop takes forecasts (DECISIONS.md, 87):
 * E20 leaves out everyone's forecasts on it but the reader's own, and E15 and
 * E25 send no average, whoever made the forecasts in it. A site admin gets
 * everything. The handlers apply it to whatever a test gives them, so a test
 * cannot show a page something the server would not send.
 */

/** Who is asking: only the two members the rule reads. */
export type MockReader = Pick<VUser, "id" | "is_admin">;

/** The prop as the server sends it to `reader`. */
export function withoutHeldBackAverages<
  T extends VProp & { options: PropOptionSummary[]; community_average?: number | null },
>(prop: T, reader: MockReader): T {
  if (!forecastsHeldBack(prop, reader, Date.now())) return prop;
  return {
    ...prop,
    ...("community_average" in prop ? { community_average: null } : {}),
    options: prop.options.map((o) => ({ ...o, community_average: null })),
  };
}

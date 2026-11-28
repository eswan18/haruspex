import { PropListPage } from "./prop-list-page";

/** `/competitions/[competitionId]/props/resolved` (frontend.md §2.2, page 13). */
export default function ResolvedPropsPage() {
  return <PropListPage bucket="resolved" />;
}

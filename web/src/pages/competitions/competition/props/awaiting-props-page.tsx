import { PropListPage } from "./prop-list-page";

/** `/competitions/[competitionId]/props/awaiting` (frontend.md §2.2, page 12). */
export default function AwaitingPropsPage() {
  return <PropListPage bucket="awaiting" />;
}

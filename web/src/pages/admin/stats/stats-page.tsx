import { useAdminStats } from "@/api/hooks/users";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { sheetCss } from "@/components/prop-list/sheet";

import { StatsSheet } from "./stats-sheet";

/**
 * `/admin/stats` (frontend.md §2.2, page 30; was `app/admin/stats/page.tsx`).
 *
 * Every number arrives computed from E35 (`GET /stats`); nothing is derived
 * here but the display strings. The route had no loading file, so nothing is
 * shown while the read is on its way. A failure was thrown to the error
 * boundary (an unauthorised one went to `/login`): `ApiErrorPage` does both.
 */
export default function StatsPage() {
  const stats = useAdminStats();
  if (stats.isPending) return null;
  if (stats.error) return <ApiErrorPage error={stats.error} notFoundAsError />;
  return (
    <>
      <style dangerouslySetInnerHTML={{ __html: sheetCss }} />
      <StatsSheet stats={stats.data} />
    </>
  );
}

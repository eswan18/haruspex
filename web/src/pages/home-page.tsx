import { useMe } from "@/api/hooks/session";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { RisoDashboard } from "@/components/dashboard/riso-dashboard";
import { SignedOutLanding } from "@/components/signed-out-landing";

/**
 * `/` (frontend.md §2.2, page 1; was `app/page.tsx`).
 *
 * "/" is the front door: visitors without a session get the landing page,
 * everyone signed in gets their dashboard. No loading file, so nothing is
 * drawn while the session is being read.
 */
export default function HomePage() {
  const { user, isLoading, error } = useMe();
  if (isLoading) return null;
  if (user === undefined) return <ApiErrorPage error={error} />;
  if (user === null) return <SignedOutLanding />;
  return <RisoDashboard user={user} />;
}

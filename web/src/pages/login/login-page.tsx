import { useSearchParams } from "@/lib/navigation";

import { LoginSheet } from "./login-sheet";

/**
 * `/login` (frontend.md §2.2, page 2; was `app/login/page.tsx`).
 *
 * Public, and shown to signed-in readers too (no redirect away). `redirect`
 * is where to land after signing in, default `/`; `error` is an OAuth failure
 * handed back by the server and printed verbatim.
 *
 * Difference from the old page: `redirect` is decoded once (by
 * URLSearchParams). The old page decoded it a second time because Next's
 * proxy encoded it twice; the guard here encodes it once.
 */
export default function LoginPage() {
  const params = useSearchParams();
  const redirectUrl = params.get("redirect") || "/";
  const error = params.get("error") ?? undefined;

  return <LoginSheet redirectUrl={redirectUrl} initialError={error} />;
}

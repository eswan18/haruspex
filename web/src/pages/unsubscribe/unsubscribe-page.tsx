import { useSearchParams } from "react-router";

import { useUnsubscribePreview } from "@/api/hooks/session";
import { isApiError } from "@/api/errors";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { NOTIFICATIONS } from "@/lib/notifications/types";

import { UnsubscribeSheet } from "./unsubscribe-sheet";

/**
 * `/unsubscribe` (frontend.md §2.2, page 4; was `app/unsubscribe/page.tsx`).
 *
 * The page an unsubscribe link lands on. It only ever asks, or reports what
 * the POST to `/api/unsubscribe` did: loading it NEVER writes (mail scanners
 * follow every URL in a message). What the token would turn off comes from E56
 * (the check the old page made while rendering); the press is the sheet's own
 * plain HTML form, unchanged, which posts to the server and is sent back here
 * with `&done=on|off`. `done` is cosmetic.
 *
 * No session is read, so it works from an email in any browser.
 *
 * Old behaviour kept: no `t` (or an empty one), or a token the server will not
 * vouch for, is the "This link is not valid" sheet. There was no loading state
 * (the server rendered it whole), so nothing is printed while E56 is on its
 * way. A failure that is not "invalid token" (server down) could not happen in
 * the old page; it is an ordinary error sheet here.
 */
export default function UnsubscribePage() {
  const [params] = useSearchParams();
  const token = params.get("t") || undefined;
  const done = params.get("done");
  const preview = useUnsubscribePreview(token);

  if (token === undefined) return <UnsubscribeSheet state="invalid" />;
  if (preview.error) {
    if (isApiError(preview.error) && preview.error.status === 400) {
      return <UnsubscribeSheet state="invalid" />;
    }
    return <ApiErrorPage error={preview.error} notFoundAsError />;
  }
  if (!preview.data) return null;

  const spec = NOTIFICATIONS[preview.data.type];
  // Only optional types survive verification, so this holds; the check is for
  // the type checker's sake rather than the reader's.
  if (!spec.optional) return <UnsubscribeSheet state="invalid" />;

  const state = done === "off" ? "off" : done === "on" ? "on" : "ask";
  return (
    <UnsubscribeSheet
      state={state}
      label={spec.label}
      description={spec.description}
      token={token}
    />
  );
}

import { useNotificationPreferences } from "@/api/hooks/notification-preferences";
import { useConfig } from "@/api/hooks/session";
import { loading } from "@/routes/loading";

import { AccountDetails } from "./account-details";

/**
 * `/account` (frontend.md §2.2, page 5; was `app/account/page.tsx`).
 *
 * The old server component read the reader's notification preferences before
 * rendering, "so the settings print with the record", and when that read
 * failed the section simply did not print. Same here: the account's loading
 * sheet stands in until E44 has answered (or failed), and a failure leaves
 * `notifications` null. The identity provider's public URL comes from
 * `GET /config` (`idp_public_url`, was `process.env.IDP_PUBLIC_URL`).
 */
export default function AccountPage() {
  const preferences = useNotificationPreferences();
  const { config, isLoading: configLoading } = useConfig();
  if (preferences.isPending || configLoading) return loading.account;

  // The sheet is the page: masthead, record, settings, and the door to the
  // provider. No wrapper heading, because the sheet prints its own.
  return (
    <AccountDetails
      idpPublicUrl={config?.idp_public_url ?? undefined}
      notifications={preferences.data ?? null}
    />
  );
}

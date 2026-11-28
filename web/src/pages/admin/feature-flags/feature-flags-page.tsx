import { useFeatureFlags } from "@/api/hooks/feature-flags";
import { describeThrownError } from "@/lib/thrown-error";
import { loading } from "@/routes/loading";

import { FeatureFlagsSheet } from "./feature-widget";

/**
 * `/admin/feature-flags` (frontend.md §2.2, page 28; was
 * `app/admin/feature-flags/page.tsx`).
 *
 * A failed read is not an error sheet: the old page passed no flags and the
 * error's message to the sheet, which prints it where the table would be.
 * Same here (so a 401 or 403 prints its message there too, as it did).
 */
export default function FeatureFlagsPage() {
  const flags = useFeatureFlags();
  if (flags.isPending) return loading.adminFeatureFlags;
  return (
    <FeatureFlagsSheet
      flags={flags.error ? [] : (flags.data ?? [])}
      error={flags.error ? describeThrownError(flags.error) : null}
    />
  );
}

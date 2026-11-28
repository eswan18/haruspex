import { useConfig } from "@/api/hooks/session";

import { HelpSheet } from "./help-sheet";

/**
 * `/help` (frontend.md §2.2, page 3; was `app/help/page.tsx`).
 *
 * The old page read the MCP URL from the server's environment per request
 * (`helpLinks()`); `GET /config` carries the same value as `mcp_url`. The old
 * page had no loading state because the server rendered it whole, so nothing
 * is printed until the config has arrived (printing "not set up" first would
 * be a lie). If the config cannot be read the sheet says the assistant setup
 * is unavailable, as it does for a site with no URL.
 */
export default function HelpPage() {
  const { config, isLoading } = useConfig();
  if (isLoading) return null;
  return <HelpSheet mcpUrl={config?.mcp_url ?? null} />;
}

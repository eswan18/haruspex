import { useConfig } from "@/api/hooks/session";
import { StatusIndicator } from "./status-indicator";

/**
 * Was a server component reading `process.env.ENV`; the value now comes from
 * `GET /config` (E55). Nothing is shown until it arrives, so production never
 * flashes a banner. (The old `VERCEL === "1"` escape is gone with Vercel.)
 */
export function EnvironmentIndicator() {
  const { config } = useConfig();
  if (!config) return null;
  const env = config.environment;

  // Only show banner for non-production environments
  if (env === "prod") {
    return null;
  }

  // This only renders outside production, so every environment it can show is
  // one you could mistake for production. They all get the second ink; the
  // word tells you which.
  return (
    <StatusIndicator variant="warning">
      {env.toUpperCase()} ENVIRONMENT
    </StatusIndicator>
  );
}

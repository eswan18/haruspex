/**
 * Prop status utilities
 *
 * This module provides centralized logic for determining prop lifecycle status
 * based on deadlines and resolution state.
 */

export type PropStatus =
  | "open" // Can still forecast
  | "unresolved" // Past deadline, awaiting resolution
  | "resolved-yes" // Resolved as true
  | "resolved-no" // Resolved as false
  | "resolved" // Resolved, but without a yes/no answer (choice props)
  | "voided"; // Settled with no outcome; scored for nobody

export interface PropStatusOptions {
  /** Current date for testing (default: new Date()) */
  currentDate?: Date;
  /**
   * Whether the prop has been resolved without a boolean resolution.
   * Choice props record their outcome via resolution_id, leaving
   * `resolution` null, so callers pass this to get "resolved".
   */
  isResolved?: boolean;
  /** Whether the prop was voided. Takes precedence over everything else. */
  isVoided?: boolean;
}

/**
 * Get the status of a prop based on its deadline and resolution
 *
 * @param closeDate - The deadline for forecasts (forecasts_due_date for private, competition_forecasts_close_date for public)
 * @param resolution - The resolution value (null if unresolved, true/false if resolved)
 * @param options - Optional configuration
 * @returns The prop status
 *
 * @example
 * // Open prop with no deadline
 * getPropStatus(null, null) // "open"
 *
 * // Prop past its deadline with no resolution yet
 * getPropStatus(pastDate, null) // "unresolved"
 *
 * // Resolved prop
 * getPropStatus(pastDate, true) // "resolved-yes"
 */
export function getPropStatus(
  closeDate: Date | null,
  resolution: boolean | null,
  options?: PropStatusOptions,
): PropStatus {
  const currentDate = options?.currentDate ?? new Date();

  // A void is settled and has no answer, whatever the dates say.
  if (options?.isVoided) {
    return "voided";
  }

  // Check resolution first - resolved props have a definitive status regardless of dates
  if (resolution !== null) {
    return resolution ? "resolved-yes" : "resolved-no";
  }

  // Choice props resolve without a boolean, so they get a plain "resolved"
  if (options?.isResolved) {
    return "resolved";
  }

  // No deadline means always open
  if (closeDate === null) {
    return "open";
  }

  const timeUntilClose = closeDate.getTime() - currentDate.getTime();

  // Past deadline
  if (timeUntilClose <= 0) {
    return "unresolved";
  }

  return "open";
}

interface ForecastDates {
  prop_forecasts_due_date?: Date | null;
  competition_forecasts_close_date?: Date | null;
  competition_is_private?: boolean | null;
}

/** The public season's effective close, or the private/personal prop's own deadline. */
export function forecastDeadline(
  prop: ForecastDates,
  isPrivate = prop.competition_is_private,
): Date | null {
  if (isPrivate) return prop.prop_forecasts_due_date ?? null;
  return prop.competition_forecasts_close_date ?? prop.prop_forecasts_due_date ?? null;
}

export function getPropStatusFromProp(
  prop: ForecastDates & {
    resolution: boolean | null;
    resolution_id?: number | null;
    resolution_voided?: boolean | null;
  },
  options?: PropStatusOptions,
): PropStatus {
  return getPropStatus(forecastDeadline(prop), prop.resolution, {
    ...options,
    isResolved: prop.resolution_id != null,
    isVoided: prop.resolution_voided === true,
  });
}

/**
 * Whether a competition's prop still takes forecasts: its deadline (the
 * prop's own in a private competition, the season's in a public one) is in the
 * future or absent, and it has not been settled. A resolution or a void
 * settles a prop even before its deadline; both leave a `resolution_id`.
 */
export function isOpenInCompetition(
  prop: {
    prop_forecasts_due_date: Date | null;
    competition_forecasts_close_date: Date | null;
    resolution_id: number | null;
  },
  isPrivate: boolean,
  now: Date,
): boolean {
  if (prop.resolution_id !== null) return false;
  const due = forecastDeadline(prop, isPrivate);
  return due === null || new Date(due) > now;
}

/**
 * Get human-readable label for a prop status
 */
export function getPropStatusLabel(status: PropStatus): string {
  switch (status) {
    case "open":
      return "Open";
    case "unresolved":
      return "Unresolved";
    case "resolved-yes":
      return "Yes";
    case "resolved-no":
      return "No";
    case "resolved":
      return "Resolved";
    case "voided":
      return "Voided";
  }
}

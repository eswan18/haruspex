/**
 * Option-label checks for choice props, run by the prop forms before the
 * server re-checks them. Pure module (no database imports). Validating
 * forecasts and outcomes, and scoring, belong to the server
 * (`api/internal/rules`).
 */
import { MAX_OPTIONS, MAX_OPTION_LENGTH, MIN_OPTIONS } from "./prop-kind";

export interface OptionOutcome {
  optionId: number;
  outcome: boolean;
}

export function validateOptionLabels(labels: string[]): string[] {
  const errors: string[] = [];
  const trimmed = labels.map((l) => l.trim());
  if (trimmed.length < MIN_OPTIONS) {
    errors.push(`At least ${MIN_OPTIONS} options are required`);
  }
  if (trimmed.length > MAX_OPTIONS) {
    errors.push(`At most ${MAX_OPTIONS} options are allowed`);
  }
  if (trimmed.some((l) => l.length === 0)) {
    errors.push("Options cannot be blank");
  }
  if (trimmed.some((l) => l.length > MAX_OPTION_LENGTH)) {
    errors.push(`Options must be at most ${MAX_OPTION_LENGTH} characters`);
  }
  if (new Set(trimmed).size !== trimmed.length) {
    errors.push("Options must be unique");
  }
  return errors;
}

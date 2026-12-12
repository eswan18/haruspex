/**
 * Prop kinds. Pure module: no database imports, safe for unit tests and
 * client components.
 *
 * - binary: one yes/no probability (every pre-existing prop).
 * - one_of: mutually exclusive options; probabilities sum to 1; exactly one
 *   option resolves true.
 * - any_of: independent options; probabilities unconstrained; any number of
 *   options (including none) resolve true.
 *
 * See docs/superpowers/specs/2026-09-01-choice-props-design.md.
 */
export const PROP_KINDS = ["binary", "one_of", "any_of"] as const;
export type PropKind = (typeof PROP_KINDS)[number];
export type ChoiceKind = Exclude<PropKind, "binary">;

export const PROP_KIND_LABELS: Record<PropKind, string> = {
  binary: "Yes / No",
  one_of: "Pick one",
  any_of: "Any that apply",
};

export const MIN_OPTIONS = 2;
export const MAX_OPTIONS = 20;
export const MAX_OPTION_LENGTH = 200;

export function isChoiceKind(kind: PropKind): kind is ChoiceKind {
  return kind === "one_of" || kind === "any_of";
}

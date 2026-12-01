"use client";

import { useCallback, useMemo, useState } from "react";

import { useServerAction } from "@/hooks/use-server-action";
import {
  saveChoiceForecast,
  saveChoiceForecastInvalidates,
} from "@/api/hooks/forecasts";
import { type ChoiceKind, isChoiceKind } from "@/lib/prop-kind";
import type { PropWithUserForecast } from "@/api/types.gen";

import {
  type ChoiceEntryValues,
  entriesEqual,
  isEntryComplete,
  toProbabilities,
  valuesFromOptions,
} from "./choice-entry";

interface UseChoiceForecastEntryOptions {
  /** Called after a successful save. The save already invalidates the queries that hold the prop. */
  onSaved?: () => void;
  /** `false` drops the "Forecast saved!" toast; a failure is still toasted. Default `true`. */
  showSuccessToast?: boolean;
}

interface ChoiceForecastEntry {
  kind: ChoiceKind;
  optionIds: number[];
  values: ChoiceEntryValues;
  setValue: (optionId: number, value: number) => void;
  hasChanges: boolean;
  canSave: boolean;
  isSaving: boolean;
  save: () => Promise<void>;
  cancel: () => void;
}

/**
 * The entry state for one choice prop, shared by every surface that lets a
 * user forecast one: the card in a competition's prop list and the single-prop
 * page. The values live here, the save button's enabled-ness comes from
 * `canSave && hasChanges`, and `save` posts the whole set of probabilities in
 * one server action.
 *
 * Only call this for a choice prop (`isChoiceKind(prop.prop_kind)`). A binary
 * prop carries no options, so the entry would be empty; it fails closed
 * (`canSave` is false) rather than saving nothing.
 *
 * Local edits are re-seeded whenever `prop.options` changes identity — a
 * `router.refresh()` after a save hands down freshly fetched options, and the
 * editor should show what the server now holds rather than the stale draft.
 */
export function useChoiceForecastEntry(
  prop: PropWithUserForecast,
  { onSaved, showSuccessToast = true }: UseChoiceForecastEntryOptions = {},
): ChoiceForecastEntry {
  // `one_of` is the safe fallback for a non-choice prop: an empty entry never
  // totals 100%, so `canSave` stays false.
  const kind: ChoiceKind = isChoiceKind(prop.prop_kind)
    ? prop.prop_kind
    : "one_of";

  const optionIds = useMemo(
    () => prop.options.map((option) => option.option_id),
    [prop.options],
  );
  const saved = useMemo(() => valuesFromOptions(prop.options), [prop.options]);

  const [values, setValues] = useState<ChoiceEntryValues>(saved);
  // Keyed on `prop.options` itself, not on the memoised `saved`: `useMemo` is
  // a performance hint React may drop, and a dropped cache must not look like
  // fresh options and discard an in-progress entry.
  const [seededFrom, setSeededFrom] = useState(prop.options);
  if (seededFrom !== prop.options) {
    // New options from the server: drop local edits and show what it holds.
    setSeededFrom(prop.options);
    setValues(valuesFromOptions(prop.options));
  }

  const saveAction = useServerAction(saveChoiceForecast, {
    successMessage: "Forecast saved!",
    invalidates: saveChoiceForecastInvalidates,
    onSuccess: onSaved,
    showSuccessToast,
  });

  const setValue = useCallback((optionId: number, value: number) => {
    setValues((previous) => ({ ...previous, [optionId]: value }));
  }, []);

  const hasChanges = !entriesEqual(values, saved, optionIds);
  const canSave = isEntryComplete(kind, optionIds, values);

  const { execute } = saveAction;
  const save = useCallback(async () => {
    // Guard as well as disabling the button: `toProbabilities` throws on an
    // incomplete entry.
    if (!canSave) return;
    await execute({
      prop_id: prop.prop_id,
      save: {
        probabilities: toProbabilities(values, optionIds).map((p) => ({
          option_id: p.optionId,
          probability: p.probability,
        })),
      },
    });
  }, [canSave, execute, optionIds, prop.prop_id, values]);

  const cancel = useCallback(() => setValues(saved), [saved]);

  return {
    kind,
    optionIds,
    values,
    setValue,
    hasChanges,
    canSave,
    isSaving: saveAction.isLoading,
    save,
    cancel,
  };
}

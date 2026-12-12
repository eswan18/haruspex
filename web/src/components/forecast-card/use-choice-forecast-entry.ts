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
  save: () => Promise<boolean>;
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
 * When the entry follows the server. A refetch hands down new options often
 * (every forecast save invalidates the props, and each option's
 * `community_average` moves whenever anyone forecasts), so the entry reacts
 * only to a change in what the reader's own saved forecast says, or in which
 * options there are, never to a new array as such:
 *
 * - An entry the reader has not touched since it was last seeded takes the
 *   new saved values.
 * - An entry with edits keeps them: the reader's work is never replaced
 *   behind their back, even by their own save from another device. Saving
 *   from here then writes what they see; Cancel shows what the server holds.
 * - After a successful save here, the entry counts as untouched against what
 *   was sent, so the refetch that follows replaces it with what the server
 *   stored (unless the reader edited again while it was on its way).
 * - Options an admin adds or removes while the reader has edits are
 *   reconciled: a removed option's value is dropped, so it no longer counts
 *   in the total, and an added option starts at the reader's saved value for
 *   it (normally unset), so a pick-one entry cannot be saved until it is
 *   placed.
 */
export function useChoiceForecastEntry(
  prop: PropWithUserForecast,
  { showSuccessToast = true }: UseChoiceForecastEntryOptions = {},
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
  // What the entry follows, as a string so it compares by value: a refetch
  // that brings a new array with the same saved forecast is no change, and
  // nothing here depends on `useMemo` keeping its cache.
  const savedKey = savedForecastKey(prop.options);

  const [values, setValues] = useState<ChoiceEntryValues>(saved);
  // The saved forecast the entry was last seeded from (`key`), and the values
  // it counts as untouched against (`values`): the server's then, or what this
  // entry last sent successfully.
  const [seed, setSeed] = useState<Seed>(() => ({
    key: savedKey,
    values: saved,
  }));
  if (seed.key !== savedKey) {
    const fresh = valuesFromOptions(prop.options);
    const ids = prop.options.map((option) => option.option_id);
    const touched = !entriesEqual(values, seed.values, unionIds(values, seed.values));
    setSeed({ key: savedKey, values: fresh });
    setValues(touched ? reconcile(values, fresh, ids) : fresh);
  }

  const saveAction = useServerAction(saveChoiceForecast, {
    successMessage: "Forecast saved!",
    invalidates: saveChoiceForecastInvalidates,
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
    if (!canSave) return false;
    const probabilities = toProbabilities(values, optionIds);
    const result = await execute({
      prop_id: prop.prop_id,
      save: {
        probabilities: probabilities.map((p) => ({
          option_id: p.optionId,
          probability: p.probability,
        })),
      },
    });
    if (result.success) {
      // Untouched against what was sent: the refetch the save set off then
      // shows what the server stored. The key is left alone, so that refetch
      // is still seen as a change.
      const sent: ChoiceEntryValues = {};
      for (const p of probabilities) sent[p.optionId] = p.probability;
      setSeed((current) => ({ ...current, values: sent }));
    }
    return result.success;
  }, [canSave, execute, optionIds, prop.prop_id, values]);

  const cancel = useCallback(() => {
    setValues(saved);
    setSeed((current) => ({ ...current, values: saved }));
  }, [saved]);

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

interface Seed {
  key: string;
  values: ChoiceEntryValues;
}

/** The options and the reader's saved value for each, in order: what the entry follows. */
function savedForecastKey(options: PropWithUserForecast["options"]): string {
  return JSON.stringify(
    options.map((option) => [option.option_id, option.user_forecast]),
  );
}

function unionIds(a: ChoiceEntryValues, b: ChoiceEntryValues): number[] {
  return [...new Set([...Object.keys(a), ...Object.keys(b)])].map(Number);
}

/** The reader's values on today's options: removed ones dropped, added ones from `fresh`. */
function reconcile(
  values: ChoiceEntryValues,
  fresh: ChoiceEntryValues,
  optionIds: number[],
): ChoiceEntryValues {
  const next: ChoiceEntryValues = {};
  for (const id of optionIds) {
    next[id] = id in values ? values[id] : fresh[id];
  }
  return next;
}

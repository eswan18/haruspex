import { useEffect, useRef, useState, type ReactNode } from "react";

import {
  createForecast,
  createForecastInvalidates,
  updateForecast,
  updateForecastInvalidates,
} from "@/api/hooks/forecasts";
import type { Competition, PropWithUserForecast } from "@/api/types.gen";
import {
  entriesEqual,
  entryTotalPercent,
  isEntryComplete,
  valuesFromOptions,
  type ChoiceEntryValues,
} from "@/components/forecast-card/choice-entry";
import { useChoiceForecastEntry } from "@/components/forecast-card/use-choice-forecast-entry";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { LocalDate } from "@/components/local-date";
import { useRouter } from "@/lib/navigation";
import { forecastDeadline } from "@/lib/prop-status";
import Link from "@/components/link";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { MarkdownRenderer } from "@/components/markdown";
import { useServerAction } from "@/hooks/use-server-action";
import { isOpenToForecast, shortDate } from "@/lib/owed-forecasts";
import { isChoiceKind } from "@/lib/prop-kind";

import {
  KIND_WORD,
  choiceLabel,
  receipt,
  nextTodo,
  pad,
  serverLabel,
  toPercent,
  totalText,
  withChoiceValues,
} from "./run";
import { runCss } from "./sheet";

const PRESETS = [1, 10, 25, 50, 75, 90, 99];
const HOME = "/";
const ENTRY_FORM = "forecast-run-entry";

/**
 * What this visit has recorded for a prop. The save invalidates the props
 * list, and the refetch will say the same; until it lands, this is what
 * counts the prop as recorded and what its figure prints.
 */
interface Recorded {
  label: string;
  /** Binary: the forecast's id, so recording it again updates rather than creates. */
  forecastId?: number;
  /** Binary: 0..1. */
  binary?: number;
  /** Choice: 0..1 per option. */
  choice?: ChoiceEntryValues;
}

function without<T>(record: Record<number, T>, id: number): Record<number, T> {
  const next = { ...record };
  delete next[id];
  return next;
}

/** What every card shows around its entry: how it got here and where it can go. */
interface CardNav {
  saved: boolean;
  canPrev: boolean;
  canSkip: boolean;
  onPrev: () => void;
  onSkip: () => void;
  recordLabel: string;
  /** The "✓ 03 recorded at 62%" line, or null. */
  last: { n: string; text: string } | null;
  /** Take focus on arrival (true once the reader has moved through the run). */
  focusOnMount: boolean;
  saving: boolean;
  record: (save: () => Promise<Recorded | undefined>, exit: boolean) => Promise<void>;
}

function CardFrame({
  prop,
  nav,
  entry,
  canRecord,
  onRecord,
}: {
  prop: PropWithUserForecast;
  nav: CardNav;
  entry: ReactNode;
  canRecord: boolean;
  onRecord: (exit: boolean) => void;
}) {
  const busy = nav.saving;
  const due = forecastDeadline(prop);
  const heading = useRef<HTMLHeadingElement>(null);
  // A new card replaces the one the reader just recorded or left, and the
  // button they pressed goes with it. Focus the new claim instead, which also
  // scrolls it into view on a phone.
  useEffect(() => {
    if (nav.focusOnMount) heading.current?.focus();
  }, [nav.focusOnMount]);

  const tags = [prop.category_name, KIND_WORD[prop.prop_kind]]
    .filter(Boolean)
    .join(" · ");

  return (
    <main className="column">
      <div className="tags">
        <span>{tags}</span>
        {nav.saved && <span className="stamp">Recorded</span>}
      </div>
      <h2 className="claim" tabIndex={-1} ref={heading}>
        <MarkdownRenderer>{prop.prop_text}</MarkdownRenderer>
      </h2>
      {prop.prop_notes && (
        <div className="notes">
          <MarkdownRenderer>{prop.prop_notes}</MarkdownRenderer>
        </div>
      )}

      {due && <p className="deadline">Forecasts due <LocalDate date={due} includeTime /></p>}

      <form
        id={ENTRY_FORM}
        onSubmit={(event) => {
          event.preventDefault();
          if (!canRecord || busy) return;
          const submitter = (event.nativeEvent as SubmitEvent).submitter;
          onRecord(submitter?.getAttribute("value") === "exit");
        }}
      >
        <fieldset className="entry" disabled={busy}>{entry}</fieldset>
      </form>

      <div className="spacer" />

      {nav.last && (
        <p className="last mono">
          {receipt(nav.last.n, nav.last.text)}
        </p>
      )}

      <div className="acts">
        <button
          type="button"
          className="quiet"
          disabled={!nav.canPrev || busy}
          onClick={nav.onPrev}
        >
          ← Previous
        </button>
        <button
          type="button"
          className="quiet"
          disabled={!nav.canSkip || busy}
          onClick={nav.onSkip}
        >
          Skip for now
        </button>
        <button
          type="submit"
          form={ENTRY_FORM}
          className="plate"
          disabled={!canRecord || busy}
        >
          <span>{busy ? "Saving…" : nav.recordLabel}</span>
          <span aria-hidden="true">→</span>
        </button>
      </div>
    </main>
  );
}

/** The category picker's value for "no category chosen". */
const ALL_CATEGORIES = "__all__";

/** Which props the list shows: the same three words as the open-props page. */
type Stage = "todo" | "done" | "all";
const STAGES: { id: Stage; label: string }[] = [
  { id: "todo", label: "To do" },
  { id: "done", label: "Done" },
  { id: "all", label: "All" },
];

/**
 * A yes/no prop: one percent, set with the slider, the steppers or a preset.
 * Nothing is set until the reader touches it, so Record waits for a touch.
 */
function BinaryCard({
  prop,
  pct,
  onPct,
  forecastId,
  nav,
}: {
  prop: PropWithUserForecast;
  /** Whole percent, or null while unset. */
  pct: number | null;
  onPct: (pct: number | null) => void;
  /** The reader's forecast on this prop, if any: Record then updates it. */
  forecastId: number | null;
  nav: CardNav;
}) {
  // One save per prop down a run of forty: a toast each time would be noise.
  // The "recorded at" line says it instead; a failure is still toasted.
  const create = useServerAction(createForecast, {
    invalidates: createForecastInvalidates,
    showSuccessToast: false,
  });
  const update = useServerAction(updateForecast, {
    invalidates: updateForecastInvalidates,
    showSuccessToast: false,
  });
  // What is in the figure's field while it has focus; null when it does not.
  const [typed, setTyped] = useState<string | null>(null);
  const set = (v: number) => onPct(Math.max(0, Math.min(100, Math.round(v))));

  const save = async (): Promise<Recorded | undefined> => {
    if (pct === null) return;
    const forecast = pct / 100;
    const label = `${pct}%`;
    if (forecastId !== null) {
      const result = await update.execute({
        id: forecastId,
        update: { forecast },
      });
      if (result.success) {
        return { label, forecastId, binary: forecast };
      }
    } else {
      const result = await create.execute({ prop_id: prop.prop_id, forecast });
      if (result.success) {
        return { label, forecastId: result.data.id, binary: forecast };
      }
    }
  };

  const entry = (
    <>
      <div className="dial">
        <button
          type="button"
          className="step"
          aria-label="One percent lower"
          onClick={() => set((pct ?? 50) - 1)}
        >
          −
        </button>
        <span className={pct === null ? "fig unset" : "fig"}>
          <input
            className="typed"
            value={typed ?? (pct === null ? "" : String(pct))}
            inputMode="numeric"
            maxLength={3}
            placeholder="–"
            aria-label="Type your forecast, percent"
            onFocus={(e) => {
              setTyped(pct === null ? "" : String(pct));
              e.currentTarget.select();
            }}
            onChange={(e) => {
              // Digits only, held to 0..100 as they are typed, so the figure
              // on screen is always the one Record would save.
              const digits = e.target.value.replace(/[^0-9]/g, "");
              const next =
                digits === "" ? "" : String(Math.min(100, Number(digits)));
              setTyped(next);
              onPct(next === "" ? null : Number(next));
            }}
            onBlur={() => setTyped(null)}
            onKeyDown={(e) => {
              if (e.key === "Escape") e.currentTarget.blur();
              if (e.key === "Enter") {
                e.preventDefault();
                if (pct !== null) void nav.record(save, false);
              }
            }}
          />
          <span className="pc">%</span>
        </span>
        <button
          type="button"
          className="step"
          aria-label="One percent higher"
          onClick={() => set((pct ?? 50) + 1)}
        >
          +
        </button>
      </div>
      <input
        type="range"
        min={0}
        max={100}
        step={1}
        value={pct ?? 50}
        onChange={(e) => set(Number(e.target.value))}
        aria-label="Your forecast, percent"
      />
      <div className="scale mono" aria-hidden="true">
        <span>0 · No</span>
        <span>50</span>
        <span>Yes · 100</span>
      </div>
      <div className="presets" role="group" aria-label="Quick picks">
        {PRESETS.map((x) => (
          <button
            key={x}
            type="button"
            aria-pressed={pct === x}
            aria-label={`${x}%`}
            onClick={() => set(x)}
          >
            {x}
          </button>
        ))}
      </div>
    </>
  );

  return (
    <CardFrame
      prop={prop}
      nav={nav}
      entry={entry}
      canRecord={pct !== null}
      onRecord={(exit) => void nav.record(save, exit)}
    />
  );
}

/**
 * A pick-one or pick-any prop: one slider and figure per option. The values,
 * the rules (`canSave`: every option set, and a pick-one totalling 100) and
 * the save are the shared choice-entry hook's, as on the open-props page.
 */
function ChoiceCard({
  prop,
  seed,
  onDraft,
  nav,
}: {
  prop: PropWithUserForecast;
  /** Where the entry starts: a draft, this visit's record, or the server's. */
  seed: ChoiceEntryValues;
  onDraft: (values: ChoiceEntryValues) => void;
  nav: CardNav;
}) {
  // Seeded once and then held while the card is up. The copy is how the run's
  // draft reaches the hook, which starts from `prop.options`; holding it also
  // keeps the card's options as they were when it came up. (The hook no
  // longer drops an entry in progress on a refetch, so holding is not what
  // protects the reader's input now.)
  const [held] = useState(() => withChoiceValues(prop, seed));
  const choice = useChoiceForecastEntry(held, {
    showSuccessToast: false,
  });
  const sum = entryTotalPercent(choice.values);
  const remaining = choice.optionIds.filter((id) => choice.values[id] == null);

  const set = (optionId: number, pct: number) => {
    choice.setValue(optionId, pct / 100);
    onDraft({ ...choice.values, [optionId]: pct / 100 });
  };

  const fillZeros = () => {
    const next = { ...choice.values };
    for (const id of remaining) {
      next[id] = 0;
      choice.setValue(id, 0);
    }
    onDraft(next);
  };

  const save = async (): Promise<Recorded | undefined> => {
    if (await choice.save()) {
      return { label: choiceLabel(choice.values, choice.optionIds), choice: choice.values };
    }
  };

  const entry = (
    <>
      {held.options.map((option) => {
        const v = choice.values[option.option_id] ?? null;
        return (
          <div className="opt" key={option.option_id}>
            <div className="head">
              <span className="name">{option.text}</span>
              <span className={v === null ? "v unset" : "v"}>
                {v === null ? "Not set" : `${toPercent(v)}%`}
              </span>
            </div>
            <input
              type="range"
              min={0}
              max={100}
              step={1}
              value={v === null ? 0 : toPercent(v)}
              onChange={(e) => set(option.option_id, Number(e.target.value))}
              aria-label={`${option.text}, percent`}
              className={v === null ? "unset" : undefined}
              aria-valuetext={v === null ? "Not set" : `${toPercent(v)}%`}
              onPointerUp={(event) => {
                if (v === null) set(option.option_id, Number(event.currentTarget.value));
              }}
              onKeyDown={(event) => {
                if (v === null && event.key === "Home") {
                  event.preventDefault();
                  set(option.option_id, 0);
                }
              }}
            />
          </div>
        );
      })}
      {remaining.length > 0 && (
        <div className="remaining">
          <span role="status">{remaining.length} {remaining.length === 1 ? "option" : "options"} left</span>
          <button type="button" onClick={fillZeros}>Set remaining to 0%</button>
        </div>
      )}
      {choice.kind === "one_of" && (
        <div className={sum === 100 ? "total mono" : "total mono off"}>
          <span>{totalText(sum)}</span>
          <span className="v">{sum}%</span>
        </div>
      )}
    </>
  );

  return (
    <CardFrame
      prop={prop}
      nav={nav}
      entry={entry}
      canRecord={choice.canSave}
      onRecord={(exit) => void nav.record(save, exit)}
    />
  );
}

/**
 * A competition's open props, one at a time: `/competitions/:id/forecast`.
 *
 * The behaviour is the approved mockup's (Run-Card): the run starts on the
 * first prop the reader has not forecast; Record saves and moves to the next
 * one still to do after it, wrapping round; Skip moves on without saving;
 * when nothing is left it ends on "All recorded" with every figure listed.
 * "All N props" swaps the card for a searchable list.
 *
 * The props are taken in one order for the whole visit, fixed when the page
 * first has them: a refetch after a save refreshes each prop's data but never
 * reorders the run or drops the prop the reader is on, and the run indexes
 * over every open prop, recorded or not, so its position never jumps.
 */
export function ForecastRun({
  competition,
  props,
}: {
  competition: Competition;
  props: PropWithUserForecast[];
}) {
  const router = useRouter();
  const [confirmExit, setConfirmExit] = useState(false);
  const [saving, setSaving] = useState(false);
  const saveInFlight = useRef(false);
  const isPrivate = competition.is_private;

  const [initial] = useState(() => {
    const now = new Date();
    const open = props.filter((p) => isOpenToForecast(p, isPrivate, now));
    return {
      ids: open.map((p) => p.prop_id),
      byId: new Map(open.map((p) => [p.prop_id, p])),
    };
  });
  const latest = new Map(props.map((p) => [p.prop_id, p]));
  const list = initial.ids.map(
    (id) => latest.get(id) ?? (initial.byId.get(id) as PropWithUserForecast),
  );
  const n = list.length;

  const [recorded, setRecorded] = useState<Record<number, Recorded>>({});
  // Entries started and not recorded, kept while the reader moves about.
  const [binaryDrafts, setBinaryDrafts] = useState<Record<number, number | null>>({});
  const [choiceDrafts, setChoiceDrafts] = useState<
    Record<number, ChoiceEntryValues>
  >({});
  const [i, setI] = useState(() =>
    Math.max(
      0,
      list.findIndex((p) => p.user_forecast_id === null),
    ),
  );
  // Arriving with everything already forecast goes straight to the end.
  const [done, setDone] = useState(
    () => n > 0 && list.every((p) => p.user_forecast_id !== null),
  );
  const [listOpen, setListOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState<string | null>(null);
  // The list opens on the work outstanding, as the open-props page does.
  const [stage, setStage] = useState<Stage>("todo");
  const [last, setLast] = useState<{ n: string; text: string } | null>(null);
  const [moved, setMoved] = useState(false);

  const isSaved = (p: PropWithUserForecast) =>
    p.user_forecast_id !== null || recorded[p.prop_id] !== undefined;
  const labelOf = (p: PropWithUserForecast) =>
    recorded[p.prop_id]?.label ?? serverLabel(p);
  const savedCount = list.filter(isSaved).length;

  if (n === 0) {
    return (
      <Sheet>
        <RunHeader name={competition.name} />
        <main className="column">
          <p className="empty">
            Nothing open to forecast in this competition.
            <Link href={`/competitions/${competition.id}`}>
              ← Back to the competition
            </Link>
          </p>
        </main>
      </Sheet>
    );
  }

  const cur = list[Math.min(i, n - 1)];
  const curId = cur.prop_id;
  const mine = recorded[curId];
  const savedPct = mine?.binary ?? cur.user_forecast;
  const initialPct = savedPct == null ? null : toPercent(savedPct);
  const initialChoices = mine?.choice ?? valuesFromOptions(cur.options);
  const choiceDraft = choiceDrafts[curId];
  const draftIds = [...Object.keys(binaryDrafts), ...Object.keys(choiceDrafts)];
  const optionIds = cur.options.map((option) => option.option_id);
  const canSaveOnExit = !listOpen && !done && (
    binaryDrafts[curId] != null ||
    (choiceDraft && isChoiceKind(cur.prop_kind) &&
      isEntryComplete(cur.prop_kind, optionIds, choiceDraft))
  );

  const head = (
    <RunHeader name={competition.name}>
      {canSaveOnExit ? (
        <button className="exit mono" type="submit" form={ENTRY_FORM} value="exit" disabled={saving}>
          Save &amp; exit ×
        </button>
      ) : draftIds.length > 0 || saving ? (
        <button className="exit mono" type="button" disabled={saving} onClick={() => setConfirmExit(true)}>
          Exit ×
        </button>
      ) : undefined}
    </RunHeader>
  );

  const go = (k: number) => {
    setI(k);
    setDone(false);
    setListOpen(false);
    setQuery("");
    setCategory(null);
    setStage("todo");
    setMoved(true);
  };

  const upcoming = nextTodo(i, n, (k) => isSaved(list[k]));
  const curSaved = isSaved(cur);

  const nav: CardNav = {
    saved: curSaved,
    canPrev: i > 0,
    canSkip: upcoming >= 0 && upcoming !== i,
    onPrev: () => {
      setI(i - 1);
      setMoved(true);
    },
    onSkip: () => {
      setI(upcoming);
      setMoved(true);
    },
    recordLabel:
      savedCount === n - 1 && !curSaved
        ? "Record & finish"
        : curSaved
          ? "Update & next"
          : "Record & next",
    last,
    focusOnMount: moved,
    saving,
    record: async (save, exit) => {
      if (saveInFlight.current) return;
      saveInFlight.current = true;
      setSaving(true);
      let rec: Recorded | undefined;
      try {
        rec = await save();
      } finally {
        saveInFlight.current = false;
        setSaving(false);
      }
      if (!rec) return;
      setRecorded((r) => ({ ...r, [curId]: rec }));
      setBinaryDrafts((d) => without(d, curId));
      setChoiceDrafts((d) => without(d, curId));
      setLast({ n: pad(i + 1), text: rec.label });
      if (exit) {
        const otherDrafts = draftIds.some((id) => Number(id) !== curId);
        if (otherDrafts) setConfirmExit(true);
        else router.push(HOME);
        return;
      }
      const j = nextTodo(i, n, (k) => k === i || isSaved(list[k]));
      if (j < 0) setDone(true);
      else setI(j);
      setMoved(true);
    },
  };

  const card = isChoiceKind(cur.prop_kind) ? (
    <ChoiceCard
      key={curId}
      prop={cur}
      seed={choiceDraft ?? initialChoices}
      onDraft={(values) => setChoiceDrafts((d) =>
        entriesEqual(values, initialChoices, optionIds)
          ? without(d, curId)
          : { ...d, [curId]: values },
      )}
      nav={nav}
    />
  ) : (
    <BinaryCard
      key={curId}
      prop={cur}
      pct={binaryDrafts[curId] === undefined ? initialPct : binaryDrafts[curId]}
      onPct={(pct) => setBinaryDrafts((d) =>
        pct === initialPct ? without(d, curId) : { ...d, [curId]: pct },
      )}
      forecastId={cur.user_forecast_id ?? mine?.forecastId ?? null}
      nav={nav}
    />
  );

  // ---- the list ----
  const categoryOf = (p: PropWithUserForecast) =>
    p.category_name ?? "Uncategorised";
  const categories = Array.from(new Set(list.map(categoryOf))).sort();
  const needle = query.trim().toLowerCase();
  const inStage = (p: PropWithUserForecast) =>
    stage === "all" || (stage === "done") === isSaved(p);
  const staged = list.filter(inStage);
  const rows = list
    .map((p, k) => ({ p, k }))
    .filter(
      ({ p }) =>
        inStage(p) &&
        (category === null || categoryOf(p) === category) &&
        (needle === "" ||
          `${p.prop_text} ${p.prop_notes ?? ""} ${categoryOf(p)}`
            .toLowerCase()
            .includes(needle)),
    );

  const listView = (
    <main className="column">
      <input
        type="search"
        className="find"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Search props…"
        aria-label="Search props"
      />
      <div className="stage">
        <span className="riso-seg" role="group" aria-label="Show">
          {STAGES.map((s) => (
            <button
              key={s.id}
              type="button"
              aria-pressed={stage === s.id}
              onClick={() => setStage(s.id)}
            >
              {s.label}
            </button>
          ))}
        </span>
        {categories.length > 1 && (
          <Select
            value={category ?? ALL_CATEGORIES}
            onValueChange={(v) => setCategory(v === ALL_CATEGORIES ? null : v)}
          >
            <SelectTrigger className="riso-pick" aria-label="Category">
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="riso-pick-list">
              <SelectItem value={ALL_CATEGORIES}>
                All categories · {staged.length}
              </SelectItem>
              {categories.map((c) => (
                <SelectItem key={c} value={c}>
                  {c} · {staged.filter((p) => categoryOf(p) === c).length}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
      <div>
        {rows.map(({ p, k }) => (
          <button
            key={p.prop_id}
            type="button"
            className={k === i ? "rowbtn here" : "rowbtn"}
            onClick={() => go(k)}
          >
            <span className="n">{pad(k + 1)}</span>
            <span className="t">{p.prop_text}</span>
            {isSaved(p) ? (
              <span className="f">{labelOf(p)}</span>
            ) : (
              <span className="f todo">To do</span>
            )}
          </button>
        ))}
      </div>
      {rows.length === 0 && (
        <p className="none">
          {stage === "todo" && staged.length === 0
            ? "Nothing left to do: every prop has your forecast."
            : "No props match those filters."}
        </p>
      )}
    </main>
  );

  // ---- the end ----
  const closesAt = isPrivate ? null : competition.forecasts_close_date;
  const doneView = (
    <main className="column">
      <p className="done-kick">All recorded</p>
      <div className="tally">
        <span className="big">
          <span className="ghost" aria-hidden="true">
            {n}
          </span>
          <span className="ink">{n}</span>
        </span>
        <span className="cap">
          of {n} {n === 1 ? "prop" : "props"} forecast.{" "}
          {closesAt !== null
            ? `You can change any of them until ${shortDate(closesAt)}.`
            : "You can change any of them while they stay open."}
        </span>
      </div>
      <div className="summary">
        {list.map((p, k) => (
          <button
            key={p.prop_id}
            type="button"
            className="rowbtn"
            onClick={() => go(k)}
          >
            <span className="n">{pad(k + 1)}</span>
            <span className="t">{p.prop_text}</span>
            <span className="f">{labelOf(p)}</span>
          </button>
        ))}
      </div>
      <Link className="plate home" href={HOME}>
        <span>Back to the dashboard</span>
        <span aria-hidden="true">→</span>
      </Link>
    </main>
  );

  return (
    <Sheet>
      {head}
      <div className="prog column">
        <div className="row">
          <span className="pos">
            <span className="at">{pad(i + 1)}</span>
            <span className="of"> / {pad(n)}</span>
          </span>
          <button
            type="button"
            disabled={saving}
            className="textbtn"
            aria-pressed={listOpen}
            onClick={() => {
              setListOpen(!listOpen);
              setQuery("");
              setCategory(null);
              setStage("todo");
            }}
          >
            {listOpen ? "Close list ×" : `All ${n} props`}
          </button>
        </div>
        <div
          className="meter"
          role="progressbar"
          aria-label="Props forecast"
          aria-valuemin={0}
          aria-valuemax={n}
          aria-valuenow={savedCount}
        >
          <div
            className="fill"
            style={{ width: `${Math.round((savedCount / n) * 100)}%` }}
          />
        </div>
        <p className="tally-line mono">
          {savedCount} recorded · {n - savedCount} to go
        </p>
      </div>
      {listOpen ? listView : done ? doneView : card}
      <AlertDialog open={confirmExit} onOpenChange={setConfirmExit}>
        <AlertDialogContent>
          <AlertDialogTitle>Discard unfinished forecasts?</AlertDialogTitle>
          <AlertDialogDescription>Your recorded forecasts are saved. Leaving will discard your remaining edits.</AlertDialogDescription>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep editing</AlertDialogCancel>
            <AlertDialogAction onClick={() => router.push(HOME)}>Discard &amp; exit</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Sheet>
  );
}

function RunHeader({ name, children }: { name: string; children?: ReactNode }) {
  return (
    <header className="runhead">
      <span className="who">
        <h1>{name}</h1>
        <span className="kick">Forecasting</span>
      </span>
      {children ?? <Link className="exit mono" href={HOME}>Exit ×</Link>}
    </header>
  );
}

function Sheet({ children }: { children: ReactNode }) {
  return (
    <div className="hxr">
      <style dangerouslySetInnerHTML={{ __html: runCss }} />
      {children}
    </div>
  );
}

import { useRef, useState } from "react";

import Link from "@/components/link";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import { getBrowserTimezone } from "@/hooks/getBrowserTimezone";
import { daysLeft, type Owed } from "@/lib/owed-forecasts";

import { dismissNudge, isNudgeDismissed } from "./nudge-cadence";

/** Where a competition's forecasting run lives. */
export const forecastRunHref = (competitionId: number) =>
  `/competitions/${competitionId}/forecast`;

/*
 * A name that ends in one of these reads as a thing with an article: "the
 * 2027 Season", "the Office Pool". Anything else ("Ethan's picks", "Haruspex
 * 2027") is printed bare rather than risk "The Ethan's picks".
 */
const TAKES_THE =
  /\b(season|pool|league|cup|tournament|challenge|competition|contest|series|open|championship|classic|derby|invitational|bracket|bowl|games)$/i;

/** "The 2027 Season is taking forecasts." */
export function takingForecasts(name: string): string {
  const bare = name.trim();
  const article =
    TAKES_THE.test(bare) && !/^the\s/i.test(bare) && !/['’]s\b/i.test(bare);
  return `${article ? "The " : ""}${bare} is taking forecasts.`;
}

/** A close date as the dashboard prints it: day and month, in the reader's timezone. */
export function shortDate(date: Date): string {
  return new Intl.DateTimeFormat(undefined, {
    day: "numeric",
    month: "short",
    timeZone: getBrowserTimezone(),
  }).format(new Date(date));
}

/** "Closes 31 Dec · 31 days left". */
export function closesPhrase(closesAt: Date, now: Date): string {
  const days = daysLeft(closesAt, now) ?? 0;
  const left =
    days <= 0 ? "last day" : days === 1 ? "1 day left" : `${days} days left`;
  return `Closes ${shortDate(closesAt)} · ${left}`;
}

/**
 * The notice a signed-in reader gets on landing when a competition is taking
 * forecasts they have not made. One competition at a time: the caller picks
 * it (`pickNudge`). It is a dialog the first time; once put away it never
 * opens again for that competition (`nudge-cadence.ts`) and a band across the
 * top of the dashboard says the same thing instead, for as long as the reader
 * still owes forecasts there.
 *
 * Desktop: a centred dialog. Phone: a sheet pinned to the bottom edge. Both
 * are `.riso-nudge` in globals.css, because Radix portals the dialog out of
 * the dashboard's sheet.
 */
export function ForecastNudge({ owed, now }: { owed: Owed | null; now: Date }) {
  // Storage remembers a dismissal across loads; this remembers it for the
  // life of the page even when storage is unavailable.
  const [putAwayId, setPutAwayId] = useState<number | null>(null);
  const panel = useRef<HTMLDivElement>(null);
  if (owed === null) return null;

  const id = owed.competitionId;
  const open = putAwayId !== id && !isNudgeDismissed(id);
  const putAway = () => {
    dismissNudge(id);
    setPutAwayId(id);
  };
  const n = owed.toForecast;

  if (!open) {
    return (
      <aside className="riso-forecast-band" aria-label="Forecasts open">
        <div className="in">
          <span className="tag">Forecasts open</span>
          <span className="msg">
            <b>{owed.name}</b>: <b>{n}</b>{" "}
            {n === 1 ? "prop needs" : "props need"} your forecast
            {owed.closesAt !== null && (
              <span className="when">{closesPhrase(owed.closesAt, now)}</span>
            )}
          </span>
          <Link className="go" href={forecastRunHref(id)}>
            <span>Start forecasting</span>
            <span aria-hidden="true">→</span>
          </Link>
        </div>
      </aside>
    );
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) putAway();
      }}
    >
      <DialogContent
        className="riso-nudge"
        // Radix would focus the first control that is not a link, "Not now",
        // and ring it on arrival. Focus the panel instead: still inside the
        // dialog, and Tab reaches "Start forecasting" first.
        ref={panel}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          panel.current?.focus();
        }}
      >
        <DialogTitle>Forecasts open</DialogTitle>
        <DialogDescription className="riso-nudge-claim">
          {takingForecasts(owed.name)}
        </DialogDescription>

        <div className="riso-nudge-count">
          <span className="riso-nudge-fig">
            <span className="ghost" aria-hidden="true">
              {n}
            </span>
            <span className="ink">{n}</span>
          </span>
          <span className="riso-nudge-cap">
            <span className="what">
              {n === 1
                ? "prop still needs your forecast"
                : "props still need your forecast"}
            </span>
            {owed.closesAt !== null && (
              <span className="when">{closesPhrase(owed.closesAt, now)}</span>
            )}
          </span>
        </div>

        <div className="riso-nudge-acts">
          {/* Following it in counts as putting it away: the reader has seen
              it, and coming back through "Save & exit" should not raise it
              again. */}
          <Link
            className="riso-nudge-go"
            href={forecastRunHref(id)}
            onClick={putAway}
          >
            <span>Start forecasting</span>
            <span aria-hidden="true">→</span>
          </Link>
          <button type="button" className="quit" onClick={putAway}>
            Not now
          </button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

import { Fragment, useState } from "react";

import Link from "@/components/link";
import { KIND_LABEL, linesOf, pct, penaltyOf, type PropView } from "./types";

const resultsCss = `
.hxp .results-toggle {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  width: fit-content;
  min-height: 2.75rem;
  margin: 0.5rem 0 0.75rem auto;
  color: var(--ink-muted);
  font-size: 0.875rem;
  cursor: pointer;
}
.hxp .results-toggle input { width: 1rem; height: 1rem; accent-color: var(--ink); }
.hxp .results-table { width: 100%; border-collapse: collapse; table-layout: fixed; }
.hxp .results-table thead th {
  border-bottom: 1px solid var(--ink);
  padding-bottom: 0.65rem;
  font: 500 0.76rem/1.25 var(--font-roboto-mono), monospace;
  color: var(--ink-muted);
  text-align: right;
  vertical-align: bottom;
}
.hxp .results-table thead th:first-child { text-align: left; }
.hxp .results-table .forecast-col { width: 7.6rem; }
.hxp .results-table .outcome-col { width: 6rem; }
.hxp .result-row > * { border-bottom: 1px solid var(--rule); padding: 1rem 0; line-height: 1.4; }
.hxp .result-row th, .hxp .question-group th {
  padding-right: 0.85rem;
  overflow-wrap: anywhere;
  text-align: left;
  font-size: 1.04rem;
  font-weight: 400;
}
.hxp .question-group th { padding-top: 1rem; font-weight: 650; }
.hxp .question-group .mono { margin-left: 0.7rem; white-space: nowrap; }
.hxp .result-row .option { padding-left: 1rem; }
.hxp .results-table a { color: inherit; text-decoration: none; }
.hxp .results-table a:hover, .hxp .results-table a:focus-visible { text-decoration: underline; text-underline-offset: 0.18em; }
.hxp .result-row .forecast { text-align: right; font: 630 1.02rem/1.4 var(--font-roboto-mono), monospace; font-variant-numeric: tabular-nums; }
.hxp .result-row .missing { font: 470 0.85rem/1.4 var(--font-archivo), sans-serif; color: var(--ink-muted); }
.hxp .result-row .outcome { text-align: right; font-size: 1.2rem; font-weight: 730; }
.hxp .result-row .muted { font-weight: 550; }
.hxp .result-row:has(+ .scoring-details) > * { padding-bottom: 0.35rem; border-bottom: 0; }
.hxp .scoring-details td { border-bottom: 1px solid var(--rule); padding: 0.25rem 0 1rem; }
.hxp .scoring-details dl { display: flex; gap: 0.75rem 2rem; flex-wrap: wrap; }
.hxp .scoring-details dt { font-size: 0.8rem; color: var(--ink-muted); }
.hxp .scoring-details dd { font: 500 0.85rem/1.65 var(--font-roboto-mono), monospace; font-variant-numeric: tabular-nums; }
@media (max-width: 37.5rem) {
  .hxp .results-toggle { margin: 0.25rem 0 0.5rem auto; }
  .hxp .results-table thead th { font: 520 0.76rem/1.2 var(--font-archivo), sans-serif; }
  .hxp .results-table .forecast-col { width: 5.2rem; }
  .hxp .results-table .outcome-col { width: 4.6rem; }
  .hxp .result-row th { font-size: 0.98rem; padding-right: 0.55rem; }
  .hxp .result-row .outcome { font-size: 1.06rem; }
}
@media (max-width: 22rem) {
  .hxp .results-table .forecast-col { width: 3.9rem; }
  .hxp .results-table .outcome-col { width: 4.25rem; }
}
`;

function outcomeLabel(voided: boolean, outcome: boolean | null): string {
  if (voided) return "Voided";
  if (outcome === null) return "Awaiting result";
  return outcome ? "Yes" : "No";
}

function QuestionResults({
  prop, href, showDetails,
}: {
  prop: PropView;
  href: string;
  showDetails: boolean;
}) {
  const choice = prop.kind !== "binary";
  const penalty = showDetails ? penaltyOf(prop) : null;
  const penaltyLabel = penalty === null ? "Not scored" : penalty.toFixed(3);

  return (
    <tbody>
      {choice && (
        <tr className="question-group">
          <th colSpan={3} scope="rowgroup">
            <Link href={href}>{prop.text}</Link>
            <span className="mono muted">{KIND_LABEL[prop.kind]}</span>
          </th>
        </tr>
      )}
      {linesOf(prop).map((line) => (
        <Fragment key={line.key}>
          <tr className="result-row">
            <th scope="row" className={choice ? "option" : undefined}>
              {choice ? line.label : <Link href={href}>{line.label}</Link>}
            </th>
            <td className={line.yourForecast === null ? "forecast missing" : "forecast"}>
              {line.yourForecast === null ? "No forecast" : pct(line.yourForecast)}
            </td>
            <td className={prop.voided || line.outcome === null ? "outcome muted" : "outcome"}>
              {outcomeLabel(prop.voided, line.outcome)}
            </td>
          </tr>
          {showDetails && (
            <tr className="scoring-details">
              <td colSpan={3}>
                <dl>
                  <div>
                    <dt>Field average</dt>
                    <dd>{line.communityAverage === null ? "—" : pct(line.communityAverage)}</dd>
                  </div>
                  {!choice && <div><dt>Brier penalty</dt><dd>{penaltyLabel}</dd></div>}
                </dl>
              </td>
            </tr>
          )}
        </Fragment>
      ))}
      {choice && showDetails && (
        <tr className="scoring-details">
          <td colSpan={3}>
            <dl><div><dt>Question Brier penalty</dt><dd>{penaltyLabel}</dd></div></dl>
          </td>
        </tr>
      )}
    </tbody>
  );
}

export function ResolvedResultsTable({ props, competitionId }: { props: PropView[]; competitionId: number }) {
  const [showDetails, setShowDetails] = useState(false);
  if (props.length === 0) return <p className="lede">No resolved questions yet.</p>;

  return (
    <>
      <style dangerouslySetInnerHTML={{ __html: resultsCss }} />
      <label className="results-toggle">
        <input type="checkbox" checked={showDetails} onChange={(event) => setShowDetails(event.target.checked)} />
        Show scoring details
      </label>
      <table className="results-table" aria-label="Resolved questions">
        <thead>
          <tr>
            <th scope="col">Question</th>
            <th scope="col" className="forecast-col">Your forecast</th>
            <th scope="col" className="outcome-col">Outcome</th>
          </tr>
        </thead>
        {props.map((prop) => (
          <QuestionResults
            key={prop.propId}
            prop={prop}
            href={`/competitions/${competitionId}/props/${prop.propId}`}
            showDetails={showDetails}
          />
        ))}
      </table>
    </>
  );
}

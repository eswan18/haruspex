import { CompetitionStamp } from "@/components/competition-stamp/competition-stamp";
import Link from "@/components/link";
import { forecastRunHref, shortDate } from "@/lib/owed-forecasts";
import { ordinal, sheetCss } from "./sheet";
import type { CompetitionViewData } from "./types";

export function CompetitionOverview({
  data,
  memberCount,
  newPropHref,
}: {
  data: CompetitionViewData;
  /** Optional count for the private competition's roster link. */
  memberCount?: number;
  /** Set when this reader may write a prop, including in an empty competition. */
  newPropHref?: string;
}) {
  const { counts, you, nextDeadline } = data;
  const base = `/competitions/${data.id}`;
  const forecasted = counts.open - counts.toForecast;
  const details: { label: string; href: string; count?: number }[] = [
    { label: "Open questions", href: `${base}/props/open`, count: counts.open },
    { label: "Awaiting results", href: `${base}/props/awaiting`, count: counts.unresolved },
    { label: "Resolved questions", href: `${base}/props/resolved`, count: counts.resolved },
  ].filter(({ count }) => count > 0);
  details.push(
    { label: "Forecast stats", href: `${base}/forecast-stats` },
    { label: "Benchmarks", href: `${base}/standings#benchmarks` },
  );
  if (data.isPrivate) {
    details.push({ label: "Members", href: `${base}/members`, count: memberCount });
  }
  if (newPropHref) details.push({ label: "Write a prop", href: newPropHref });

  return (
    <main className="hxc">
      <style dangerouslySetInnerHTML={{ __html: sheetCss }} />
      <header>
        <div className="meta">
          <span>{data.isPrivate ? "Private" : "Public"} competition</span>
          <CompetitionStamp state={data.state} />
        </div>
        <h1>{data.name}</h1>
      </header>

      <div className="summary">
        <section>
          <h2>Your forecasts</h2>
          {counts.open === 0 ? (
            <p>No open questions.</p>
          ) : (
            <>
              <p className="progress-label">
                You’ve forecast {forecasted} of {counts.open} open {counts.open === 1 ? "question" : "questions"}.
              </p>
              <progress aria-label="Open questions forecast" max={counts.open} value={forecasted} />
              {counts.toForecast > 0 && (
                <Link className="forecast" href={forecastRunHref(data.id)}>
                  Forecast {counts.toForecast} remaining <span aria-hidden="true">→</span>
                </Link>
              )}
              {nextDeadline !== null && (
                <p className="deadline">
                  Next deadline <time dateTime={nextDeadline.toISOString()}>{shortDate(nextDeadline)}</time>
                </p>
              )}
            </>
          )}
        </section>

        <section>
          <div className="section-heading">
            <h2>Your standing</h2>
            <Link href={`${base}/standings`}>Standings <span aria-hidden="true">→</span></Link>
          </div>
          {you === null ? (
            <p>You don’t have a score yet.</p>
          ) : (
            <>
              <dl className="measures">
                <div>
                  <dt>Rank</dt>
                  <dd>
                    {you.rank === null ? "Unranked" : (
                      <>{ordinal(you.rank)} <small>of {data.rankedCount}</small></>
                    )}
                  </dd>
                </div>
                <div>
                  <dt>Brier score</dt>
                  <dd>{you.score.toFixed(3)}</dd>
                </div>
              </dl>
              {you.rank === null && <p className="rank-note">You haven’t forecast every prop in this competition.</p>}
            </>
          )}
        </section>
      </div>

      <nav className="details" aria-labelledby="competition-details">
        <h2 id="competition-details">Competition details</h2>
        {details.map(({ label, href, count }) => (
          <Link key={href} href={href}>
            <span>{label}</span>
            <span className="link-end">{count}<span aria-hidden="true">→</span></span>
          </Link>
        ))}
      </nav>
    </main>
  );
}

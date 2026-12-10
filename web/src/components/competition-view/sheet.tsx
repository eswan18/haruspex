export const sheetCss = `
body:has(.hxc) { background: var(--riso-paper); }
.hxc {
  --ink: var(--riso-ink);
  --paper: var(--riso-paper);
  --quiet: color-mix(in oklab, var(--ink) 72%, var(--paper));
  --rule: color-mix(in oklab, var(--ink) 25%, var(--paper));
  max-width: 56rem;
  margin: auto;
  padding: clamp(1.3rem, 4vw, 3.5rem) clamp(1.15rem, 3.5vw, 2.5rem) 3rem;
  color: var(--ink);
  font: 1rem/1.45 var(--font-archivo), sans-serif;
}
.hxc h1 {
  font-size: clamp(2rem, 4.7vw, 4rem);
  line-height: 1.04;
  font-weight: 740;
  letter-spacing: -0.055em;
  margin: 0.6rem 0 clamp(1.3rem, 3vw, 2.5rem);
  overflow-wrap: anywhere;
}
.hxc h2 {
  font-size: 1.16rem;
  font-weight: 700;
  line-height: 1.25;
  letter-spacing: -0.025em;
  margin: 0 0 0.8rem;
}
.hxc .meta {
  display: flex;
  align-items: center;
  gap: 0.8rem;
  color: var(--quiet);
  font-size: 0.81rem;
  font-weight: 500;
}
.hxc .meta .riso-stamp { font-size: 0.6rem; letter-spacing: 0.08em; padding: 0.23rem 0.35rem; }
.hxc .summary {
  display: grid;
  grid-template-columns: minmax(0, 1.1fr) minmax(0, 1fr);
  gap: clamp(1.5rem, 4vw, 3rem);
}
.hxc .summary section, .hxc .details { border-top: 2px solid var(--ink); padding-top: 1rem; }
.hxc a { color: inherit; text-decoration: none; }
.hxc a:hover, .hxc a:focus-visible { text-decoration: underline; text-underline-offset: 3px; }
.hxc a:focus-visible { outline: 2px solid var(--ink); outline-offset: 2px; }
.hxc .progress-label { color: var(--quiet); font-size: 0.91rem; }
.hxc progress { display: block; width: 100%; height: 4px; margin: 0.55rem 0 1rem; border: 0; appearance: none; background: var(--rule); }
.hxc progress::-webkit-progress-bar { background: var(--rule); }
.hxc progress::-webkit-progress-value { background: var(--ink); }
.hxc progress::-moz-progress-bar { background: var(--ink); }
.hxc .forecast {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.8rem;
  min-height: 46px;
  padding: 0.75rem 1rem;
  color: var(--paper);
  background: var(--ink);
  font-weight: 640;
}
.hxc .forecast:hover { background: var(--riso-red-text); text-decoration: none; }
.hxc .deadline, .hxc .rank-note { margin: 0.5rem 0 0; font-size: 0.83rem; color: var(--quiet); }
.hxc time { color: var(--ink); font-weight: 600; }
.hxc .section-heading { display: flex; align-items: baseline; justify-content: space-between; gap: 1rem; }
.hxc .section-heading a { font-size: 0.85rem; }
.hxc .measures { display: grid; grid-template-columns: 1fr 1fr; margin: 0; gap: 1rem; }
.hxc .measures dt { color: var(--quiet); font-size: 0.82rem; }
.hxc .measures dd { margin: 0; font-size: 1.8rem; font-weight: 690; letter-spacing: -0.04em; font-variant-numeric: tabular-nums; }
.hxc .measures small { color: var(--quiet); font-size: 0.85rem; font-weight: 400; letter-spacing: normal; }
.hxc .details { margin-top: 2rem; }
.hxc .details h2 { margin-bottom: 0.45rem; }
.hxc .details a {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 1rem;
  min-height: 46px;
  border-bottom: 1px solid var(--rule);
  font-size: 0.97rem;
}
.hxc .link-end { display: inline-flex; gap: 0.8rem; align-items: center; color: var(--quiet); font: 0.86rem var(--font-roboto-mono), monospace; }
@media (max-width: 40.625rem) {
  .hxc .summary { grid-template-columns: 1fr; gap: 1.35rem; }
  .hxc .details { margin-top: 1.35rem; }
}
`;

const ORDINAL_SUFFIXES = ["th", "st", "nd", "rd"];
export function ordinal(rank: number): string {
  const lastTwo = rank % 100;
  const suffix = lastTwo >= 11 && lastTwo <= 13 ? "th" : ORDINAL_SUFFIXES[rank % 10] ?? "th";
  return `${rank}${suffix}`;
}

/** The big number, printed on two plates that slip by the registration vector. */
export function BigRank({ n }: { n: number }) {
  const text = ordinal(n);
  return (
    <span className="rank">
      <span className="ghost" aria-hidden="true">
        {text}
      </span>
      <span className="top-ink">{text}</span>
    </span>
  );
}

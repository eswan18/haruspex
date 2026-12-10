/**
 * The forecasting run's sheet, scoped to .hxr and injected by the page.
 *
 * One prop at a time on paper: a hairline under the run's own head, a
 * continuous meter for how far through the reader is, the claim set large,
 * and one plate (Record) per screen. Red means only "still to do", "this
 * failed" or a slider's live mark. The wide values are the mockup's desktop
 * ones; the phone block at the end carries its compact ones.
 *
 * NOTE: never put a backtick inside this string, even in a comment: it ends
 * the template literal.
 */
export const runCss = `
.hxr {
  --paper: var(--riso-paper);
  --ink: var(--riso-ink);
  --red: var(--riso-red);
  --red-text: var(--riso-red-text);
  --rule: color-mix(in oklab, var(--ink) 22%, transparent);
  --ink-muted: color-mix(in oklab, var(--ink) 70%, transparent);
  --ink-faint: color-mix(in oklab, var(--ink) 38%, transparent);
  --mono: var(--font-roboto-mono), ui-monospace, monospace;
  --gutter: 1.75rem;

  font-family: var(--font-archivo), ui-sans-serif, system-ui, sans-serif;
  background: var(--paper);
  color: var(--ink);
  line-height: 1.5;
  position: relative;
  overflow-x: hidden;
  /* the viewport under the navbar (h-16 plus its 3px rule), so the actions
     sit at the foot of the screen when the card is short */
  min-height: calc(100dvh - 4rem - 3px);
  display: flex;
  flex-direction: column;
}
/* --riso-paper, not --paper: the sheet's tokens do not reach the body. */
body:has(.hxr) { background: var(--riso-paper); }

/* the stock's tooth, screened at 45 degrees */
.hxr::before {
  content: "";
  position: absolute;
  inset: 0;
  background-image:
    radial-gradient(var(--ink) 0.7px, transparent 0.9px),
    radial-gradient(var(--ink) 0.7px, transparent 0.9px);
  background-size: 8.5px 8.5px;
  background-position: 0 0, 4.25px 4.25px;
  opacity: 0.05;
  pointer-events: none;
  z-index: 0;
}
.hxr > * { position: relative; z-index: 1; }

.hxr a { color: var(--ink); }
.hxr a:hover { color: var(--red-text); }
.hxr :is(a, button, input):focus-visible {
  outline: 2px solid var(--red);
  outline-offset: 2px;
}
.hxr .mono {
  font-family: var(--mono);
  font-size: 0.6875rem;
  letter-spacing: 0.12em;
  text-transform: uppercase;
}

/* ---- the run's own head, under the navbar ---- */
.hxr .runhead {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  min-height: 3.5rem;
  padding: 0 var(--gutter);
  border-bottom: 1px solid var(--rule);
}
.hxr .runhead .who {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 0.125rem 0.75rem;
  min-width: 0;
  padding: 0.5rem 0;
}
.hxr .runhead h1 {
  margin: 0;
  font-size: 1.0625rem;
  font-weight: 700;
  letter-spacing: -0.01em;
  line-height: 1.3;
}
.hxr .runhead .kick {
  font-family: var(--mono);
  font-size: 0.6875rem;
  letter-spacing: 0.16em;
  text-transform: uppercase;
  color: var(--red-text);
}
.hxr .runhead .exit {
  border: 0;
  background: none;
  color: var(--ink);
  cursor: pointer;
  flex: none;
  display: inline-flex;
  align-items: center;
  min-height: 2.75rem;
  text-decoration: none;
}

.hxr .runhead .exit:hover { color: var(--red-text); }
.hxr .runhead .exit:disabled { cursor: wait; }

/* ---- where the reader is ---- */
.hxr .column {
  width: 100%;
  max-width: 47.5rem;
  margin: 0 auto;
  box-sizing: border-box;
}
.hxr .prog { flex: none; padding: 1.75rem var(--gutter) 0; }
.hxr .prog .row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
}
.hxr .pos { font-family: var(--mono); font-variant-numeric: tabular-nums; }
.hxr .pos .at { font-size: 1.75rem; font-weight: 700; }
.hxr .pos .of { font-size: 0.8125rem; color: var(--ink-muted); }

/* a text control with its underline at the words and a full touch target
   grown around it */
.hxr .textbtn {
  position: relative;
  padding: 0 0 0.125rem;
  background: none;
  border: 0;
  border-bottom: 1px solid color-mix(in oklab, var(--ink) 40%, transparent);
  border-radius: 0;
  font-family: var(--mono);
  font-size: 0.6875rem;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--ink);
  cursor: pointer;
  white-space: nowrap;
}
.hxr .textbtn::after {
  content: "";
  position: absolute;
  inset: -0.875rem -0.5rem;
}
.hxr .textbtn:hover { color: var(--red-text); border-bottom-color: var(--red-text); }

.hxr .meter {
  height: 10px;
  margin-top: 0.25rem;
  border: 1px solid var(--ink);
  box-sizing: border-box;
}
.hxr .meter .fill {
  height: 100%;
  background: var(--ink);
  transition: width 200ms ease;
}
.hxr .tally-line {
  margin: 0.5rem 0 0;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

/* ---- the card ---- */
.hxr main {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  padding: 1.5rem var(--gutter) 2.5rem;
}
.hxr .tags {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 1rem;
  font-family: var(--mono);
  font-size: 0.6875rem;
  letter-spacing: 0.16em;
  text-transform: uppercase;
  color: var(--ink-muted);
}
.hxr .tags .stamp {
  flex: none;
  color: var(--ink);
  border: 1px solid var(--ink);
  padding: 1px 0.5rem;
}
.hxr .claim {
  margin: 0.75rem 0 0;
  font-size: 2.375rem;
  line-height: 1.15;
  font-weight: 700;
  letter-spacing: -0.025em;
  text-wrap: balance;
  overflow-wrap: anywhere;
  /* focused on arrival, so it scrolls clear of the sticky navbar */
  scroll-margin-top: 5.5rem;
}
.hxr .claim:focus { outline: none; }
.hxr .notes {
  margin: 0.75rem 0 0;
  max-width: 34rem;
  font-size: 0.9375rem;
  color: var(--ink-muted);
  /* a pasted link is one unbreakable word, and would run off the sheet */
  overflow-wrap: anywhere;
}
.hxr .deadline { margin-top: 0.625rem; font-size: 0.8125rem; color: var(--ink-muted); }
.hxr .entry { margin-top: 2.5rem; min-width: 0; padding: 0; border: 0; }

.hxr input[type="range"] {
  display: block;
  width: 100%;
  height: 2.75rem;
  margin: 1rem 0 0;
  accent-color: var(--red);
  background: transparent;
  cursor: pointer;
}

/* binary: the figure between its two steppers, the slider, the presets */
.hxr .dial {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
}
.hxr .step {
  flex: none;
  width: 3.25rem;
  height: 3.25rem;
  padding: 0;
  background: none;
  border: 2px solid var(--ink);
  border-radius: 0;
  color: var(--ink);
  font-family: var(--mono);
  font-size: 1.375rem;
  line-height: 1;
  cursor: pointer;
}
.hxr .step:hover { color: var(--red-text); border-color: var(--red-text); }
.hxr .fig {
  font-weight: 800;
  font-size: 7.5rem;
  line-height: 0.9;
  letter-spacing: -0.05em;
  font-variant-numeric: tabular-nums;
}
.hxr .fig.unset { color: var(--ink-faint); }
/* The figure is itself a field: type a number into it. The rule under it is
   what says so, and carries the focus in the red ink. */
.hxr .fig .typed {
  width: 1.85em;
  padding: 0 0 0.04em;
  background: none;
  border: 0;
  border-bottom: 2px solid var(--rule);
  border-radius: 0;
  font: inherit;
  letter-spacing: inherit;
  color: inherit;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.hxr .fig .typed::placeholder { color: var(--ink-faint); opacity: 1; }
.hxr .fig .typed:hover { border-bottom-color: var(--ink); }
.hxr .fig .typed:focus { outline: none; border-bottom-color: var(--red-text); }
.hxr .fig .pc { font-size: 0.4em; letter-spacing: 0; margin-left: 0.1em; }
.hxr .scale {
  display: flex;
  justify-content: space-between;
  color: var(--ink-muted);
}
.hxr .presets {
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  gap: 6px;
  margin-top: 1.25rem;
}
.hxr .presets button {
  height: 2.75rem;
  padding: 0;
  background: transparent;
  color: var(--ink);
  border: 1px solid var(--ink);
  border-radius: 0;
  font-family: var(--mono);
  font-size: 0.8125rem;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
}
.hxr .presets button:hover { color: var(--red-text); border-color: var(--red-text); }
.hxr .presets button[aria-pressed="true"] {
  background: var(--ink);
  border-color: var(--ink);
  color: var(--paper);
}

/* choice: one figure and slider per option, then the total on a 2px rule */
.hxr .opt { padding: 0.625rem 0; border-top: 1px solid var(--rule); }
.hxr .opt .head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 1rem;
}
.hxr .opt .name { font-size: 1rem; font-weight: 600; min-width: 0; overflow-wrap: anywhere; }
.hxr .opt .v {
  flex: none;
  font-family: var(--mono);
  font-size: 1.25rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.hxr .opt .v.unset { color: var(--ink-muted); font-size: 0.875rem; font-weight: 400; }
.hxr .opt input.unset { accent-color: var(--ink-muted); }
.hxr .opt input[type="range"] { height: 2.5rem; margin: 0; }
.hxr .remaining {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.25rem 0.75rem;
  color: var(--ink-muted);
  font-size: 0.875rem;
}
.hxr .remaining button {
  min-height: 2.75rem;
  color: var(--ink);
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 0.2em;
}
.hxr .total {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 1rem;
  padding-top: 0.75rem;
  border-top: 2px solid var(--ink);
}
.hxr .total .v {
  font-family: var(--mono);
  font-size: 1.25rem;
  font-weight: 700;
  letter-spacing: 0;
  font-variant-numeric: tabular-nums;
}
.hxr .total.off { color: var(--red-text); }

.hxr .spacer { flex: 1 1 1.5rem; min-height: 1.5rem; }
.hxr .last {
  margin: 0 0 0.75rem;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

/* ---- previous, skip, and the one plate ---- */
.hxr .acts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 0.75rem 1.75rem;
  padding-top: 1rem;
  border-top: 2px solid var(--ink);
}
.hxr .quiet {
  min-height: 2.75rem;
  padding: 0;
  background: none;
  border: 0;
  font-family: var(--mono);
  font-size: 0.6875rem;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--ink-muted);
  cursor: pointer;
}
.hxr .quiet:hover:not(:disabled) { color: var(--red-text); }
.hxr .quiet:disabled { color: var(--ink-faint); cursor: default; }
.hxr .plate {
  margin-left: auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 2rem;
  min-height: 3.5rem;
  padding: 0 1.25rem;
  box-sizing: border-box;
  background: var(--ink);
  color: var(--paper);
  border: 0;
  border-radius: 0;
  font-family: var(--mono);
  font-size: 0.8125rem;
  letter-spacing: 0.16em;
  text-transform: uppercase;
  font-weight: 700;
  text-decoration: none;
  cursor: pointer;
  transition: background-color 120ms ease;
}
.hxr .plate:hover:not(:disabled) { background: var(--red); color: var(--paper); }
.hxr .plate:disabled { background: var(--ink-faint); cursor: default; }

/* ---- every prop, as a list ---- */
.hxr .find {
  display: block;
  width: 100%;
  box-sizing: border-box;
  height: 3rem;
  padding: 0;
  background: none;
  border: 0;
  border-bottom: 2px solid var(--ink);
  border-radius: 0;
  font: inherit;
  font-size: 1rem;
  color: var(--ink);
}
.hxr .find::placeholder { color: var(--ink-faint); }
/* one row under the search rule: how far along on the left, which category
   on the right (the picker itself is .riso-pick, in globals) */
.hxr .stage {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem 1.5rem;
  padding: 0.875rem 0 0.5rem;
}
.hxr .stage .riso-seg button { min-height: 2.75rem; padding: 0 0.875rem; }
.hxr .stage .riso-pick { min-height: 2.75rem; }
.hxr .rowbtn {
  display: grid;
  grid-template-columns: 2rem minmax(0, 1fr) auto;
  gap: 0.75rem;
  align-items: baseline;
  width: 100%;
  min-height: 3rem;
  padding: 0.625rem 0;
  background: none;
  border: 0;
  border-bottom: 1px solid var(--rule);
  border-radius: 0;
  text-align: left;
  font: inherit;
  color: var(--ink);
  cursor: pointer;
}
.hxr .rowbtn:hover .t { color: var(--red-text); }
.hxr .rowbtn .n {
  font-family: var(--mono);
  font-size: 0.75rem;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}
.hxr .rowbtn .t { font-size: 0.9375rem; overflow-wrap: anywhere; }
.hxr .rowbtn.here .t { font-weight: 700; }
.hxr .rowbtn .f {
  white-space: nowrap;
  font-family: var(--mono);
  font-size: 0.875rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  text-align: right;
}
.hxr .rowbtn .f.todo {
  font-size: 0.6875rem;
  font-weight: 400;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--red-text);
}
.hxr .none { margin: 1.25rem 0 0; font-size: 0.9375rem; color: var(--ink-muted); }

/* ---- all recorded ---- */
.hxr .done-kick {
  margin: 0;
  font-family: var(--mono);
  font-size: 0.75rem;
  letter-spacing: 0.16em;
  text-transform: uppercase;
  color: var(--red-text);
}
.hxr .tally {
  display: flex;
  align-items: flex-end;
  gap: 1.25rem;
  margin-top: 1.25rem;
}
.hxr .big {
  position: relative;
  display: inline-block;
  flex: none;
  font-weight: 800;
  font-size: 7.5rem;
  line-height: 0.82;
  letter-spacing: -0.05em;
  font-variant-numeric: tabular-nums;
}
.hxr .big .ghost {
  position: absolute;
  inset: 0;
  color: var(--red);
  transform: translate(6px, 6px);
  -webkit-user-select: none;
  user-select: none;
}
.hxr .big .ink { position: relative; }
.hxr .tally .cap {
  font-size: 1.0625rem;
  font-weight: 600;
  line-height: 1.3;
  padding-bottom: 0.25rem;
}
.hxr .summary { margin-top: 2.25rem; border-top: 2px solid var(--ink); }
.hxr .summary .rowbtn .n { color: var(--red-text); }
.hxr .home { margin: 2rem 0 0; }

.hxr .empty { font-size: 1rem; color: var(--ink-muted); margin: 0; }
.hxr .empty a { margin-left: 0.5rem; }

/* ---- phone ---- */
@media (max-width: 40rem) {
  .hxr { --gutter: 1.25rem; }
  .hxr .prog { padding-top: 1rem; }
  .hxr main { padding: 0.75rem var(--gutter) 1.25rem; }
  .hxr .claim { font-size: 1.5625rem; }
  .hxr .fig, .hxr .big { font-size: 5rem; }
  .hxr .entry { margin-top: 1.5rem; }
  /* the plate goes full width, above previous and skip, under the thumb */
  .hxr .acts .plate { order: -1; flex: 1 1 100%; margin-left: 0; }
}
`;

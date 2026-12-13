import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The four faces, self-hosted (see fonts.css). Variable fonts, full weight
// range, as next/font loaded them.
import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import "@fontsource-variable/archivo";
import "@fontsource-variable/roboto-mono";
import "./fonts.css";
import "./globals.css";

import { App } from "./app";
import { initSentry, loadReplay } from "./lib/sentry";
import { recoverFromStaleBundles } from "./lib/stale-bundle";

// Sentry, before the first render. Does nothing without VITE_SENTRY_DSN (local
// development, tests); see docs/rewrite/notes/frontend-sentry.md.
initSentry();

// A page left open across a deploy asks for route chunks that no longer
// exist; reload it once instead of showing a broken screen (stale-bundle.ts).
recoverFromStaleBundles(window);

// Into <body> itself, not a wrapper div: see the note in index.html. The old
// layout's elements were the body's direct children and the sheets' CSS
// (the login sheet's centring, for one) is written against that.
createRoot(document.body).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

// Session replay, the largest part of the Sentry SDK, in its own chunk once
// the app has started: the first paint does not wait for it (lib/sentry.ts).
void loadReplay();

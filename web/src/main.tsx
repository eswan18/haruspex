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

// ---------------------------------------------------------------------------
// SENTRY SEAM. Sentry is deliberately not wired in yet. When it is, this is
// the place, before the first render:
//
//   Sentry.init({ dsn, environment, tunnel: "/monitoring", integrations: [...] });
//   setErrorReporter(Sentry.captureException);   // @/lib/monitoring
//   setBugReporter({ send: ... });               // @/lib/bug-report
//
// Both setters have working stand-ins until then: errors go to the console,
// and the bug-report dialog says the report did not send.
// ---------------------------------------------------------------------------

// Into <body> itself, not a wrapper div: see the note in index.html. The old
// layout's elements were the body's direct children and the sheets' CSS
// (the login sheet's centring, for one) is written against that.
createRoot(document.body).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

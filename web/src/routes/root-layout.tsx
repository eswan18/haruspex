import { Outlet, ScrollRestoration } from "react-router";

import { NavBar } from "@/components/navbar";
import { StatusIndicatorStack } from "@/components/status-indicators";
import { Toaster } from "@/components/ui/toaster";

/**
 * The shell around every page (was `app/layout.tsx`), in the same order:
 * status banners, navbar, the page, the toaster.
 *
 * What the old layout did that is elsewhere now: the fonts and globals.css
 * are imported in main.tsx; `ThemeProvider` wraps the router in app.tsx; the
 * document title and description are in index.html.
 *
 * `ScrollRestoration` gives back what Next did unasked: a new page starts at
 * the top, Back returns to where the reader was. A navigation that passed
 * `scroll: false` (the filter controls) keeps its place.
 */
export function RootLayout() {
  return (
    <>
      <div className="riso-title-banner w-full py-1.5 text-center font-medium">
        Haruspex
      </div>
      <StatusIndicatorStack />
      <NavBar />
      <div className="w-full">
        <Outlet />
      </div>
      <Toaster />
      <ScrollRestoration />
    </>
  );
}

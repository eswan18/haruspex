import { useState } from "react";
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { ThemeProvider } from "next-themes";
// The DOM build of the provider: the same component, given ReactDOM's
// `flushSync`, which a navigation asked to commit synchronously needs
// (`useLogout`).
import { RouterProvider } from "react-router/dom";

import { createQueryClient } from "@/api/query-client";
import { AppErrorBoundary } from "@/routes/app-error-boundary";
import { createAppRouter } from "@/routes/router";

type AppRouter = ReturnType<typeof createAppRouter>;

// next-themes renders its pre-paint <script> from a component. In a
// client-rendered app React never runs such a script (index.html carries the
// real one) and warns about it in development; marking it as a data block
// tells React it is not meant to run. It changes nothing a reader can see.
const THEME_SCRIPT_PROPS = { type: "application/json" };

/**
 * The providers, outermost first: the last-resort error boundary, server
 * state, the theme, the router (whose root route is the shell).
 *
 * `ThemeProvider attribute="class"` and no other option that matters, exactly
 * as the old root layout had it, so next-themes' defaults still apply: the choice is
 * kept in `localStorage["theme"]`, the default is the system's, and the
 * class `light` or `dark` goes on <html>. A reader's saved theme therefore
 * carries over from the old app. (index.html sets the class before first
 * paint; next-themes used to inject that script itself on the server.)
 *
 * Tests pass their own router and query client.
 */
export function App({
  router,
  queryClient,
}: {
  router?: AppRouter;
  queryClient?: QueryClient;
}) {
  const [ownClient] = useState(() => queryClient ?? createQueryClient());
  const [ownRouter] = useState(() => router ?? createAppRouter());
  return (
    <AppErrorBoundary>
      <QueryClientProvider client={ownClient}>
        <ThemeProvider attribute="class" scriptProps={THEME_SCRIPT_PROPS}>
          <RouterProvider router={ownRouter} />
        </ThemeProvider>
      </QueryClientProvider>
    </AppErrorBoundary>
  );
}

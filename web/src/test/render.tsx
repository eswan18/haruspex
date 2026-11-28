import type { ReactElement, ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { HttpHandler } from "msw";
import { MemoryRouter } from "react-router";

import { App } from "@/app";
import { createQueryClient } from "@/api/query-client";
import { Toaster } from "@/components/ui/toaster";
import { server } from "@/mocks/server";
import { createTestRouter } from "@/routes/router";

/** The app's query client, minus the retry that would slow a failing test. */
export function createTestQueryClient(): QueryClient {
  const client = createQueryClient();
  client.setDefaultOptions({
    ...client.getDefaultOptions(),
    queries: { ...client.getDefaultOptions().queries, retry: false },
  });
  return client;
}

/**
 * The whole app at a URL: providers, shell, guard and the page, against the
 * mock API. `handlers` replace the defaults for this test (for example
 * `sessionHandlers({ user: null })` for an anonymous visitor).
 *
 *   const { router } = renderApp("/admin/users", {
 *     handlers: sessionHandlers({ user: users.admin }),
 *   });
 *   await screen.findByRole("heading", { name: "Users" });
 *   expect(router.state.location.pathname).toBe("/admin/users");
 */
export function renderApp(
  url: string,
  options: { handlers?: HttpHandler[] } = {},
) {
  if (options.handlers) server.use(...options.handlers);
  const router = createTestRouter(url);
  const queryClient = createTestQueryClient();
  const view = render(<App router={router} queryClient={queryClient} />);
  return { ...view, router, queryClient };
}

/**
 * One component (or a hook's harness) with what most of them need: server
 * state, a router and the toaster. For a component that needs neither the
 * shell nor the guard.
 */
export function renderWithProviders(
  ui: ReactElement,
  options: { url?: string; handlers?: HttpHandler[] } = {},
) {
  if (options.handlers) server.use(...options.handlers);
  const queryClient = createTestQueryClient();
  function Providers({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[options.url ?? "/"]}>
          {children}
          <Toaster />
        </MemoryRouter>
      </QueryClientProvider>
    );
  }
  return { ...render(ui, { wrapper: Providers }), queryClient };
}

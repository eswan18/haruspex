import { render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";

import { resetErrorReporter, setErrorReporter } from "@/lib/monitoring";

import { AppErrorBoundary } from "./app-error-boundary";
import { RouteError } from "./route-error";

function Boom(): never {
  throw new Error("kaboom");
}

const REPORTED = "The failure has been reported.";

afterEach(() => {
  resetErrorReporter();
  vi.restoreAllMocks();
});

describe.each([
  [
    "app error boundary",
    () =>
      render(
        <AppErrorBoundary>
          <Boom />
        </AppErrorBoundary>,
      ),
  ],
  [
    "route error boundary",
    () => {
      const router = createMemoryRouter([
        { path: "/", element: <Boom />, errorElement: <RouteError /> },
      ]);
      return render(
        <QueryClientProvider client={new QueryClient()}>
          <RouterProvider router={router} />
        </QueryClientProvider>,
      );
    },
  ],
])("%s", (_name, mount) => {
  it("reports the error and says so when a reporter is registered", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const report = vi.fn();
    setErrorReporter(report);
    mount();
    expect(await screen.findByText(new RegExp(REPORTED))).toBeInTheDocument();
    expect(report).toHaveBeenCalledWith(expect.objectContaining({ message: "kaboom" }));
  });

  it("does not claim a report when none is registered", async () => {
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    mount();
    expect(await screen.findByRole("link", { name: /Return home/ })).toBeInTheDocument();
    expect(screen.queryByText(new RegExp(REPORTED))).not.toBeInTheDocument();
    expect(consoleError).toHaveBeenCalled();
  });
});

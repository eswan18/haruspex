import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { forecastWithOptions, forecasts } from "@/mocks/builders";
import { competitions, users } from "@/mocks/fixtures";
import { forecastsHandlers } from "@/mocks/forecasts";
import { apiPath, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

/*
 * When the reader owes forecasts, the dashboard opens a "forecasts open"
 * dialog over itself, which hides the page from role queries; the default
 * mock world owes a few. These tests are about the dashboard underneath, so
 * their reader owes nothing. The dialog has its own tests
 * (components/dashboard/forecast-nudge.test.tsx).
 */
const owesNothing = http.get(apiPath("/props/with-forecasts"), () =>
  HttpResponse.json([]),
);

describe("/ signed out", () => {
  it("is the landing page, with a way in", async () => {
    renderApp("/", { handlers: sessionHandlers({ user: null }) });
    expect(
      await screen.findByRole("heading", { level: 1, name: /never wrong/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "How scoring works" })).toBeInTheDocument();
    for (const link of screen.getAllByRole("link", { name: "Sign in" })) {
      expect(link).toHaveAttribute("href", "/oauth/login");
    }
  });
});

describe("/ signed in", () => {
  it("renders the dashboard from the default mock API", async () => {
    renderApp("/", {
      handlers: [owesNothing, ...sessionHandlers({ user: users.member })],
    });
    // The member's seasons: the open public one and the private one, but not
    // the upcoming one (for anyone, admins included).
    expect(await screen.findByRole("heading", { name: "Public competitions" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Private competitions" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /2026 Public Season/ })).toHaveAttribute(
      "href",
      "/competitions/1",
    );
    expect(screen.getByRole("link", { name: /Office Pool/ })).toHaveAttribute(
      "href",
      "/competitions/2",
    );
    expect(screen.queryByText(/2999 Future Season/)).not.toBeInTheDocument();
    // Recently resolved: the binary forecast, as "You said 90% · Yes".
    expect(screen.getByRole("link", { name: "Proposition number 12" })).toHaveAttribute(
      "href",
      "/props/12",
    );
    expect(screen.getByText(/You said 90%/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Personal calibrations" })).toHaveAttribute(
      "href",
      "/standalone/calibration",
    );
  });

  it("hides the upcoming season from an admin too", async () => {
    renderApp("/", {
      handlers: [owesNothing, ...sessionHandlers({ user: users.admin })],
    });
    await screen.findByRole("heading", { name: "Recently resolved" });
    expect(screen.queryByText(/2999 Future Season/)).not.toBeInTheDocument();
  });

  it("asks for the reader's four newest resolved forecasts", async () => {
    const urls: string[] = [];
    renderApp("/", {
      handlers: [
        http.get(apiPath("/forecasts/recently-resolved"), ({ request }) => {
          urls.push(new URL(request.url).search);
          return HttpResponse.json([]);
        }),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByText("Nothing resolved yet.");
    expect(urls).toEqual(["?user_id=2&limit=4"]);
  });

  it("says so when you are in no competition and nothing has resolved", async () => {
    renderApp("/", {
      handlers: [
        ...sessionHandlers({ user: users.member, competitions: [] }),
        ...forecastsHandlers({ recentlyResolved: [] }),
      ],
    });
    expect(await screen.findByText("You're not in a competition yet.")).toBeInTheDocument();
    expect(screen.getByText("Nothing resolved yet.")).toBeInTheDocument();
  });

  it("keeps only binary forecasts in Recently resolved", async () => {
    renderApp("/", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...forecastsHandlers({
          recentlyResolved: [
            forecastWithOptions({
              ...forecasts.scored,
              forecast_id: 90,
              prop_id: 99,
              prop_text: "A pick-one prop",
              prop_kind: "one_of",
              forecast: null,
            }),
          ],
        }),
      ],
    });
    await screen.findByText("Nothing resolved yet.");
    expect(screen.queryByText("A pick-one prop")).not.toBeInTheDocument();
  });

  it("leaves a failed read empty rather than showing a sheet", async () => {
    renderApp("/", {
      handlers: [
        owesNothing,
        ...sessionHandlers({ user: users.member }),
        failEndpoint("get", "/forecasts/recently-resolved", 403, "UNAUTHORIZED", "No"),
        failEndpoint("get", "/competitions/1/scores", 404, "NOT_FOUND", "Gone"),
      ],
    });
    // The season whose scores failed is dropped; the rest of the page stands.
    expect(await screen.findByRole("heading", { name: "Private competitions" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /2026 Public Season/ })).not.toBeInTheDocument();
    expect(screen.getByText("Nothing resolved yet.")).toBeInTheDocument();
    expect(document.querySelector(".hxstop")).toBeNull();
  });

  it("shows no seasons when the competitions list itself fails", async () => {
    renderApp("/", {
      handlers: [
        failEndpoint("get", "/competitions", 500, "DATABASE_ERROR", "Failed to retrieve competitions"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    expect(await screen.findByText("You're not in a competition yet.")).toBeInTheDocument();
    expect(document.querySelector(".hxstop")).toBeNull();
  });

  describe("?show=all", () => {
    const finished = {
      ...competitions.open,
      id: 7,
      name: "2019 Old Season",
      forecasts_open_date: new Date("2019-01-01T00:00:00Z"),
      forecasts_close_date: new Date("2019-06-01T00:00:00Z"),
      end_date: new Date("2019-12-31T00:00:00Z"),
    };
    const world = () => [
      owesNothing,
      ...sessionHandlers({
        user: users.member,
        competitions: [competitions.open, finished],
      }),
    ];

    it("hides finished seasons by default and says how many", async () => {
      renderApp("/", { handlers: world() });
      expect(await screen.findByRole("link", { name: /2026 Public Season/ })).toBeInTheDocument();
      expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Active" })).toHaveAttribute("aria-pressed", "true");
    });

    it("lists them with show=all", async () => {
      renderApp("/?show=all", { handlers: world() });
      expect(await screen.findByRole("link", { name: /2019 Old Season/ })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "All" })).toHaveAttribute("aria-pressed", "true");
    });

    it("the filter writes and clears the query", async () => {
      const { router } = renderApp("/", { handlers: world() });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "All" }));
      await waitFor(() => expect(router.state.location.search).toBe("?show=all"));
      expect(await screen.findByRole("link", { name: /2019 Old Season/ })).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Active" }));
      await waitFor(() => expect(router.state.location.search).toBe(""));
      await waitFor(() =>
        expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument(),
      );
    });

    it("treats anything but show=all as the default view", async () => {
      renderApp("/?show=everything", { handlers: world() });
      await screen.findByRole("link", { name: /2026 Public Season/ });
      expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument();
    });
  });
});

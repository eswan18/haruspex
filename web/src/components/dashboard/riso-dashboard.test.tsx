import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { competitions, users } from "@/mocks/fixtures";
import { apiPath, sessionHandlers } from "@/mocks/handlers";
import { holdRequests, recordRequests } from "@/test/request-log";
import { renderApp } from "@/test/render";

/*
 * Which scores the dashboard reads. The Active view lists no finished season,
 * so it does not ask for their scores; All does, when the reader picks it.
 * What the page shows is covered in pages/home-page.test.tsx.
 */

const finished = {
  ...competitions.open,
  id: 7,
  name: "2019 Old Season",
  forecasts_open_date: new Date("2019-01-01T00:00:00Z"),
  forecasts_close_date: new Date("2019-06-01T00:00:00Z"),
  end_date: new Date("2019-12-31T00:00:00Z"),
};

// The reader owes nothing, so no "forecasts open" dialog covers the page.
const owesNothing = http.get(apiPath("/props/with-forecasts"), () =>
  HttpResponse.json([]),
);

const world = (list = [competitions.open, competitions.private, finished]) => [
  owesNothing,
  ...sessionHandlers({ user: users.member, competitions: list }),
];

describe("the dashboard's score reads", () => {
  it("reads each listed season's scores once and no finished season's", async () => {
    const requests = recordRequests();
    renderApp("/", { handlers: world() });
    expect(await screen.findByRole("link", { name: /2026 Public Season/ })).toBeInTheDocument();
    expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument();

    expect(requests.count("/competitions/1/scores")).toBe(1);
    expect(requests.count("/competitions/2/scores")).toBe(1);
    expect(requests.count("/competitions/7/scores")).toBe(0);
  });

  it("says every season has finished without reading any of their scores", async () => {
    const requests = recordRequests();
    renderApp("/", { handlers: world([finished]) });
    expect(await screen.findByText("Every season you are in has finished.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Active" })).toHaveAttribute("aria-pressed", "true");
    expect(requests.paths().filter((p) => p.endsWith("/scores"))).toEqual([]);
  });

  it("reads the finished seasons' scores when the reader picks All, keeping Active up until they are in", async () => {
    const requests = recordRequests();
    const held = holdRequests("/competitions/7/scores");
    const { router } = renderApp("/", { handlers: [held.handler, ...world()] });
    const user = userEvent.setup();

    await user.click(await screen.findByRole("button", { name: "All" }));
    await waitFor(() => expect(router.state.location.search).toBe("?show=all"));
    await waitFor(() => expect(requests.count("/competitions/7/scores")).toBe(1));

    // While it is on its way the page does not blank or half-list All.
    expect(screen.getByRole("link", { name: /2026 Public Season/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Active" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument();

    held.release();
    expect(await screen.findByRole("link", { name: /2019 Old Season/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "All" })).toHaveAttribute("aria-pressed", "true");

    // Back to Active and to All again: the answer is cached, nothing is re-read.
    await user.click(screen.getByRole("button", { name: "Active" }));
    await waitFor(() => expect(screen.queryByText(/2019 Old Season/)).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "All" }));
    expect(await screen.findByRole("link", { name: /2019 Old Season/ })).toBeInTheDocument();
    expect(requests.count("/competitions/1/scores")).toBe(1);
    expect(requests.count("/competitions/7/scores")).toBe(1);
  });

  it("draws nothing on a direct ?show=all until the finished seasons' scores are in", async () => {
    const requests = recordRequests();
    const held = holdRequests("/competitions/7/scores");
    renderApp("/?show=all", { handlers: [held.handler, ...world()] });

    await waitFor(() => expect(requests.count("/competitions/7/scores")).toBe(1));
    await waitFor(() => expect(requests.count("/competitions/1/scores")).toBe(1));
    // Time enough for every other read to answer.
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(screen.queryByRole("heading", { name: "Recently resolved" })).not.toBeInTheDocument();

    held.release();
    expect(await screen.findByRole("link", { name: /2019 Old Season/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /2026 Public Season/ })).toBeInTheDocument();
    expect(requests.count("/competitions/7/scores")).toBe(1);
  });
});

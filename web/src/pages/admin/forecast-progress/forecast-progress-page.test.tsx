import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { forecasts, props } from "@/mocks/builders";
import { competitionsHandlers } from "@/mocks/competitions";
import { users } from "@/mocks/fixtures";
import { apiError, apiPath, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { usersHandlers } from "@/mocks/users";
import { renderApp } from "@/test/render";

const admin = () => sessionHandlers({ user: users.admin });

/** Per-user answers: how many props each is still owed, and which forecasts they made. */
function progress(
  owed: Record<number, number>,
  made: Record<number, typeof forecasts.open[]>,
  failing: { unforecasted?: number[]; forecasts?: number[] } = {},
) {
  return [
    http.get(apiPath("/competitions/:id/unforecasted-props"), ({ request }) => {
      const uid = Number(new URL(request.url).searchParams.get("user_id"));
      if (failing.unforecasted?.includes(uid))
        return apiError(500, "DATABASE_ERROR", "Failed to retrieve unforecasted props");
      return HttpResponse.json(Array.from({ length: owed[uid] ?? 0 }, () => props.open));
    }),
    http.get(apiPath("/forecasts"), ({ request }) => {
      const uid = Number(new URL(request.url).searchParams.get("user_id"));
      if (failing.forecasts?.includes(uid))
        return apiError(500, "DATABASE_ERROR", "Failed to retrieve forecasts");
      return HttpResponse.json(made[uid] ?? []);
    }),
  ];
}

const row = (name: string) =>
  screen.getByText(name, { selector: ".name" }).closest(".row") as HTMLElement;

async function open(url = "/admin/forecast-progress", handlers = admin()) {
  const view = renderApp(url, { handlers });
  await screen.findByRole("heading", { level: 1, name: "Forecast progress" });
  return view;
}

describe("/admin/forecast-progress", () => {
  it("renders the board from the default handlers: the latest season, the tally, the rows", async () => {
    await open();
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    expect(screen.getByText("Forecaster", { selector: ".lbl" })).toBeInTheDocument();
    expect(screen.getByText("0%", { selector: ".ticks span" })).toBeInTheDocument();
    expect(screen.getByText("Made", { selector: ".lbl" })).toBeInTheDocument();
    expect(screen.getByText("Left", { selector: ".lbl" })).toBeInTheDocument();
    expect(document.querySelectorAll(".row")).toHaveLength(3);
  });

  it("shows the loading sheet first", async () => {
    renderApp("/admin/forecast-progress", { handlers: admin() });
    expect(await screen.findByLabelText("Loading forecast progress")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Forecast progress" });
  });

  it("computes each forecaster's progress, furthest behind first, and the overall tally", async () => {
    await open("/admin/forecast-progress?competition=1", [
      ...progress({ 1: 2, 2: 1, 3: 0 }, { 1: [], 2: [forecasts.open, forecasts.scored], 3: [forecasts.open] }),
      ...admin(),
    ]);
    const kicker = screen.getByRole("link", { name: "2026 Public Season" });
    expect(kicker).toHaveAttribute("href", "/competitions/1");
    expect(kicker.closest("h2")).toHaveTextContent("· 3 forecasters · 3 props");
    // 3 made of 6 → 50%; one finished (Olu).
    expect(document.querySelector(".tally .big")).toHaveTextContent("50%");
    expect(document.querySelector(".tally .of")).toHaveTextContent("3 of 6 forecasts made · 1 of 3 finished");
    const names = [...document.querySelectorAll(".row .name")].map((n) => n.textContent);
    expect(names).toEqual(["Ada Admin", "Mel Member", "Olu Other"]);
    const ada = [...row("Ada Admin").querySelectorAll(".n")].map((n) => n.textContent);
    expect(ada).toEqual(["0", "2"]); // made none; owes two
    const mel = [...row("Mel Member").querySelectorAll(".n")].map((n) => n.textContent);
    expect(mel).toEqual(["2", "1"]);
    const olu = [...row("Olu Other").querySelectorAll(".n")].map((n) => n.textContent);
    expect(olu).toEqual(["1", "—"]); // nothing left: dash
    // The measure: a mark at the end of the done part.
    expect(row("Mel Member").querySelector(".done")).toHaveStyle({ width: `${(2 / 3) * 100}%` });
    expect(row("Ada Admin").querySelector(".mark")).toBeNull();
    expect(row("Olu Other").querySelector(".mark")).toHaveStyle({ left: "100%" });
  });

  it("leaves out test accounts and deactivated ones, from the rows and the tally", async () => {
    await open("/admin/forecast-progress?competition=1", [
      ...progress({ 1: 2, 2: 1, 3: 2 }, { 2: [forecasts.open] }),
      ...usersHandlers({
        list: [
          { ...users.admin, is_test: true },
          users.member,
          { ...users.other, deactivated_at: new Date("2026-03-01T00:00:00Z") },
        ],
      }),
      ...admin(),
    ]);
    expect([...document.querySelectorAll(".row .name")].map((n) => n.textContent)).toEqual(["Mel Member"]);
    expect(document.querySelector(".tally .of")).toHaveTextContent("1 of 2 forecasts made · 0 of 1 finished");
  });

  it("does not count a forecast on a voided prop as progress", async () => {
    await open("/admin/forecast-progress?competition=1", [
      ...progress({ 1: 0, 2: 1, 3: 0 }, { 2: [{ ...forecasts.open, resolution_voided: true }] }),
      ...admin(),
    ]);
    expect([...row("Mel Member").querySelectorAll(".n")].map((n) => n.textContent)).toEqual(["0", "1"]);
  });

  it("falls back to the first competition for a missing or unknown ?competition=", async () => {
    await open("/admin/forecast-progress?competition=999");
    // E1 serves the fixtures in name order; the first is the private pool.
    expect(screen.getByRole("link", { name: "Office Pool" })).toHaveAttribute("href", "/competitions/2");
  });

  it("switches season with the picker, pushing ?competition=", async () => {
    const user = userEvent.setup();
    const { router } = await open("/admin/forecast-progress?competition=1");
    await user.click(screen.getByRole("combobox", { name: "Competition" }));
    await user.click(await screen.findByRole("option", { name: "Office Pool" }));
    await waitFor(() => expect(router.state.location.search).toBe("?competition=2"));
    expect(router.state.historyAction).toBe("PUSH");
    expect(await screen.findByRole("link", { name: "Office Pool" })).toHaveAttribute("href", "/competitions/2");
  });

  it("marks a forecaster whose data failed to load, sorts them last, and says so", async () => {
    await open("/admin/forecast-progress?competition=1", [
      ...progress({ 1: 2, 2: 1, 3: 1 }, { 3: [forecasts.open] }, { forecasts: [2] }),
      ...admin(),
    ]);
    const mel = row("Mel Member");
    expect(mel).toHaveClass("nodata");
    expect(within(mel).getByText("no data")).toBeInTheDocument();
    expect(mel.querySelector(".meter")).toHaveClass("unknown");
    expect([...mel.querySelectorAll(".n")].map((n) => n.textContent)).toEqual(["—", "—"]);
    const names = [...document.querySelectorAll(".row .name")].map((n) => n.textContent?.replace("no data", ""));
    expect(names).toEqual(["Ada Admin", "Olu Other", "Mel Member"]);
    expect(screen.getByText("1 forecaster could not be loaded — marked no data below. Check the server logs.")).toBeInTheDocument();
    // And the one-off toast.
    expect(await screen.findByText("Partial Data Loaded")).toBeInTheDocument();
    expect(
      screen.getByText("Some user data could not be loaded. Affected users are marked 'no data' below. Check server logs for details."),
    ).toBeInTheDocument();
  });

  it("says a failed half (the unforecasted read) leaves the row unknown too", async () => {
    await open("/admin/forecast-progress?competition=1", [
      ...progress({}, {}, { unforecasted: [1, 2] }),
      ...admin(),
    ]);
    expect(screen.getByText("2 forecasters could not be loaded — marked no data below. Check the server logs.")).toBeInTheDocument();
  });

  it("says there are no forecasters when there are none", async () => {
    await open("/admin/forecast-progress?competition=1", [
      http.get(apiPath("/users"), () => HttpResponse.json([])),
      ...admin(),
    ]);
    expect(screen.getByText("There are no forecasters to report on.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "2026 Public Season" }).closest("h2")).toHaveTextContent("· 0 forecasters · 0 props");
    expect(document.querySelector(".tally")).toBeNull();
  });

  it("says 0% of nothing when nobody owes anything and nothing has been made", async () => {
    await open("/admin/forecast-progress?competition=1", [...progress({}, {}), ...admin()]);
    expect(document.querySelector(".tally .big")).toHaveTextContent("0%");
    expect(document.querySelector(".tally .of")).toHaveTextContent("0 of 0 forecasts made · 0 of 3 finished");
  });

  it("refuses with 'No competitions' when there are none", async () => {
    renderApp("/admin/forecast-progress", {
      handlers: [...competitionsHandlers({ list: [] }), ...admin().filter((h) => !String(h.info.path).endsWith("/competitions"))],
    });
    expect(await screen.findByText("No competitions")).toBeInTheDocument();
    expect(screen.getByText("There is nothing to report progress on yet.")).toBeInTheDocument();
  });

  it("refuses with 'Competitions unavailable' and the error when they cannot be read", async () => {
    renderApp("/admin/forecast-progress", {
      handlers: [
        failEndpoint("get", "/competitions", 500, "DATABASE_ERROR", "Failed to fetch competitions"),
        ...admin().filter((h) => !String(h.info.path).endsWith("/competitions")),
      ],
    });
    expect(await screen.findByText("Competitions unavailable")).toBeInTheDocument();
    expect(screen.getByText("Failed to fetch competitions")).toBeInTheDocument();
  });

  it("prints an error sheet when the users cannot be read", async () => {
    renderApp("/admin/forecast-progress?competition=1", {
      handlers: [failEndpoint("get", "/users", 500, "DATABASE_ERROR", "Failed to fetch users"), ...admin()],
    });
    expect(await screen.findByText("Failed to fetch users")).toBeInTheDocument();
  });
});

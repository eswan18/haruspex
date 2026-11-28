import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { propWithUserForecast, props as propFixtures } from "@/mocks/builders";
import { forecastsHandlers } from "@/mocks/forecasts";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "../competitions/competition/test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const mine = propWithUserForecast({ ...propFixtures.personal });
const settled = propWithUserForecast({
  ...propFixtures.personal,
  prop_id: 15,
  prop_text: "I will run a marathon this year",
  resolution_id: 5,
  resolution: true,
  resolution_voided: false,
});

const on = { "personal-props": true };
const world = (props = [mine, settled], user = users.member, flags: Record<string, boolean> = on) => [
  ...sessionHandlers({ user, flags }),
  ...forecastsHandlers({ withForecasts: props }),
];

describe("/props", () => {
  it("lists the reader's personal props, from the default mock API", async () => {
    renderApp("/props?tab=all", {
      handlers: [...sessionHandlers({ user: users.member, flags: on })],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "Your props" })).toBeInTheDocument();
    expect(screen.getByText("Personal props")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: /\S/ }).some((l) => l.getAttribute("href")?.startsWith("/props/"))).toBe(true);
  });

  it("asks for the personal props of the signed-in reader (no competition)", async () => {
    let seen = "";
    const { http, HttpResponse } = await import("msw");
    const { apiPath } = await import("@/mocks/handlers");
    renderApp("/props", {
      handlers: [
        http.get(apiPath("/props/with-forecasts"), ({ request }) => {
          seen = new URL(request.url).search;
          return HttpResponse.json([mine]);
        }),
        ...world(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Your props" });
    const sp = new URLSearchParams(seen);
    expect(sp.get("user_id")).toBe("2");
    expect(sp.get("competition_id")).toBe("null");
  });

  it("lists every prop, settled ones included, and every row is editable", async () => {
    renderApp("/props?tab=all", { handlers: world() });
    expect(await screen.findByRole("link", { name: mine.prop_text })).toHaveAttribute("href", `/props/${mine.prop_id}`);
    expect(screen.getByRole("link", { name: settled.prop_text })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Edit prop" }).length).toBeGreaterThan(0);
    expect(screen.getByRole("link", { name: "Write a prop →" })).toHaveAttribute("href", "/props/new");
  });

  it("filters by life stage with ?tab=", async () => {
    const { router } = renderApp("/props?tab=final", { handlers: world() });
    await screen.findByRole("link", { name: settled.prop_text });
    expect(screen.queryByRole("link", { name: mine.prop_text })).not.toBeInTheDocument();
    expect(router.state.location.search).toBe("?tab=final");
  });

  it("says so when the reader has written nothing", async () => {
    renderApp("/props", { handlers: world([]) });
    await screen.findByRole("heading", { level: 1, name: "Your props" });
    // A quirk, kept: the shared list's empty line talks about a competition
    // even on the personal list.
    expect(
      screen.getByText("There is nothing open to forecast in this competition."),
    ).toBeInTheDocument();
  });

  it("without the personal-props flag: Not available", async () => {
    renderApp("/props", { handlers: world([mine], users.member, {}) });
    await screen.findByRole("heading", { level: 1, name: "Not available" });
    expect(screen.getByText("Personal props are not turned on for your account.")).toBeInTheDocument();
    expect(sheet().code).toBe("Locked");
  });

  it("a flag read that fails reads as off", async () => {
    renderApp("/props", {
      handlers: [failEndpoint("get", "/me/feature-flags/personal-props", 500, "DATABASE_ERROR", "Boom"), ...world()],
    });
    await screen.findByRole("heading", { level: 1, name: "Not available" });
  });

  it("a 403 on the list is a Locked sheet", async () => {
    renderApp("/props", {
      handlers: [failEndpoint("get", "/props/with-forecasts", 403, "UNAUTHORIZED", "Nope"), ...world()],
    });
    await screen.findByRole("heading", { level: 1, name: "Nope" });
    expect(sheet().code).toBe("Locked");
  });

  it("another failure on the list is an Error sheet titled with the message", async () => {
    renderApp("/props", {
      handlers: [failEndpoint("get", "/props/with-forecasts", 500, "DATABASE_ERROR", "Failed to fetch props"), ...world()],
    });
    await screen.findByRole("heading", { level: 1, name: "Failed to fetch props" });
    expect(sheet().code).toBe("Error");
  });

  it("a row's edit saves with PATCH /props/{id} and 'Prop updated!'", async () => {
    const patch = recorder("patch", `/props/${mine.prop_id}`);
    renderApp("/props?tab=all", { handlers: [patch.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByRole("link", { name: mine.prop_text });
    const row = within(screen.getByRole("link", { name: mine.prop_text }).closest(".entryrow") as HTMLElement);
    await user.click(row.getByRole("button", { name: "Edit prop" }));
    const dialog = within(await screen.findByRole("dialog"));
    const claim = dialog.getByLabelText("The claim");
    await user.clear(claim);
    await user.type(claim, "I will finish the draft this week");
    await user.click(dialog.getByRole("button", { name: /^Update/ }));
    expect(await screen.findByText("Prop updated!")).toBeInTheDocument();
    expect(patch.calls).toMatchObject([{ method: "PATCH", body: { text: "I will finish the draft this week" } }]);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });
});

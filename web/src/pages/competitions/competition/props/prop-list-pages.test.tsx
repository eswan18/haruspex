import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { forecastsHandlers } from "@/mocks/forecasts";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { allProps, awaitingProp, resolvedProp, voidedProp } from "../test-support";

const world = (props = allProps) => [
  ...sessionHandlers({ user: users.member }),
  ...forecastsHandlers({ withForecasts: props }),
];

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

describe("/competitions/[competitionId]/props/awaiting", () => {
  it("lists the props past their deadline with no result", async () => {
    renderApp("/competitions/1/props/awaiting", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /^Awaiting result/ })).toHaveTextContent("1 prop");
    expect(screen.getByRole("link", { name: awaitingProp.prop_text })).toHaveAttribute(
      "href",
      "/competitions/1/props/16",
    );
    expect(screen.queryByRole("link", { name: resolvedProp.prop_text })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Overview" })).toHaveAttribute("href", "/competitions/1");
  });

  it("says so when nothing is waiting", async () => {
    renderApp("/competitions/1/props/awaiting", { handlers: world([resolvedProp]) });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(screen.getByRole("heading", { name: /^Awaiting result/ })).toHaveTextContent("0 props");
    expect(screen.queryByRole("link", { name: /\/props\// })).not.toBeInTheDocument();
  });

  it("the bucket picker offers both lists with their sizes and goes to the other", async () => {
    const { router } = renderApp("/competitions/1/props/awaiting", { handlers: world() });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Awaiting result/ }));
    const resolved = await screen.findByRole("menuitem", { name: /^Resolved/ });
    expect(resolved).toHaveTextContent("2");
    expect(screen.getByRole("menuitem", { name: /^Awaiting result/ })).toHaveTextContent("1");
    await user.click(resolved);
    await screen.findByRole("heading", { name: /^Resolved/ });
    expect(router.state.location.pathname).toBe("/competitions/1/props/resolved");
  });
});

describe("/competitions/[competitionId]/props/resolved", () => {
  it("lists the resolved props, voided ones included", async () => {
    renderApp("/competitions/1/props/resolved", { handlers: world() });
    expect(await screen.findByRole("heading", { name: /^Resolved/ })).toHaveTextContent("2 props");
    expect(screen.getByRole("link", { name: resolvedProp.prop_text })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: voidedProp.prop_text })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: awaitingProp.prop_text })).not.toBeInTheDocument();
  });

  it("says so when nothing has resolved", async () => {
    renderApp("/competitions/1/props/resolved", { handlers: world([awaitingProp]) });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(screen.getByText("No resolved questions yet.")).toBeVisible();
    expect(screen.queryByRole("checkbox", { name: "Show scoring details" })).toBeNull();
    expect(screen.getByRole("heading", { name: /^Resolved/ })).toHaveTextContent("0 props");
  });

  it("goes back to Awaiting from the picker", async () => {
    const { router } = renderApp("/competitions/1/props/resolved", { handlers: world() });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /^Resolved/ }));
    await user.click(await screen.findByRole("menuitem", { name: /^Awaiting result/ }));
    await screen.findByRole("heading", { name: /^Awaiting result/ });
    expect(router.state.location.pathname).toBe("/competitions/1/props/awaiting");
  });
});

describe.each(["awaiting", "resolved"])("/competitions/1/props/%s refusals", (bucket) => {
  const url = `/competitions/1/props/${bucket}`;

  it("a 403 from the API is a Locked sheet", async () => {
    renderApp(url, {
      handlers: [
        failEndpoint("get", "/props/with-forecasts", 403, "UNAUTHORIZED", "Nope"),
        ...world(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Nope" });
    expect(sheet().code).toBe("Locked");
  });

  it("a 404 from the API is an Error sheet titled with the message", async () => {
    renderApp(url, {
      handlers: [
        failEndpoint("get", "/props/with-forecasts", 404, "NOT_FOUND", "No such props"),
        ...world(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "No such props" });
    expect(sheet().code).toBe("Error");
  });

  it("an upcoming competition is not available to an ordinary reader", async () => {
    renderApp(`/competitions/3/props/${bucket}`, { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Competition Not Available" });
    expect(sheet().code).toBe("Locked");
  });

  it("a private competition the reader is not in is refused", async () => {
    renderApp(`/competitions/2/props/${bucket}`, { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Private Competition" });
  });
});

import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

const page = () => within(document.querySelector(".hxp") as HTMLElement);

describe("/competitions", () => {
  it("lists the seasons, hiding the upcoming one from a member", async () => {
    renderApp("/competitions", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "Competitions" })).toBeInTheDocument();
    expect(await page().findByRole("link", { name: "2026 Public Season" })).toHaveAttribute(
      "href",
      "/competitions/1",
    );
    expect(page().getByRole("link", { name: "Office Pool" })).toHaveAttribute(
      "href",
      "/competitions/2",
    );
    expect(page().queryByText("2999 Future Season")).not.toBeInTheDocument();
    expect(page().getByText("private")).toBeInTheDocument();
    expect(page().getByText(/· 2$/)).toBeInTheDocument();
  });

  it("shows the upcoming season to a site admin", async () => {
    renderApp("/competitions", { handlers: sessionHandlers({ user: users.admin }) });
    await screen.findByRole("heading", { level: 1, name: "Competitions" });
    expect(await page().findByRole("link", { name: "2999 Future Season" })).toBeInTheDocument();
    expect(page().getByText(/· 3$/)).toBeInTheDocument();
  });

  it("says so when there is nothing to show", async () => {
    renderApp("/competitions", {
      handlers: sessionHandlers({ user: users.member, competitions: [] }),
    });
    expect(await screen.findByText("There are no competitions to show yet.")).toBeInTheDocument();
  });

  it("shows the loading sheet while the list is on its way", async () => {
    renderApp("/competitions", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("status", { name: "Loading competition..." })).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Competitions" });
  });

  it("a 403 from the API is a Locked sheet", async () => {
    renderApp("/competitions", {
      handlers: [
        failEndpoint("get", "/competitions", 403, "UNAUTHORIZED", "Not for you"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "Not for you" })).toBeInTheDocument();
    expect(document.querySelector(".hxstop .top-ink")).toHaveTextContent("Locked");
  });

  it("a 404 is an Error sheet titled with the API's message, as the old page printed it", async () => {
    renderApp("/competitions", {
      handlers: [
        failEndpoint("get", "/competitions", 404, "NOT_FOUND", "Competition not found"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "Competition not found" })).toBeInTheDocument();
    expect(document.querySelector(".hxstop .top-ink")).toHaveTextContent("Error");
  });

  it("any other failure is an Error sheet titled with the message", async () => {
    renderApp("/competitions", {
      handlers: [
        failEndpoint("get", "/competitions", 500, "DATABASE_ERROR", "Failed to retrieve competitions"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Failed to retrieve competitions" }),
    ).toBeInTheDocument();
  });
});

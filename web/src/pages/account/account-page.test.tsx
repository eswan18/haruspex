import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { config, users } from "@/mocks/fixtures";
import { apiError, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";
import { recorder } from "../competitions/competition/test-support";

const world = (over: Parameters<typeof sessionHandlers>[0] = {}) =>
  sessionHandlers({ user: users.member, ...over });

/** The row of one notification: a pair of buttons, "<label> on" and "<label> off". */
const line = (label: string) =>
  within(screen.getByText(label, { selector: ".who" }).closest(".line") as HTMLElement);

describe("/account", () => {
  it("renders the record, the settings and the door to the provider from the default handlers", async () => {
    renderApp("/account", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "Account" })).toBeInTheDocument();
    expect(screen.getByText("Signed in as")).toBeInTheDocument();
    expect(screen.getByText(users.member.email)).toBeInTheDocument();
    expect(screen.getByText(users.member.name!)).toBeInTheDocument();
    expect(screen.getByText("Notifications")).toBeInTheDocument();
    expect(screen.getByText("Added to a competition")).toBeInTheDocument();
    expect(screen.getByText("New props")).toBeInTheDocument();
    expect(screen.getByText("Announcements", { selector: ".who" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "How to connect one" })).toHaveAttribute("href", "/help#mcp");
    const out = screen.getByRole("link", { name: /Manage account details/ });
    expect(out).toHaveAttribute("href", `${config.idp_public_url}/oauth/account-settings`);
    expect(out).toHaveAttribute("target", "_blank");
  });

  it("shows the loading sheet while the preferences are on their way", async () => {
    renderApp("/account", { handlers: world() });
    expect(await screen.findByLabelText("Loading your account")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Account" });
  });

  it("prints each switch as the API reports it", async () => {
    renderApp("/account", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(line("New props").getByRole("button", { name: "New props on" })).toHaveAttribute("aria-pressed", "true");
    expect(line("Announcements").getByRole("button", { name: "Announcements on" })).toHaveAttribute("aria-pressed", "false");
  });

  it("omits the sections that have nothing to print: no picture, name or username", async () => {
    renderApp("/account", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(screen.queryByRole("button", { name: "Enlarge your profile picture" })).not.toBeInTheDocument();
    expect(screen.queryByText("Username")).not.toBeInTheDocument();
  });

  it("prints username and picture when the reader has them, and enlarges the picture", async () => {
    renderApp("/account", {
      handlers: world({
        user: { ...users.member, username: "mel", picture_url: "https://img.example.test/mel.png" },
      }),
    });
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(screen.getByText("mel")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Enlarge your profile picture" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("says no identity provider is configured when /config has none", async () => {
    renderApp("/account", { handlers: world({ config: { ...config, idp_public_url: null } }) });
    expect(await screen.findByText("No identity provider is configured")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Manage account details/ })).not.toBeInTheDocument();
  });

  it("leaves the notification section out when the preferences cannot be read", async () => {
    renderApp("/account", {
      handlers: [
        failEndpoint("get", "/me/notification-preferences", 500, "DATABASE_ERROR", "Failed to read your notification settings"),
        ...world(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Account" });
    expect(screen.queryByText("Notifications")).not.toBeInTheDocument();
    expect(screen.getByText("AI assistants")).toBeInTheDocument();
  });

  describe("a switch", () => {
    it("PUTs the choice for that one notification, and says nothing", async () => {
      const put = recorder("put", "/me/notification-preferences/admin.announcement");
      renderApp("/account", { handlers: [put.handler, ...world()] });
      await screen.findByRole("heading", { level: 1, name: "Account" });
      const user = userEvent.setup();
      await user.click(line("Announcements").getByRole("button", { name: "Announcements on" }));
      await waitFor(() => expect(put.calls).toHaveLength(1));
      expect(put.calls[0]).toMatchObject({
        method: "PUT",
        path: "/me/notification-preferences/admin.announcement",
        body: { enabled: true },
      });
      await waitFor(() => expect(line("Announcements").getByRole("button", { name: "Announcements on" })).toHaveAttribute("aria-pressed", "true"));
      expect(screen.queryByText("That didn't save")).not.toBeInTheDocument();
    });

    it("turns one off with enabled: false", async () => {
      const put = recorder("put", "/me/notification-preferences/competition.prop_added");
      renderApp("/account", { handlers: [put.handler, ...world()] });
      await screen.findByRole("heading", { level: 1, name: "Account" });
      const user = userEvent.setup();
      await user.click(line("New props").getByRole("button", { name: "New props off" }));
      await waitFor(() => expect(put.calls).toHaveLength(1));
      expect(put.calls[0].body).toEqual({ enabled: false });
      expect(line("New props").getByRole("button", { name: "New props off" })).toHaveAttribute("aria-pressed", "true");
    });

    it("puts the switch back and toasts the API's message when the save is refused", async () => {
      const put = recorder("put", "/me/notification-preferences/admin.announcement", () =>
        apiError(400, "VALIDATION_ERROR", "That notification cannot be turned off"),
      );
      renderApp("/account", { handlers: [put.handler, ...world()] });
      await screen.findByRole("heading", { level: 1, name: "Account" });
      const user = userEvent.setup();
      await user.click(line("Announcements").getByRole("button", { name: "Announcements on" }));
      expect(await screen.findByText("That didn't save")).toBeInTheDocument();
      expect(screen.getByText("That notification cannot be turned off")).toBeInTheDocument();
      expect(line("Announcements").getByRole("button", { name: "Announcements on" })).toHaveAttribute("aria-pressed", "false");
    });
  });
});

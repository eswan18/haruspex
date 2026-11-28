import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { adminRoutes } from "./admin-test-support";

describe("/admin", () => {
  it("prints the seven sections, each a link with its description", async () => {
    renderApp("/admin", { handlers: sessionHandlers({ user: users.admin }) });
    expect(await screen.findByRole("heading", { level: 1, name: "Admin" })).toBeInTheDocument();
    expect(screen.getByText("Sections")).toBeInTheDocument();
    const expected: [string, string, string][] = [
      ["Users", "/admin/users", "Browse accounts, manage access, and impersonate users."],
      ["Competitions", "/admin/competitions", "Create competitions and review their props and resolutions."],
      ["Announcements", "/admin/announcements", "Email every active user at once."],
      ["Feature Flags", "/admin/feature-flags", "Toggle features globally or for individual users."],
      ["Suggested Props", "/admin/suggested-props", "Review propositions submitted by forecasters."],
      ["Stats", "/admin/stats", "Users, sign-ups, forecasting activity and competitions at a glance."],
      ["Forecast Progress", "/admin/forecast-progress", "See how far along each forecaster is in a competition."],
    ];
    const entries = document.querySelectorAll<HTMLAnchorElement>("a.entry");
    expect(entries).toHaveLength(7);
    expected.forEach(([title, href, what], i) => {
      expect(entries[i]).toHaveAttribute("href", href);
      expect(within(entries[i]).getByText(title)).toBeInTheDocument();
      expect(within(entries[i]).getByText(what)).toBeInTheDocument();
    });
  });
});

describe("the admin gate, in place, on every admin page", () => {
  it.each(adminRoutes)("refuses a signed-in non-admin at %s", async (url) => {
    const { router } = renderApp(url, { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByText("Only admins can see this page.")).toBeInTheDocument();
    expect(screen.getByText("No access")).toBeInTheDocument();
    expect(router.state.location.pathname + router.state.location.search).toBe(url);
  });
});

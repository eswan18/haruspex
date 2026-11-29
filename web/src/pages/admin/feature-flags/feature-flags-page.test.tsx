import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { vFeatureFlag } from "@/mocks/builders";
import { featureFlagsHandlers } from "@/mocks/feature-flags";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });

const flagRow = (name: string) =>
  screen.getByText(name, { selector: ".nm" }).closest(".frow") as HTMLElement;

async function open(handlers = admin()) {
  const user = userEvent.setup();
  renderApp("/admin/feature-flags", { handlers });
  await screen.findByRole("heading", { level: 1, name: "Feature flags" });
  return user;
}

describe("/admin/feature-flags", () => {
  it("renders the table from the default handlers", async () => {
    await open();
    expect(screen.getByText("All features")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    expect(
      screen.getByText(
        "What each feature is set to for everyone, and for the forecasters who are an exception to it.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Feature", { selector: ".flaghead span" })).toBeInTheDocument();
    const row = within(flagRow("personal-props"));
    expect(row.getByRole("button", { name: "personal-props default off" })).toHaveAttribute("aria-pressed", "true");
    expect(row.getByRole("button", { name: "personal-props — 1 user-level flag" })).toHaveTextContent("1 user");
    expect(screen.queryByText("Not set")).not.toBeInTheDocument();
  });

  it("shows the loading sheet first", async () => {
    renderApp("/admin/feature-flags", { handlers: admin() });
    expect(await screen.findByLabelText("Loading feature flags")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Feature flags" });
  });

  it("says none are defined when there are none", async () => {
    await open([...featureFlagsHandlers([]), ...admin()]);
    expect(screen.getByText("No feature flags are defined.")).toBeInTheDocument();
    expect(screen.getByText("All features").textContent).toBe("All features · 0");
  });

  it("prints the error's message in place of the table when the read fails", async () => {
    await open([
      failEndpoint("get", "/feature-flags", 500, "DATABASE_ERROR", "Failed to fetch feature flags"),
      ...admin(),
    ]);
    expect(screen.getByText("Failed to fetch feature flags")).toHaveClass("failed");
    expect(screen.queryByText("Feature", { selector: ".flaghead span" })).not.toBeInTheDocument();
    expect(screen.getByText("All features").textContent).toBe("All features");
  });

  it("turns a feature's default on with a PATCH and the old toast", async () => {
    const patch = recorder("patch", "/feature-flags/:id");
    const user = await open([patch.handler, ...admin()]);
    await user.click(within(flagRow("personal-props")).getByRole("button", { name: "personal-props default on" }));
    expect(await screen.findByText("Feature flag updated")).toBeInTheDocument();
    expect(screen.getByText('The default for "personal-props" is now on.')).toBeInTheDocument();
    expect(patch.calls[0]).toMatchObject({ path: "/feature-flags/1", body: { enabled: true } });
  });

  it("creates the default row for a feature that has none", async () => {
    const post = recorder("post", "/feature-flags", { id: 301 });
    const user = await open([
      post.handler,
      ...featureFlagsHandlers([
        vFeatureFlag({ id: 5, name: "beta", user_id: users.member.id, enabled: true, user_name: users.member.name }),
      ]),
      ...admin(),
    ]);
    expect(within(flagRow("beta")).getByText("Not set")).toBeInTheDocument();
    await user.click(within(flagRow("beta")).getByRole("button", { name: "beta default on" }));
    expect(await screen.findByText("Default flag created")).toBeInTheDocument();
    expect(screen.getByText('The default for "beta" is now on.')).toBeInTheDocument();
    expect(post.calls[0].body).toEqual({ name: "beta", user_id: null, enabled: true });
  });

  it("shows the API's message and puts the control back when a save is refused", async () => {
    const user = await open([
      failEndpoint("patch", "/feature-flags/:id", 403, "UNAUTHORIZED", "Only admins can update feature flags"),
      ...admin(),
    ]);
    const on = within(flagRow("personal-props")).getByRole("button", { name: "personal-props default on" });
    await user.click(on);
    expect(await screen.findByText("Only admins can update feature flags")).toBeInTheDocument();
    await waitFor(() => expect(on).toHaveAttribute("aria-pressed", "false"));
  });

  it("opens the per-user overrides and toggles one", async () => {
    const patch = recorder("patch", "/feature-flags/:id");
    const user = await open([patch.handler, ...admin()]);
    const expand = screen.getByRole("button", { name: "personal-props — 1 user-level flag" });
    expect(expand).toHaveAttribute("aria-expanded", "false");
    await user.click(expand);
    expect(expand).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Forecaster", { selector: ".uhead" })).toBeInTheDocument();
    expect(screen.getByText(String(users.member.id), { selector: ".uid" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Mel Member off" }));
    expect(await screen.findByText("Mel Member is now off.")).toBeInTheDocument();
    expect(patch.calls[0]).toMatchObject({ path: "/feature-flags/2", body: { enabled: false } });
  });

  it("says nobody overrides a feature that has no overrides, and closes again", async () => {
    const user = await open([
      ...featureFlagsHandlers([vFeatureFlag({ id: 1, name: "personal-props" })]),
      ...admin(),
    ]);
    const expand = screen.getByRole("button", { name: "personal-props — 0 user-level flags" });
    expect(expand).toHaveTextContent("No users");
    await user.click(expand);
    expect(screen.getByText("Nobody overrides this feature; everyone gets the default.")).toBeInTheDocument();
    await user.click(expand);
    expect(screen.queryByText("Nobody overrides this feature; everyone gets the default.")).not.toBeInTheDocument();
  });

  it("adds an override for a forecaster who has none, leaving out those who do", async () => {
    const post = recorder("post", "/feature-flags", { id: 302 });
    const user = await open([post.handler, ...admin()]);
    await user.click(screen.getByRole("button", { name: "personal-props — 1 user-level flag" }));
    await user.click(screen.getByRole("button", { name: "+ Add forecaster" }));
    const pick = screen.getByRole("combobox", { name: "Forecaster to override personal-props for" });
    await waitFor(() => expect(within(pick).getAllByRole("option").length).toBeGreaterThan(1));
    // Mel already overrides it.
    expect(within(pick).queryByRole("option", { name: "Mel Member" })).not.toBeInTheDocument();
    expect(within(pick).getByRole("option", { name: "Choose a forecaster…" })).toBeInTheDocument();
    // Nothing to switch until somebody is named.
    expect(screen.getByRole("button", { name: "New override on" })).toBeDisabled();
    await user.selectOptions(pick, "Olu Other");
    await user.click(screen.getByRole("button", { name: "Olu Other on" }));
    expect(await screen.findByText("User-level flag created")).toBeInTheDocument();
    expect(screen.getByText('Olu Other is now on for "personal-props".')).toBeInTheDocument();
    expect(post.calls[0].body).toEqual({ name: "personal-props", user_id: 3, enabled: true });
    // The add row closes.
    await waitFor(() => expect(screen.queryByRole("combobox")).not.toBeInTheDocument());
  });

  it("cancels adding", async () => {
    const user = await open();
    await user.click(screen.getByRole("button", { name: "personal-props — 1 user-level flag" }));
    await user.click(screen.getByRole("button", { name: "+ Add forecaster" }));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add forecaster" })).toBeInTheDocument();
  });

  it("toasts when the users cannot be loaded for the add row", async () => {
    const user = await open([
      failEndpoint("get", "/users", 500, "DATABASE_ERROR", "Failed to fetch users"),
      ...admin(),
    ]);
    await user.click(screen.getByRole("button", { name: "personal-props — 1 user-level flag" }));
    await user.click(screen.getByRole("button", { name: "+ Add forecaster" }));
    expect(await screen.findByText("Failed to load users")).toBeInTheDocument();
  });

  it("shows the API's message when creating an override is refused", async () => {
    const user = await open([
      failEndpoint("post", "/feature-flags", 400, "VALIDATION_ERROR", "That user already has a flag"),
      ...admin(),
    ]);
    await user.click(screen.getByRole("button", { name: "personal-props — 1 user-level flag" }));
    await user.click(screen.getByRole("button", { name: "+ Add forecaster" }));
    const pick = screen.getByRole("combobox");
    await waitFor(() => expect(within(pick).getAllByRole("option").length).toBeGreaterThan(1));
    await user.selectOptions(pick, "Olu Other");
    await user.click(screen.getByRole("button", { name: "Olu Other off" }));
    expect(await screen.findByText("That user already has a flag")).toBeInTheDocument();
    expect(screen.getByRole("combobox")).toBeInTheDocument();
  });
});

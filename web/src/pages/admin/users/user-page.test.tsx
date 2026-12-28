import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { usersHandlers } from "@/mocks/users";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });
const closed = {
  ...users.other,
  idp_user_id: null,
  deactivated_at: new Date("2026-03-01T12:30:00Z"),
  username: "olu",
  picture_url: "https://img.example.test/olu.png",
};

afterEach(() => vi.restoreAllMocks());

describe("/admin/users/:userId", () => {
  it("renders the record from the default handlers", async () => {
    renderApp("/admin/users/3", { handlers: admin() });
    expect(await screen.findByRole("heading", { level: 1, name: "Olu Other" })).toBeInTheDocument();
    expect(screen.getByText("Account")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Users" })).toHaveAttribute("href", "/admin/users");
    expect(screen.getByText(users.other.email)).toBeInTheDocument();
    expect(screen.getByText("idp-3")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Impersonate" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deactivate account" })).toHaveClass("danger");
    expect(screen.queryByText("Deactivated", { selector: ".mark" })).not.toBeInTheDocument();
  });

  it("shows the loading sheet while the user is read", async () => {
    renderApp("/admin/users/3", { handlers: admin() });
    expect(await screen.findByLabelText("Loading users")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Olu Other" });
  });

  it("prints dashes for what the account does not have, and the closed state", async () => {
    renderApp("/admin/users/3", {
      handlers: [
        ...usersHandlers({ list: [users.admin, { ...closed, email: "", username: null, picture_url: null }] }),
        ...admin(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Olu Other" });
    expect(screen.getByText("Deactivated", { selector: ".mark" })).toBeInTheDocument();
    expect(screen.getAllByText("—").length).toBe(4);
    expect(screen.getByText("Deactivated", { selector: ".k" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Activate account" })).not.toHaveClass("danger");
    // A closed account cannot be impersonated.
    expect(screen.queryByRole("button", { name: "Impersonate" })).not.toBeInTheDocument();
  });

  it("links the photo and offers copy for username and ids", async () => {
    const write = vi.fn().mockResolvedValue(undefined);
    renderApp("/admin/users/3", {
      handlers: [...usersHandlers({ list: [users.admin, closed] }), ...admin()],
    });
    await screen.findByRole("heading", { level: 1, name: "Olu Other" });
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, "writeText").mockImplementation(write);
    const photo = screen.getByRole("link", { name: "https://img.example.test/olu.png" });
    expect(photo).toHaveAttribute("target", "_blank");
    const copies = screen.getAllByRole("button", { name: "Copy" });
    expect(copies).toHaveLength(2); // username, user id; no idp id
    await user.click(copies[0]);
    expect(write).toHaveBeenCalledWith("olu");
    expect(await screen.findByText("Username copied to clipboard")).toBeInTheDocument();
  });

  it("does not offer to impersonate an admin", async () => {
    renderApp("/admin/users/1", { handlers: admin() });
    await screen.findByRole("heading", { level: 1, name: "Ada Admin" });
    expect(screen.getByText("Admin", { selector: ".mark" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Impersonate" })).not.toBeInTheDocument();
  });

  it("marks and unmarks a test account", async () => {
    const user = userEvent.setup();
    const put = recorder("put", "/users/:id/test", { ...users.other, is_test: false });
    renderApp("/admin/users/3", {
      handlers: [put.handler, ...usersHandlers({ list: [users.admin, { ...users.other, is_test: true }] }), ...admin()],
    });
    await screen.findByRole("heading", { level: 1, name: "Olu Other" });
    expect(screen.getByText("Test", { selector: ".mark" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Unmark as test account" }));
    expect(await screen.findByText("Olu Other is no longer a test account")).toBeInTheDocument();
    expect(put.calls[0]).toMatchObject({ path: "/users/3/test", body: { is_test: false } });
  });

  it("shows the API's message when marking fails", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users/3", {
      handlers: [failEndpoint("put", "/users/:id/test", 500, "DATABASE_ERROR", "Failed to update user status"), ...admin()],
    });
    await user.click(await screen.findByRole("button", { name: "Mark as test account" }));
    expect(await screen.findByText("Failed to update user status")).toBeInTheDocument();
  });

  it("deactivates with the old toast", async () => {
    const user = userEvent.setup();
    const put = recorder("put", "/users/:id/active", { ...users.other, deactivated_at: new Date() });
    renderApp("/admin/users/3", { handlers: [put.handler, ...admin()] });
    await user.click(await screen.findByRole("button", { name: "Deactivate account" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Deactivate User?")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: /^Deactivate/ }));
    expect(await screen.findByText("User Olu Other has been deactivated")).toBeInTheDocument();
    expect(put.calls[0]).toMatchObject({ path: "/users/3/active", body: { active: false } });
  });

  it("activates with the old toast", async () => {
    const user = userEvent.setup();
    const put = recorder("put", "/users/:id/active", { ...closed, deactivated_at: null });
    renderApp("/admin/users/3", {
      handlers: [put.handler, ...usersHandlers({ list: [users.admin, closed] }), ...admin()],
    });
    await user.click(await screen.findByRole("button", { name: "Activate account" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(
      "Are you sure you want to activate Olu Other? They will regain access to the system.",
    );
    await user.click(within(dialog).getByRole("button", { name: /^Activate/ }));
    expect(await screen.findByText("User Olu Other has been activated")).toBeInTheDocument();
    expect(put.calls[0].body).toEqual({ active: true });
  });

  it("shows the fixed message when the change fails", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users/3", {
      handlers: [failEndpoint("put", "/users/:id/active", 403, "UNAUTHORIZED", "nope"), ...admin()],
    });
    await user.click(await screen.findByRole("button", { name: "Deactivate account" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Deactivate/ }));
    expect(await screen.findByText("Failed to update user status")).toBeInTheDocument();
  });

  it("impersonates and goes home", async () => {
    const user = userEvent.setup();
    const post = recorder("post", "/impersonation");
    const { router } = renderApp("/admin/users/3", { handlers: [post.handler, ...admin()] });
    await user.click(await screen.findByRole("button", { name: "Impersonate" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Impersonate/ }));
    expect(await screen.findByText("Now viewing as Olu Other")).toBeInTheDocument();
    expect(post.calls[0].body).toEqual({ user_id: 3 });
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
  });

  it("toasts the API's refusal to impersonate", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users/3", {
      handlers: [failEndpoint("post", "/impersonation", 400, "VALIDATION_ERROR", "User not found"), ...admin()],
    });
    await user.click(await screen.findByRole("button", { name: "Impersonate" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Impersonate/ }));
    expect(await screen.findByText("User not found")).toBeInTheDocument();
  });

  it.each(["/admin/users/999", "/admin/users/abc"])("sends %s back to the list", async (url) => {
    const { router } = renderApp(url, { handlers: admin() });
    await screen.findByRole("heading", { level: 1, name: "Users" });
    expect(router.state.location.pathname).toBe("/admin/users");
  });

  it("prints an error sheet when the read fails", async () => {
    renderApp("/admin/users/3", {
      handlers: [failEndpoint("get", "/users/:id", 500, "DATABASE_ERROR", "Failed to fetch user"), ...admin()],
    });
    expect(await screen.findByText("Failed to fetch user")).toBeInTheDocument();
  });
});

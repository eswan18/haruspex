import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { apiError, apiPath, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { usersHandlers } from "@/mocks/users";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });
const closed = {
  ...users.other,
  id: 4,
  name: "Dee Closed",
  email: "dee@example.com",
  deactivated_at: new Date("2026-03-01T00:00:00Z"),
};
const withClosed = () => usersHandlers({ list: [users.admin, users.member, users.other, closed] });

describe("/admin/users", () => {
  it("renders the directory from the default handlers: groups, counts, the viewer marked", async () => {
    renderApp("/admin/users", { handlers: admin() });
    expect(await screen.findByRole("heading", { level: 1, name: "Users" })).toBeInTheDocument();
    expect(screen.getByText("3 accounts")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    expect(screen.getByRole("heading", { level: 2, name: /Admins/ })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: /Forecasters/ })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: /Deactivated/ })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Mel Member" })).toHaveAttribute("href", "/admin/users/2");
    // The admin is the viewer: "(you)" is read aloud, not seen.
    expect(screen.getByText("(you)")).toBeInTheDocument();
    expect(screen.getByText(users.other.email)).toBeInTheDocument();
  });

  it("shows the loading sheet first", async () => {
    renderApp("/admin/users", { handlers: admin() });
    expect(await screen.findByLabelText("Loading users")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Users" });
  });

  it("says nobody has signed up when the list is empty", async () => {
    renderApp("/admin/users", {
      handlers: [...usersHandlers({ list: [] }), ...admin()],
    });
    expect(await screen.findByText("Nobody has signed up yet.")).toBeInTheDocument();
    expect(screen.getByText("0 accounts")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Find a name or address")).not.toBeInTheDocument();
  });

  it("files a closed account under Deactivated, with the Admin mark if it was an admin", async () => {
    renderApp("/admin/users", {
      handlers: [...usersHandlers({ list: [users.admin, { ...closed, is_admin: true }] }), ...admin()],
    });
    await screen.findByRole("heading", { level: 2, name: /Deactivated/ });
    expect(screen.getByText("Admin", { selector: ".mark" })).toBeInTheDocument();
    expect(screen.getByText("2 accounts")).toBeInTheDocument();
  });

  it("files a test account under Test accounts, marking it there if it is an admin", async () => {
    renderApp("/admin/users", {
      handlers: [
        ...usersHandlers({
          list: [users.admin, { ...users.member, is_test: true }, { ...users.other, is_test: true, is_admin: true }],
        }),
        ...admin(),
      ],
    });
    expect(await screen.findByRole("heading", { level: 2, name: /Test accounts/ })).toHaveTextContent("· 2");
    expect(screen.getByRole("heading", { level: 2, name: /Admins/ })).toHaveTextContent("· 1");
    expect(screen.queryByRole("heading", { level: 2, name: /Forecasters/ })).not.toBeInTheDocument();
    expect(screen.getByText("Admin", { selector: ".mark" }).closest(".acct")).toHaveTextContent("Olu Other");
    // The heading says it; the entries do not say it again.
    expect(screen.queryByText("Test", { selector: ".mark" })).not.toBeInTheDocument();
  });

  it("files a closed test account under Deactivated, marked Test", async () => {
    renderApp("/admin/users", {
      handlers: [...usersHandlers({ list: [users.admin, { ...closed, is_test: true }] }), ...admin()],
    });
    await screen.findByRole("heading", { level: 2, name: /Deactivated/ });
    expect(screen.queryByRole("heading", { level: 2, name: /Test accounts/ })).not.toBeInTheDocument();
    expect(screen.getByText("Test", { selector: ".mark" })).toBeInTheDocument();
  });

  it("marks a test account from the menu, without asking, and refiles it", async () => {
    const user = userEvent.setup();
    let list = [users.admin, users.member];
    renderApp("/admin/users", {
      handlers: [
        http.get(apiPath("/users"), () => HttpResponse.json(list)),
        http.put(apiPath("/users/:id/test"), async ({ request, params }) => {
          expect(params.id).toBe("2");
          const body = (await request.json()) as { is_test: boolean };
          list = [users.admin, { ...users.member, ...body }];
          return HttpResponse.json(list[1]);
        }),
        ...admin(),
      ],
    });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Mark as test account" }));
    expect(await screen.findByText("Mel Member is now a test account")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { level: 2, name: /Test accounts/ })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Unmark as test account" }));
    expect(await screen.findByText("Mel Member is no longer a test account")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { level: 2, name: /Forecasters/ })).toBeInTheDocument();
  });

  it("filters on name or address together and says when nothing matches", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users", { handlers: admin() });
    const box = await screen.findByPlaceholderText("Find a name or address");
    await user.type(box, "olu.other@");
    expect(screen.getByText("1 found")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Mel Member" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: /Admins/ })).not.toBeInTheDocument();
    await user.clear(box);
    await user.type(box, "zzz");
    expect(screen.getByText("No account matches “zzz”.")).toBeInTheDocument();
  });

  it("deactivates an account after confirmation, with the old toast, and refreshes the list", async () => {
    const user = userEvent.setup();
    const put = recorder("put", "/users/:id/active", { ...users.member, deactivated_at: new Date() });
    renderApp("/admin/users", { handlers: [put.handler, ...admin()] });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Deactivate account" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Deactivate User?")).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        "Are you sure you want to deactivate Mel Member? They will no longer be able to access the system.",
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: /^Deactivate/ }));
    expect(await screen.findByText("User Mel Member has been deactivated")).toBeInTheDocument();
    expect(put.calls[0]).toMatchObject({ path: "/users/2/active", body: { active: false } });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("activates a closed account", async () => {
    const user = userEvent.setup();
    const put = recorder("put", "/users/:id/active", { ...closed, deactivated_at: null });
    renderApp("/admin/users", { handlers: [put.handler, ...withClosed(), ...admin()] });
    await user.click(await screen.findByRole("button", { name: "Manage Dee Closed" }));
    // A deactivated account cannot be impersonated.
    expect(screen.queryByRole("menuitem", { name: "Impersonate" })).not.toBeInTheDocument();
    await user.click(await screen.findByRole("menuitem", { name: "Activate account" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Activate User?")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: /^Activate/ }));
    expect(await screen.findByText("User Dee Closed has been activated")).toBeInTheDocument();
    expect(put.calls[0].body).toEqual({ active: true });
  });

  it("shows the one fixed message when the status change fails, whatever the API said", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users", {
      handlers: [
        failEndpoint("put", "/users/:id/active", 500, "DATABASE_ERROR", "Failed to update user status"),
        ...admin(),
      ],
    });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Deactivate account" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Deactivate/ }));
    expect(await screen.findByText("Failed to update user status")).toBeInTheDocument();
    // The dialog stays open.
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("offers no Impersonate for an admin and no Send email without an address", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users", {
      handlers: [...usersHandlers({ list: [users.admin, { ...users.member, email: "" }] }), ...admin()],
    });
    await user.click(await screen.findByRole("button", { name: "Manage Ada Admin" }));
    expect(screen.getByRole("menuitem", { name: "Send email…" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Impersonate" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Manage Mel Member" }));
    expect(screen.queryByRole("menuitem", { name: "Send email…" })).not.toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Impersonate" })).toBeInTheDocument();
  });

  it("opens the email page from the menu", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/admin/users", { handlers: admin() });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Send email…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/users/2/email"));
  });

  it("impersonates after confirmation: toast, POST /impersonation, then home", async () => {
    const user = userEvent.setup();
    const post = recorder("post", "/impersonation");
    const { router } = renderApp("/admin/users", { handlers: [post.handler, ...admin()] });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Impersonate" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Impersonate User?")).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      'You will view the app as Mel Member. Your admin session remains active - click "Stop Impersonating" in the banner to return to your own view.',
    );
    await user.click(within(dialog).getByRole("button", { name: /^Impersonate/ }));
    expect(await screen.findByText("Now viewing as Mel Member")).toBeInTheDocument();
    expect(post.calls[0].body).toEqual({ user_id: 2 });
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
  });

  it("toasts the API's message when impersonation is refused", async () => {
    const user = userEvent.setup();
    renderApp("/admin/users", {
      handlers: [
        http.post(apiPath("/impersonation"), () =>
          apiError(400, "VALIDATION_ERROR", "Cannot impersonate another admin"),
        ),
        ...admin(),
      ],
    });
    await user.click(await screen.findByRole("button", { name: "Manage Mel Member" }));
    await user.click(await screen.findByRole("menuitem", { name: "Impersonate" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Impersonate/ }));
    expect(await screen.findByText("Cannot impersonate another admin")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("prints an error sheet when the list cannot be read", async () => {
    renderApp("/admin/users", {
      handlers: [failEndpoint("get", "/users", 500, "DATABASE_ERROR", "Failed to fetch users"), ...admin()],
    });
    expect(await screen.findByText("Failed to fetch users")).toBeInTheDocument();
  });

  it("sends a 401 to sign-in", async () => {
    const { router } = renderApp("/admin/users", {
      handlers: [
        http.get(apiPath("/users"), () => HttpResponse.json({ error: { code: "UNAUTHORIZED", message: "x" } }, { status: 401 })),
        ...admin(),
      ],
    });
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  });
});

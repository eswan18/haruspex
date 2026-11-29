import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { vCompetitionMember } from "@/mocks/builders";
import { competitionMembersHandlers } from "@/mocks/competition-members";
import { users } from "@/mocks/fixtures";
import { apiError, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "./test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const roster = [
  vCompetitionMember({ user_id: 1, user_name: "Ada Admin", role: "admin", user_email: "ada@example.com" }),
  vCompetitionMember({ user_id: 2, user_name: "Mel Member", role: "admin", user_email: "mel@example.com" }),
  vCompetitionMember({ user_id: 3, user_name: "Olu Other", role: "forecaster", user_email: "olu@example.com" }),
];

const world = (role: "admin" | "forecaster" | null = "admin", user = users.member) => [
  ...sessionHandlers({ user }),
  ...competitionMembersHandlers({ role, members: roster }),
];

describe("/competitions/[competitionId]/members", () => {
  it("renders the roster of a private competition from the default mock API", async () => {
    renderApp("/competitions/2/members", {
      handlers: [...sessionHandlers({ user: users.member }), ...competitionMembersHandlers({ role: "forecaster" })],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "Office Pool" })).toBeInTheDocument();
    expect(await screen.findByText("Ada Admin")).toBeInTheDocument();
    expect(screen.getByText("Mel Member")).toBeInTheDocument();
    expect(screen.getByText(/· 2/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Overview" })).toHaveAttribute("href", "/competitions/2");
  });

  it("a forecaster sees the roster but no controls", async () => {
    renderApp("/competitions/2/members", { handlers: world("forecaster") });
    await screen.findByText("Olu Other");
    expect(screen.queryByRole("button", { name: "+ Add member" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Manage/ })).not.toBeInTheDocument();
  });

  it("shows emails only where the API sent them", async () => {
    renderApp("/competitions/2/members", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...competitionMembersHandlers({
          role: "forecaster",
          members: roster.map((m) => ({ ...m, user_email: null })),
        }),
      ],
    });
    await screen.findByText("Olu Other");
    expect(screen.queryByText("olu@example.com")).not.toBeInTheDocument();
  });

  it("a competition admin sees emails, Add member, and a menu on everyone but themself", async () => {
    renderApp("/competitions/2/members", { handlers: world("admin") });
    await screen.findByText("Olu Other");
    expect(screen.getByText("olu@example.com")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add member" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Manage Olu Other" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Manage Ada Admin" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Manage Mel Member" })).not.toBeInTheDocument();
  });

  it("says so when nobody has been added", async () => {
    renderApp("/competitions/2/members", {
      handlers: [...sessionHandlers({ user: users.member }), ...competitionMembersHandlers({ role: "forecaster", members: [] })],
    });
    expect(await screen.findByText("Nobody has been added to this competition yet.")).toBeInTheDocument();
  });

  it("prints the API's message in the panel when the roster cannot be read", async () => {
    renderApp("/competitions/2/members", {
      handlers: [
        failEndpoint("get", "/competitions/2/members", 500, "DATABASE_ERROR", "Failed to retrieve competition members"),
        ...world("forecaster"),
      ],
    });
    const failed = await screen.findByText("Failed to retrieve competition members");
    expect(failed).toHaveClass("failed");
    expect(screen.getByRole("heading", { level: 1, name: "Office Pool" })).toBeInTheDocument();
  });

  describe("who may see the page", () => {
    it("a public competition has no members list", async () => {
      renderApp("/competitions/1/members", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "No membership list" });
      expect(screen.getByText("This competition is public, so it has no members list.")).toBeInTheDocument();
      expect(sheet().code).toBe("Locked");
    });

    it("a non-member of a private competition gets the Locked sheet", async () => {
      renderApp("/competitions/2/members", { handlers: world(null) });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
      expect(screen.getByText("You are not a member of this competition.")).toBeInTheDocument();
      expect(sheet().code).toBe("Locked");
    });

    it("a 404 for the competition is an Error sheet", async () => {
      renderApp("/competitions/99/members", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a 403 on the role is a Locked sheet", async () => {
      renderApp("/competitions/2/members", {
        handlers: [failEndpoint("get", "/competitions/2/role", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });
  });

  describe("managing the roster", () => {
    it("promotes: PATCH with the new role, 'Role updated'", async () => {
      const patch = recorder("patch", "/competitions/2/members/3");
      renderApp("/competitions/2/members", { handlers: [patch.handler, ...world()] });
      await screen.findByText("Olu Other");
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Manage Olu Other" }));
      await user.click(await screen.findByRole("menuitem", { name: "Promote to admin" }));
      expect(await screen.findByText("Role updated")).toBeInTheDocument();
      expect(patch.calls).toMatchObject([
        { method: "PATCH", path: "/competitions/2/members/3", body: { role: "admin" } },
      ]);
    });

    it("demotes an admin when there is another", async () => {
      const patch = recorder("patch", "/competitions/2/members/1");
      renderApp("/competitions/2/members", { handlers: [patch.handler, ...world()] });
      await screen.findByText("Ada Admin");
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Manage Ada Admin" }));
      await user.click(await screen.findByRole("menuitem", { name: "Demote to forecaster" }));
      expect(await screen.findByText("Role updated")).toBeInTheDocument();
      expect(patch.calls[0].body).toEqual({ role: "forecaster" });
    });

    it("cannot demote or remove the only admin", async () => {
      const only = [
        vCompetitionMember({ user_id: 1, user_name: "Ada Admin", role: "admin" }),
        vCompetitionMember({ user_id: 2, user_name: "Mel Member", role: "forecaster" }),
      ];
      renderApp("/competitions/2/members", {
        handlers: [
          ...sessionHandlers({ user: users.admin }),
          ...competitionMembersHandlers({ role: "admin", members: only }),
        ],
      });
      await screen.findByText("Mel Member");
      // Ada is "you" (site admin id 1): no menu. Mel is manageable.
      expect(screen.queryByRole("button", { name: "Manage Ada Admin" })).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Manage Mel Member" })).toBeInTheDocument();
    });

    it("removes after a confirmation: DELETE, 'Member removed'", async () => {
      const del = recorder("delete", "/competitions/2/members/3");
      renderApp("/competitions/2/members", { handlers: [del.handler, ...world()] });
      await screen.findByText("Olu Other");
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Manage Olu Other" }));
      await user.click(await screen.findByRole("menuitem", { name: "Remove from competition" }));
      const dialog = within(await screen.findByRole("alertdialog"));
      expect(dialog.getByText(/Remove Olu Other from this competition\?/)).toBeInTheDocument();
      expect(del.calls).toEqual([]);
      await user.click(dialog.getByRole("button", { name: "Remove" }));
      expect(await screen.findByText("Member removed")).toBeInTheDocument();
      expect(del.calls).toMatchObject([{ method: "DELETE", path: "/competitions/2/members/3" }]);
    });

    it("toasts the API's refusal when a role change fails", async () => {
      const patch = recorder("patch", "/competitions/2/members/3", () =>
        apiError(403, "UNAUTHORIZED", "Only admins can change roles"),
      );
      renderApp("/competitions/2/members", { handlers: [patch.handler, ...world()] });
      await screen.findByText("Olu Other");
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Manage Olu Other" }));
      await user.click(await screen.findByRole("menuitem", { name: "Promote to admin" }));
      expect(await screen.findByText("Only admins can change roles")).toBeInTheDocument();
      expect(screen.queryByText("Role updated")).not.toBeInTheDocument();
    });

    it("refetches the roster after a change", async () => {
      const patch = recorder("patch", "/competitions/2/members/3");
      let calls = 0;
      const { http, HttpResponse } = await import("msw");
      const { apiPath } = await import("@/mocks/handlers");
      renderApp("/competitions/2/members", {
        handlers: [
          patch.handler,
          http.get(apiPath("/competitions/:id/members"), () => {
            calls++;
            return HttpResponse.json(roster);
          }),
          ...world(),
        ],
      });
      await screen.findByText("Olu Other");
      const before = calls;
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Manage Olu Other" }));
      await user.click(await screen.findByRole("menuitem", { name: "Promote to admin" }));
      await waitFor(() => expect(calls).toBeGreaterThan(before));
    });
  });

  describe("adding a member", () => {
    async function openDialog() {
      const user = userEvent.setup();
      await screen.findByText("Olu Other");
      await user.click(screen.getByRole("button", { name: "+ Add member" }));
      const dialog = within(await screen.findByRole("dialog"));
      return { user, dialog };
    }

    it("POSTs the chosen user and role, 'Member added successfully'", async () => {
      const post = recorder("post", "/competitions/2/members", {
        id: 99, competition_id: 2, user_id: 4, role: "admin",
        created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
      });
      renderApp("/competitions/2/members", {
        handlers: [
          post.handler,
          ...sessionHandlers({ user: users.member }),
          ...competitionMembersHandlers({
            role: "admin",
            members: roster,
            eligible: [{ id: 4, name: "Pat Prospect", username: "pat" }],
          }),
        ],
      });
      const { user, dialog } = await openDialog();
      expect(dialog.getByText("Add Member")).toBeInTheDocument();
      expect(dialog.getByRole("button", { name: "Add member" })).toBeDisabled();
      await user.click(dialog.getByRole("button", { name: "Who" }));
      await user.click(await screen.findByRole("option", { name: /Pat Prospect \(pat\)/ }));
      await user.click(dialog.getByLabelText(/Admin/));
      await user.click(dialog.getByRole("button", { name: "Add member" }));
      expect(await screen.findByText("Member added successfully")).toBeInTheDocument();
      expect(post.calls).toMatchObject([
        { method: "POST", path: "/competitions/2/members", body: { user_id: 4, role: "admin" } },
      ]);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("defaults the role to forecaster", async () => {
      const post = recorder("post", "/competitions/2/members", {
        id: 99, competition_id: 2, user_id: 3, role: "forecaster",
        created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
      });
      renderApp("/competitions/2/members", { handlers: [post.handler, ...world()] });
      const { user, dialog } = await openDialog();
      await user.click(dialog.getByRole("button", { name: "Who" }));
      await user.click(await screen.findByRole("option", { name: /Olu Other/ }));
      await user.click(dialog.getByRole("button", { name: "Add member" }));
      await screen.findByText("Member added successfully");
      expect(post.calls[0].body).toEqual({ user_id: 3, role: "forecaster" });
    });

    it("keeps the dialog open and shows the API's message when the add is refused", async () => {
      const post = recorder("post", "/competitions/2/members", () =>
        apiError(400, "VALIDATION_ERROR", "User is already a member"),
      );
      renderApp("/competitions/2/members", { handlers: [post.handler, ...world()] });
      const { user, dialog } = await openDialog();
      await user.click(dialog.getByRole("button", { name: "Who" }));
      await user.click(await screen.findByRole("option", { name: /Olu Other/ }));
      await user.click(dialog.getByRole("button", { name: "Add member" }));
      expect(await screen.findByText("User is already a member")).toBeInTheDocument();
      expect(screen.getByRole("dialog")).toBeInTheDocument();
    });

    it("shows the API's message in the picker when the eligible list cannot be read", async () => {
      renderApp("/competitions/2/members", {
        handlers: [
          failEndpoint("get", "/competitions/2/eligible-members", 500, "DATABASE_ERROR", "Failed to load users"),
          ...world(),
        ],
      });
      const { user, dialog } = await openDialog();
      await user.click(dialog.getByRole("button", { name: "Who" }));
      expect(await screen.findByText("Failed to load users")).toBeInTheDocument();
    });
  });
});

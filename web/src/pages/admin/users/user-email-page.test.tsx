import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { renderEmailMarkdown } from "@/lib/email-markdown";
import { BODY_MAX_LENGTH, SUBJECT_MAX_LENGTH } from "@/lib/manual-email";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { usersHandlers } from "@/mocks/users";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });

async function open() {
  const view = renderApp("/admin/users/3/email", { handlers: admin() });
  await screen.findByRole("heading", { level: 1, name: "Email Olu Other" });
  return view;
}

describe("/admin/users/:userId/email", () => {
  it("renders the form from the default handlers", async () => {
    await open();
    expect(screen.getByText("New message")).toBeInTheDocument();
    expect(
      screen.getByText(
        `Goes to ${users.other.email}. They will not be able to tell it was written by hand rather than sent by the app.`,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Users/ })).toHaveAttribute("href", "/admin/users");
    expect(screen.getByLabelText("Subject")).toBeInTheDocument();
    expect(screen.getByText("0/200")).toBeInTheDocument();
    expect(screen.getByText("0/10000")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Queue email/ })).toBeInTheDocument();
  });

  it("previews the markdown as the shared renderer does", async () => {
    const user = userEvent.setup();
    await open();
    const sample = "## Hello\n\n**Bold** and *italic*\nsecond line\n\n- one\n- two\n\n[site](https://example.com) <b>raw</b>";
    await user.click(screen.getByLabelText("Message"));
    await user.paste(sample);
    expect(screen.getByText(`${sample.length}/10000`)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Preview" }));
    const preview = document.querySelector(".preview") as HTMLElement;
    expect(preview.innerHTML).toBe(renderEmailMarkdown(sample));
    expect(preview.querySelector("h2")?.textContent).toBe("Hello");
    expect(preview.querySelector("br")).not.toBeNull();
    expect(preview.querySelector("b")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Write" }));
    expect(screen.getByLabelText("Message")).toBeVisible();
  });

  it("says there is nothing to preview for an empty message", async () => {
    const user = userEvent.setup();
    await open();
    await user.click(screen.getByRole("button", { name: "Preview" }));
    expect(screen.getByText("Nothing to preview yet.")).toBeInTheDocument();
  });

  it("queues the email, toasts, and goes back to the list", async () => {
    const user = userEvent.setup();
    const post = recorder("post", "/users/:id/email", { email: "olu.other@example.com" });
    const { router } = renderApp("/admin/users/3/email", { handlers: [post.handler, ...admin()] });
    await screen.findByRole("heading", { level: 1, name: "Email Olu Other" });
    await user.type(screen.getByLabelText("Subject"), "  About your account  ");
    await user.type(screen.getByLabelText("Message"), "Hello there");
    await user.click(screen.getByRole("button", { name: /Queue email/ }));
    expect(await screen.findByText("Email queued")).toBeInTheDocument();
    expect(screen.getByText("Queued for olu.other@example.com.")).toBeInTheDocument();
    // The schema trims.
    expect(post.calls[0]).toMatchObject({
      path: "/users/3/email",
      body: { subject: "About your account", body: "Hello there" },
    });
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/users"));
  });

  it("asks for a subject and a message", async () => {
    const user = userEvent.setup();
    const post = recorder("post", "/users/:id/email", { email: "x" });
    renderApp("/admin/users/3/email", { handlers: [post.handler, ...admin()] });
    await screen.findByRole("heading", { level: 1, name: "Email Olu Other" });
    await user.click(screen.getByRole("button", { name: /Queue email/ }));
    expect(await screen.findByText("A subject is required")).toBeInTheDocument();
    expect(screen.getByText("A message is required")).toBeInTheDocument();
    expect(post.calls).toHaveLength(0);
  });

  it("enforces the length limits with the old wording", async () => {
    const user = userEvent.setup();
    const post = recorder("post", "/users/:id/email", { email: "x" });
    renderApp("/admin/users/3/email", { handlers: [post.handler, ...admin()] });
    await screen.findByRole("heading", { level: 1, name: "Email Olu Other" });
    await user.click(screen.getByLabelText("Subject"));
    await user.paste("s".repeat(SUBJECT_MAX_LENGTH + 1));
    await user.click(screen.getByLabelText("Message"));
    await user.paste("b".repeat(BODY_MAX_LENGTH + 1));
    await user.click(screen.getByRole("button", { name: /Queue email/ }));
    expect(await screen.findByText("Keep the subject under 200 characters")).toBeInTheDocument();
    expect(screen.getByText("Keep the message under 10000 characters")).toBeInTheDocument();
    expect(post.calls).toHaveLength(0);
  });

  it("shows the API's refusal under the form and stays put", async () => {
    const user = userEvent.setup();
    const { router } = renderApp("/admin/users/3/email", {
      handlers: [
        failEndpoint("post", "/users/:id/email", 400, "VALIDATION_ERROR", "That user has no email address"),
        ...admin(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Email Olu Other" });
    await user.type(screen.getByLabelText("Subject"), "Hi");
    await user.type(screen.getByLabelText("Message"), "Hi");
    await user.click(screen.getByRole("button", { name: /Queue email/ }));
    expect(await screen.findByText("That user has no email address")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/admin/users/3/email");
  });

  it("sends an account with no address to its own page", async () => {
    const { router } = renderApp("/admin/users/3/email", {
      handlers: [...usersHandlers({ list: [users.admin, { ...users.other, email: "" }] }), ...admin()],
    });
    await screen.findByRole("heading", { level: 1, name: "Olu Other" });
    expect(router.state.location.pathname).toBe("/admin/users/3");
  });

  it.each(["/admin/users/999/email", "/admin/users/x/email"])("sends %s back to the list", async (url) => {
    const { router } = renderApp(url, { handlers: admin() });
    await screen.findByRole("heading", { level: 1, name: "Users" });
    expect(router.state.location.pathname).toBe("/admin/users");
  });
});

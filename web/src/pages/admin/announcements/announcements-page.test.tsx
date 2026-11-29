import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, type HttpHandler } from "msw";
import { describe, expect, it } from "vitest";

import { renderEmailMarkdown } from "@/lib/email-markdown";
import { announcementsHandlers } from "@/mocks/announcements";
import { users } from "@/mocks/fixtures";
import { apiError, apiPath, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";

const admin = () => sessionHandlers({ user: users.admin });

async function open(handlers: HttpHandler[] = admin()) {
  const user = userEvent.setup();
  const view = renderApp("/admin/announcements", { handlers });
  await screen.findByRole("heading", { level: 1, name: "Send an announcement" });
  return { user, ...view };
}

async function write(user: ReturnType<typeof userEvent.setup>, subject = "Ideas for next season", body = "Hello all") {
  await user.type(screen.getByLabelText("Subject"), subject);
  await user.type(screen.getByLabelText("Message"), body);
}

describe("/admin/announcements", () => {
  it("renders the form from the default handlers", async () => {
    await open();
    expect(screen.getByText("Announcement", { selector: ".kicker, .kicker *, *" })).toBeInTheDocument();
    expect(
      screen.getByText(
        "Goes to every active user who has not turned announcements off. Each email carries a link to unsubscribe.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Admin/ })).toHaveAttribute("href", "/admin");
    expect(screen.getByLabelText("Subject")).toBeInTheDocument();
    expect(screen.getByLabelText("Message")).toBeInTheDocument();
    expect(screen.getByText("Button label")).toBeInTheDocument();
    expect(screen.getByText("Button link")).toBeInTheDocument();
    expect(screen.getAllByText(/optional/)).toHaveLength(2);
    expect(screen.getByRole("button", { name: /Send to everyone/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send a test to me" })).toBeInTheDocument();
  });

  it("previews the markdown the way the email will set it", async () => {
    const { user } = await open();
    const sample = "## News\n\nline one\nline two\n\n[a](javascript:alert(1)) and [b](https://example.com)";
    await user.click(screen.getByLabelText("Message"));
    await user.paste(sample);
    await user.click(screen.getByRole("button", { name: "Preview" }));
    const preview = document.querySelector(".preview") as HTMLElement;
    expect(preview.innerHTML).toBe(renderEmailMarkdown(sample));
    expect(preview.querySelectorAll("a")).toHaveLength(1);
  });

  it("asks for a subject and a message", async () => {
    const { user } = await open();
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("A subject is required")).toBeInTheDocument();
    expect(screen.getByText("A message is required")).toBeInTheDocument();
  });

  it("enforces the length limits with the old wording", async () => {
    const { user } = await open();
    await user.click(screen.getByLabelText("Subject"));
    await user.paste("s".repeat(201));
    await user.click(screen.getByLabelText("Message"));
    await user.paste("b".repeat(10_001));
    await user.type(screen.getByLabelText(/^Button label/), "l".repeat(61));
    await user.click(screen.getByLabelText(/^Button link/));
    await user.paste("/" + "p".repeat(2_000));
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("Keep the subject under 200 characters")).toBeInTheDocument();
    expect(screen.getByText("Keep the message under 10000 characters")).toBeInTheDocument();
    expect(screen.getByText("Keep the label under 60 characters")).toBeInTheDocument();
    expect(screen.getByText("That link is too long")).toBeInTheDocument();
  });

  it("wants both halves of a button or neither", async () => {
    const { user } = await open();
    await write(user);
    await user.type(screen.getByLabelText(/^Button label/), "Suggest a prop");
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("A button needs a link too")).toBeInTheDocument();
    await user.clear(screen.getByLabelText(/^Button label/));
    await user.type(screen.getByLabelText(/^Button link/), "/props/suggest");
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("A button needs a label too")).toBeInTheDocument();
  });

  it("refuses a link that is neither a path nor https", async () => {
    const { user } = await open();
    await write(user);
    await user.type(screen.getByLabelText(/^Button label/), "Go");
    await user.type(screen.getByLabelText(/^Button link/), "http://example.com");
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("Use a path like /props/suggest, or an https:// URL")).toBeInTheDocument();
  });

  it("confirms with the audience size, then sends without a button", async () => {
    const post = recorder("post", "/announcements", { queued: 9, failed: 0 });
    const { user, router } = await open([post.handler, ...announcementsHandlers({ audience: 9 }), ...admin()]);
    await write(user);
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Send to 9 people?")).toBeInTheDocument();
    expect(dialog).toHaveTextContent("“Ideas for next season” will be queued for 9 people at once. This cannot be undone.");
    expect(post.calls).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: /^Send/ }));
    expect(await screen.findByText("Announcement queued")).toBeInTheDocument();
    expect(screen.getByText("Queued for 9 people.")).toBeInTheDocument();
    expect(post.calls[0]).toMatchObject({
      path: "/announcements",
      body: { subject: "Ideas for next season", body: "Hello all", test: false, button_label: "", button_link: "" },
    });
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin"));
  });

  it("sends with a button", async () => {
    const post = recorder("post", "/announcements", { queued: 1, failed: 0 });
    const { user } = await open([post.handler, ...announcementsHandlers({ audience: 1 }), ...admin()]);
    await write(user);
    await user.type(screen.getByLabelText(/^Button label/), "  Suggest a prop ");
    await user.type(screen.getByLabelText(/^Button link/), " /props/suggest ");
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Send to 1 person?")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: /^Send/ }));
    expect(await screen.findByText("Queued for 1 person.")).toBeInTheDocument();
    expect(post.calls[0].body).toMatchObject({
      button_label: "Suggest a prop",
      button_link: "/props/suggest",
      test: false,
    });
  });

  it("reports partial failure in a destructive toast", async () => {
    const post = recorder("post", "/announcements", { queued: 3, failed: 2 });
    const { user } = await open([post.handler, ...announcementsHandlers({ audience: 5 }), ...admin()]);
    await write(user);
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Send/ }));
    expect(await screen.findByText("Queued for 3 people; 2 could not be queued.")).toBeInTheDocument();
  });

  it("will not send when the audience is empty", async () => {
    const { user } = await open([...announcementsHandlers({ audience: 0 }), ...admin()]);
    await write(user);
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Send to 0 people?")).toBeInTheDocument();
    expect(dialog).toHaveTextContent("Nobody would receive this: every active user has turned announcements off.");
    expect(within(dialog).getByRole("button", { name: /^Send/ })).toBeDisabled();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("sends a test to the admin alone, without asking, and stays on the page", async () => {
    const post = recorder("post", "/announcements", { queued: 1, failed: 0 });
    const { user, router } = await open([post.handler, ...admin()]);
    await write(user);
    await user.click(screen.getByRole("button", { name: "Send a test to me" }));
    expect(await screen.findByText("Test queued")).toBeInTheDocument();
    expect(screen.getByText("A copy is on its way to you.")).toBeInTheDocument();
    expect(post.calls[0].body).toMatchObject({ test: true });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/admin/announcements");
  });

  it("shows the API's refusal of a send under the form, with the dialog still open", async () => {
    const { user } = await open([
      failEndpoint("post", "/announcements", 400, "VALIDATION_ERROR", "Button link must be a path like /props/suggest or an https:// URL"),
      ...announcementsHandlers({ audience: 4 }),
      ...admin(),
    ]);
    await write(user);
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /^Send/ }));
    expect(await screen.findByText("Button link must be a path like /props/suggest or an https:// URL")).toBeInTheDocument();
  });

  it("shows the refusal of a test send", async () => {
    const { user } = await open([
      failEndpoint("post", "/announcements", 400, "VALIDATION_ERROR", "You have no email address on file to send a test to"),
      ...admin(),
    ]);
    await write(user);
    await user.click(screen.getByRole("button", { name: "Send a test to me" }));
    expect(await screen.findByText("You have no email address on file to send a test to")).toBeInTheDocument();
  });

  it("shows the API's message when the audience cannot be counted", async () => {
    const { user } = await open([
      http.get(apiPath("/announcements/audience-size"), () =>
        apiError(500, "DATABASE_ERROR", "Failed to count recipients"),
      ),
      ...admin(),
    ]);
    await write(user);
    await user.click(screen.getByRole("button", { name: /Send to everyone/ }));
    expect(await screen.findByText("Failed to count recipients")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

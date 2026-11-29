import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";
import { recorder } from "../competitions/competition/test-support";

const TOKEN = "1%3Aadmin.announcement%3Aabc";
const anon = sessionHandlers({ user: null });

describe("/unsubscribe", () => {
  it("asks first, from the default mock API, and says what the link would turn off", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}`, { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "Stop sending announcements?" })).toBeInTheDocument();
    expect(
      screen.getByText(/Occasional messages to everyone on Haruspex/),
    ).toBeInTheDocument();
    expect(screen.getByText("Nothing is switched off until you press it.", { exact: false })).toBeInTheDocument();
  });

  it("never writes on load", async () => {
    const write = recorder("post", "/unsubscribe");
    const other = recorder("put", "/notification-preferences/admin.announcement");
    renderApp(`/unsubscribe?t=${TOKEN}`, { handlers: [write.handler, other.handler, ...anon] });
    await screen.findByRole("heading", { level: 1, name: "Stop sending announcements?" });
    expect(write.calls).toEqual([]);
    expect(other.calls).toEqual([]);
  });

  it("its press is a plain form POST to /api/unsubscribe with enabled=false", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}`, { handlers: anon });
    const press = await screen.findByRole("button", { name: /Turn it off/ });
    const form = press.closest("form")!;
    expect(form.getAttribute("method")).toBe("post");
    expect(form.getAttribute("action")).toBe(`/api/unsubscribe?t=${TOKEN}`);
    expect(form.querySelector('input[name="enabled"]')).toHaveValue("false");
    let submitted = false;
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      submitted = true;
    });
    fireEvent.click(press);
    expect(submitted).toBe(true);
  });

  it("done=off reports it and offers the undo (enabled=true)", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}&done=off`, { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "No more announcements" })).toBeInTheDocument();
    const undo = screen.getByRole("button", { name: /Actually, keep sending these/ });
    expect(undo.closest("form")!.querySelector('input[name="enabled"]')).toHaveValue("true");
    expect(screen.getByText("That is switched off. Nothing else about your account has changed.")).toBeInTheDocument();
  });

  it("done=on reports it, with no press", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}&done=on`, { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "You will get announcements again" })).toBeInTheDocument();
    expect(screen.getByText("Switched back on.")).toBeInTheDocument();
    expect(document.querySelector(".unsub form")).toBeNull();
  });

  it("an unknown done value is the ask", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}&done=maybe`, { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "Stop sending announcements?" })).toBeInTheDocument();
  });

  it("names the other optional notifications by their registry label", async () => {
    renderApp("/unsubscribe?t=1%3Acompetition.prop_added%3Aabc", { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "Stop sending new props?" })).toBeInTheDocument();
  });

  it("is the 'not valid' sheet with no token", async () => {
    renderApp("/unsubscribe", { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "This link is not valid" })).toBeInTheDocument();
    expect(screen.getByText(/Your settings are unchanged/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "your account page" })).toHaveAttribute("href", "/account");
  });

  it("is the 'not valid' sheet when the server will not vouch for the token", async () => {
    renderApp("/unsubscribe?t=1%3Aadmin.manual_email%3Aabc", { handlers: anon });
    expect(await screen.findByRole("heading", { level: 1, name: "This link is not valid" })).toBeInTheDocument();
  });

  it("is the 'not valid' sheet for a 400 from the preview", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}`, {
      handlers: [
        failEndpoint("get", "/unsubscribe-preview", 400, "VALIDATION_ERROR", "This unsubscribe link is not valid."),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "This link is not valid" })).toBeInTheDocument();
  });

  it("prints an error sheet when the preview itself fails", async () => {
    renderApp(`/unsubscribe?t=${TOKEN}`, {
      handlers: [
        failEndpoint("get", "/unsubscribe-preview", 500, "DATABASE_ERROR", "Something broke"),
        ...anon,
      ],
    });
    expect(await screen.findByRole("heading", { level: 1, name: "Something broke" })).toBeInTheDocument();
  });
});

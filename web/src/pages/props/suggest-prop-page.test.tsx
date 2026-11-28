import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { apiError, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "../competitions/competition/test-support";

const world = () => sessionHandlers({ user: users.member });
const claim = () => screen.getByLabelText("The claim");
const notes = () => screen.getByLabelText(/Notes/);

describe("/props/suggest", () => {
  it("renders the form from the default mock API", async () => {
    renderApp("/props/suggest", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "Suggest a prop" })).toBeInTheDocument();
    expect(screen.getByText("New suggestion")).toBeInTheDocument();
    expect(
      screen.getByText("Propose something for a future season. An admin reviews every suggestion before it goes in."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Home/ })).toHaveAttribute("href", "/");
  });

  it("is open to any signed-in reader (no flag)", async () => {
    renderApp("/props/suggest", { handlers: sessionHandlers({ user: users.other, flags: {} }) });
    expect(await screen.findByRole("button", { name: /Send suggestion/ })).toBeInTheDocument();
  });

  it("sends the suggestion, says 'Suggestion sent', and clears the form", async () => {
    const post = recorder("post", "/suggested-props");
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "Bitcoin closes the year above $150,000.");
    await user.type(notes(), "Coinbase close");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    expect(await screen.findByText("Suggestion sent")).toBeInTheDocument();
    expect(screen.getByText("An admin will look at it before it goes in a season.")).toBeInTheDocument();
    expect(post.calls).toEqual([
      {
        method: "POST",
        path: "/suggested-props",
        contentType: "application/json",
        body: { prop: "Bitcoin closes the year above $150,000.", notes: "Coinbase close" },
      },
    ]);
    expect(claim()).toHaveValue("");
    expect(notes()).toHaveValue("");
  });

  it("trims what it sends", async () => {
    const post = recorder("post", "/suggested-props");
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "   Bitcoin closes above 150k   ");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    await screen.findByText("Suggestion sent");
    expect(post.calls[0].body).toEqual({ prop: "Bitcoin closes above 150k", notes: "" });
  });

  it("checks the claim's length before sending (the old Zod messages)", async () => {
    const post = recorder("post", "/suggested-props");
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "short");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    expect(await screen.findByText("Say a little more — at least 8 characters")).toBeInTheDocument();
    expect(post.calls).toEqual([]);
  });

  it("checks the claim's and notes' maximums", async () => {
    renderApp("/props/suggest", { handlers: world() });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.click(claim());
    await user.paste("c".repeat(501));
    await user.click(notes());
    await user.paste("n".repeat(501));
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    expect(await screen.findByText("Keep the claim under 500 characters")).toBeInTheDocument();
    expect(screen.getByText("Keep the notes under 500 characters")).toBeInTheDocument();
  });

  it("puts the API's field error on the claim, where the client-side ones appear", async () => {
    const post = recorder("post", "/suggested-props", () =>
      apiError(400, "VALIDATION_ERROR", "Keep the claim under 500 characters", {
        prop: ["Keep the claim under 500 characters"],
      }),
    );
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "A perfectly fine claim");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    expect(await screen.findByText("Keep the claim under 500 characters")).toHaveClass("bad-msg");
    expect(screen.queryByText("Suggestion sent")).not.toBeInTheDocument();
    // Kept for correction.
    expect(claim()).toHaveValue("A perfectly fine claim");
  });

  it("puts the API's field error on the notes", async () => {
    const post = recorder("post", "/suggested-props", () =>
      apiError(400, "VALIDATION_ERROR", "Keep the notes under 500 characters", {
        notes: ["Keep the notes under 500 characters"],
      }),
    );
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "A perfectly fine claim");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    expect(await screen.findByText("Keep the notes under 500 characters")).toHaveClass("bad-msg");
  });

  it("prints any other refusal above the button", async () => {
    const post = recorder("post", "/suggested-props", () =>
      apiError(500, "DATABASE_ERROR", "Failed to create suggested prop"),
    );
    renderApp("/props/suggest", { handlers: [post.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(claim(), "A perfectly fine claim");
    await user.click(screen.getByRole("button", { name: /Send suggestion/ }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("That didn't save");
    expect(alert).toHaveTextContent("Failed to create suggested prop");
  });
});

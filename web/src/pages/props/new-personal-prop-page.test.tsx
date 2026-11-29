import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { recorder } from "../competitions/competition/test-support";
import {
  FORECASTS_DUE,
  pickBothDates,
  pinNow,
  restoreNow,
  RESOLVES,
} from "../competitions/competition/props/new-prop-test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
});

const on = { "personal-props": true };
const world = (flags: Record<string, boolean> = on) =>
  sessionHandlers({ user: users.member, flags });

beforeEach(pinNow);
afterEach(restoreNow);

describe("/props/new", () => {
  it("renders the form for a reader with the flag, from the default mock API", async () => {
    renderApp("/props/new", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "Your props" })).toBeInTheDocument();
    expect(screen.getByText("New prop")).toBeInTheDocument();
    expect(document.querySelector(".hxp a[href='/props']")).not.toBeNull();
    // Nobody to announce a personal prop to.
    expect(screen.queryByText("Email the members")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Category", { exact: false })).toBeInTheDocument();
  });

  it("without the flag: Not available", async () => {
    renderApp("/props/new", { handlers: world({}) });
    await screen.findByRole("heading", { level: 1, name: "Not available" });
    expect(screen.getByText("Personal props are not turned on for your account.")).toBeInTheDocument();
    expect(sheet().code).toBe("Locked");
  });

  it("still opens with no categories when they cannot be read", async () => {
    renderApp("/props/new", {
      handlers: [failEndpoint("get", "/categories", 500, "DATABASE_ERROR", "Failed"), ...world()],
    });
    await screen.findByLabelText("The claim");
  });

  it("creates a personal prop: personal true, no competition, then 'Prop created' and back to /props", async () => {
    const create = recorder("post", "/props", { prop_id: 901 });
    const { router } = renderApp("/props/new", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(screen.getByLabelText("The claim"), "I will finish the draft this month");
    await pickBothDates(user);
    await user.click(screen.getByRole("button", { name: /Create prop/ }));
    expect(await screen.findByText("Prop created")).toBeInTheDocument();
    expect(create.calls).toEqual([
      {
        method: "POST",
        path: "/props",
        contentType: "application/json",
        body: {
          text: "I will finish the draft this month",
          kind: "binary",
          notes: null,
          category_id: null,
          competition_id: null,
          personal: true,
          forecasts_due_date: FORECASTS_DUE,
          resolution_due_date: RESOLVES,
          notify_members: false,
        },
      },
    ]);
    await screen.findByRole("heading", { level: 1, name: "Your props" });
    expect(router.state.location.pathname).toBe("/props");
  });

  it("a personal choice prop sends its options", async () => {
    const create = recorder("post", "/props", { prop_id: 901 });
    renderApp("/props/new", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.type(screen.getByLabelText("The claim"), "Where do we eat on Friday");
    await user.selectOptions(screen.getByLabelText("Kind"), "any_of");
    const options = await screen.findAllByRole("textbox", { name: /Option \d/ });
    await user.type(options[0], "Pizza");
    await user.type(options[1], "Tacos");
    await pickBothDates(user);
    await user.click(screen.getByRole("button", { name: /Create prop/ }));
    await screen.findByText("Prop created");
    expect(create.calls[0].body).toMatchObject({
      kind: "any_of",
      options: ["Pizza", "Tacos"],
      personal: true,
    });
  });

  it("the form's validation messages are the old ones", async () => {
    const create = recorder("post", "/props", { prop_id: 901 });
    renderApp("/props/new", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByLabelText("The claim");
    await user.click(screen.getByRole("button", { name: /Create prop/ }));
    expect(await screen.findByText("Say a little more — at least 8 characters")).toBeInTheDocument();
    expect(screen.getByText("A forecast deadline is required")).toBeInTheDocument();
    expect(screen.getByText("A resolution date is required")).toBeInTheDocument();
    expect(create.calls).toEqual([]);
  });
});

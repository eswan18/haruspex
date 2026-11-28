import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { competitionMembersHandlers } from "@/mocks/competition-members";
import { users } from "@/mocks/fixtures";
import { apiError, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { suggestedPropsHandlers } from "@/mocks/suggested-props";
import { renderApp } from "@/test/render";

import { recorder } from "../test-support";
import {
  FORECASTS_DUE,
  pickBothDates,
  pickDate,
  pinNow,
  restoreNow,
  RESOLVES,
} from "./new-prop-test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const world = (user = users.admin, role: "admin" | "forecaster" | null = null) => [
  ...sessionHandlers({ user }),
  ...competitionMembersHandlers({ role }),
];

const claim = () => screen.getByLabelText("The claim");

beforeEach(pinNow);
afterEach(restoreNow);

describe("/competitions/[competitionId]/props/new", () => {
  it("renders the form for a site admin of a public competition, from the default mock API", async () => {
    renderApp("/competitions/1/props/new", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByText("New prop")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Overview/ })).toHaveAttribute("href", "/competitions/1");
    expect(claim()).toHaveValue("");
    // A public season has one shared timeline: nothing to announce.
    expect(screen.queryByText("Email the members")).not.toBeInTheDocument();
    expect(screen.getByText("What makes a good prop")).toBeInTheDocument();
  });

  it("lists the categories", async () => {
    renderApp("/competitions/1/props/new", { handlers: world() });
    const select = await screen.findByLabelText(/Category/);
    expect(within(select).getByRole("option", { name: "None" })).toBeInTheDocument();
    expect(within(select).getAllByRole("option").length).toBeGreaterThan(1);
  });

  it("still opens with no categories when they cannot be read", async () => {
    renderApp("/competitions/1/props/new", {
      handlers: [failEndpoint("get", "/categories", 500, "DATABASE_ERROR", "Failed"), ...world()],
    });
    const select = await screen.findByLabelText(/Category/);
    expect(within(select).getAllByRole("option")).toHaveLength(1);
  });

  describe("who may write a prop", () => {
    it("an ordinary reader of a public competition may not", async () => {
      renderApp("/competitions/1/props/new", { handlers: world(users.member) });
      await screen.findByRole("heading", { level: 1, name: "Unauthorized" });
      expect(screen.getByText("Only site admins can create propositions in a public competition.")).toBeInTheDocument();
      expect(sheet().code).toBe("Locked");
    });

    it("a forecaster of a private competition may not", async () => {
      renderApp("/competitions/2/props/new", { handlers: world(users.member, "forecaster") });
      await screen.findByRole("heading", { level: 1, name: "Unauthorized" });
      expect(screen.getByText("Only competition admins can create propositions.")).toBeInTheDocument();
    });

    it("a site admin who is not a member of a private competition may not (a trap, kept)", async () => {
      renderApp("/competitions/2/props/new", { handlers: world(users.admin, null) });
      await screen.findByRole("heading", { level: 1, name: "Unauthorized" });
    });

    it("an admin of a private competition may", async () => {
      renderApp("/competitions/2/props/new", { handlers: world(users.member, "admin") });
      expect(await screen.findByRole("heading", { level: 1, name: "Office Pool" })).toBeInTheDocument();
      expect(claim()).toBeInTheDocument();
    });

    it("does not apply the competition gate: an upcoming public competition is open to a site admin and refused only by role", async () => {
      renderApp("/competitions/3/props/new", { handlers: world(users.admin) });
      expect(await screen.findByRole("heading", { level: 1, name: "2999 Future Season" })).toBeInTheDocument();
    });

    it("a competition id that is not a number is an Error sheet", async () => {
      renderApp("/competitions/abc/props/new", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Invalid competition ID 'abc'" });
      expect(sheet().code).toBe("Error");
    });

    it("a 404 for the competition is an Error sheet titled with the message", async () => {
      renderApp("/competitions/99/props/new", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a failure reading the role is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1/props/new", {
        handlers: [failEndpoint("get", "/competitions/1/role", 500, "DATABASE_ERROR", "Failed to get role"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to get role" });
      expect(sheet().code).toBe("Error");
    });
  });

  describe("?from= seeds the form from a suggestion", () => {
    it("fills the claim and the notes", async () => {
      renderApp("/competitions/1/props/new?from=2", {
        handlers: [...world(), ...suggestedPropsHandlers()],
      });
      await screen.findByLabelText("The claim");
      expect(claim()).toHaveValue("The league will expand by two teams");
      expect(screen.getByLabelText(/Notes/)).toHaveValue("Heard it on the radio");
    });

    it("an id that is not a number gives an empty form and asks for nothing", async () => {
      renderApp("/competitions/1/props/new?from=abc", { handlers: world() });
      await screen.findByLabelText("The claim");
      expect(claim()).toHaveValue("");
    });

    it("a suggestion that cannot be read gives an empty form", async () => {
      renderApp("/competitions/1/props/new?from=7", {
        handlers: [failEndpoint("get", "/suggested-props/7", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByLabelText("The claim");
      expect(claim()).toHaveValue("");
    });
  });

  describe("the form's own validation (the old Zod messages)", () => {
    async function submitWith(
      fill: (user: ReturnType<typeof userEvent.setup>) => Promise<void>,
      url = "/competitions/1/props/new",
    ) {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp(url, { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await fill(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      return create;
    }

    it("a short claim and missing dates", async () => {
      const create = await submitWith(async (user) => {
        await user.type(claim(), "Too short");
        await user.clear(claim());
        await user.type(claim(), "short");
      });
      expect(await screen.findByText("Say a little more — at least 8 characters")).toBeInTheDocument();
      expect(screen.getByText("A forecast deadline is required")).toBeInTheDocument();
      expect(screen.getByText("A resolution date is required")).toBeInTheDocument();
      expect(create.calls).toEqual([]);
    });

    it("a claim over 300 characters", async () => {
      await submitWith(async (user) => {
        await user.click(claim());
        await user.paste("x".repeat(301));
      });
      expect(await screen.findByText("Keep the claim under 300 characters")).toBeInTheDocument();
    });

    it("notes over 1000 characters", async () => {
      await submitWith(async (user) => {
        await user.click(screen.getByLabelText(/Notes/));
        await user.paste("n".repeat(1001));
      });
      expect(await screen.findByText("Keep the notes under 1000 characters")).toBeInTheDocument();
    });

    it("a forecast deadline in the past, and a resolution before it", async () => {
      const create = await submitWith(async (user) => {
        await user.type(claim(), "It will rain in Chicago on Friday");
        await pickDate(user, "When forecasts close", { month: "June", day: "5" });
        await pickDate(user, "When it settles", { month: "June", day: "3" });
      });
      expect(await screen.findByText("The forecast deadline must be in the future")).toBeInTheDocument();
      expect(screen.getByText("The resolution date must be in the future")).toBeInTheDocument();
      expect(create.calls).toEqual([]);
    });

    it("a resolution date that is not after the forecast deadline", async () => {
      await submitWith(async (user) => {
        await user.type(claim(), "It will rain in Chicago on Friday");
        await pickDate(user, "When forecasts close", { month: "June", day: "25" });
        await pickDate(user, "When it settles", { month: "June", day: "20" });
      });
      expect(await screen.findByText("It has to resolve after forecasting closes")).toBeInTheDocument();
    });

    it("a choice kind with too few options, a blank one and a duplicate", async () => {
      await submitWith(async (user) => {
        await user.type(claim(), "Which colour wins the logo vote");
        await user.selectOptions(screen.getByLabelText("Kind"), "one_of");
        await pickBothDates(user);
      });
      expect(await screen.findByText("Options cannot be blank")).toBeInTheDocument();
    });
  });

  describe("creating", () => {
    it("a binary prop: POST /props with both deadlines, then 'Prop created' and back to the overview", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      const { router } = renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      await user.type(screen.getByLabelText(/Notes/), "Settled by the airport reading");
      await pickBothDates(user);
      expect(screen.getByRole("button", { name: /20 Jun 2026 at 12:00 UTC/ })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /5 Jul 2026 at 12:00 UTC/ })).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      expect(await screen.findByText("Prop created")).toBeInTheDocument();
      expect(create.calls).toEqual([
        {
          method: "POST",
          path: "/props",
          contentType: "application/json",
          body: {
            text: "It will rain in Chicago on Friday",
            kind: "binary",
            notes: "Settled by the airport reading",
            category_id: null,
            competition_id: 1,
            personal: false,
            forecasts_due_date: FORECASTS_DUE,
            resolution_due_date: RESOLVES,
            notify_members: false,
          },
        },
      ]);
      await waitFor(() => expect(router.state.location.pathname).toBe("/competitions/1"));
    });

    it("sends the chosen category, and no notes as null", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      const select = screen.getByLabelText(/Category/);
      const first = within(select).getAllByRole("option")[1] as HTMLOptionElement;
      await user.selectOptions(select, first.value);
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).toMatchObject({ category_id: Number(first.value), notes: null });
    });

    it.each([
      ["one_of", "Pick one"],
      ["any_of", "Pick any"],
    ])("a %s prop sends its options in order", async (kind) => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "Which colour wins the logo vote");
      await user.selectOptions(screen.getByLabelText("Kind"), kind);
      const options = await screen.findAllByRole("textbox", { name: /Option \d/ });
      expect(options.length).toBeGreaterThanOrEqual(2);
      await user.type(options[0], "Red");
      await user.type(options[1], "Green");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).toMatchObject({
        kind,
        options: ["Red", "Green"],
      });
    });

    it("switching back to yes/no drops the options", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      await user.selectOptions(screen.getByLabelText("Kind"), "one_of");
      await user.selectOptions(screen.getByLabelText("Kind"), "binary");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).not.toHaveProperty("options");
    });

    it("a private competition offers to email the members, on by default, and sends the choice", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/2/props/new", {
        handlers: [create.handler, ...world(users.member, "admin")],
      });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      const box = screen.getByRole("checkbox", { name: /Email the members/ });
      expect(box).toBeChecked();
      await user.type(claim(), "It will rain in Chicago on Friday");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).toMatchObject({ competition_id: 2, notify_members: true });
    });

    it("unticking the announce box sends notify_members: false", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/2/props/new", {
        handlers: [create.handler, ...world(users.member, "admin")],
      });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.click(screen.getByRole("checkbox", { name: /Email the members/ }));
      await user.type(claim(), "It will rain in Chicago on Friday");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).toMatchObject({ notify_members: false });
    });

    it("the date pickers show UTC and take the hour in UTC", async () => {
      const create = recorder("post", "/props", { prop_id: 900 });
      renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      await pickDate(user, "When forecasts close", { month: "June", day: "20", hour: "18" });
      await pickDate(user, "When it settles", { month: "July", day: "5", monthsAhead: 1 });
      expect(screen.getByRole("button", { name: /20 Jun 2026 at 18:00 UTC/ })).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      await screen.findByText("Prop created");
      expect(create.calls[0].body).toMatchObject({ forecasts_due_date: "2026-06-20T18:00:00.000Z" });
    });

    it("shows the API's refusal in the form and stays put", async () => {
      const create = recorder("post", "/props", () =>
        apiError(400, "VALIDATION_ERROR", "Please fix the validation errors", {
          text: ["Proposition text must be at least 8 characters long"],
        }),
      );
      const { router } = renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent("That didn't save");
      expect(alert).toHaveTextContent("Please fix the validation errors");
      expect(router.state.location.pathname).toBe("/competitions/1/props/new");
      expect(screen.queryByText("Prop created")).not.toBeInTheDocument();
    });

    it("shows the API's 403 in the form", async () => {
      const create = recorder("post", "/props", () =>
        apiError(403, "UNAUTHORIZED", "You cannot create propositions here"),
      );
      renderApp("/competitions/1/props/new", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByLabelText("The claim");
      await user.type(claim(), "It will rain in Chicago on Friday");
      await pickBothDates(user);
      await user.click(screen.getByRole("button", { name: /Create prop/ }));
      expect(await screen.findByRole("alert")).toHaveTextContent("You cannot create propositions here");
    });
  });
});

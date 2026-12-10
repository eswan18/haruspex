import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { PropWithUserForecast } from "@/api/types.gen";
import { propWithUserForecast, props as propFixtures } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { forecastsHandlers } from "@/mocks/forecasts";
import { apiError, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import {
  allProps,
  anyOfProp,
  doneBinary,
  oneOfProp,
  recorder,
  todoBinary,
} from "./test-support";

const world = (withForecasts: PropWithUserForecast[] = allProps) => [
  ...sessionHandlers({ user: users.member }),
  ...forecastsHandlers({ withForecasts }),
];

const claim = () => screen.getByRole("heading", { level: 2 });
const record = (name: RegExp | string) => screen.getByRole("button", { name });

/** A Sports prop beside test-support's Politics ones. */
const sportsProp = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 19,
  prop_text: "The home side wins the final",
  category_id: 2,
  category_name: "Sports",
});

describe("/competitions/[competitionId]/forecast", () => {
  it("starts on the first prop still to do, and records a binary forecast then moves on", async () => {
    const create = recorder("post", "/forecasts", { id: 300 });
    renderApp("/competitions/1/forecast", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();

    // Open: the two binaries and the two choice props; the reader has done one.
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(claim()).toHaveTextContent(todoBinary.prop_text);
    expect(screen.getByText("1 recorded · 3 to go")).toBeInTheDocument();
    expect(screen.getByRole("progressbar", { name: "Props forecast" })).toHaveAttribute("aria-valuenow", "1");
    expect(screen.getByRole("link", { name: "Exit ×" })).toHaveAttribute("href", "/");

    // Nothing is set until the reader touches it.
    expect(record(/^Record & next/)).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "75%" }));
    expect(screen.getByRole("button", { name: "75%" })).toHaveAttribute("aria-pressed", "true");
    await user.click(screen.getByRole("button", { name: "One percent higher" }));
    await user.click(record(/^Record & next/));

    // The next one still to do after it, skipping the one already forecast.
    await waitFor(() => expect(claim()).toHaveTextContent(oneOfProp.prop_text));
    expect(create.calls).toEqual([
      {
        method: "POST",
        path: "/forecasts",
        body: { prop_id: todoBinary.prop_id, forecast: 0.76 },
        contentType: "application/json",
      },
    ]);
    expect(screen.getByText("✓ 01 recorded at 76%")).toBeInTheDocument();
    // Counted as recorded although the refetched list does not say so yet.
    expect(screen.getByText("2 recorded · 2 to go")).toBeInTheDocument();
    // The line says it; a toast per save would be noise.
    expect(screen.queryByText("Forecast recorded")).not.toBeInTheDocument();
  });

  it("stays on the prop when the save is refused, with the API's message", async () => {
    const create = recorder("post", "/forecasts", () =>
      apiError(400, "VALIDATION_ERROR", "Forecasts are closed"),
    );
    renderApp("/competitions/1/forecast", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 2, name: todoBinary.prop_text });
    await user.click(screen.getByRole("button", { name: "25%" }));
    await user.click(record(/^Record & next/));
    expect(await screen.findByText("Forecasts are closed")).toBeInTheDocument();
    expect(claim()).toHaveTextContent(todoBinary.prop_text);
    expect(screen.getByText("1 recorded · 3 to go")).toBeInTheDocument();
  });

  it("records a pick-one forecast once its options total 100", async () => {
    const save = recorder("put", `/props/${oneOfProp.prop_id}/choice-forecast`, { id: 301 });
    renderApp("/competitions/1/forecast", {
      handlers: [save.handler, ...world([oneOfProp, doneBinary])],
    });
    await screen.findByRole("heading", { level: 2, name: oneOfProp.prop_text });

    // Each option needs an explicit value.
    fireEvent.change(screen.getByLabelText("Red, percent"), { target: { value: "50" } });
    expect(screen.getByText("2 options left")).toBeInTheDocument();
    expect(screen.getByText("Total · 50 left to place")).toBeInTheDocument();
    expect(record(/^Record & finish/)).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Green, percent"), { target: { value: "30" } });
    fireEvent.change(screen.getByLabelText("Blue, percent"), { target: { value: "20" } });
    expect(screen.getByText("Total")).toBeInTheDocument();

    const user = userEvent.setup();
    await user.click(record(/^Record & finish/));

    // The last one: the run ends with every figure listed.
    expect(await screen.findByText("All recorded")).toBeInTheDocument();
    expect(save.calls).toMatchObject([
      {
        body: {
          probabilities: [
            { option_id: 101, probability: 0.5 },
            { option_id: 102, probability: 0.3 },
            { option_id: 103, probability: 0.2 },
          ],
        },
      },
    ]);
    expect(screen.getByRole("button", { name: /Which colour wins the logo vote\s*50 \/ 30 \/ 20/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to the dashboard" })).toHaveAttribute("href", "/");
    expect(screen.queryByText("Forecast saved!")).not.toBeInTheDocument();
  });

  it("keeps a valid draft on a failed exit, then saves it once on retry", async () => {
    let refuse = true;
    const create = recorder("post", "/forecasts", () => refuse
      ? apiError(400, "VALIDATION_ERROR", "Try again")
      : Response.json({ id: 301 }));
    const { router } = renderApp("/competitions/1/forecast", { handlers: [create.handler, ...world()] });
    const user = userEvent.setup();
    const field = await screen.findByRole("textbox", { name: "Type your forecast, percent" });
    await user.type(field, "72");
    await user.click(record(/Save & exit/));
    expect(await screen.findByText("Try again")).toBeInTheDocument();
    expect(field).toHaveValue("72");
    refuse = false;
    await user.click(record(/Save & exit/));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(create.calls.map((call) => call.body)).toEqual([
      { prop_id: todoBinary.prop_id, forecast: 0.72 },
      { prop_id: todoBinary.prop_id, forecast: 0.72 },
    ]);
  });

  it("updates a previously recorded forecast and protects a skipped draft on exit", async () => {
    const update = recorder("patch", `/forecasts/${doneBinary.user_forecast_id}`);
    const { router } = renderApp("/competitions/1/forecast", { handlers: [update.handler, ...world()] });
    const user = userEvent.setup();
    await screen.findByRole("heading", { name: todoBinary.prop_text });
    await user.click(record("25%"));
    await user.click(record("All 4 props"));
    await user.click(within(screen.getByRole("group", { name: "Show" })).getByRole("button", { name: "Done" }));
    await user.click(record(new RegExp(doneBinary.prop_text)));
    await user.click(record("75%"));
    await user.click(record(/Save & exit/));
    expect(await screen.findByRole("alertdialog")).toBeVisible();
    expect(update.calls).toMatchObject([{ body: { forecast: 0.75 } }]);
    await user.click(record("Keep editing"));
    await user.click(record(/Previous/));
    expect(screen.getByRole("textbox", { name: "Type your forecast, percent" })).toHaveValue("25");
    expect(router.state.location.pathname).toBe("/competitions/1/forecast");
  });

  it("submits untouched choices only when the reader explicitly fills the remaining zeros", async () => {
    const save = recorder("put", `/props/${anyOfProp.prop_id}/choice-forecast`, { id: 301 });
    const { router } = renderApp("/competitions/1/forecast", { handlers: [save.handler, ...world([anyOfProp])] });
    const user = userEvent.setup();
    fireEvent.change(await screen.findByLabelText("Red, percent"), { target: { value: "65" } });
    expect(screen.getByLabelText("Green, percent")).toHaveAttribute("aria-valuetext", "Not set");
    expect(screen.getByText("2 options left")).toBeInTheDocument();
    expect(record(/Record & finish/)).toBeDisabled();
    await user.click(record("Exit ×"));
    await user.click(record("Keep editing"));
    expect(save.calls).toHaveLength(0);
    await user.click(record("Set remaining to 0%"));
    await user.click(record(/Save & exit/));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(save.calls).toMatchObject([{ body: { probabilities: [
      { option_id: 101, probability: 0.65 },
      { option_id: 102, probability: 0 },
      { option_id: 103, probability: 0 },
    ] } }]);
  });

  it("lists every prop, filters the list by category, and jumps to the one tapped", async () => {
    renderApp("/competitions/1/forecast", { handlers: world([...allProps, sportsProp]) });
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 2, name: todoBinary.prop_text });

    await user.click(screen.getByRole("button", { name: "All 5 props" }));
    const show = within(screen.getByRole("group", { name: "Show" }));
    const category = () => screen.getByRole("combobox", { name: "Category" });
    // It opens on the work outstanding: the one already forecast is not listed.
    expect(show.getByRole("button", { name: "To do" })).toHaveAttribute("aria-pressed", "true");
    expect(category()).toHaveTextContent("All categories · 4");
    expect(screen.queryByRole("button", { name: /The bridge will reopen on time/ })).not.toBeInTheDocument();

    await user.click(show.getByRole("button", { name: "All" }));
    expect(category()).toHaveTextContent("All categories · 5");
    expect(screen.getByRole("button", { name: /The bridge will reopen on time\s*60%/ })).toBeInTheDocument();

    await user.click(category());
    await user.click(await screen.findByRole("option", { name: "Sports · 1" }));
    expect(screen.queryByText(todoBinary.prop_text)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /The home side wins the final/ }));

    // The list closes on the prop tapped.
    expect(claim()).toHaveTextContent(sportsProp.prop_text);
    expect(screen.queryByRole("combobox", { name: "Category" })).not.toBeInTheDocument();
    expect(screen.getByText("05")).toBeInTheDocument();
  });

  it("takes a figure typed into the field", async () => {
    renderApp("/competitions/1/forecast", { handlers: world() });
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 2, name: todoBinary.prop_text });

    await user.type(screen.getByRole("textbox", { name: "Type your forecast, percent" }), "37");
    expect(screen.getByRole("slider", { name: "Your forecast, percent" })).toHaveValue("37");
    expect(record(/^Record & next/)).toBeEnabled();
  });

  it("says so when nothing is open", async () => {
    renderApp("/competitions/1/forecast", { handlers: world([]) });
    expect(
      await screen.findByText("Nothing open to forecast in this competition."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Back to the competition" })).toHaveAttribute(
      "href",
      "/competitions/1",
    );
  });
});

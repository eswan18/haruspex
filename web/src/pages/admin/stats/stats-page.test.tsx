import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { adminStats } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { usersHandlers } from "@/mocks/users";
import { renderApp } from "@/test/render";

import { BarChart } from "./bar-chart";

const admin = () => sessionHandlers({ user: users.admin });

async function open(stats = adminStats()) {
  const user = userEvent.setup();
  renderApp("/admin/stats", { handlers: [...usersHandlers({ stats }), ...admin()] });
  await screen.findByRole("heading", { level: 1, name: "Stats" });
  return user;
}

const figure = (label: string) =>
  screen.getAllByText(label, { selector: ".figure .lbl" })[0].closest(".figure") as HTMLElement;

describe("/admin/stats", () => {
  it("renders every section from the default handlers, reading the API's snake_case members", async () => {
    await open();
    expect(screen.getByText(/^As of/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    const active = figure("Active users");
    expect(within(active).getByText("9")).toBeInTheDocument();
    expect(within(active).getByText("1 deactivated")).toBeInTheDocument();
    expect(within(figure("New this month")).getByText("2")).toBeInTheDocument();
    expect(within(figure("New this month")).getByText("3 last month")).toBeInTheDocument();
    expect(within(figure("Forecasts")).getByText("120")).toBeInTheDocument();
    expect(within(figure("Forecasts")).getByText("14 in the last 7 days")).toBeInTheDocument();
    expect(within(figure("Props")).getByText("30")).toBeInTheDocument();
    expect(within(figure("Props")).getByText("plus 6 personal props")).toBeInTheDocument();
    expect(within(figure("Competitions")).getByText("1 taking forecasts")).toBeInTheDocument();
    expect(within(figure("Suggestions waiting")).getByText("for review")).toBeInTheDocument();
    expect(screen.getByText("Of all accounts")).toBeInTheDocument();
    expect(screen.getByText("Sign-ups by month")).toBeInTheDocument();
    expect(screen.getByText("People forecasting, by week")).toBeInTheDocument();
    expect(screen.getByText("Email notifications")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Review suggestions →" })).toHaveAttribute("href", "/admin/suggested-props");
  });

  it("prints nothing at all while the read is on its way (the old route had no loading file)", async () => {
    renderApp("/admin/stats", { handlers: admin() });
    await screen.findByRole("link", { name: "Haruspex home" });
    expect(screen.queryByLabelText(/Loading/)).not.toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Stats" });
  });

  it("prints the competitions table with members, completion and the stamp", async () => {
    await open();
    const table = screen.getByRole("table");
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(3);
    const open_ = within(rows[1]);
    expect(open_.getByRole("link", { name: "2026 Public Season" })).toHaveAttribute("href", "/competitions/1");
    expect(open_.getByText("60%")).toBeInTheDocument();
    const cells = rows[1].querySelectorAll("td");
    expect(cells[2].textContent).toBe("—"); // public: no member list
    const priv = rows[2].querySelectorAll("td");
    expect(priv[2].textContent).toBe("4");
    expect(priv[6].textContent).toBe("—"); // complete is null
    expect(screen.getByText(/Complete: forecasts made out of props × members/)).toBeInTheDocument();
  });

  it("says there are no competitions when there are none", async () => {
    await open(adminStats({ competitions: { total: 0, taking_forecasts: 0, rows: [] } }));
    expect(screen.getByText("No competitions yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("prints the notification opt-outs and suggestion counts", async () => {
    await open();
    expect(screen.getByText("Announcements", { selector: ".nm" })).toBeInTheDocument();
    expect(screen.getByText("2 off")).toBeInTheDocument();
    expect(screen.getAllByText("of 9 active")).toHaveLength(3);
    expect(screen.getByText("Waiting for review", { selector: ".nm" })).toBeInTheDocument();
    expect(screen.getByText("Accepted", { selector: ".nm" })).toBeInTheDocument();
    expect(screen.getByText("Rejected", { selector: ".nm" })).toBeInTheDocument();
  });

  it("shows a dash for the share of accounts when nobody is active, and a percentage otherwise", async () => {
    await open();
    // 9 active; adminStats() has last_30_days_still_active of its own.
    expect(figure("Of all accounts").querySelector(".val")?.textContent).toMatch(/^\d+%$/);
  });

  it("shows the dash with no active users", async () => {
    await open(adminStats({ users: { active: 0, deactivated: 0, new_this_month: 0, new_last_month: 0 } }));
    expect(figure("Of all accounts").querySelector(".val")?.textContent).toBe("—");
  });

  describe("the active-users chart", () => {
    it("starts on the daily view with the latest day read out, so far", async () => {
      await open();
      const group = screen.getByRole("group", { name: "Chart period" });
      expect(within(group).getByRole("button", { name: "Daily" })).toHaveAttribute("aria-pressed", "true");
      expect(screen.getByText("Last 30 days", { selector: ".chart-head .aside" })).toBeInTheDocument();
      const readout = document.querySelector(".readout") as HTMLElement;
      expect(readout).toHaveTextContent("so far");
      expect(screen.getByText("People who used Haruspex while signed in that UTC day.", { exact: false })).toBeInTheDocument();
      expect(document.querySelectorAll('.stack.pick').length).toBe(30);
    });

    it("switches to weekly and monthly, with each one's span, caption and readout", async () => {
      const user = await open();
      await user.click(screen.getByRole("button", { name: "Weekly" }));
      expect(screen.getByText("Last 26 weeks")).toBeInTheDocument();
      expect(document.querySelectorAll(".stack.pick").length).toBe(26);
      expect((document.querySelector(".readout .when") as HTMLElement).textContent).toMatch(/^Week of /);
      expect(screen.getByText(/Distinct people active each week, Monday to Sunday, UTC/)).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Monthly" }));
      expect(screen.getByText("Last 12 months")).toBeInTheDocument();
      expect(document.querySelectorAll(".stack.pick").length).toBe(12);
      // Only the monthly view prints its counts over the bars.
      expect(document.querySelectorAll(".stack.pick .n").length).toBe(12);
      expect(screen.getByText(/Distinct people active each calendar month, UTC/)).toBeInTheDocument();
    });

    it("reads out the bar pointed at, and goes back to the latest when the view changes", async () => {
      const user = await open();
      const bars = document.querySelectorAll<HTMLButtonElement>(".stack.pick");
      await user.click(bars[0]);
      const readout = document.querySelector(".readout") as HTMLElement;
      expect(readout).not.toHaveTextContent("so far");
      expect(readout).toHaveTextContent("1 person");
      expect(bars[0]).toHaveAttribute("aria-pressed", "true");
      await user.click(screen.getByRole("button", { name: "Weekly" }));
      expect(document.querySelector(".readout")).toHaveTextContent("so far");
    });

    it("inks the last bar red-live", async () => {
      await open();
      const bars = document.querySelectorAll(".stack.pick .bar");
      expect(bars[bars.length - 1]).toHaveClass("live");
      expect(bars[0]).not.toHaveClass("live");
    });
  });

  describe("BarChart", () => {
    const points = [
      { start: new Date("2026-01-01T00:00:00Z"), count: 2 },
      { start: new Date("2026-02-01T00:00:00Z"), count: 4 },
    ];
    const label = (d: Date) => d.toISOString().slice(0, 7);

    it("is an image with a spoken summary when it cannot be pointed at, scaling bars to the maximum", () => {
      render(<BarChart points={points} label={label} />);
      expect(screen.getByRole("img")).toHaveAttribute("aria-label", "2026-01: 2, 2026-02: 4");
      const bars = document.querySelectorAll<HTMLElement>(".bar");
      expect(bars[0].style.height).toBe("50%");
      expect(bars[1].style.height).toBe("100%");
    });

    it("labels every nth bar counted back from the last", () => {
      const many = Array.from({ length: 9 }, (_, i) => ({ start: new Date(Date.UTC(2026, 0, 1 + i)), count: i }));
      render(<BarChart points={many} label={(d) => String(d.getUTCDate())} labelEvery={4} showValues={false} />);
      const lbls = [...document.querySelectorAll(".axis .lbl")].map((n) => n.textContent);
      expect(lbls).toEqual(["1", "", "", "", "5", "", "", "", "9"]);
    });
  });

  it("prints an error sheet when the read fails", async () => {
    renderApp("/admin/stats", {
      handlers: [failEndpoint("get", "/stats", 500, "DATABASE_ERROR", "Failed to compute stats"), ...admin()],
    });
    expect(await screen.findByText("Failed to compute stats")).toBeInTheDocument();
  });
});

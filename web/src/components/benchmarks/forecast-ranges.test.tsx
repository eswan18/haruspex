import { fireEvent, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { sampleBenchmark } from "@/mocks/benchmarks";
import { renderWithProviders } from "@/test/render";
import { ForecastRanges } from "./forecast-ranges";

it("sorts comparable ranges, keeps options separate, and distinguishes zero from missing", () => {
  const [binary, choice] = sampleBenchmark.forecasts;
  const a = {
    ...sampleBenchmark,
    id: 1,
    name: "A",
    forecasts: [{ ...binary, forecast: 0 }, choice],
  };
  const b = {
    ...sampleBenchmark,
    id: 2,
    name: "B",
    forecasts: [
      { ...binary, forecast: 1 },
      { ...choice, options: [{ ...choice.options[0], probability: 0.6 }] },
    ],
  };
  const c = { ...sampleBenchmark, id: 3, name: "C", forecasts: [] };
  renderWithProviders(
    <ForecastRanges cid={1} canManage={false} released={[a, b, c]} />,
  );
  const rows = screen.getAllByRole("button");
  expect(rows.map((row) => row.textContent)).toEqual([
    "Binary prop100 pp",
    "Choice prop · North10 pp",
    "Choice prop · South—",
  ]);
  expect(screen.getByText(/2\/3 estimates · Mean 50%/)).toHaveTextContent(
    "SD 50 pp",
  );
  expect(screen.getByText("0%", { selector: "dd" })).toBeInTheDocument();
  expect(screen.getByText("No estimate")).toBeInTheDocument();
  fireEvent.focus(rows[1]);
  expect(
    screen.getByRole("heading", { name: "Choice prop · North" }),
  ).toBeInTheDocument();
  fireEvent.click(rows[2]);
  expect(screen.getByText(/1\/3 estimates · Mean 50%/)).toBeInTheDocument();
  expect(screen.getAllByText("No estimate")).toHaveLength(2);
});

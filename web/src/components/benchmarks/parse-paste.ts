import type { PropWithUserForecast } from "@/api/types.gen";

type Prop = Pick<PropWithUserForecast, "prop_id" | "prop_kind" | "options">;

type ParsedProp = { values: Record<number, string>; notes?: string };

export function parseBenchmarkPaste(text: string, props: Prop[]) {
  const byId = new Map(props.map((p) => [p.prop_id, p]));
  const issues: string[] = [];
  const entries = new Map<number, ParsedProp>();
  const firstLines = new Map<string, number>();

  for (const [index, line] of text.split(/\r\n|\n|\r/).entries()) {
    if (!line.trim()) continue;
    const columns = line.split("\t");
    const report = (message: string) =>
      issues.push(`Line ${index + 1}: ${message}`);
    if (columns.length < 3 || columns.length > 4) {
      report(
        `Expected 3 or 4 tab-separated columns, found ${columns.length}. Use tabs between columns and keep each forecast on one line.`,
      );
      continue;
    }
    const [pid, oid, percent, notes] = columns;
    if (!/^\d+$/.test(pid.trim())) {
      report("Enter a numeric prop ID in the first column.");
      continue;
    }
    const prop = byId.get(Number(pid));
    if (!prop) {
      report(
        `Prop #${pid.trim()} is not in this competition. Check the ID against the blank template.`,
      );
      continue;
    }
    const option = Number(oid);
    const options =
      prop.prop_kind === "binary" ? [0] : prop.options.map((o) => o.option_id);
    if (!/^\d+$/.test(oid.trim()) || !options.includes(option)) {
      report(
        `Invalid option ID "${oid.trim()}" for prop #${prop.prop_id}. Expected ${options.join(", ")}.`,
      );
      continue;
    }
    // Blank percentage and notes are placeholders from the blank template.
    if (!percent.trim() && !notes?.trim()) continue;
    const value = Number(percent);
    if (
      !percent.trim() ||
      !Number.isFinite(value) ||
      value < 0 ||
      value > 100
    ) {
      report(
        `Enter a percentage from 0 to 100 for prop #${prop.prop_id}, option ${option}. Received "${percent.trim()}".`,
      );
      continue;
    }
    const key = `${prop.prop_id}/${option}`;
    const first = firstLines.get(key);
    if (first !== undefined) {
      report(
        `Duplicate of line ${first} for prop #${prop.prop_id}, option ${option}.`,
      );
      continue;
    }
    firstLines.set(key, index + 1);
    const entry: ParsedProp = entries.get(prop.prop_id) ?? { values: {} };
    if (notes?.trim() && entry.notes !== undefined && entry.notes !== notes) {
      report(
        `Conflicting notes for prop #${prop.prop_id}. Supply one note per prop.`,
      );
      continue;
    }
    if (notes?.trim()) entry.notes = notes;
    entry.values[option] = percent.trim();
    entries.set(prop.prop_id, entry);
  }
  if (!entries.size && !issues.length)
    issues.push(
      "The paste contains no forecasts. Fill in at least one percentage.",
    );
  const missing = props
    .filter((p) => !entries.has(p.prop_id))
    .map((p) => p.prop_id);
  return { entries, issues, missing, count: firstLines.size };
}

// Prints, for each tool's Zod input schema (copied from lib/mcp/server.ts),
// the old SDK's validation text for each argument object in cases.json: ""
// when the arguments pass. The text is what followed "Input validation error:
// Invalid arguments for tool <name>: " in the old tool error. It needs only
// the repository's installed node_modules.
//
//   node vectors.mjs <repo root> > ../zod_vectors.jsonl
const root = process.argv[2];
const { z } = await import(`${root}/node_modules/zod/index.js`);

const PROP_KINDS = ["binary", "one_of", "any_of"];
const idOrName = z.union([z.number().int(), z.string().min(1)]);
const deadline = z.iso.datetime({ offset: true });
const propStatus = z.enum(["open", "closed", "resolved", "voided"]);
const schemas = {
  list_competitions: z.object({}),
  list_categories: z.object({}),
  list_props: z.object({
    competition: idOrName.optional().describe("A competition id or name. Omit for every competition."),
    personal: z.boolean().optional().describe("true for only your personal props. Not with competition."),
    status: propStatus.optional(),
    limit: z.number().int().min(1).max(200).optional(),
  }),
  get_prop: z.object({ prop_id: z.number().int() }),
  create_prop: z.object({
    text: z.string().min(1),
    kind: z.enum(PROP_KINDS).optional(),
    options: z.array(z.string().min(1)).optional(),
    competition: idOrName.optional(),
    personal: z.boolean().optional(),
    category: idOrName.optional(),
    forecasts_due_date: deadline.optional(),
    resolution_due_date: deadline.optional(),
    notes: z.string().optional(),
    notify_members: z.boolean().optional(),
  }),
  resolve_prop: z.object({
    prop_id: z.number().int(),
    resolution: z.boolean().optional(),
    outcomes: z.array(z.object({ option_id: z.number().int(), outcome: z.boolean() })).optional(),
    voided: z.boolean().optional(),
    notes: z.string().optional(),
    overwrite: z.boolean().optional(),
  }),
  list_suggested_props: z.object({
    status: z.enum(["undecided", "accepted", "rejected", "all"]).optional().describe("Which suggestions to list. Default: undecided."),
    limit: z.number().int().min(1).max(200).optional(),
  }),
};
function formatIssue(issue) {
  if (!issue.path?.length) return issue.message;
  return `${issue.path.map((p) => String(typeof p === "object" ? p.key : p)).join(".")}: ${issue.message}`;
}
const fs = await import("node:fs");
const cases = JSON.parse(fs.readFileSync(new URL("cases.json", import.meta.url), "utf8"));
for (const [tool, argsText] of cases) {
  const args = JSON.parse(argsText);
  const result = await schemas[tool]["~standard"].validate(args);
  const error = result.issues && result.issues.length > 0 ? result.issues.map(formatIssue).join(", ") : "";
  console.log(JSON.stringify({ tool, args: argsText, error }));
}

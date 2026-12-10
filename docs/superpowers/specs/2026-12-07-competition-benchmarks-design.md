# Competition benchmarks

A competition admin can record a set of predictions under a name and compare its performance with participants. In the 2027 annual competition, the admin could enter four sets from Opus and Fable using two prompts apiece, plus an “Always 50%” baseline. All five use the same form. The admin supplies each probability explicitly. A prop added later starts blank for every benchmark.

## Admin workflow

Open **Benchmarks** from the competition overview or the full standings. **Add benchmark** takes a name and a free-text setup description. Each benchmark belongs to this competition. Its description can capture the model version, prompt, information sources, or how a baseline was constructed.

Selecting a benchmark opens a list of the competition’s props. Each row has the prop text, its usual probability inputs, and one optional plain-text notes field. For example, an admin could enter 65% and write “The response gave a range of 60–70%. I entered the midpoint.” A choice prop has one probability per option and one note for the whole forecast. The editor accepts corrections before or after closing, resolution, or competition end.

For bulk entry, provide a paste template with stable prop and option IDs and labels for reference. Accept percentages in the editor and template. Preview the affected props, values, and notes before saving. Report errors against the corresponding rows. Commit the submitted forecasts together. Omitted props retain their values, and an explicit zero is a valid prediction.

## Scripted imports

The portal and scripts use the same JSON endpoints under `/api/v1/competitions/{competition_id}/benchmarks`. Scripts authenticate with an admin’s bearer token carrying `haruspex:write`. POST a name, description, and optional array of forecasts to create a benchmark and import its predictions in one transaction. The response contains its ID. PUT a batch to `/{benchmark_id}/forecasts` to correct or add predictions. Each supplied prop replaces its whole forecast, including notes. Other props retain their values. GET the collection with read scope to see released forecasts. Admins can request `?manage=true` to include unreleased entries.

## Access and reveal

| Competition | Who manages its benchmarks |
| --- | --- |
| Public | A site admin |
| Private | A member with the admin role in that competition |

Use this same permission for creating benchmarks, editing forecasts and notes, and reading unreleased entries. A site admin needs the competition admin role to manage a private competition. Enforce the rule on the server and in row-level security.

Readers with access to the competition can see benchmark names and setup descriptions. Prop-specific material belongs in the notes field, which follows the forecast’s reveal time. Use the existing prop status semantics. A prop closes at its effective deadline or when it is settled, including an early resolution or void. An unsettled prop without a deadline stays open. A closed prop awaiting an outcome can display its benchmark probability and notes immediately.

Filter forecast headers and option values before returning participant data or computing participant-facing summaries. Give the management editor its own query and cache key. A closed prop can show one benchmark while another prop in the same competition still hides all benchmark entries for that prop.

## Standings and scoring

Include unranked benchmark rows in the full standings by default. Sort them among forecasters by mean Brier score and show the number of scored props so readers can interpret partial coverage. List benchmarks awaiting a score last with a dash. Readers can hide benchmarks independently of partial forecasters. The **Benchmarks** link opens the competition’s benchmark page with forecast ranges, setup descriptions, and a per-prop breakdown of released forecasts, notes, and scores.

Average the scored props equally, as for human entrants. Unresolved, voided, and missing forecasts contribute neither a score nor a denominator. Corrections take effect the next time standings are read. Human rankings, field size, and awards are computed exclusively from participant rows.

## Implementation sequence

1. Add competition-owned benchmark records, forecast headers unique on benchmark and prop, and choice probabilities unique on forecast and option. Use database constraints to tie each prop to the benchmark’s competition and each option to the forecast’s prop. Store notes on the header. Keep the signed-in editor’s identity and update time as write metadata.
2. Add competition-scoped operations for management and reader views. Reuse binary and choice probability validation. Save a forecast’s header, notes, and option values in one transaction. The existing human write path continues to enforce its own deadline.
3. Factor the scoring expression used by the database’s `v_forecasts` into shared SQL for human and benchmark reads. Preserve its weighting for binary, pick-one, and pick-many props. Keep benchmark aggregation outside the query feeding `RankForecasters`.
4. Connect the management editor, bulk preview, standings, and reader breakdown through the Go API and typed React hooks. Use the competition management permission for the frontend route so a private competition admin can open it.

## Acceptance checks

- A private competition admin can edit their competition’s benchmark. A regular member, an admin of another competition, and a site admin without that private competition role cannot. Verify competition isolation and embargoes using the non-owner database role.
- Two props with different deadlines reveal independently. Before close, inspect participant API responses for both the probability and the note, including choice option rows. At the deadline both become readable. An early settlement and a prop without a deadline follow the prop status rules above.
- A 50% binary forecast scores 0.25 for either outcome. Identical human and benchmark predictions receive matching scores for all three prop kinds. A void removes the score from the average. A post-resolution edit updates the benchmark score and preserves human rank and field size.
- Save two prompt variants against the same prop and verify independent notes and scores. Paste a batch containing an invalid choice distribution and confirm that every submitted row is preserved for correction and no partial write occurs. Retrying a successful save yields one forecast per benchmark and prop.

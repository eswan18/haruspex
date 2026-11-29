# The frontend's API types come from the Go code

State on 2026-11-28. `web/src/api/types.gen.ts` is no longer a hand
transcription of API.md §3: it is the output of `api/cmd/gentypes`, generated
from the Go structs the server encodes and decodes (`api/internal/ops/types_*.go`,
registered in `ops.WireTypes()`). This note records how each difference that
`types-diff.md` listed was settled, what changed in the frontend (nothing),
and the checks that keep the wire, the Go tags and the TypeScript together.
`types-diff.md` is the history; this note supersedes its "what remains".

## Commands

| What | From the repository root | From `api/` |
|---|---|---|
| Regenerate | `make types` | `go run ./cmd/gentypes -o ../web/src/api/types.gen.ts` |
| Check (CI) | `make types-check` | `go run ./cmd/gentypes -check ../web/src/api/types.gen.ts` |

`npm run types:check` in `web/` runs the same check (`cd ../api && go run
...`); it needs Go on the machine. The check writes nothing; when the file is
stale it exits 1 and prints a unified diff from the file on disk to what it
should be, then the regenerate command. `go test ./cmd/gentypes` also fails
when the file is stale (`TestCommittedFileIsCurrent`).

Not done here: no CI workflow runs `make types-check` yet.
`.github/workflows/pr-checks.yml` was outside this task's files; adding one
step (`make types-check`, with Go set up) is all it takes.

## Each difference, settled

API.md decides every disagreement; where it and the server differ, the
server (which is tested) wins and the TypeScript follows the server. In every
case below the contract and the server agree, and the generated declaration
now says what the contract says a client may send or will receive.

| # | Member | What the server accepts | What API.md says | Generated now | How |
|---|---|---|---|---|---|
| 1 | `PropCreate.text` | Absent is let through the decoder, so that the operation answers it with the field error `text: ["Proposition text must be at least 8 characters long"]` (as it answers a short one), not the generic "Invalid request body". A body without it never succeeds. | §3.4: Req "opt", rules "**in effect required**, but a missing `text` is E16's field error… not §1.4's 'Invalid request body'". | `text: string;` | `ts:"required"` on a plain `string` with `omitempty`. The "opt" in the contract's column describes which error the server gives, not what a client may usefully send; the TypeScript states "in effect required". Decoder unchanged (`decodeBody` never reads `ts` for a non-Optional). |
| 2 | `ForecastUpdate.forecast` | E22 decodes with `httpx.DecodeJSONMembers` and requires the members to be exactly `["forecast"]`: `{}` is 403 "Unauthorized"; `{"forecast": null}` reaches the database and is 500 "Failed to update forecast". | §3.5: `{ forecast: number }`, the body must have exactly this one member (E22 lists both errors). | `forecast: number;` | `ts:"nonnull,required"` on the `Optional[float64]`. E22 never consults the tag at run time. |
| 3 | `ResolveRequest.voided` | `ops.VoidedFlag`, decoded by hand: absent = false; `true`/`false`; any other JSON value, `null` included, reaches the operation, which answers "voided must be true or false". | §3.6: `boolean`, opt; absent = false; any non-boolean (including `null`) is that error. | `voided?: boolean;` | `ts:"nonnull,acceptnull"`. `nonnull` drops `\| null` from the TypeScript; `decodeBody` refuses a null only when the tag is exactly `nonnull`, so this tag keeps the null going to the operation (`acceptnull` says that is deliberate). Pinned by `TestE27ResolveProp` (`{"voided":null}` → "voided must be true or false"). |
| 4 | `ResolveRequest.outcomes` | A slice: `null` decodes to nil, which the operation treats as "not supplied". | §3.6: `OptionOutcome[]`, opt, "`null` = absent (an empty array is *present*)". | `outcomes?: OptionOutcome[] \| null;` | `ts:"nullable"`. The contract documents `null` as an accepted input, as it does for `resolution` (`*bool`, already `boolean \| null`); the two now read alike. Pinned by `TestE27ResolveProp` (`"outcomes":null` on a void). |
| 5 | `NotificationPreferences` | A struct with three members named `competition.member_added`, `competition.prop_added`, `admin.announcement`. | §3.11: exactly the three `OptionalNotificationType` keys, each a boolean. | `export interface NotificationPreferences { "competition.member_added": boolean; … }` | **Generator bug fixed**: a member name that is not a plain identifier (`^[A-Za-z_$][A-Za-z0-9_$]*$`) is written as a string literal. Equivalent to the hand-written mapped type `{ [K in OptionalNotificationType]: boolean }`; every use in `web/src` typechecks unchanged. Test: `TestRenderQuotesMemberNamesThatAreNotIdentifiers`. |

The cosmetic differences `types-diff.md` also listed:

- **Order.** Declaration order is registration order, which follows API.md
  §3. The one place it did not: §3.1 now registers `ErrorResponse` before
  `ErrorBody`, as API.md lists them. (The hand-written file departed from
  API.md's order in §3.4, §3.5, §3.6, §3.8 and §3.12; the generated one
  does not.)
- **Unions** longer than 80 columns are broken one value per line with a
  leading `|` (`ErrorCode`, `OptionalNotificationType`), as the hand-written
  file and a formatter do.
- **Section banners** are `// --- §3.4 Props and options ---…`, padded to the
  hand-written file's width.
- **Banner**: says the file is generated, from what, and the two commands.
- **Doc comments** are carried over from Go: the generator parses the ops
  source (`go/parser`, via `go/build` to find it) and writes each registered
  type's and field's Go doc comment as JSDoc, replacing a field's Go name by
  its member name in backticks (and `Code` by `ErrorCode`). Where the
  hand-written file had a useful comment the Go lacked, it was added to the
  Go struct: `ErrorBody.Message` ("shown to the user verbatim"),
  `VForecast.CompetitionForecastsCloseDate` (the effective deadline),
  `ResolveRequest.Notes` (absent vs null), `AdminStats.Notifications`
  (registry order), `ActiveUserStats.Daily/Weekly/Monthly` (30 days, 26
  weeks Monday start, 12 months), `PropOptionLabel` (E19). Two Go comments
  that had become wrong were corrected: `CompetitionUpdate` said a null
  `name` reaches the database (the decoder refuses it with the generic 400;
  `TestE5UpdateCompetition` pins that) and `NotificationPreferences` still said the
  generator must learn to quote.

Result: apart from `NotificationPreferences`' form, every one of the 75
declarations (`DateTime` and the 74 contract types) declares exactly the
members, optionality and types the hand-written file did.

## The `ts` tag vocabulary

A comma-separated list; the full text is on `render` in
`api/cmd/gentypes/gen.go`, the summary table in `operations.md` §6. The
generator refuses an unknown word, and a word that would change nothing
(`required` on a member that is already required, `nullable` on a pointer,
`nonnull` on anything but an Optional, `acceptnull` without `nonnull`,
`key=` on a non-map), so a tag never claims what the Go type already says.

| Word | TypeScript | `decodeBody` |
|---|---|---|
| `nonnull` | Optional written `T` | refuses null (generic 400) when it is the whole tag |
| `acceptnull` | nothing | lets null through (with `nonnull`) |
| `required` | no `?` | nothing |
| `nullable` | adds `\| null` | nothing |
| `key=NAME` | `{ [NAME: string]: T }` | nothing |

`internal/api/api.go` (not this task's file) compares the whole tag with
`"nonnull"`. That is why `acceptnull` exists; a cleaner arrangement is for
`decodeBody` to split the list and honour `nonnull` and `acceptnull` by
name. Until then: on a type decoded by `decodeBody`, adding a word to a bare
`ts:"nonnull"` lets nulls through. Today the only `decodeBody` members
tagged `nonnull` are `CompetitionUpdate.name` and `PropCreate.kind` (bare,
refusing null) and `ResolveRequest.voided` (with `acceptnull`).

## Dates

The client turns a response member into a `Date` by its name
(`isDateKey` in `web/src/api/dates.ts`: ends in `_at` or `_date`, or is
`as_of` or `start`). The generator now enforces the rule: it refuses a
`time.Time` member (plain, pointer or Optional) whose name the rule misses,
a string or string-enum member whose name the rule catches, and a list or
map of times (never revived). `TestDateRuleMatchesTheClient` reads
`dates.ts` and fails if its suffixes or `EXTRA_DATE_KEYS` differ from the
generator's copy.

The 21 DateTime member names the registry declares, every one caught by the
rule (`TestRegistryDateMembers` pins the list):

`as_of`, `competition_forecasts_close_date`, `competition_forecasts_open_date`,
`created_at`, `deactivated_at`, `decided_at`, `end_date`,
`forecast_created_at`, `forecast_updated_at`, `forecasts_close_date`,
`forecasts_due_date`, `forecasts_open_date`, `membership_created_at`,
`membership_updated_at`, `prop_forecasts_due_date`,
`prop_resolution_due_date`, `resolution_created_at`, `resolution_due_date`,
`resolution_updated_at`, `start`, `updated_at`.

Members of any other type that the rule catches: **none**, across every
member of the 68 registered structs.

## The frontend after the switch

The generated file replaced the hand-written one entirely. In `web/`:
`npm run typecheck` (0 errors), `npm run lint` (0 errors; the 5
`react-hooks/incompatible-library` warnings are the existing ones in five
form components), `npm test` (85 files, 996 tests, all pass), `npm run
build` (succeeds). **No file under `web/src` needed a change**: the four
member differences were settled to the forms the hand-written file already
had (which matched the contract), and `NotificationPreferences` as an
interface is used exactly as the mapped type was. So the frontend disagreed
with the server nowhere.

## Wire = tags = TypeScript (`api/internal/api/wire_shapes_test.go`)

`TestResponsesHaveExactlyTheGeneratedMembers` drives the real handlers
through `httptest` on `opstest`, reusing `newScoresWorld` (two settled props,
one a choice, forecast, in a private competition) plus an open prop of each
kind, a void, prop resolutions written through E27, a decided suggestion,
feature flags and a stored preference. For each endpoint it decodes the body
and checks, against the members the generator declares for the type API.md
says that endpoint returns, that every required member is present, an
optional one may be absent, and nothing else is there; members holding
another registered struct are checked the same way, recursively. Covered:
E1, E2, E3, E7–E11, E14–E16, E20, E21, E23–E26, E30, E31–E33, E35–E37,
E40–E42, E44, E46–E50, the error envelope with and without `fields`, and
E51 (anonymous and signed in), E55, E56 from `auth` and `notify`. It ends by
requiring that every registered struct that is not purely a request body (44
types) was seen with a real object, so a new response type cannot go
unchecked.

`TestGeneratedTypeScriptDeclaresTheTaggedMembers` parses `types.gen.ts` and
checks it declares, for all 68 registered structs, the same member names and
optionality the Go tags give (with `extends` flattened).

**Mismatches found: none.** Both tests were checked against deliberate
breakage (E2 expected as `CompetitionWithRole`; `ts:"required"` added to
`ErrorBody.fields`) and failed with readable messages.

What this test can and cannot catch: for the types `ops` encodes itself the
member set on the wire is fixed by the same struct, so its force there is in
the per-endpoint type (a handler returning a different type than the
contract names), in the tags the generator reads beyond `encoding/json`
(`ts:"required"` on an `omitempty` response member would be caught when the
value is empty), and in duplicate embedded names that `encoding/json` would
silently drop. For what other packages write (`auth`'s `/me` and `/config`,
`notify`'s preview, `httpx`'s error envelope) it compares two independent
encodings. It checks member names and presence, not value types; the number
and timestamp forms stay with the existing per-endpoint tests (`wantNumber`,
`wantUTC`). Request types are not exercised here; their decoding is pinned
by each endpoint's own tests.

## Notes for API.md

- §3.6 writes the type of `resolution` and `outcomes` as `boolean` and
  `OptionOutcome[]` and says "`null` = absent" in the rules. The generated
  types say `boolean | null` and `OptionOutcome[] | null`, since a client may
  send null. The type column could say so.
- Slices elsewhere (`PropCreate.options`, `ChoiceForecastSave.probabilities`,
  `PropOptionsUpdate.options`) also decode a `null` (to nil) without error;
  API.md does not mention it, and the TypeScript does not offer it. That is
  the stricter side, so nothing was changed.

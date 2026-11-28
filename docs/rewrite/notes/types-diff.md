# Generated types vs the hand-written `web/src/api/types.gen.ts`

Produced 2026-11-28 by `cd api && go run ./cmd/gentypes`. The generator has
NOT overwritten `web/src/api/types.gen.ts`. It covers the 17 names the Go
side has so far (API.md §3.1–§3.3 in part, §3.7); the hand-written file has
75.

## Method

Both files were reduced to their declarations (comments stripped, white space
collapsed, a leading `|` in a multi-line union dropped) and compared name by
name.

## Result

**All 17 declarations are identical in meaning and, after that
normalisation, in text.** Both match API.md §3.

| Name | Compared with hand-written | Matches API.md |
|---|---|---|
| `DateTime` | same | n/a (frontend convention) |
| `ErrorCode` | same | yes |
| `CompetitionRole` | same | yes |
| `ErrorBody` | same | yes |
| `ErrorResponse` | same | yes |
| `CountResponse` | same | yes |
| `RoleResponse` | same | yes |
| `Competition` | same | yes |
| `CompetitionWithRole` | same (`extends Competition`) | yes |
| `CompetitionCreate` | same | yes |
| `CompetitionUpdate` | same | yes |
| `CompetitionMember` | same | yes |
| `VCompetitionMember` | same | yes |
| `EligibleMember` | same | yes |
| `MemberAdd` | same | yes |
| `MemberRoleUpdate` | same | yes |
| `Category` | same | yes |

## Differences that remain (none change a type)

1. **Formatting.** The generator writes a union on one line
   (`export type ErrorCode = "UNAUTHORIZED" | "NOT_FOUND" | …;`); the
   hand-written file breaks long ones across lines with leading `|`. Run the
   frontend's formatter over the output, or accept the long line.
2. **Comments.** The hand-written file has a doc comment on most types and
   some members ("E21, E23, E42.", "Shown to the user verbatim."). The
   generator writes none: Go doc comments are not available to `reflect`.
   If they matter, the generator would have to parse the source
   (`go/packages`), which it does not.
3. **Section banners.** `// --- 3.3 Competitions and members ---` against the
   hand-written `// --- §3.3 Competitions and members -----…`.
4. **Order within §3.1.** The hand-written file lists all six enums, then
   the envelope; the generator has only the two enums registered so far.

## Two places where the Go struct needed a hint to match

Recorded so the next tasks know the tags exist:

- `CompetitionUpdate.name` is an `ops.Optional[string]` (PATCH: absent =
  unchanged). An Optional is written `member?: T | null`; API.md gives `name`
  as `string`, not nullable, so the field is tagged `ts:"nonnull"` and comes
  out `name?: string`. The hand-written file and API.md agree; without the
  tag the struct would not.
- `ErrorBody.fields` is a `map[string][]string`; a map is written
  `{ [key: string]: T }` and the hand-written file (and API.md) name the key
  `field`. Tagged `ts:"key=field"`.

## Not yet generated (hand-written only, 58 names)

`PropKind`, `SuggestedPropStatus`, `OptionalNotificationType`, `SeasonState`,
`IdResponse`, `EnabledResponse`, `PropCreated`, and every type of API.md
§3.4–§3.6 and §3.8–§3.14. They appear when the later tasks add
`types_<domain>.go`. `Me`, `ImpersonationStart`, `AppConfig` (owned by
`auth`) and `UnsubscribePreview` (owned by `notify`) are declared as
unexported structs in those packages, which `ops` cannot import; to generate
them, mirror them in an `ops/types_session.go` the way `ErrorBody` mirrors
`httpx`'s envelope, or give `gentypes` a second registry.

## The generated output

```ts
/*
 * GENERATED FILE. Do not edit.
 *
 * Written by `go run ./cmd/gentypes` (from api/) out of the Go types in
 * api/internal/ops/types_*.go, which implement docs/rewrite/API.md section 3.
 * To change a type, change the Go struct and regenerate; CI fails when this
 * file is stale. Never declare a request or response type anywhere else in
 * web/src.
 *
 * A timestamp is a DateTime, which is a real Date: these types describe
 * values as components receive them, not the raw JSON. On the wire it is an
 * RFC 3339 string (API.md section 1.7); the client revives every response.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a Date everywhere in the
 * frontend.
 */
export type DateTime = Date;

// --- 3.1 Enums and the envelope ---

export type ErrorCode = "UNAUTHORIZED" | "NOT_FOUND" | "VALIDATION_ERROR" | "DATABASE_ERROR" | "UNKNOWN_ERROR";

export type CompetitionRole = "admin" | "forecaster";

export interface ErrorBody {
  code: ErrorCode;
  message: string;
  fields?: { [field: string]: string[] };
}

export interface ErrorResponse {
  error: ErrorBody;
}

// --- 3.2 Small shared shapes ---

export interface CountResponse {
  count: number;
}

export interface RoleResponse {
  role: CompetitionRole | null;
}

// --- 3.3 Competitions and members ---

export interface Competition {
  id: number;
  name: string;
  forecasts_open_date: DateTime | null;
  forecasts_close_date: DateTime | null;
  end_date: DateTime | null;
  is_private: boolean;
  created_by_user_id: number | null;
  created_at: DateTime;
  updated_at: DateTime;
}

export interface CompetitionWithRole extends Competition {
  role: CompetitionRole | null;
  can_add_props: boolean;
}

export interface CompetitionCreate {
  name: string;
  is_private?: boolean;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

export interface CompetitionUpdate {
  name?: string;
  forecasts_open_date?: DateTime | null;
  forecasts_close_date?: DateTime | null;
  end_date?: DateTime | null;
}

export interface CompetitionMember {
  id: number;
  competition_id: number;
  user_id: number;
  role: CompetitionRole;
  created_at: DateTime;
  updated_at: DateTime;
}

export interface VCompetitionMember {
  membership_id: number;
  competition_id: number;
  user_id: number;
  role: CompetitionRole;
  membership_created_at: DateTime;
  membership_updated_at: DateTime;
  competition_name: string;
  competition_is_private: boolean;
  user_name: string;
  user_email: string | null;
  user_username: string | null;
  user_picture_url: string | null;
}

export interface EligibleMember {
  id: number;
  name: string;
  username: string | null;
}

export interface MemberAdd {
  user_id: number;
  role: CompetitionRole;
}

export interface MemberRoleUpdate {
  role: CompetitionRole;
}

// --- 3.7 Categories ---

export interface Category {
  id: number;
  name: string;
  created_at: DateTime;
  updated_at: DateTime;
}
```

---

## Props, forecasts, resolutions (E14–E29)

Added 2026-11-28, same method. The generator now writes 37 names (the
hand-written file still has 75). This section compares the 20 that the props
task registered: `PropKind`, `IdResponse`, `EnabledResponse`, `PropCreated`
(`ops/types_shared.go`), the eight of §3.4 (`ops/types_props.go`), the six of
§3.5 (`ops/types_forecasts.go`) and the two of §3.6
(`ops/types_resolutions.go`). `web/src/api/types.gen.ts` was not touched.

### Result

**17 of the 20 are identical** after normalisation, and match API.md §3:
`PropKind`, `IdResponse`, `EnabledResponse`, `PropCreated`, `VProp`,
`PropOptionSummary`, `PropWithOptions` (`extends VProp`),
`PropWithUserForecast` (`extends VProp`), `PropUpdate`, `PropOptionsUpdate`,
`PropOptionLabel`, `VForecast`, `ForecastWithOptions` (`extends VForecast`),
`ForecastCreate`, `ChoiceForecastSave`, `OptionProbability`, `OptionOutcome`.
`PropCreate`, `ForecastUpdate` and `ResolveRequest` differ, in four members,
below.

### Every difference

| # | Type.member | Generated | Hand-written | Which matches API.md §3 |
|---|---|---|---|---|
| 1 | `PropCreate.text` | `text?: string` | `text: string` | **Hand-written.** API.md says `text` is *req*. The Go field is tagged `omitempty` on purpose: `decodeBody` answers a missing required member with the generic 400 "Invalid request body", but API.md E16 (and the old code) say a missing text is the field error `text: ["Proposition text must be at least 8 characters long"]`. The server therefore accepts a body without it and refuses it in the operation. A client should treat it as required. |
| 2 | `ForecastUpdate.forecast` | `forecast?: number` | `forecast: number` | **Hand-written.** The Go field is an `ops.Optional[float64]` (tagged `ts:"nonnull"`) so that `{"forecast": null}` reaches the database as before, and the generator insists an Optional is `omitempty`. The body must still have exactly this one member (E22): `{}` is 403 "Unauthorized". |
| 3 | `ResolveRequest.voided` | `voided?: boolean \| null` | `voided?: boolean` | **Hand-written.** API.md: absent = false; `null` is the error "voided must be true or false". The Go type is `ops.VoidedFlag`, decoded by hand; it reports itself to the generator (and to `decodeBody`) as an Optional so that a `null` is let through to the operation, which is why `\| null` appears. Sending `null` is always an error. |
| 4 | `ResolveRequest.outcomes` | `outcomes?: OptionOutcome[]` | `outcomes?: OptionOutcome[] \| null` | **Hand-written**, strictly: API.md says "`null` = absent". The server does accept `null` (a Go slice decodes it as nil, and nil is "not supplied"); the generator simply never writes `\| null` for a slice. `PropCreate.options` has the same shape and there both sides say `options?: string[]`, as API.md does. |

Members where the two sides agree and it is worth knowing why:

- `PropCreate.kind?: PropKind` (not nullable) on both sides and in API.md.
  In Go it is `Optional[PropKind]` tagged `ts:"nonnull"`: absent is binary,
  any present string outside the enum (the empty string included) is the
  `kind` field error, and `null` is the generic 400.
- `ResolveRequest.resolution?: boolean | null` on both sides; API.md:
  "`null` = absent".
- `ResolveRequest.notes?: string | null` on both sides; here absent and
  `null` differ (E27).
- `PropUpdate.text?: string` on both sides (`ts:"nonnull"`), the other five
  members `?: T | null`.

### Order

The generator writes a section's types in registration order; the
hand-written file differs in three adjacent pairs, none of which changes a
type:

- §3.4: generated `PropOptionsUpdate`, `PropOptionLabel`; hand-written the
  other way round. API.md lists `PropOptionsUpdate` first.
- §3.5: generated `ChoiceForecastSave`, `OptionProbability`; hand-written the
  other way round. API.md lists `ChoiceForecastSave` first.
- §3.6: generated `ResolveRequest`, `OptionOutcome`; hand-written the other
  way round. API.md lists `ResolveRequest` first.

So the generated order is API.md's in all three. In §3.1 `PropKind` now sits
between `ErrorCode` and `CompetitionRole`, as in API.md and the hand-written
file; in §3.2 the order is `IdResponse`, `CountResponse`, `RoleResponse`,
`EnabledResponse`, `PropCreated` on both sides.

### Missing or extra

None among these 20: every one exists on both sides under the same name, and
the generator emits no type of §3.4–§3.6 that the hand-written file lacks.
Not wire types, and correctly not generated: `ops.NullableID`,
`ops.ForecastFilter`, `ops.ForecastSort`, `ops.VoidedFlag`.

Still hand-written only (38 names): `SuggestedPropStatus`,
`OptionalNotificationType`, `SeasonState` and every type of §3.8–§3.14.

`go test ./cmd/...` passes unchanged with the new registrations.

---

## Users, stats, suggestions, flags, preferences, scores, mail, session (E31–E56)

Added 2026-11-28, same method (`cd api && go run ./cmd/gentypes`, both files
reduced to their declarations and compared name by name).
`web/src/api/types.gen.ts` was not touched. The generator now writes **75
declarations: `DateTime` and all 74 contract types**; the hand-written file
has the same 75 names, and no name is on one side only.

This section compares the 38 that were still hand-written only:
`SuggestedPropStatus`, `OptionalNotificationType`, `SeasonState`
(`ops/types_shared.go`), the thirteen of §3.8 (`ops/types_users.go`), the
three of §3.9 (`types_suggested_props.go`), the three of §3.10
(`types_feature_flags.go`), the two of §3.11
(`types_notification_preferences.go`), the six of §3.12 (`types_scores.go`),
the four of §3.13 (`types_mail.go`) and the four of §3.14
(`types_session.go`, mirrors of `auth`'s and `notify`'s unexported structs,
checked against the real handlers by `api/session_types_test.go`).

### Result

**37 of the 38 are identical** after normalisation, and match API.md §3.
The one difference:

| # | Type | Generated | Hand-written | Which matches API.md §3 |
|---|---|---|---|---|
| 5 | `NotificationPreferences` | `export interface NotificationPreferences { competition.member_added: boolean; competition.prop_added: boolean; admin.announcement: boolean; }` | `export type NotificationPreferences = { [K in OptionalNotificationType]: boolean; };` | **Both say what API.md says** ("exactly the three `OptionalNotificationType` keys, each a boolean"), but **the generated text is not valid TypeScript**: the member names contain dots and the generator writes every member name bare. The Go type is a struct with those three json names, which is right for the wire. **Fix (in `cmd/gentypes`, not this task's directory):** in `declaration`, pass any member name that does not match `^[A-Za-z_$][A-Za-z0-9_$]*$` through `strconv.Quote` before writing it, which yields `"competition.member_added": boolean;` and so on, equivalent to the mapped type. No other registered type has such a name. Until that lands the generated file must not replace the hand-written one. |

The three earlier differences (`PropCreate.text`, `ForecastUpdate.forecast`,
`ResolveRequest.voided`/`outcomes`, numbered 1 to 4 above) are unchanged.

Members where the two sides agree and it is worth knowing why:

- `UserUpdate.name?: string`, `email?: string`: `ops.Optional[string]`
  tagged `ts:"nonnull"` (absent = untouched; the handler reads the raw
  member names, and a `null` still reaches the database as before).
- `FeatureFlagCreate.user_id?: number | null`: `*int64` with `omitempty`.
- `SuggestedPropCreate.notes?: string | null`; `SuggestedPropStatusUpdate.status:
  SuggestedPropStatus | null` (required, nullable: `*SuggestedPropStatus`
  without `omitempty`).
- `AnnouncementSend.button_label?: string`, `button_link?: string` (plain
  strings with `omitempty`: absent = "", `null` is the generic 400).
- `CompetitionStats.members: number | null`, `complete: number | null`;
  `CompetitionStats.state: SeasonState`; `NotificationOptOut.type:
  OptionalNotificationType`; `PeriodCount.start: DateTime`.
- `Me.user: VUser | null` (the mirror reuses ops' `VUser`; the test checks
  auth's user object has exactly `VUser`'s members).

### Order

Generated order is registration order, which follows API.md §3; the
hand-written file differs in two sections, neither changing a type:

- §3.8: generated `VUser`, `UserActiveUpdate`, `UserUpdate`, `AdminStats`,
  `UserCounts`, `ForecastCounts`, `PropCounts`, `CompetitionsStats`,
  `CompetitionStats`, `SuggestionCounts`, `NotificationOptOut`,
  `ActiveUserStats`, `PeriodCount` (API.md's order); the hand-written file
  puts `PeriodCount` first after `UserUpdate`, `AdminStats` last, and
  `CompetitionStats` before `CompetitionsStats`.
- §3.12: generated `CompetitionScore`, `UserScore`, `UserCategoryScore`,
  `UserScoreBreakdown`, `UserForecastScore`, `ScoredOption` (API.md's
  order); the hand-written file starts with `UserScore`,
  `UserCategoryScore`, `CompetitionScore` and puts `ScoredOption` before
  `UserForecastScore`.
- §3.1 now has all six enums, then the envelope, on both sides and in
  API.md: `ErrorCode`, `PropKind`, `CompetitionRole`,
  `SuggestedPropStatus`, `OptionalNotificationType`, `SeasonState`,
  `ErrorBody`, `ErrorResponse` (API.md lists `ErrorResponse` before
  `ErrorBody`; both files put `ErrorBody` first).

### Not wire types, and correctly not generated

`ops.UserSort`, `ops.NullableID`, `ops.ForecastFilter`, `ops.ForecastSort`,
`ops.VoidedFlag`, `ops.User`, `ops.Caller`.

### The 74 contract types and whether each is generated

All 74 are registered and generated (`TestEveryContractTypeIsRegistered` in
`api/session_types_test.go` holds the list). One, marked †, is generated as
invalid TypeScript until the generator quotes member names (row 5).

| § | Types | Generated |
|---|---|---|
| 3.1 | `ErrorCode`, `PropKind`, `CompetitionRole`, `SuggestedPropStatus`, `OptionalNotificationType`, `SeasonState`, `ErrorResponse`, `ErrorBody` | yes (8) |
| 3.2 | `IdResponse`, `CountResponse`, `RoleResponse`, `EnabledResponse`, `PropCreated` | yes (5) |
| 3.3 | `Competition`, `CompetitionWithRole`, `CompetitionCreate`, `CompetitionUpdate`, `CompetitionMember`, `VCompetitionMember`, `EligibleMember`, `MemberAdd`, `MemberRoleUpdate` | yes (9) |
| 3.4 | `VProp`, `PropOptionSummary`, `PropWithOptions`, `PropWithUserForecast`, `PropCreate`, `PropUpdate`, `PropOptionsUpdate`, `PropOptionLabel` | yes (8) |
| 3.5 | `VForecast`, `ForecastWithOptions`, `ForecastCreate`, `ForecastUpdate`, `ChoiceForecastSave`, `OptionProbability` | yes (6) |
| 3.6 | `ResolveRequest`, `OptionOutcome` | yes (2) |
| 3.7 | `Category` | yes (1) |
| 3.8 | `VUser`, `UserActiveUpdate`, `UserUpdate`, `AdminStats`, `UserCounts`, `ForecastCounts`, `PropCounts`, `CompetitionsStats`, `CompetitionStats`, `SuggestionCounts`, `NotificationOptOut`, `ActiveUserStats`, `PeriodCount` | yes (13) |
| 3.9 | `VSuggestedProp`, `SuggestedPropCreate`, `SuggestedPropStatusUpdate` | yes (3) |
| 3.10 | `VFeatureFlag`, `FeatureFlagCreate`, `FeatureFlagUpdate` | yes (3) |
| 3.11 | `NotificationPreferences` †, `NotificationPreferenceUpdate` | yes (2) |
| 3.12 | `CompetitionScore`, `UserScore`, `UserCategoryScore`, `UserScoreBreakdown`, `UserForecastScore`, `ScoredOption` | yes (6) |
| 3.13 | `AnnouncementSend`, `AnnouncementResult`, `ManualEmailSend`, `ManualEmailResult` | yes (4) |
| 3.14 | `Me`, `ImpersonationStart`, `AppConfig`, `UnsubscribePreview` | yes (4) |

Total 74 of 74 generated (73 valid as written, 1 † pending the quoting fix).
`go test ./cmd/...` passes unchanged with the new registrations.

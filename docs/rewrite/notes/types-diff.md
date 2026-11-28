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

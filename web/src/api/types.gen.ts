/*
 * GENERATED FILE — or it will be.
 *
 * The whole of this file is to be replaced by the output of the Go type
 * generator (`go run ./cmd/gentypes`, DESIGN.md "Frontend > Types"), and CI
 * will fail when it is stale. Until that exists it holds a hand transcription
 * of ONLY the types the scaffold needs, copied from docs/rewrite/API.md §3.
 *
 * Rules, now and after:
 *   - Do not add a type here by hand for a new page. Ask for the generator
 *     (or, until it lands, transcribe from API.md §3 here and nowhere else).
 *   - Never declare a response type anywhere else in web/src.
 *   - A timestamp is a `DateTime`, which is a real `Date`: these types
 *     describe values as components receive them, not the raw JSON. On the
 *     wire it is an RFC 3339 string (API.md §1.7); the client (./client.ts,
 *     via ./dates.ts) revives every response and `JSON.stringify` writes a
 *     `Date` back out as one. The generator must emit `DateTime`, not
 *     `string`, for datetime members.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a `Date` everywhere in the
 * frontend: see ./dates.ts for the one place the conversion happens.
 */
export type DateTime = Date;

// --- §3.1 Enums and the envelope -----------------------------------------

export type ErrorCode =
  | "UNAUTHORIZED"
  | "NOT_FOUND"
  | "VALIDATION_ERROR"
  | "DATABASE_ERROR"
  | "UNKNOWN_ERROR";

export type CompetitionRole = "admin" | "forecaster";

export interface ErrorBody {
  code: ErrorCode;
  /** Shown to the user verbatim. */
  message: string;
  /** Absent unless the endpoint says the error carries field errors. */
  fields?: { [field: string]: string[] };
}

export interface ErrorResponse {
  error: ErrorBody;
}

// --- §3.2 Small shared shapes ---------------------------------------------

export interface EnabledResponse {
  enabled: boolean;
}

// --- §3.3 Competitions ----------------------------------------------------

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

// --- §3.8 Users -----------------------------------------------------------

export interface VUser {
  id: number;
  name: string;
  email: string;
  is_admin: boolean;
  deactivated_at: DateTime | null;
  idp_user_id: string | null;
  username: string | null;
  picture_url: string | null;
  created_at: DateTime;
  updated_at: DateTime;
}

// --- §3.14 Session and shell ----------------------------------------------

export interface Me {
  user: VUser | null;
  impersonating: boolean;
}

export interface ImpersonationStart {
  user_id: number;
}

export interface AppConfig {
  environment: string;
  idp_public_url: string | null;
  mcp_url: string | null;
}

/**
 * Limits for a reader's prop suggestion, shared by the form and the server
 * action that re-checks it.
 *
 * They live here rather than in `lib/db_actions/suggested-props.ts` because
 * that file is `"use server"`, and such a module may only export async
 * functions.
 */
export const CLAIM_MIN_LENGTH = 8;
export const CLAIM_MAX_LENGTH = 500;
export const NOTES_MAX_LENGTH = 500;

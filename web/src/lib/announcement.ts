/**
 * The rules for an admin's announcement, shared by the form and the server
 * action that re-checks it.
 *
 * Pure, and outside `lib/db_actions/admin-announcement.ts`, for the same
 * reason as `lib/manual-email.ts`: a `"use server"` module may only export
 * async functions.
 */
import { BODY_MAX_LENGTH, SUBJECT_MAX_LENGTH } from "@/lib/manual-email";

export { BODY_MAX_LENGTH, SUBJECT_MAX_LENGTH };
export const BUTTON_LABEL_MAX_LENGTH = 60;
export const BUTTON_LINK_MAX_LENGTH = 2_000;

/**
 * Turns what the admin typed into the absolute URL a button points at, or
 * null if it cannot be one.
 *
 * A path is the usual case (`/props/suggest`) and is resolved against the
 * app's own address, so the same text works on staging and prod. A full URL
 * must be https: this goes out to everyone at once, and a link that does not
 * work is worse than no button.
 */
export function resolveButtonLink(
  link: string,
  baseUrl: string,
): string | null {
  // "//host" is a path to a browser but another site to a mail client.
  if (link.startsWith("/") && !link.startsWith("//")) {
    return `${baseUrl.replace(/\/+$/, "")}${link}`;
  }
  try {
    const url = new URL(link);
    return url.protocol === "https:" ? url.toString() : null;
  } catch {
    return null;
  }
}

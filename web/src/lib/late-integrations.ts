/**
 * Session replay, on its own: the one thing this module does is give
 * `lib/sentry.ts` something to `import()` so the bundler puts the replay
 * integration (about 125 KB of the SDK) in a chunk of its own instead of the
 * one every page waits for. See `loadReplay` in `lib/sentry.ts`.
 *
 * The chunk is named after this file. Keep "sentry" and "replay" out of the
 * name: ad blockers match on such words, and a chunk that fails to load makes
 * `lib/stale-bundle.ts` reload the page.
 */
export { replayIntegration } from "@sentry/react";

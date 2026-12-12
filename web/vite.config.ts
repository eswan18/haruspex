/// <reference types="vitest/config" />
import path from "node:path";
import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const dirname = path.dirname(fileURLToPath(import.meta.url));

// Everything the Go binary serves that is not the frontend. In development
// the Vite server owns the page and hands these to the API on :3000, so the
// browser still sees one origin (cookies and the cross-site rule just work).
// HARUSPEX_API_TARGET points it somewhere else (another port, a stub).
const API_TARGET = process.env.HARUSPEX_API_TARGET ?? "http://localhost:3000";
const proxied = ["/api", "/oauth", "/mcp", "/.well-known"];

// Source maps exist for one reader: Sentry, so browser stack traces are
// legible. They are written only when SENTRY_SOURCEMAPS is "1" (the main
// image build), and uploaded by a later step of the Dockerfile, not here.
// That is deliberate: this build runs the frontend's own code, some of which
// the software factory may merge unread, so the Sentry token must never be
// in this process's environment. Do not add an upload plugin back.
//
// "hidden" writes the .map files without a sourceMappingURL comment in the
// bundle: Sentry pairs them by debug ID, and the Dockerfile deletes the maps
// before the image is assembled, so a browser is never pointed at a file the
// server does not have.
const writeSourceMaps = process.env.SENTRY_SOURCEMAPS === "1";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(dirname, "./src"),
    },
  },
  server: {
    proxy: Object.fromEntries(
      proxied.map((prefix) => [prefix, { target: API_TARGET }]),
    ),
  },
  build: {
    outDir: "dist",
    sourcemap: writeSourceMaps ? "hidden" : false,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            // The libraries the first page needs (React, the router, TanStack
            // Query, Radix, the Sentry core) in a chunk of their own. It is
            // most of what a first visit downloads and changes only when a
            // dependency does, so a deploy of the app's own code leaves it
            // cached and returning readers fetch just the small entry chunk.
            // "$initial" keeps it to what the entry imports statically:
            // libraries only lazy pages use (the calendar, markdown, zod)
            // stay in those pages' chunks.
            {
              name: "vendor",
              test: /[\\/]node_modules[\\/]/,
              tags: ["$initial"],
            },
          ],
        },
      },
    },
  },
  test: {
    name: "web",
    environment: "jsdom",
    // Each test file still gets its own fresh environment (isolation is on),
    // but in a thread, which starts faster than a process: about 20% off the
    // suite. Sharing one environment across files was faster still and broke
    // tests that leak state into each other; that trade is not worth making.
    pool: "threads",
    globals: true,
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
    // Well above the 5 s findBy/waitFor timeout set in src/test/setup.ts, so
    // a query that fails late in a long test is reported as that query, and
    // a slow but correct test on a busy machine is not cut off (the slowest
    // take ~1 s at default parallelism).
    testTimeout: 20_000,
    css: false,
    // jsdom's own origin; the client resolves `/api/v1/...` against it and
    // the MSW handlers match on the path alone.
    environmentOptions: { jsdom: { url: "http://localhost:5173/" } },
  },
});

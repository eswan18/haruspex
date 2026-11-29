/// <reference types="vitest/config" />
import path from "node:path";
import { fileURLToPath } from "node:url";

import { sentryVitePlugin } from "@sentry/vite-plugin";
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
// legible. They are built and uploaded only when SENTRY_AUTH_TOKEN is set (the
// main image build; see the Dockerfile's `web` stage). Without a token (a
// local `npm run build`, CI, a preview image) no maps are emitted and the
// plugin is not loaded at all, so nothing here can reach the network.
//
// "hidden" writes the .map files without a sourceMappingURL comment in the
// bundle: Sentry pairs them by the debug IDs the plugin injects, and the maps
// themselves are deleted once uploaded, so a browser is never pointed at a
// file the server does not have. The Dockerfile deletes any stray .map again
// as a backstop; the application's source must not be served.
const sentryAuthToken = process.env.SENTRY_AUTH_TOKEN || undefined;
const uploadSourceMaps = sentryAuthToken !== undefined;

const sentry = uploadSourceMaps
  ? sentryVitePlugin({
      org: process.env.SENTRY_ORG || undefined,
      project: process.env.SENTRY_PROJECT || undefined,
      authToken: sentryAuthToken,
      // The same name the browser client reports (src/lib/sentry.ts reads
      // VITE_SENTRY_RELEASE) and the Go server's main.release: the short SHA.
      release: {
        name:
          process.env.VITE_SENTRY_RELEASE ||
          process.env.SENTRY_RELEASE ||
          undefined,
      },
      sourcemaps: { filesToDeleteAfterUpload: ["./dist/**/*.map"] },
      silent: !process.env.SENTRY_VERBOSE,
      telemetry: false,
    })
  : [];

export default defineConfig({
  // Sentry's plugin goes last, as its documentation asks.
  plugins: [react(), tailwindcss(), sentry],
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
    sourcemap: uploadSourceMaps ? "hidden" : false,
  },
  test: {
    name: "web",
    environment: "jsdom",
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

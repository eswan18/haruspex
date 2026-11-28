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
    sourcemap: true,
  },
  test: {
    name: "web",
    environment: "jsdom",
    globals: true,
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
    css: false,
    // jsdom's own origin; the client resolves `/api/v1/...` against it and
    // the MSW handlers match on the path alone.
    environmentOptions: { jsdom: { url: "http://localhost:5173/" } },
  },
});

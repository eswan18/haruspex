import { defineConfig } from "vitest/config";

// `npm run test:guard`: the factory's rules (tests/guard), the Kubernetes
// manifests (k8s/) and the migration runner (db/). None needs Docker. The
// smoke suite is Playwright's (`npm run test:e2e`); web/ has its own config.
export default defineConfig({
  test: {
    include: [
      "tests/guard/**/*.test.ts",
      "k8s/**/*.test.ts",
      "db/**/*.test.ts",
    ],
    environment: "node",
  },
});

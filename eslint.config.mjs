import globals from "globals";
import tseslint from "typescript-eslint";

// The tools package's TypeScript: db/, e2e/, .github/guard, tests/guard, k8s/
// and the configs, under typescript-eslint's recommended set. That is what the
// root linted with before (eslint-config-next/typescript, less the Next
// rules). web/ lints itself, with ESLint's own recommended set on top.
export default tseslint.config(
  {
    ignores: [
      "node_modules/**",
      // The compiled migration runner: a generated bundle.
      "dist/**",
      "test-results/**",
      "playwright-report/**",
      // Migrations are never edited once applied, so they stay as written.
      "db/migrations/**",
      "db/testing/000000000000_create-initial-schema.ts",
      // Git worktrees: full second checkouts of this repo, node_modules and
      // all. Without this every file inside one is linted twice over.
      ".claude/worktrees/**",
      "web/**",
      "api/**",
    ],
  },
  ...tseslint.configs.recommended,
  {
    languageOptions: { globals: { ...globals.node } },
  },
  {
    // Allow "any" in tests and test helpers.
    files: ["**/*.test.ts", "db/testing/**/*.ts"],
    rules: {
      "@typescript-eslint/no-explicit-any": "off",
    },
  },
);

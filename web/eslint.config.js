import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

// The root config is `eslint-config-next` (typescript + core-web-vitals).
// This is the same set without the Next rules: ESLint's and
// typescript-eslint's recommended sets and the React hooks rules.
export default tseslint.config(
  { ignores: ["dist/**", "coverage/**", "node_modules/**"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  reactHooks.configs.flat.recommended,
  {
    languageOptions: {
      globals: { ...globals.browser },
    },
  },
  {
    files: ["*.config.{js,ts}"],
    languageOptions: { globals: { ...globals.node } },
  },
  {
    // As at the root: allow "any" in test files.
    files: ["**/*.test.ts", "**/*.test.tsx", "src/test/**", "src/mocks/**"],
    rules: {
      "@typescript-eslint/no-explicit-any": "off",
    },
  },
);

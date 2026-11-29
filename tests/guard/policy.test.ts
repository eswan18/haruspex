import { existsSync, readdirSync, statSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  LIMITS,
  classifyAuthor,
  evaluate,
  packageJsonViolations,
  type ChangedFile,
} from "../../.github/guard/policy";

const HUMAN = { login: "eswan18", type: "User" };
const FACTORY = { login: "haruspex-factory[bot]", type: "Bot" };
const DEPENDABOT = { login: "dependabot[bot]", type: "Bot" };

function file(filename: string, extra: Partial<ChangedFile> = {}): ChangedFile {
  return { filename, status: "modified", additions: 1, deletions: 1, ...extra };
}

function verdict(author: typeof HUMAN, files: ChangedFile[]) {
  return evaluate({ author, files });
}

const blocked = (path: string, extra: Partial<ChangedFile> = {}) =>
  verdict(FACTORY, [file(path, extra)]).violations;

/**
 * The places policy.ts lets a bot edit. ALLOWED_AREAS is not exported, so
 * this is a copy; the tests below check it against both the rules and the
 * tree, so the copy cannot drift without a failure.
 */
const ALLOWED_DIRS = [
  "web/src/",
  "api/internal/rules/",
  "api/internal/ops/",
  "api/internal/store/",
  "api/internal/api/",
  "api/internal/notify/",
];

describe("classifyAuthor", () => {
  it("treats a user account as human", () => {
    expect(classifyAuthor(HUMAN)).toBe("human");
  });

  it("treats Dependabot as the bump bot", () => {
    expect(classifyAuthor(DEPENDABOT)).toBe("bump-bot");
  });

  it("treats any other bot account as an agent", () => {
    expect(classifyAuthor(FACTORY)).toBe("agent");
    expect(classifyAuthor({ login: "whatever[bot]", type: "Bot" })).toBe("agent");
  });

  it("does not trust the login alone", () => {
    // A user could register a name that merely looks like a bot's, and a bot
    // could not register one that looks like a user's; the account type decides.
    expect(classifyAuthor({ login: "dependabot[bot]", type: "User" })).toBe("human");
    expect(classifyAuthor({ login: "eswan18", type: "Bot" })).toBe("agent");
  });

  // Only "User" is known to be a person; any other type, including ones
  // GitHub may add later, gets a bot's rules.
  it.each(["Organization", "Mannequin", "", "user", "USER"])(
    "treats the account type %j as not a person",
    (type) => {
      expect(classifyAuthor({ login: "ghost", type })).toBe("agent");
      expect(classifyAuthor({ login: "dependabot[bot]", type })).toBe("bump-bot");
    },
  );

  it("gives a person's PR a bot's rules when a contributor's type is unknown", () => {
    const result = evaluate({
      author: HUMAN,
      contributors: [HUMAN, { login: "someone", type: "Organization" }],
      files: [file("Dockerfile")],
    });
    expect(result.kind).toBe("agent");
    expect(result.violations).toHaveLength(1);
  });
});

describe("evaluate: human PRs", () => {
  it("passes whatever the diff touches", () => {
    const result = verdict(HUMAN, [
      file(".github/workflows/pr-checks.yml"),
      file("api/internal/auth/oauth.go"),
      file("api/go.mod"),
      file("migrations/1_x.ts", { additions: 5000 }),
    ]);
    expect(result).toEqual({ kind: "human", violations: [] });
  });
});

describe("evaluate: agent PRs, source files", () => {
  it.each([
    "web/src/app.tsx",
    "web/src/main.tsx",
    "web/src/globals.css",
    "web/src/components/ui/button.tsx",
    "web/src/pages/admin/users/user-page.tsx",
    "web/src/api/client.ts",
    "web/src/api/types.gen.ts",
    "web/src/api/hooks/props.ts",
    "web/src/hooks/use-toast.ts",
    "web/src/lib/notifications/types.ts",
    "web/src/vite-env.d.ts",
    "api/internal/rules/scoring.go",
    "api/internal/rules/doc.go",
    "api/internal/ops/props.go",
    "api/internal/ops/newpkg/thing.go",
    "api/internal/store/props.go",
    "api/internal/api/props.go",
    "api/internal/notify/publish.go",
    "api/internal/notify/memstore.go",
  ])("allows %s", (path) => {
    expect(blocked(path)).toEqual([]);
  });
});

describe("evaluate: agent PRs, outside the allowed places", () => {
  it.each([
    ".github/workflows/pr-checks.yml",
    ".github/guard/policy.ts",
    ".github/guard/sensitive.ts",
    ".github/CODEOWNERS",
    "tests/guard/policy.test.ts",
    "tests/helpers/db.ts",
    "e2e/smoke.e2e.ts",
    "migrations/1731802396765_create-table.ts",
    "k8s/haruspex-staging/deployment.yaml",
    "Dockerfile",
    ".dockerignore",
    "cloudbuild.yaml",
    "scripts/build-migration-runner.ts",
    "CLAUDE.md",
    "AGENTS.md",
    "docs/rewrite/DECISIONS.md",
    ".env.prod",
    "vitest.config.ts",
    // The frontend's own configuration and the files around its source.
    "web/vite.config.ts",
    "web/tsconfig.json",
    "web/eslint.config.js",
    "web/index.html",
    "web/.gitignore",
    "web/public/favicon.ico",
    "web/dist/assets/index.js",
    "web/app.tsx",
    // The Go module's files outside the allowed packages.
    "api/x.go",
    "api/internal/x.go",
    "api/go.work",
  ])("blocks %s", (path) => {
    const violations = blocked(path);
    expect(violations).toHaveLength(1);
    expect(violations[0]).toContain(path);
  });

  // Decision 54: sign-in, the database and its row-level security, request
  // plumbing, the MCP gate, configuration, the schema check, the static file
  // server, the test database and every command.
  it.each([
    "api/internal/auth/oauth.go",
    "api/internal/auth/new.go",
    "api/internal/db/db.go",
    "api/internal/httpx/middleware.go",
    "api/internal/mcp/handler.go",
    "api/internal/config/config.go",
    "api/internal/schema/schema.go",
    "api/internal/schema/manifestgen/main.go",
    "api/internal/web/web.go",
    "api/internal/testdb/factories.go",
    "api/internal/testdb/schema.sql",
    "api/internal/deps/deps.go",
    "api/cmd/haruspex/main.go",
    "api/cmd/haruspex/routes.go",
    "api/cmd/gentypes/gen.go",
    "api/cmd/genmanifest/main.go",
    "api/cmd/newtool/main.go",
  ])("blocks the forbidden Go file %s", (path) => {
    expect(blocked(path)).toHaveLength(1);
    expect(blocked(path, { status: "added" })).toHaveLength(1);
  });

  it.each([
    // Prefixes must end at a directory boundary.
    "web/srcx/app.tsx",
    "web/src2/app.tsx",
    "api/internal/rulesx/a.go",
    "api/internal/opsy/a.go",
    "api/internal/apikeys/a.go",
    "api/internal/notifyx/a.go",
  ])("does not mistake %s for an allowed place", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });
});

describe("evaluate: odd paths", () => {
  it.each([
    "web/src/../../.github/workflows/x.yml",
    "web/src/../src/app.tsx",
    "api/internal/ops/../auth/oauth.go",
    "api/internal/rules/../../cmd/haruspex/main.go",
    "/web/src/app.tsx",
    "WEB/src/app.tsx",
    "web/SRC/app.tsx",
    "Web/src/app.tsx",
    "API/internal/ops/props.go",
    "web",
    "web/src",
    "web/src/",
    "api/internal/rules",
    "api/internal/rules/",
    "web//src/app.tsx",
    "web/src//app.tsx",
    "web/src/./app.tsx",
    "",
  ])("blocks %j", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });

  it("names an empty path in the message", () => {
    expect(blocked("")[0]).toContain("(empty path)");
  });

  it("reports every blocked file, not only the first", () => {
    const { violations } = verdict(FACTORY, [
      file("web/src/app.tsx"),
      file("Dockerfile"),
      file("api/internal/auth/oauth.go"),
      file("web/src/test/setup.ts"),
    ]);
    expect(violations).toHaveLength(3);
  });
});

describe("evaluate: dotfiles, underscores and files that are not source", () => {
  it.each([
    // Instructions a later agent run would load.
    "web/src/CLAUDE.md",
    "web/src/AGENTS.md",
    "api/internal/ops/CLAUDE.md",
    "api/internal/rules/AGENTS.md",
    "web/src/.claude/settings.json",
    "api/internal/ops/.cursorrules",
    // Tooling config that changes how the code is built, linted or tested.
    "web/src/.eslintrc.ts",
    "web/src/.prettierrc.ts",
    "web/src/package.json",
    "web/src/tsconfig.json",
    "web/src/.env",
    "web/src/.hidden/page.tsx",
    "web/src/lib/.x.ts",
    "api/internal/ops/.x.go",
    "api/internal/rules/go.mod",
    "api/internal/ops/go.work",
    // Go skips files and directories whose names start with "." or "_".
    "api/internal/rules/_x.go",
    "api/internal/ops/_tools/x.go",
    "web/src/_x.ts",
    "web/src/lib/_draft/x.ts",
    // File types these places are not written in.
    "web/src/x.js",
    "web/src/x.mjs",
    "web/src/x.cjs",
    "web/src/x.jsx",
    "web/src/x.json",
    "web/src/x.svg",
    "web/src/x.html",
    "web/src/x.md",
    "web/src/x.scss",
    "web/src/x.TS",
    "web/src/x.ts.bak",
    "web/src/blob",
    "web/src/x.go",
    "api/internal/rules/x.ts",
    "api/internal/ops/x.css",
    "api/internal/rules/x.GO",
    "api/internal/rules/x.s",
    "api/internal/rules/x.c",
    "api/internal/rules/x.h",
    "api/internal/rules/x.syso",
    "api/internal/rules/x.sql",
    "api/internal/store/queries.sql",
    "api/internal/notify/template.html",
  ])("blocks %s", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });
});

describe("evaluate: vendored and installed code inside the source tree", () => {
  it.each([
    "web/src/node_modules/react/index.ts",
    "web/src/lib/node_modules/zod/index.ts",
    "web/src/mocks/node_modules/msw/index.ts",
    "api/internal/ops/vendor/github.com/x/y/y.go",
    "api/internal/rules/vendor/strings/strings.go",
    "web/src/lib/vendor/x.ts",
  ])("rejects %s", (path) => {
    expect(blocked(path, { status: "added" })).toHaveLength(1);
  });
});

describe("evaluate: tool configuration inside the allowed places", () => {
  it.each([
    "web/src/vite.config.ts",
    "web/src/vitest.config.ts",
    "web/src/lib/eslint.config.ts",
    "web/src/tailwind.config.ts",
    "web/src/postcss.config.ts",
    "web/src/vitest.workspace.ts",
    "web/src/vitest.setup.ts",
    "api/internal/ops/x.config.go",
  ])("blocks %s", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });

  it.each([
    "web/src/lib/config.ts",
    "web/src/lib/setup.ts",
    "web/src/pages/config/page.tsx",
    "api/internal/ops/config.go",
    "api/internal/ops/setup.go",
  ])("still allows ordinary source named like %s", (path) => {
    expect(blocked(path)).toEqual([]);
  });
});

describe("evaluate: tests and what they are built on", () => {
  it.each([
    // Go tests, the files they read and the helper package they share.
    "api/internal/rules/scoring_test.go",
    "api/internal/rules/helpers_test.go",
    "api/internal/ops/props_matrix_test.go",
    "api/internal/api/props_test.go",
    "api/internal/notify/events_test.go",
    "api/internal/notify/testdata/announcement.json",
    "api/internal/notify/testdata/helper.go",
    "api/internal/rules/testdata/cases.go",
    "api/internal/ops/opstest/opstest.go",
    "api/internal/ops/opstest/sub/x.go",
    // Frontend tests and the setup every one of them runs.
    "web/src/test/setup.ts",
    "web/src/test/render.tsx",
    "web/src/test/new-helper.ts",
    "web/src/api/client.test.ts",
    "web/src/lib/x.spec.tsx",
    "web/src/api/hooks/feature-flags.test.tsx",
    "web/src/components/__tests__/x.tsx",
    "web/src/lib/__mocks__/client.ts",
    "web/src/lib/__fixtures__/data.ts",
    "web/src/components/mocks/x.ts",
    "web/src/components/fixtures/x.ts",
    "web/src/lib/testing/x.ts",
    "web/src/lib/test-utils/render.tsx",
    "web/src/lib/testdata/x.ts",
    "web/src/lib/x.mock.ts",
    "web/src/lib/x.mocks.ts",
    "web/src/lib/x.fixture.ts",
    "web/src/lib/x.fixtures.ts",
    "web/src/lib/fixtures.ts",
    "web/src/lib/fixture.ts",
    "web/src/lib/mocks.ts",
    "web/src/lib/mock.ts",
    "web/src/lib/test-utils.ts",
    // The checked stand-in server's own tests are still tests.
    "web/src/mocks/handlers.test.ts",
    "web/src/mocks/sub/x.spec.tsx",
  ])("blocks %s", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });

  it.each(["added", "removed", "modified", "renamed", "copied", "changed"])(
    "blocks a test whatever the change (%s)",
    (status) => {
      expect(blocked("api/internal/rules/scoring_test.go", { status })).toHaveLength(1);
      expect(blocked("web/src/api/client.test.ts", { status })).toHaveLength(1);
    },
  );

  it.each([
    "web/src/lib/latest-results.ts",
    "web/src/components/testimonial.tsx",
    "web/src/lib/mockingbird.ts",
    "web/src/pages/contest/page.tsx",
    "web/src/lib/attest.ts",
    "api/internal/rules/latest.go",
    "api/internal/ops/contest.go",
    // Go treats only a lower-case _test.go suffix as a test.
    "api/internal/ops/props_Test.go",
  ])("does not mistake %s for one", (path) => {
    expect(blocked(path)).toEqual([]);
  });
});

describe("evaluate: the checked stand-in server (web/src/mocks)", () => {
  it.each([
    "web/src/mocks/handlers.ts",
    "web/src/mocks/fixtures.ts",
    "web/src/mocks/builders.ts",
    "web/src/mocks/props.ts",
    "web/src/mocks/new-endpoint.ts",
  ])("lets the agent edit %s", (path) => {
    expect(blocked(path)).toEqual([]);
    expect(blocked(path, { status: "added" })).toEqual([]);
  });

  it.each([
    "web/src/mocks/.x.ts",
    "web/src/mocks/x.config.ts",
    "web/src/mocks/x.json",
    "web/src/mocks/../test/setup.ts",
  ])("still blocks %s", (path) => {
    expect(blocked(path)).toHaveLength(1);
  });
});

describe("evaluate: renames are judged by both names", () => {
  it.each([
    ["api/internal/rules/scoring_old.go", "api/internal/rules/scoring_test.go"],
    ["web/src/lib/x.ts", "web/src/lib/x.test.ts"],
    ["web/src/lib/x.ts", "web/src/test/setup.ts"],
    ["api/internal/ops/oauth.go", "api/internal/auth/oauth.go"],
    ["web/src/lib/x.ts", ".github/guard/policy.ts"],
    [".github/guard/policy.ts", "web/src/lib/x.ts"],
    ["api/internal/auth/x.go", "api/internal/ops/x.go"],
  ])("blocks %s renamed from %s", (to, from) => {
    const violations = blocked(to, { status: "renamed", previous_filename: from });
    expect(violations).toHaveLength(1);
    const outside = [to, from].find(
      (path) => blocked(path).length > 0,
    );
    expect(violations[0]).toContain(outside);
  });

  it("allows a rename between two source files", () => {
    expect(
      blocked("api/internal/rules/score.go", {
        status: "renamed",
        previous_filename: "api/internal/rules/scoring.go",
      }),
    ).toEqual([]);
  });

  it("checks a copy's source too", () => {
    expect(
      blocked("web/src/lib/x.ts", {
        status: "copied",
        previous_filename: "web/src/test/setup.ts",
      }),
    ).toHaveLength(1);
  });
});

describe("evaluate: size cap", () => {
  it("allows a diff exactly at the line limit", () => {
    expect(blocked("web/src/app.tsx", { additions: LIMITS.maxLines, deletions: 0 })).toEqual([]);
  });

  it("blocks a diff one line over, counting additions and deletions", () => {
    const { violations } = verdict(FACTORY, [
      file("web/src/a.tsx", { additions: LIMITS.maxLines - 10, deletions: 0 }),
      file("api/internal/ops/b.go", { additions: 5, deletions: 6 }),
    ]);
    expect(violations).toHaveLength(1);
    expect(violations[0]).toMatch(/lines/);
  });

  it("allows exactly the file limit and blocks one more", () => {
    const files = (n: number) =>
      Array.from({ length: n }, (_, i) => file(`web/src/f${i}.tsx`));
    expect(verdict(FACTORY, files(LIMITS.maxFiles)).violations).toEqual([]);
    const { violations } = verdict(FACTORY, files(LIMITS.maxFiles + 1));
    expect(violations).toHaveLength(1);
    expect(violations[0]).toMatch(/files/);
  });

  it("does not count any of the three lockfiles on a bump PR", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [
        file("package-lock.json", { additions: 9000, deletions: 9000 }),
        file("web/package-lock.json", { additions: 9000, deletions: 9000 }),
        file("api/go.sum", { additions: 9000, deletions: 9000 }),
        file("package.json"),
        file("web/package.json"),
        file("api/go.mod"),
      ],
      packageJsons: {
        "package.json": { base: "{}", head: "{}" },
        "web/package.json": { base: "{}", head: "{}" },
      },
    });
    expect(violations).toEqual([]);
  });

  it("counts go.mod and package.json, which are not lockfiles", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [
        file("api/go.mod", { additions: LIMITS.maxLines, deletions: 0 }),
        file("package.json", { additions: 1, deletions: 0 }),
      ],
      packageJsons: { "package.json": { base: "{}", head: "{}" } },
    });
    expect(violations).toHaveLength(1);
    expect(violations[0]).toMatch(/lines/);
  });

  it("fails when the file list is not known to be complete", () => {
    const { violations } = evaluate({
      author: FACTORY,
      files: [file("web/src/app.tsx")],
      truncated: true,
    });
    expect(violations).toHaveLength(1);
    expect(violations[0]).toMatch(/complete/);
  });
});

describe("evaluate: bump-bot PRs", () => {
  const pkg = (scripts: Record<string, string>, deps: Record<string, string>) =>
    JSON.stringify({ name: "haruspex", scripts, dependencies: deps });
  const bump = {
    base: pkg({ test: "vitest run" }, { zod: "3.0.0" }),
    head: pkg({ test: "vitest run" }, { zod: "4.0.0" }),
  };
  const sabotage = {
    base: pkg({ test: "vitest run" }, { zod: "3.0.0" }),
    head: pkg({ test: "true" }, { zod: "4.0.0" }),
  };

  it("allows every manifest and source fixes together", () => {
    const { kind, violations } = evaluate({
      author: DEPENDABOT,
      files: [
        file("package.json"),
        file("package-lock.json"),
        file("web/package.json"),
        file("web/package-lock.json"),
        file("api/go.mod"),
        file("api/go.sum"),
        file("web/src/lib/uses-the-dep.ts"),
        file("api/internal/ops/uses-the-dep.go"),
      ],
      packageJsons: { "package.json": bump, "web/package.json": bump },
    });
    expect(kind).toBe("bump-bot");
    expect(violations).toEqual([]);
  });

  it("still blocks tests, CI and the forbidden packages", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [
        file("web/src/lib/x.test.ts"),
        file("api/internal/rules/scoring_test.go"),
        file(".github/workflows/pr-checks.yml"),
        file("api/internal/auth/oauth.go"),
      ],
    });
    expect(violations).toHaveLength(4);
  });

  it.each([
    "web/src/package.json",
    "api/internal/ops/go.mod",
    "tests/package.json",
    "api/package.json",
    "web/go.mod",
  ])("does not treat %s as a manifest", (path) => {
    expect(evaluate({ author: DEPENDABOT, files: [file(path)] }).violations).toHaveLength(1);
  });

  it.each(["package.json", "web/package.json"])(
    "blocks a %s change outside the dependency sections",
    (path) => {
      const { violations } = evaluate({
        author: DEPENDABOT,
        files: [file(path)],
        packageJsons: { [path]: sabotage },
      });
      expect(violations).toHaveLength(1);
      expect(violations[0]).toContain(path);
      expect(violations[0]).toContain("scripts");
    },
  );

  it.each(["package.json", "web/package.json"])(
    "fails closed when %s changed but its contents were not supplied",
    (path) => {
      const { violations } = evaluate({ author: DEPENDABOT, files: [file(path)] });
      expect(violations).toHaveLength(1);
      expect(violations[0]).toContain(path);
    },
  );

  it("does not accept one package.json's contents for the other", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [file("web/package.json")],
      packageJsons: { "package.json": bump },
    });
    expect(violations).toHaveLength(1);
    expect(violations[0]).toContain("web/package.json");
  });

  it("checks both package.json files independently", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [file("package.json"), file("web/package.json")],
      packageJsons: { "package.json": bump, "web/package.json": sabotage },
    });
    expect(violations).toEqual([
      'web/package.json: "scripts" changed; a bot may only change dependency sections',
    ]);
  });

  it("checks a package.json that is renamed away", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [
        file("web/src/lib/x.ts", { status: "renamed", previous_filename: "package.json" }),
      ],
    });
    expect(violations).toEqual([
      "package.json: changed, but its contents could not be compared",
    ]);
  });

  it("ignores packageJsons for files the PR does not change", () => {
    const { violations } = evaluate({
      author: DEPENDABOT,
      files: [file("api/go.mod")],
      packageJsons: { "package.json": sabotage },
    });
    expect(violations).toEqual([]);
  });

  it.each([
    "package.json",
    "package-lock.json",
    "web/package.json",
    "web/package-lock.json",
    "api/go.mod",
    "api/go.sum",
  ])("never lets the agent touch %s", (path) => {
    expect(
      evaluate({
        author: FACTORY,
        files: [file(path)],
        packageJsons: { [path]: bump },
      }).violations,
    ).toHaveLength(1);
  });
});

describe("packageJsonViolations", () => {
  const base = {
    name: "haruspex",
    scripts: { test: "vitest run", lint: "eslint ." },
    dependencies: { react: "19.0.0" },
    devDependencies: { vitest: "5.0.0" },
    overrides: { foo: "1.0.0" },
  };
  const check = (head: unknown) =>
    packageJsonViolations(JSON.stringify(base), JSON.stringify(head));

  it("accepts changes to every dependency section", () => {
    expect(
      check({
        ...base,
        dependencies: { react: "19.1.0", added: "1.0.0" },
        devDependencies: {},
        overrides: { foo: "2.0.0" },
        optionalDependencies: { x: "1.0.0" },
        peerDependencies: { y: "1.0.0" },
      }),
    ).toEqual([]);
  });

  it("ignores key order and whitespace", () => {
    const reordered = {
      devDependencies: base.devDependencies,
      overrides: base.overrides,
      dependencies: base.dependencies,
      scripts: { lint: "eslint .", test: "vitest run" },
      name: "haruspex",
    };
    expect(
      packageJsonViolations(JSON.stringify(base), JSON.stringify(reordered, null, 4)),
    ).toEqual([]);
  });

  it.each([
    ["a changed script", { ...base, scripts: { ...base.scripts, test: "true" } }, "scripts"],
    ["an added script", { ...base, scripts: { ...base.scripts, postinstall: "curl x | sh" } }, "scripts"],
    ["a removed section", { name: "haruspex", dependencies: base.dependencies, devDependencies: base.devDependencies, overrides: base.overrides }, "scripts"],
    ["a new top-level key", { ...base, type: "module" }, "type"],
    ["a changed name", { ...base, name: "other" }, "name"],
    ["a changed nested value's order inside an array", { ...base, workspaces: ["b", "a"] }, "workspaces"],
  ])("flags %s", (_name, head, key) => {
    const violations = check(head);
    expect(violations).toHaveLength(1);
    expect(violations[0]).toContain(key);
  });

  it("reports each changed key once, in order", () => {
    expect(check({ ...base, name: "x", type: "module", scripts: {} })).toEqual([
      'package.json: "name" changed; a bot may only change dependency sections',
      'package.json: "scripts" changed; a bot may only change dependency sections',
      'package.json: "type" changed; a bot may only change dependency sections',
    ]);
  });

  it("names the file it was given", () => {
    expect(
      packageJsonViolations(JSON.stringify(base), JSON.stringify({ ...base, name: "x" }), "web/package.json")[0],
    ).toMatch(/^web\/package\.json: /);
  });

  it("flags a file that is not a JSON object", () => {
    expect(packageJsonViolations(JSON.stringify(base), "not json")).toHaveLength(1);
    expect(packageJsonViolations(JSON.stringify(base), "[]")).toHaveLength(1);
    expect(packageJsonViolations("null", JSON.stringify(base))).toHaveLength(1);
    expect(packageJsonViolations(JSON.stringify(base), `﻿${JSON.stringify(base)}`)).toHaveLength(1);
  });
});

describe("evaluate: bots working on someone else's PR", () => {
  const WEB_FLOW = { login: "web-flow", type: "User" };

  it("applies bot rules when a bot contributed to a person's PR", () => {
    const result = evaluate({
      author: HUMAN,
      contributors: [HUMAN, WEB_FLOW, FACTORY],
      files: [file("web/src/app.tsx"), file("web/src/api/client.test.ts")],
    });
    expect(result.kind).toBe("agent");
    expect(result.violations).toHaveLength(1);
  });

  it("still passes a person's PR when every contributor is a person", () => {
    const result = evaluate({
      author: HUMAN,
      contributors: [HUMAN, WEB_FLOW],
      files: [file(".github/workflows/pr-checks.yml")],
    });
    expect(result).toEqual({ kind: "human", violations: [] });
  });

  it("passes a person's PR with no contributors listed", () => {
    expect(evaluate({ author: HUMAN, contributors: [], files: [file("Dockerfile")] }).kind).toBe(
      "human",
    );
  });

  it("applies bot rules when a contributor could not be identified", () => {
    const result = evaluate({
      author: HUMAN,
      contributors: [HUMAN, null],
      files: [file("Dockerfile")],
    });
    expect(result.kind).toBe("agent");
    expect(result.violations).toHaveLength(1);
  });

  it("does not give a person's PR the bump bot's manifest allowance", () => {
    const result = evaluate({
      author: HUMAN,
      contributors: [HUMAN, DEPENDABOT],
      files: [file("package.json"), file("api/go.mod")],
      packageJsons: { "package.json": { base: "{}", head: "{}" } },
    });
    expect(result.kind).toBe("agent");
    expect(result.violations).toHaveLength(2);
  });

  it("keeps bump rules when an agent pushes a fix to a Dependabot PR", () => {
    const result = evaluate({
      author: DEPENDABOT,
      contributors: [DEPENDABOT, FACTORY],
      files: [file("web/package.json"), file("web/src/lib/call-site.ts")],
      packageJsons: { "web/package.json": { base: "{}", head: "{}" } },
    });
    expect(result).toEqual({ kind: "bump-bot", violations: [] });
  });
});

describe("evaluate: an agent allowed to add tests", () => {
  const added = (filename: string) => file(filename, { status: "added", deletions: 0 });
  const allowed = (files: ChangedFile[], author = FACTORY) =>
    evaluate({ author, files, allowNewTests: true }).violations;

  it.each([
    "api/internal/rules/scoring_extra_test.go",
    "api/internal/ops/props_extra_test.go",
    "api/internal/ops/newpkg/x_test.go",
    "api/internal/store/props_test.go",
    "api/internal/api/props_extra_test.go",
    "api/internal/notify/x_test.go",
    "web/src/lib/x.test.ts",
    "web/src/components/x.test.tsx",
    "web/src/pages/x.spec.ts",
    "web/src/pages/x.spec.tsx",
    // A test of the stand-in server, beside it.
    "web/src/mocks/handlers-extra.test.ts",
  ])("accepts the new test file %s", (path) => {
    expect(allowed([file("web/src/lib/x.ts"), added(path)])).toEqual([]);
  });

  it.each(["modified", "removed", "renamed", "copied", "changed"])(
    "rejects a test file whose status is %s",
    (status) => {
      expect(allowed([file("api/internal/rules/scoring_test.go", { status })])).toHaveLength(1);
      expect(allowed([file("web/src/api/client.test.ts", { status })])).toHaveLength(1);
    },
  );

  it("rejects renaming an existing test, whatever the new name", () => {
    expect(
      allowed([
        file("api/internal/rules/new_test.go", {
          status: "renamed",
          previous_filename: "api/internal/rules/scoring_test.go",
        }),
      ]),
    ).toHaveLength(2);
    // Even if a rename were reported as an addition.
    expect(
      allowed([
        file("web/src/lib/new.test.ts", {
          status: "added",
          previous_filename: "web/src/lib/old.ts",
        }),
      ]),
    ).toHaveLength(1);
  });

  it.each([
    // Test data, helpers and setup that other tests are built on.
    "api/internal/rules/testdata/x_test.go",
    "api/internal/rules/testdata/cases.json",
    "api/internal/ops/opstest/x_test.go",
    "api/internal/ops/opstest/helpers.go",
    "web/src/test/x.test.ts",
    "web/src/test/helpers.ts",
    "web/src/lib/__tests__/x.ts",
    "web/src/lib/__tests__/x.test.ts",
    "web/src/lib/mocks/x.test.ts",
    "web/src/lib/fixtures.ts",
    "web/src/lib/x.mock.ts",
    "web/src/lib/test-utils.ts",
    // Tests where the agent may not write at all.
    "api/internal/auth/x_test.go",
    "api/internal/db/x_test.go",
    "api/internal/mcp/x_test.go",
    "api/cmd/haruspex/x_test.go",
    "tests/guard/new.test.ts",
    "e2e/new.e2e.ts",
    ".github/guard/x.test.ts",
    "web/src/../../tests/a.test.ts",
    // Names the toolchains would skip or not treat as a test.
    "web/src/node_modules/x/a.test.ts",
    "api/internal/ops/vendor/x/a_test.go",
    "api/internal/rules/_x_test.go",
    "api/internal/rules/.x_test.go",
    "web/src/.hidden/a.test.ts",
    "web/src/a.test.js",
    "web/src/a.test.css",
    "web/src/a.test.ts.sh",
    "api/internal/rules/x_test.go.txt",
    "web/vitest.config.ts",
    "web/src/vitest.setup.ts",
  ])("still rejects the new file %s", (path) => {
    expect(allowed([added(path)])).toHaveLength(1);
  });

  it("changes nothing without the flag", () => {
    expect(
      evaluate({ author: FACTORY, files: [added("web/src/lib/a.test.ts")] }).violations,
    ).toHaveLength(1);
    expect(
      evaluate({
        author: FACTORY,
        files: [added("api/internal/rules/a_test.go")],
        allowNewTests: false,
      }).violations,
    ).toHaveLength(1);
  });

  it("does not extend to a dependency bump", () => {
    expect(allowed([added("web/src/lib/a.test.ts")], DEPENDABOT)).toHaveLength(1);
    expect(allowed([added("api/internal/ops/a_test.go")], DEPENDABOT)).toHaveLength(1);
  });

  it("counts new tests toward the size cap", () => {
    const violations = allowed([
      file("api/internal/rules/a_test.go", {
        status: "added",
        additions: LIMITS.maxLines + 1,
        deletions: 0,
      }),
    ]);
    expect(violations).toHaveLength(1);
    expect(violations[0]).toMatch(/lines/);
  });
});

describe("the allowed places and the tree", () => {
  const goPackages = (root: string): string[] => {
    const out: string[] = [];
    const walk = (dir: string) => {
      const entries = readdirSync(dir);
      if (entries.some((name) => name.endsWith(".go"))) out.push(`${dir}/`);
      for (const name of entries) {
        if (statSync(`${dir}/${name}`).isDirectory()) walk(`${dir}/${name}`);
      }
    };
    walk(root);
    return out;
  };

  // A renamed directory would otherwise leave an entry allowing nothing.
  it.each(ALLOWED_DIRS)("%s exists and a source file in it is allowed", (dir) => {
    expect(existsSync(dir)).toBe(true);
    const name = dir.startsWith("web/") ? "x.ts" : "x.go";
    expect(blocked(`${dir}${name}`)).toEqual([]);
  });

  it("allows exactly the Go packages decision 54 names, and none other on disk", () => {
    const allowedGo = ALLOWED_DIRS.filter((dir) => dir.startsWith("api/"));
    const packages = [...goPackages("api/internal"), ...goPackages("api/cmd")];
    expect(packages.length).toBeGreaterThan(10);
    for (const dir of packages) {
      const testHelper = /\/(testdata|opstest)\//.test(dir);
      const expected = allowedGo.some((area) => dir.startsWith(area)) && !testHelper;
      expect(blocked(`${dir}zz.go`).length === 0, dir).toBe(expected);
    }
  });
});

describe("evaluate: the stand-in server exemption is only the files CI compares", () => {
  it.each([
    "web/src/mocks/server.ts",
    "web/src/mocks/sub/x.ts",
    "web/src/mocks/handlers.tsx",
  ])("blocks %s", (path) => {
    expect(verdict(FACTORY, [file(path)]).violations).not.toEqual([]);
  });

  it("still lets the agent edit a handler file", () => {
    expect(verdict(FACTORY, [file("web/src/mocks/props.ts")]).violations).toEqual([]);
  });
});

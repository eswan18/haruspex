/**
 * The Guard check's rules: what a bot's pull request may change.
 *
 * Pure functions, no I/O, so they can be unit-tested (tests/guard) and run
 * directly by Node in the workflow (.github/workflows/guard.yml). Keep the
 * syntax erasable: Node strips the types, it does not compile them.
 *
 * The rules are an allowlist. Anything not named here is blocked, so a new
 * top-level directory or config file is protected by default.
 */

export const LIMITS = { maxFiles: 25, maxLines: 800 } as const;

/**
 * Where a bot may edit, and the one kind of file each place is made of.
 *
 * web/src is the whole frontend. In the Go module only the packages that hold
 * the application's own behaviour are listed: the pure rules, the operations,
 * their queries and handlers, and notifications. Sign-in (auth), the
 * connection and row-level security (db), the request plumbing (httpx), the
 * agent-facing gate (mcp), configuration, the schema check, the static file
 * server, the test database and every command are absent, so they are
 * blocked. Which of the allowed places may merge unread is a separate
 * question: sensitive.ts.
 */
const ALLOWED_AREAS: { dir: string; extensions: string[] }[] = [
  { dir: "web/src/", extensions: [".ts", ".tsx", ".css"] },
  { dir: "api/internal/rules/", extensions: [".go"] },
  { dir: "api/internal/ops/", extensions: [".go"] },
  { dir: "api/internal/store/", extensions: [".go"] },
  { dir: "api/internal/api/", extensions: [".go"] },
  { dir: "api/internal/notify/", extensions: [".go"] },
];

/**
 * The frontend's stand-in server. Tests are built on it, which would normally
 * put it out of reach, but a change to what an endpoint returns has to change
 * it too, and CI compares it with the real server's responses, so a bot
 * cannot make it say something the backend does not.
 */
const CHECKED_MOCKS = "web/src/mocks/";

/**
 * Exactly the files that comparison loads (e2e/support/mock-truth/mocks.ts):
 * the .ts files directly in the directory, except the one that starts the
 * stand-in server for the tests, which it does not load.
 */
function isCheckedMock(path: string): boolean {
  if (!path.startsWith(CHECKED_MOCKS)) return false;
  const name = path.slice(CHECKED_MOCKS.length);
  return !name.includes("/") && name.endsWith(".ts") && name !== "server.ts";
}

/**
 * Dependency manifests, which only the bump bot's PRs may change: the root
 * package (the migration runner, the browser suite, these rules' tests), the
 * frontend, and the Go module.
 */
const PACKAGE_JSONS = ["package.json", "web/package.json"];
const LOCKFILES = ["package-lock.json", "web/package-lock.json", "api/go.sum"];
const GO_MOD = "api/go.mod";
const MANIFESTS = [...PACKAGE_JSONS, ...LOCKFILES, GO_MOD];

/** The parts of package.json a dependency bump is allowed to change. */
const DEPENDENCY_SECTIONS = [
  "dependencies",
  "devDependencies",
  "optionalDependencies",
  "peerDependencies",
  "overrides",
];

const BUMP_BOT_LOGINS = ["dependabot[bot]"];

export type AuthorKind = "human" | "bump-bot" | "agent";

export interface Author {
  login: string;
  /** GitHub's account type: "User", "Bot" or "Organization". */
  type: string;
}

/** One entry from GitHub's "list pull request files" API. */
export interface ChangedFile {
  filename: string;
  status: string;
  additions: number;
  deletions: number;
  previous_filename?: string;
}

export interface GuardInput {
  author: Author;
  files: ChangedFile[];
  /**
   * Everyone else with a hand in the PR: each commit's author and committer,
   * and whoever triggered this run. `null` is someone GitHub could not match
   * to an account, which is treated as not a person.
   */
  contributors?: (Author | null)[];
  /** True when the file list may be incomplete (API cap reached). */
  truncated?: boolean;
  /**
   * Each package.json the PR changes, by path, at the base and head commits.
   * One that is changed but missing here could not be compared.
   */
  packageJsons?: Record<string, { base: string; head: string }>;
  /**
   * True for an agent's PR written from an issue (issue.ts). It lets the
   * agent add new test files. It never lets it edit, rename or delete one
   * that already exists.
   */
  allowNewTests?: boolean;
}

export interface GuardResult {
  kind: AuthorKind;
  violations: string[];
}

/**
 * Who opened the PR. The account type decides, not the login: GitHub sets the
 * type, and only an App can be a "Bot".
 */
export function classifyAuthor(author: Author): AuthorKind {
  if (author.type === "User") return "human";
  return BUMP_BOT_LOGINS.includes(author.login) ? "bump-bot" : "agent";
}

/** Directory names that hold tests or the data and stand-ins they run on. */
const TEST_DIRS = [
  "__tests__",
  "__mocks__",
  "__fixtures__",
  "mocks",
  "fixtures",
  "testing",
  "test",
  "test-utils",
  // Go: files a test reads, and the helper package the operation tests share.
  "testdata",
  "opstest",
];

/**
 * Tests, and the fixtures and mocks tests are built on. Editing a fixture can
 * change what a test proves just as surely as editing the test.
 */
function isTestFile(path: string): boolean {
  const segments = path.split("/");
  const name = segments[segments.length - 1];
  if (name.endsWith("_test.go")) return true;
  if (isCheckedMock(path)) {
    // The stand-in server itself is source; a test of it is still a test.
    return /\.(test|spec)\.[^/]+$/.test(name);
  }
  return (
    segments.slice(0, -1).some((dir) => TEST_DIRS.includes(dir)) ||
    /\.(test|spec|mock|mocks|fixture|fixtures)\.[^/]+$/.test(name) ||
    /^(fixtures?|mocks?|test-utils)\.[^/]+$/.test(name)
  );
}

/**
 * A file of the kind its area is written in, somewhere a bot may write.
 * Says nothing about whether it is a test; see isSourceFile and isNewTestPath.
 */
function isAppPath(path: string): boolean {
  // Refuse anything that is not a plain repo-relative path before matching
  // prefixes, so "web/src/../../.github/x" cannot ride in on "web/src/".
  const segments = path.split("/");
  if (path.startsWith("/") || segments.includes("..") || segments.includes("")) {
    return false;
  }
  // Being inside an allowed directory is not enough. Dotfiles and anything
  // that is not source would let a bot plant tooling config or instructions
  // for a later agent run: web/src/.eslintrc, api/internal/ops/CLAUDE.md.
  // A leading underscore hides a file from the Go toolchain the same way.
  if (segments.some((part) => part.startsWith(".") || part.startsWith("_"))) {
    return false;
  }
  // A nested node_modules or vendor would be picked up ahead of the real
  // package by anything importing from beside it: a dependency change by
  // another name.
  if (segments.includes("node_modules") || segments.includes("vendor")) {
    return false;
  }
  const area = ALLOWED_AREAS.find((allowed) => path.startsWith(allowed.dir));
  if (!area) return false;
  if (!area.extensions.some((ext) => path.endsWith(ext))) return false;
  // Tool configuration is not source, whatever directory it sits in. Some
  // tools look for theirs beside the file they are processing.
  const name = segments[segments.length - 1];
  if (/\.(config|workspace|setup)\.[^.]+$/.test(name)) return false;
  return true;
}

function isSourceFile(path: string): boolean {
  return isAppPath(path) && !isTestFile(path);
}

/**
 * Where an agent may put a test it writes: beside the code, named *_test.go,
 * or *.test.ts / *.spec.ts (or .tsx). Fixtures, mocks and shared test helpers
 * stay out of reach, because other tests are built on them.
 */
function isNewTestPath(path: string): boolean {
  if (!isAppPath(path)) return false;
  const segments = path.split("/");
  if (segments.slice(0, -1).some((dir) => TEST_DIRS.includes(dir))) {
    return isCheckedMock(path) && /\.(test|spec)\.ts$/.test(path);
  }
  const name = segments[segments.length - 1];
  return name.endsWith("_test.go") || /\.(test|spec)\.tsx?$/.test(name);
}

function isAllowed(
  file: ChangedFile,
  path: string,
  kind: AuthorKind,
  allowNewTests: boolean,
): boolean {
  if (kind === "bump-bot" && MANIFESTS.includes(path)) {
    return true;
  }
  if (isSourceFile(path)) return true;
  // "added" is the one status that cannot change or remove an existing test.
  return (
    allowNewTests &&
    kind === "agent" &&
    file.status === "added" &&
    file.previous_filename === undefined &&
    isNewTestPath(path)
  );
}

function parseObject(text: string): Record<string, unknown> | null {
  try {
    const value: unknown = JSON.parse(text);
    if (value === null || typeof value !== "object" || Array.isArray(value)) {
      return null;
    }
    return value as Record<string, unknown>;
  } catch {
    return null;
  }
}

/** Stable serialisation, so key order does not count as a change. */
function canonical(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
  if (value !== null && typeof value === "object") {
    const record = value as Record<string, unknown>;
    const entries = Object.keys(record)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${canonical(record[key])}`);
    return `{${entries.join(",")}}`;
  }
  return JSON.stringify(value) ?? "undefined";
}

/**
 * A bump may change which packages are installed and nothing else. Without
 * this, a PR could rewrite the "test" script to a no-op and pass every check.
 */
export function packageJsonViolations(
  baseText: string,
  headText: string,
  path = "package.json",
): string[] {
  const base = parseObject(baseText);
  const head = parseObject(headText);
  if (!base || !head) {
    return [`${path}: could not be read as a JSON object`];
  }

  const keys = new Set([...Object.keys(base), ...Object.keys(head)]);
  const changed = [...keys]
    .filter((key) => !DEPENDENCY_SECTIONS.includes(key))
    .filter((key) => canonical(base[key]) !== canonical(head[key]))
    .sort();

  return changed.map(
    (key) =>
      `${path}: "${key}" changed; a bot may only change dependency sections`,
  );
}

/**
 * Which rules apply to the whole PR. Who opened it is not enough: a bot with
 * write access can push to a branch a person opened, so a person's PR counts
 * as a person's only when every contributor is one.
 *
 * A bump bot's PR keeps the bump rules when an agent adds a fix to it; that is
 * the dependency workflow. A person's PR never gains the bump allowance.
 */
function classifyPullRequest(input: GuardInput): AuthorKind {
  const opener = classifyAuthor(input.author);
  if (opener !== "human") return opener;
  const allPeople = (input.contributors ?? []).every(
    (contributor) =>
      contributor !== null && classifyAuthor(contributor) === "human",
  );
  return allPeople ? "human" : "agent";
}

export function evaluate(input: GuardInput): GuardResult {
  const kind = classifyPullRequest(input);
  if (kind === "human") return { kind, violations: [] };

  const violations: string[] = [];

  if (input.truncated) {
    violations.push(
      "The list of changed files may not be complete, so the diff cannot be checked",
    );
  }

  for (const file of input.files) {
    // A rename touches two paths; both must be allowed, or a test could be
    // "renamed" out of existence.
    const paths = [file.filename, file.previous_filename].filter(
      (path): path is string => path !== undefined,
    );
    for (const path of paths) {
      if (!isAllowed(file, path, kind, input.allowNewTests === true)) {
        violations.push(`${path || "(empty path)"}: outside what a bot may change`);
      }
    }
  }

  const counted = input.files.filter(
    (file) => !LOCKFILES.includes(file.filename),
  );
  if (counted.length > LIMITS.maxFiles) {
    violations.push(
      `${counted.length} files changed; the limit is ${LIMITS.maxFiles}`,
    );
  }
  const lines = counted.reduce(
    (sum, file) => sum + file.additions + file.deletions,
    0,
  );
  if (lines > LIMITS.maxLines) {
    violations.push(`${lines} lines changed; the limit is ${LIMITS.maxLines}`);
  }

  if (kind === "bump-bot") {
    for (const path of PACKAGE_JSONS) {
      const changed = input.files.some(
        (file) => file.filename === path || file.previous_filename === path,
      );
      if (!changed) continue;
      const texts = input.packageJsons?.[path];
      violations.push(
        ...(texts
          ? packageJsonViolations(texts.base, texts.head, path)
          : [`${path}: changed, but its contents could not be compared`]),
      );
    }
  }

  return { kind, violations };
}

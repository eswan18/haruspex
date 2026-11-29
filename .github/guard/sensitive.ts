/**
 * Which of the agent's pull requests must be read before they merge.
 *
 * The guard (policy.ts) decides what the agent may change at all. This
 * decides which of those changes the owner reads before they reach staging.
 * The factory asks this module before merging, and merges only if the answer
 * is "no reason to wait". Labels cannot override it.
 *
 * The application is two programs with one boundary between them, and the
 * rule follows the boundary:
 *
 *   1. The frontend (web/src) may merge unread. The API decides again who
 *      may do what, whatever the browser sends, so a frontend change cannot
 *      give anyone a power they lack. It still runs with the session of
 *      whoever opens the page, and at build and test time it runs in Node.
 *      So a file waits when it starts doing something the rest of the
 *      frontend does not: loading code that cannot be read, reaching outside
 *      the site, sending data or markup by hand, or touching the build.
 *   2. The pure rules (api/internal/rules) may merge unread while they stay
 *      pure: arithmetic and validation with no I/O and no state, pinned by
 *      tests the agent cannot edit. A file there that imports anything able
 *      to reach outside the function, that could change how its package's
 *      tests run, or that decides who may do something, waits.
 *   3. Everything else waits: the operations, their queries, the handlers and
 *      notifications are where authorization lives. To loosen this tier
 *      later, move a directory into UNREAD_AREAS with a test of its own; do
 *      not add exceptions here.
 *
 * What this is not: a wall. It reads text for familiar shapes, and code
 * written to avoid them on purpose can get past it (tests/guard records the
 * known ways). An unread frontend change can still act as the reader through
 * the typed client, and an unread rule can still be wrong for an input no
 * test uses. The walls are elsewhere: the guard's limits on what the agent
 * may touch at all, the checks, the page's content security policy, and
 * production moving only when the owner promotes, with the unread changes
 * listed. This errs toward reading.
 *
 * Pure functions; merge-review.ts fetches the files and calls them.
 */

const FRONTEND = "web/src/";
const RULES = "api/internal/rules/";

/** The only places whose changes can merge with nobody having read them. */
export const UNREAD_AREAS = [FRONTEND, RULES];

// ---------------------------------------------------------------------------
// The pure rules.

/**
 * What a rules file may import: packages that compute and nothing else.
 * Absent on purpose: os, io, net, net/http, syscall, unsafe, reflect, embed,
 * plugin, runtime, sync, context, log, and everything outside the standard
 * library, including this module's other packages.
 */
export const PURE_IMPORTS = [
  "bytes",
  "cmp",
  "errors",
  "fmt",
  "maps",
  "math",
  "math/big",
  "net/netip",
  "regexp",
  "slices",
  "sort",
  "strconv",
  "strings",
  "time",
  "unicode",
  "unicode/utf8",
];

/** Allowed in a test file only: outside one it lets code tell it is under test. */
const TEST_ONLY_IMPORTS = ["testing"];

// No alias, dot or blank imports: a renamed package hides what is called.
const IMPORT_LINE = /^"([^"\\\n]*)"$/;

/**
 * Why a Go file's imports are not plainly pure, or null if they are.
 *
 * Every appearance of the word `import` must be an import written the way
 * gofmt writes one, naming an allowed package. Go cannot spell the keyword
 * any other way, so an import this does not see does not exist. The cost is
 * that the word in a comment or a string also sends the file to a reader.
 */
export function impureImports(text: string, isTest = true): string | null {
  const allowed = isTest ? [...PURE_IMPORTS, ...TEST_ONLY_IMPORTS] : PURE_IMPORTS;
  const lines = text.split("\n");
  let seen = 0;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (!line.startsWith("import ")) continue;
    const rest = line.slice("import ".length);
    const paths: string[] = [];
    if (rest === "(") {
      seen += 1;
      let closed = false;
      for (i += 1; i < lines.length; i++) {
        if (lines[i] === ")") {
          closed = true;
          break;
        }
        if (lines[i] === "") continue;
        const entry = lines[i].startsWith("\t")
          ? IMPORT_LINE.exec(lines[i].slice(1))
          : null;
        if (!entry) return "imports written in a way that cannot be checked";
        paths.push(entry[1]);
      }
      if (!closed) return "imports written in a way that cannot be checked";
    } else {
      const entry = IMPORT_LINE.exec(rest);
      if (!entry) return "imports written in a way that cannot be checked";
      seen += 1;
      paths.push(entry[1]);
    }
    const outside = paths.find((path) => !allowed.includes(path));
    if (outside !== undefined) {
      return `imports "${outside}", which pure rules do not need`;
    }
  }
  const mentions = text.match(/\bimport\b/g)?.length ?? 0;
  if (mentions !== seen) {
    return "imports written in a way that cannot be checked";
  }
  return null;
}

/**
 * Things a rules file can do without importing anything that would still
 * change what the package's tests prove, or what runs at start-up.
 */
const RULES_MARKERS: [RegExp, string][] = [
  // A TestMain that never calls m.Run passes every test in the package.
  [/\bTestMain\b/, "replaces how the package's tests are run"],
  [/\binit\s*(?:\/\*[\s\S]*?\*\/\s*)*\(/, "runs code at start-up"],
  // Build constraints, linkname, embed, generate.
  [/^\s*\/\/\s*go:|^\s*\/\/\s*\+build\b/m, "a compiler directive"],
  [/\.Skip(?:f|Now)?\s*\(|\btesting\.Short\b|\bTesting\s*\(/, "skips tests or asks whether it is under test"],
  [/\bimport\s+"C"|\bunsafe\./, "leaves the language's safety"],
  [/\bfmt\.(?:Print|Scan|Fprint|Fscan|Sscan)|\bprint(?:ln)?\s*\(/, "reads or writes outside the function"],
];

/**
 * Package-level variables: state that outlives a call, or code that runs at
 * start-up. None is allowed, a sentinel error included, since any function
 * in the package could assign to it. This reads gofmt's layout, where a
 * package-level declaration starts its line; CI fails code that is not
 * formatted that way.
 */
function packageState(text: string): string | null {
  return /^var\b|^[^\n]*[;}][ \t]*var\b|^[^\n]*\*\/[ \t]*var\b/m.test(text)
    ? "keeps a package-level variable"
    : null;
}

/**
 * Pure is not the same as powerless: a few rules decide who may write what,
 * or where sign-in may send a reader. Those always wait, by file and by the
 * names such decisions go by, wherever in the package they are written.
 * Deadlines and scoring stay unread: they are pinned by tests the agent
 * cannot edit, and a wrong one is visible, not a way in.
 */
export const RULES_ALWAYS_READ = [
  "propwriteaccess",
  "safereturnpath",
  "whatwgurl",
  // Decides which links an announcement's mail may carry.
  "announcement",
  // The helpers those share.
  "doc",
];

const ACCESS_NAMES =
  /\b(?:Can|May)[A-Z]\w*|\b\w*Admin\w*|\b\w*Role\w*|\b\w*(?:Permission|Authoriz|Impersonat|WriteAccess)\w*|\bis_admin\b/;

/** Why a rules file must be read, or null. `isTest`: a *_test.go file. */
export function rulesReason(text: string, isTest = false): string | null {
  if (ACCESS_NAMES.test(text)) return "decides who may do something";
  const imports = impureImports(text, isTest);
  if (imports !== null) return imports;
  for (const [pattern, meaning] of RULES_MARKERS) {
    if (pattern.test(text)) return meaning;
  }
  // A rule has no business naming anywhere on the network.
  if (isTest) return null;
  if (outsideHosts(text).size > 0) return "names an address";
  return packageState(text);
}

/** Plain names only: a suffix like _linux or _arm64 is a build constraint. */
const RULES_FILE_NAME = /^[a-z0-9]+(?:_test)?\.go$/;

// ---------------------------------------------------------------------------
// The frontend.

/**
 * Loading code in a way that cannot be read. `import.meta` alone is absent on
 * purpose: Vite's `import.meta.env` is how the frontend reads its settings.
 */
const UNCHECKABLE_LOADING =
  /\bimport\s*(?:\/\*[\s\S]*?\*\/\s*|\/\/[^\n]*\n\s*)*\(\s*(?!["'][^"'`$\\\n?]*["']\s*\))|\b(?:require|createRequire|getBuiltinModule|eval|Function|globalThis|Reflect|Proxy|importScripts)\b|\bglobal\s*(?:\?\.|!)?\s*[.[]|(?<![-.\w])global(?![-\w])|\bdefaultView\b|\b(?:window|self|top|parent|frames|document)\s*(?:\?\.|!)?\s*\[|\(\s*(?:window|self|top|parent|frames|document)\b[^()]*\)\s*(?:\?\.|!)?\s*\[|=\s*\(*\s*(?:window|self|top|parent|frames|document)\s*\)*\s*(?:[;,)\n]|as\b|$)|\.constructor\b|\bnew\s+(?:Worker|SharedWorker)\b|\bserviceWorker\b|\bset(?:Timeout|Interval)\s*\(\s*["'`]|\\(?:x[0-9a-fA-F]|u[0-9a-fA-F{])/;

/**
 * Reaching the machine the build and the tests run on. Frontend modules are
 * loaded by Node there, with whatever that job's environment holds, and Vite
 * will happily bundle a file from outside the project.
 */
const BUILD_MACHINE: [RegExp, string][] = [
  [
    /["'`]node:|["'`](?:fs|child_process|os|path|net|tls|dns|dgram|http|https|http2|vm|worker_threads|module|cluster|readline|repl|inspector|v8|process|tinyexec|cross-spawn|execa|undici)(?:\/[^"'`]*)?["'`]/,
    "uses Node, not the browser",
  ],
  [/\bprocess\b(?!\.env\.NODE_ENV\b)/, "reads the environment it is built or tested in"],
  // Under the test runner import.meta.env holds every environment variable,
  // so only the names Vite defines for a page may be read from it.
  [
    /\bimport\.meta\b(?!\.env\.(?:VITE_\w+|MODE|DEV|PROD|SSR|BASE_URL)\b)/,
    "asks the bundler for more than its settings",
  ],
  // Any query on a module path: the bundler reads many (?raw, ?url,
  // &lang.css, ...) and will read more.
  [/["'`][^"'`\n]*[?&](?:raw|url|inline|worker|sharedworker|init|lang)\b[^"'`\n]*["'`]/, "imports a file as data"],
  [
    /\b(?:from|import)\s*(?:\/\*[\s\S]*?\*\/\s*|\/\/[^\n]*\n\s*)*\(?\s*["'`][^"'`\n]*\?|["'`](?:\.\.?|@)?\/[^"'`\n\s]*[?&](?:raw|url|inline|worker|sharedworker|init|lang)\b/,
    "imports a file as data",
  ],
  [
    /\b(?:from|import)\s*(?:\/\*[\s\S]*?\*\/\s*|\/\/[^\n]*\n\s*)*\(?\s*["'`](?:\/|~|[a-zA-Z]:[\\/]|file:)/,
    "imports by an absolute path",
  ],
];

/** Lines of a stylesheet that make the bundler load or run something. */
const CSS_LOADERS = /@(?:plugin|config|import|source|reference|custom-variant|utility)\b[^;{}]*/g;

/**
 * A relative import that climbs out of web/src, where nothing the frontend
 * needs lives.
 */
function climbsOut(path: string, text: string): boolean {
  const dir = path.split("/").slice(0, -1);
  const specifiers = [
    // Imports in any form, and "@/", which the bundler reads as web/src/.
    ...text.matchAll(
      /\b(?:from|import)\s*(?:\/\*[\s\S]*?\*\/\s*|\/\/[^\n]*\n\s*)*\(?\s*["'`]((?:\.\.?|@)\/[^"'`\n]*)["'`]/g,
    ),
    // Stylesheet addresses, quoted or not.
    ...text.matchAll(/\burl\(\s*["']?((?:\.\.?|@)\/[^"')\s]*)/g),
  ];
  for (const match of specifiers) {
    const parts = match[1].startsWith("@/") ? ["web", "src"] : [...dir];
    for (const part of match[1].replace(/^@\//, "").split("/")) {
      if (part === "..") parts.pop();
      else if (part !== "." && part !== "") parts.push(part);
    }
    if (!`${parts.join("/")}/`.startsWith(FRONTEND)) return true;
  }
  return false;
}

/**
 * The ways a page can send something out or run text as markup, and the ways
 * a module can bend the tests that load it. The typed client is the one
 * place the frontend talks to the server; a file that starts using one of
 * these itself is doing something the others do not.
 */
const SINKS: [RegExp, string][] = [
  [/\bfetch\b/, "fetch"],
  [/\bXMLHttpRequest\b/, "XMLHttpRequest"],
  [/\bsendBeacon\b/, "sendBeacon"],
  [/\bWebSocket\b/, "WebSocket"],
  [/\bEventSource\b/, "EventSource"],
  [/\bRTCPeerConnection\b/, "RTCPeerConnection"],
  [/\bpostMessage\b/, "postMessage"],
  [/\batob\b|\bfromCharCode\b|\bfromCodePoint\b/, "decoded text"],
  // React's dangerouslySetInnerHTML is absent on purpose: it is how every
  // sheet here injects its CSS, and it gives a component nothing its own
  // code could not already do.
  [
    /\.innerHTML\b|\bouterHTML\b|\binsertAdjacentHTML\b|\bdocument\.write|\bcreateContextualFragment\b|\bsetHTMLUnsafe\b|\bparseFromString\b/,
    "raw markup",
  ],
  // The one use the sheets make of it: a value whose name says it is CSS.
  [/\bdangerouslySetInnerHTML\b(?!\s*=\s*\{\s*\{\s*__html:\s*\w*[cC]ss\w*\s*,?\s*\}\s*\})/, "markup from something other than a stylesheet"],
  [/\bdocument\.cookie\b/, "document.cookie"],
  [/(?<![.\w])open\s*\(|\b(?:window|self|top|parent)\s*\.\s*open\b/, "open()"],
  [
    /(?<!(?:const|let|var)\s+)\blocation\s*=(?!=)|\blocation\s*\[|\blocation\s*\.\s*(?:assign|replace)\b|\blocation\s*\.\s*\w+\s*=(?!=)|,\s*\{\s*href\b|\bnavigation\s*\.\s*navigate\b/,
    "the page's address",
  ],
  [
    /\bObject\s*\.\s*(?:defineProperty|defineProperties|setPrototypeOf)\b|\.prototype\b|\b(?:Object|Array|String|Number|JSON|Math|Promise|Reflect|Element|Node|window|document)\s*\.\s*\w+\s*=(?!=)/,
    "a built-in changed in place",
  ],
  [/\bnew\s+Image\b|\.src\s*=|\bsrcdoc\b/i, "a source set by hand"],
  [/(?<!React\.)\bcreateElement\b(?!\s*\(\s*["'](?:div|span|p|style)["'])|\bsetAttribute\b/, "elements built by hand"],
  // Lower case only: <Link> and <Form> are components, and JSX tags are
  // case-sensitive.
  [/<(?:script|iframe|embed|base|link|meta)\b|<object\s/, "a tag that loads"],
  [/\s(?:formAction|action)=/, "a form sent by hand"],
  [/javascript:/i, "a javascript: address"],
  [/["'`](?:vitest|@vitest|chai)(?:\/[^"'`]*)?["'`]|\b(?:expect|vi)\b/, "the test framework, outside a test"],
  [/\burl\s*\(/, "a stylesheet address"],
];

function sinksIn(text: string, isTest: boolean): string[] {
  return SINKS.filter(
    ([pattern, name]) =>
      !(isTest && name.startsWith("the test framework")) && pattern.test(text),
  ).map(([, name]) => name);
}

/** Hosts that appear in markup, not in requests. */
const INERT_HOSTS = ["www.w3.org"];

/**
 * Every host the text addresses, as a browser would read it: any scheme or
 * none, slashes or backslashes, with the sign-in part and the port dropped.
 * Lower-cased and percent-decoded. A name with no dot counts: `//intranet`
 * and a bare number are addresses too.
 */
export function outsideHosts(text: string): Set<string> {
  const hosts = new Set<string>();
  const pattern =
    /(\b(?:https?|wss?|ftp):[/\\]*|(?:\b[a-zA-Z][a-zA-Z0-9+.-]*:)?[/\\]{2,})([^/\\\s"'`<>(){},;]+)/giu;
  for (const match of text.matchAll(pattern)) {
    // The address ends at the first ? or #; only then is the part before an
    // @ the sign-in, so "evil.example?@known.example" is evil.example.
    let host = match[2].replace(/[?#].*$/, "");
    host = host.slice(host.lastIndexOf("@") + 1);
    try {
      host = decodeURIComponent(host);
    } catch {
      // Left as written: still a name the file did not have before.
    }
    host = host.normalize("NFKC").toLowerCase();
    if (!host.startsWith("[")) host = host.replace(/:\d*$/, "");
    if (!/[\p{L}\p{N}\]]/u.test(host)) continue;
    // Written with "://" it is an address whatever it looks like. Without,
    // it must look like a host, or every regular expression and every
    // comment written without a space would count.
    const explicit = /:[/\\]{2}$/.test(match[1]);
    const hostShaped =
      /^(?:[^.\s]+\.)+[^.\s]+$/.test(host) ||
      /^(?:\d+|0x[0-9a-f]+|\[[0-9a-f:.]+\]|localhost)$/.test(host);
    if (!explicit && !hostShaped) continue;
    if (!INERT_HOSTS.includes(host)) hosts.add(host);
  }
  return hosts;
}

/** Frontend files that always wait: the one door to the server. */
export const FRONTEND_ALWAYS_READ = ["web/src/api/client"];

const isTestName = (path: string) => /\.(?:test|spec)\.tsx?$/.test(path);

/**
 * Why a frontend file must be read, or null. `path` is where the file is
 * about to be; it decides whether the file is a test and what its relative
 * imports resolve to.
 */
export function frontendReason(
  base: string | null,
  head: string | null,
  path = "web/src/x.ts",
): string | null {
  const isTest = isTestName(path);
  // Both sides: a change that removes the oddity is fine, but one that edits
  // around it is still a change to a file a reader should have seen once.
  for (const text of [base, head]) {
    if (text === null) continue;
    if (UNCHECKABLE_LOADING.test(text)) {
      return "loads code in a way that cannot be checked";
    }
    for (const [pattern, meaning] of BUILD_MACHINE) {
      if (pattern.test(text)) return meaning;
    }
  }
  if (head === null) return null;
  if (climbsOut(path, head)) return "imports from outside the frontend";

  // In any file, not only stylesheets: the bundler can be told to read a
  // module as CSS.
  {
    const before = new Set((base ?? "").match(CSS_LOADERS) ?? []);
    const added = (head.match(CSS_LOADERS) ?? []).find((line) => !before.has(line));
    if (added !== undefined) {
      return "changes what the stylesheet makes the bundler load";
    }
  }

  const before = base !== null ? sinksIn(base, isTest) : [];
  const sink = sinksIn(head, isTest).find((name) => !before.includes(name));
  if (sink !== undefined) {
    return `starts using ${sink}, which can send data out, run markup or bend the tests`;
  }

  const known = base !== null ? outsideHosts(base) : new Set<string>();
  const hosts = [...outsideHosts(head)].filter((host) => !known.has(host));
  if (hosts.length > 0) {
    return `names an address outside the site that it did not before (${hosts.sort()[0]})`;
  }
  return null;
}

// ---------------------------------------------------------------------------

export interface ChangedSource {
  path: string;
  /** The old name, when the file was renamed. */
  previousPath?: string;
  /** The file's text before and after; null where it did not exist. */
  base: string | null;
  head: string | null;
}

/** A plain repo-relative path inside `area`. */
function within(area: string, path: string): boolean {
  return path.startsWith(area) && !path.split("/").includes("..");
}

/** What a path outside the unread areas is, for the notice the owner reads. */
function waitingTier(path: string): string {
  if (path.startsWith("api/")) {
    return "backend code outside the pure rules";
  }
  return "outside the frontend and the pure rules";
}

/**
 * Why a pull request must be read before merging: one line per file that
 * gives a reason. Empty means nothing in it calls for a reader.
 */
export function reviewReasons(files: ChangedSource[]): string[] {
  const reasons: string[] = [];
  for (const file of files) {
    const paths = [file.path, file.previousPath].filter(
      (path): path is string => path !== undefined,
    );
    // A rename is judged by both names: moving a file out of, or into, an
    // unread area is not a frontend change.
    const waiting = paths.find(
      (path) => !UNREAD_AREAS.some((area) => within(area, path)),
    );
    if (waiting !== undefined) {
      reasons.push(`${waiting}: ${waitingTier(waiting)}`);
      continue;
    }
    if (paths.some((path) => within(RULES, path))) {
      const odd = paths.find(
        (path) =>
          !within(RULES, path) || !RULES_FILE_NAME.test(path.slice(RULES.length)),
      );
      if (odd !== undefined) {
        reasons.push(`${odd}: not a plainly named Go file of the pure rules`);
        continue;
      }
      const listed = paths.find((path) =>
        RULES_ALWAYS_READ.some((stem) =>
          path.slice(RULES.length).startsWith(stem),
        ),
      );
      if (listed !== undefined) {
        reasons.push(`${listed}: decides who may do something`);
        continue;
      }
      // Both sides: the dangerous edit is the one that removes the check.
      const isTest = paths.every((path) => path.endsWith("_test.go"));
      const meaning =
        (file.base !== null ? rulesReason(file.base, isTest) : null) ??
        (file.head !== null ? rulesReason(file.head, isTest) : null);
      if (meaning !== null) reasons.push(`${file.path}: ${meaning}`);
      continue;
    }
    const door = paths.find((path) =>
      FRONTEND_ALWAYS_READ.some(
        (stem) =>
          path === stem || path.startsWith(`${stem}.`) || path.startsWith(`${stem}/`),
      ),
    );
    if (door !== undefined) {
      reasons.push(`${door}: the frontend's one door to the server`);
      continue;
    }
    // A test under an old name and a plain file under the new one is judged
    // as the plain file.
    const strictest = paths.find((path) => !isTestName(path)) ?? file.path;
    const meaning = frontendReason(file.base, file.head, strictest);
    if (meaning !== null) reasons.push(`${file.path}: ${meaning}`);
  }
  return reasons;
}

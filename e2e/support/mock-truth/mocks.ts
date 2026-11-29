/**
 * The frontend's mock API, loaded into the Playwright process as it is: the
 * MSW handlers of `web/src/mocks/` and the `msw` they were built with.
 *
 * Why this works across the two `node_modules`: the mocks are imported by
 * file URL at run time, so Node resolves *their* `import ... from "msw"`
 * from their own directory, i.e. `web/node_modules/msw`, while this code
 * resolves `getResponse` from that same file (`createRequire` on
 * `web/package.json`), so both use one module instance. Playwright's loader
 * compiles the `.ts` files on the way in; the mocks import the API types
 * only with `import type`, which compiles away, so web's `@/` alias never
 * has to resolve here. Nothing in this repository's root installs msw.
 *
 * The imports are by computed path, so the root `tsc` does not follow them
 * into `web/` (whose `@/` alias it would resolve wrongly); the few members
 * used are described by the interfaces below.
 */
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";

import ts from "typescript";

import { ROOT, WEB } from "../harness";

export const MOCKS_DIR = path.join(WEB, "src", "mocks");

/** The members of an MSW `HttpHandler` the check uses. */
export interface MswHandler {
  info: { method: string | RegExp; path: string | RegExp; header: string };
  resolver?: unknown;
}

interface Msw {
  getResponse(handlers: MswHandler[], request: Request): Promise<Response | undefined>;
}

/** A handler, and the factory call that made it, for messages. */
export interface TaggedHandler {
  handler: MswHandler;
  method: string;
  /** The MSW path pattern, e.g. `*\/api/v1/props/:id`. */
  path: string;
  /** "propsHandlers() in web/src/mocks/props.ts". */
  origin: string;
  /** The factory (not its arguments), position, method and path. */
  id: string;
}

/** A refusal (`apiError(...)` with literal arguments) written in a mock file. */
export interface ModelledRefusal {
  status: number;
  code: string;
  message: string;
  /** "web/src/mocks/competitions.ts:39". */
  at: string;
}

export interface Mocks {
  /**
   * Every handler of every `*Handlers` factory exported by a file in
   * `web/src/mocks/`, called with its defaults, plus any handler of
   * `defaultHandlers` none of those factories made.
   */
  handlers: TaggedHandler[];
  /** Calls a factory by name with arguments (for the anonymous world). */
  call(factory: string, ...args: unknown[]): TaggedHandler[];
  /** `defaultHandlers`, in order, for "which handler answers first". */
  defaultHandlers: TaggedHandler[];
  /** The modules' exports by file name (`fixtures`, `builders`, ...). */
  modules: Record<string, Record<string, unknown>>;
  /** Asks one handler list, as MSW would; undefined when none answers. */
  answer(handlers: TaggedHandler[], request: Request): Promise<Response | undefined>;
  refusals: ModelledRefusal[];
}

const relative = (file: string) => path.relative(ROOT, file).split(path.sep).join("/");

/** server.ts starts nothing but would pull in msw/node; it holds no handlers of its own. */
const SKIP_FILES = new Set(["server.ts"]);

function isHandler(value: unknown): value is MswHandler {
  return (
    typeof value === "object" &&
    value !== null &&
    "info" in value &&
    typeof (value as MswHandler).info?.header === "string"
  );
}

function tag(handler: MswHandler, origin: string, index: number, maker = origin): TaggedHandler {
  const { method, path: pattern } = handler.info;
  if (typeof method !== "string" || typeof pattern !== "string") {
    throw new Error(
      `${origin} has a handler matched by a RegExp (${handler.info.header}); the mock-truth check can only map string patterns to real routes`,
    );
  }
  return {
    handler,
    method: method.toUpperCase(),
    path: pattern,
    origin,
    // The same for every call of one factory, whatever its arguments: a
    // handler's code is what is checked, across every world it is asked in.
    id: `${maker} #${index} ${method.toUpperCase()} ${pattern}`,
  };
}

/** A key that is equal for two handlers made by two calls of the same code. */
function sameCode(handler: MswHandler): string {
  return `${handler.info.header}\n${String(handler.resolver)}`;
}

/** Loads every mock module and its handlers. */
export async function loadMocks(): Promise<Mocks> {
  const files = fs
    .readdirSync(MOCKS_DIR)
    .filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts") && !SKIP_FILES.has(name))
    .sort();

  const modules: Record<string, Record<string, unknown>> = {};
  for (const name of files) {
    modules[name.replace(/\.ts$/, "")] = (await import(
      pathToFileURL(path.join(MOCKS_DIR, name)).href
    )) as Record<string, unknown>;
  }

  const factories = new Map<string, { file: string; fn: (...args: unknown[]) => unknown }>();
  for (const [name, exports] of Object.entries(modules)) {
    for (const [exported, value] of Object.entries(exports)) {
      if (typeof value === "function" && /Handlers$/.test(exported)) {
        factories.set(exported, {
          file: relative(path.join(MOCKS_DIR, `${name}.ts`)),
          fn: value as (...args: unknown[]) => unknown,
        });
      }
    }
  }

  const call = (factory: string, ...args: unknown[]): TaggedHandler[] => {
    const entry = factories.get(factory);
    if (!entry) throw new Error(`No mock factory named ${factory} in ${relative(MOCKS_DIR)}`);
    let made: unknown;
    try {
      made = entry.fn(...args);
    } catch (error) {
      throw new Error(
        `${factory}() in ${entry.file} threw when called ${args.length ? "with the check's arguments" : "with no arguments"}: ${(error as Error).message}. Give every *Handlers factory defaults, or list it in EXCLUSIONS.`,
      );
    }
    if (!Array.isArray(made) || !made.every(isHandler)) {
      throw new Error(`${factory}() in ${entry.file} did not return an array of MSW handlers`);
    }
    const origin = `${factory}(${args.length ? "…" : ""}) in ${entry.file}`;
    return made.map((handler, index) => tag(handler, origin, index, `${factory}() in ${entry.file}`));
  };

  const handlers: TaggedHandler[] = [];
  for (const name of [...factories.keys()].sort()) handlers.push(...call(name));

  const rawDefaults = modules.handlers?.defaultHandlers;
  if (!Array.isArray(rawDefaults) || !rawDefaults.every(isHandler)) {
    throw new Error(`${relative(MOCKS_DIR)}/handlers.ts no longer exports defaultHandlers as an array of handlers`);
  }
  const known = new Map(handlers.map((t) => [sameCode(t.handler), t]));
  const defaultHandlers = rawDefaults.map((handler, index) => {
    const fromFactory = known.get(sameCode(handler));
    if (fromFactory) return { ...fromFactory, handler };
    const inline = tag(handler, "defaultHandlers (inline) in web/src/mocks/handlers.ts", index);
    handlers.push(inline);
    return inline;
  });

  const msw = (await import(
    pathToFileURL(createRequire(path.join(WEB, "package.json")).resolve("msw")).href
  )) as Msw;

  return {
    handlers,
    call,
    defaultHandlers,
    modules,
    answer: (list, request) => msw.getResponse(list.map((t) => t.handler), request),
    refusals: findRefusals(files.map((name) => path.join(MOCKS_DIR, name))),
  };
}

/**
 * Every `apiError(status, "CODE", "message")` call with literal arguments in
 * the mock files: the refusals the mocks model, each of which some case must
 * exercise. (`http.ts` defines `apiError` and `failEndpoint`, whose calls
 * take variables; a test that builds its own refusal with `failEndpoint` is
 * that test's business.)
 */
function findRefusals(files: string[]): ModelledRefusal[] {
  const found: ModelledRefusal[] = [];
  for (const file of files) {
    const source = ts.createSourceFile(file, fs.readFileSync(file, "utf8"), ts.ScriptTarget.Latest, true);
    const visit = (node: ts.Node) => {
      if (
        ts.isCallExpression(node) &&
        ts.isIdentifier(node.expression) &&
        node.expression.text === "apiError"
      ) {
        const [status, code, message] = node.arguments;
        if (
          status && ts.isNumericLiteral(status) &&
          code && ts.isStringLiteralLike(code) &&
          message && ts.isStringLiteralLike(message)
        ) {
          const { line } = source.getLineAndCharacterOfPosition(node.getStart());
          found.push({
            status: Number(status.text),
            code: code.text,
            message: message.text,
            at: `${relative(file)}:${line + 1}`,
          });
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(source);
  }
  return found;
}

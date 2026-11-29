/**
 * Shape comparison for the mock-truth check: the real server's answer and
 * the mock's answer to the same request must have the same status and, for
 * JSON, the same shape. Values are not compared, except an error envelope's
 * `code` and `message`, which are contract strings the frontend shows.
 *
 * A shape is the union of every value seen at a position: an array's
 * elements are merged into one element shape, so `[{a: 1}, {a: null}]` says
 * "`a` is a number or null". Positions are written as a path from the body,
 * `$`, with `.key` for a member, `[]` for "every element" and `{}` for "every
 * value of a map" (`$[].options[].outcome`).
 *
 * The rules (docs/rewrite/notes/mock-truth.md says why):
 *
 * - Same set of JSON kinds (string, number, boolean, object, array) at every
 *   position, null aside.
 * - Null on one side and never on the other is allowed only where
 *   types.gen.ts declares the member `| null`. Where nothing is declared
 *   (the top of the body, or an object no generated interface matches) it
 *   is a mismatch.
 * - Objects: the same keys. A key only the real server sends is allowed when
 *   the declaration marks it optional (`fields?`); a key only the mock sends
 *   never is. A map (`{ [field: string]: T }`) compares its values, not its
 *   keys.
 * - What cannot be compared is a gap or a note. A gap fails the check: the
 *   mock shows an object (or a list of them) where the real server only ever
 *   sent `[]` or `null`, or both sides only sent `[]`/`null` where the
 *   declaration is an object. A note does not fail: the same for a primitive,
 *   or the mock saying less than the real server (`[]` where the real server
 *   sends elements), which cannot make the mock say something false.
 */
import type { Decl, Declarations, Interface } from "./declared";

export type Kind = "null" | "string" | "number" | "boolean" | "object" | "array";

export interface Shape {
  kinds: Set<Kind>;
  /** The first value seen of each kind, for messages. */
  examples: Map<Kind, unknown>;
  /** How many objects were seen here. */
  objects: number;
  /** Every key of those objects, with the union of its values. */
  keys: Map<string, { shape: Shape; count: number }>;
  /** How many arrays were seen here, and how many of them were empty. */
  arrays: number;
  emptyArrays: number;
  /** The union of every element of those arrays; absent when all were empty. */
  element?: Shape;
}

function emptyShape(): Shape {
  return {
    kinds: new Set(),
    examples: new Map(),
    objects: 0,
    keys: new Map(),
    arrays: 0,
    emptyArrays: 0,
  };
}

function kindOf(value: unknown): Kind {
  if (value === null) return "null";
  if (Array.isArray(value)) return "array";
  const type = typeof value;
  if (type === "string" || type === "number" || type === "boolean") return type;
  if (type === "object") return "object";
  throw new Error(`not a JSON value: ${String(value)}`);
}

function addValue(shape: Shape, value: unknown): void {
  const kind = kindOf(value);
  shape.kinds.add(kind);
  if (!shape.examples.has(kind)) shape.examples.set(kind, value);
  if (kind === "object") {
    shape.objects++;
    for (const [key, child] of Object.entries(value as Record<string, unknown>)) {
      let entry = shape.keys.get(key);
      if (!entry) {
        entry = { shape: emptyShape(), count: 0 };
        shape.keys.set(key, entry);
      }
      entry.count++;
      addValue(entry.shape, child);
    }
  } else if (kind === "array") {
    const items = value as unknown[];
    shape.arrays++;
    if (items.length === 0) shape.emptyArrays++;
    for (const item of items) {
      shape.element ??= emptyShape();
      addValue(shape.element, item);
    }
  }
}

/** The shape of one JSON value. */
export function shapeOf(value: unknown): Shape {
  const shape = emptyShape();
  addValue(shape, value);
  return shape;
}

/** The union of several shapes (a map's values). */
function mergeAll(shapes: Shape[]): Shape {
  const merged = emptyShape();
  const visit = (into: Shape, from: Shape) => {
    for (const kind of from.kinds) into.kinds.add(kind);
    for (const [kind, example] of from.examples) {
      if (!into.examples.has(kind)) into.examples.set(kind, example);
    }
    into.objects += from.objects;
    for (const [key, entry] of from.keys) {
      let target = into.keys.get(key);
      if (!target) {
        target = { shape: emptyShape(), count: 0 };
        into.keys.set(key, target);
      }
      target.count += entry.count;
      visit(target.shape, entry.shape);
    }
    into.arrays += from.arrays;
    into.emptyArrays += from.emptyArrays;
    if (from.element) {
      into.element ??= emptyShape();
      visit(into.element, from.element);
    }
  };
  for (const shape of shapes) visit(merged, shape);
  return merged;
}

/** A short rendering of a value, for a log line. */
export function preview(value: unknown, max = 100): string {
  const text = JSON.stringify(value) ?? String(value);
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

const nonNull = (shape: Shape) => [...shape.kinds].filter((k) => k !== "null").sort();

/** "string (e.g. "abc")", "object with keys a, b", "array (always [])". */
export function describeKinds(shape: Shape, kinds = [...shape.kinds].sort()): string {
  return kinds
    .map((kind) => {
      if (kind === "null") return "null";
      if (kind === "object") {
        const keys = [...shape.keys.keys()];
        return keys.length ? `an object with keys ${keys.join(", ")}` : "an empty object";
      }
      if (kind === "array") {
        return shape.element
          ? `an array of ${describeKinds(shape.element)}`
          : "an array (always [])";
      }
      return `${kind} (e.g. ${preview(shape.examples.get(kind), 60)})`;
    })
    .join(" or ");
}

export interface Finding {
  path: string;
  /** What is wrong, with what each side sent. */
  message: string;
}

export interface GapCandidate extends Finding {
  /**
   * The gap is closed if this path is compared on both sides in any other
   * case of the same route and handler (another request filled it in).
   */
  closedBy: string;
}

export interface ShapeComparison {
  mismatches: Finding[];
  gaps: GapCandidate[];
  notes: Finding[];
  /** Paths where an object, or an array's elements, were compared on both sides. */
  compared: Set<string>;
}

interface Position {
  /** What types.gen.ts declares here, when it is known. */
  decl?: Decl;
  /** "VProp.resolution: boolean | null", for messages; or why nothing is known. */
  where: string;
}

/**
 * Compares two JSON values' shapes. `ignore(path)` skips a position and
 * everything under it (an explicit exclusion).
 */
export function compareShapes(
  real: Shape,
  mock: Shape,
  declarations: Declarations,
  ignore: (path: string) => boolean = () => false,
): ShapeComparison {
  const result: ShapeComparison = {
    mismatches: [],
    gaps: [],
    notes: [],
    compared: new Set(),
  };

  const isStructured = (shape: Shape): boolean =>
    shape.kinds.has("object") ||
    (shape.kinds.has("array") && shape.element !== undefined && isStructured(shape.element));
  const declaresStructure = (decl?: Decl): boolean =>
    !decl ||
    decl.base.kind === "interface" ||
    decl.base.kind === "unknown" ||
    decl.base.kind === "map" ||
    (decl.base.kind === "array" && declaresStructure(decl.base.element));

  const walk = (path: string, r: Shape, m: Shape, at: Position) => {
    if (ignore(path)) return;
    const rKinds = nonNull(r);
    const mKinds = nonNull(m);
    const rNull = r.kinds.has("null");
    const mNull = m.kinds.has("null");

    // Null on one side only.
    if (rNull !== mNull && rKinds.length + mKinds.length > 0) {
      const sides = rNull
        ? `the real server sent null here and the mock never did (the mock sent ${describeKinds(m)})`
        : `the mock sent null here and the real server never did (the real server sent ${describeKinds(r)})`;
      if (!at.decl) {
        result.mismatches.push({
          path,
          message: `${sides}; nothing in types.gen.ts says this position may be null (${at.where})`,
        });
      } else if (!at.decl.nullable) {
        result.mismatches.push({
          path,
          message: `${sides}; types.gen.ts declares ${at.where}, which is not nullable`,
        });
      }
    }

    if (rKinds.length && mKinds.length) {
      if (rKinds.join() !== mKinds.join()) {
        result.mismatches.push({
          path,
          message: `the real server sent ${describeKinds(r, rKinds)}; the mock sent ${describeKinds(m, mKinds)}`,
        });
      }
    } else if (rKinds.length) {
      result.notes.push({
        path,
        message: `the mock only ever sends null here; the real server sends ${describeKinds(r, rKinds)}`,
      });
    } else if (mKinds.length) {
      const entry = {
        path,
        message: `the real server only ever sent null here, so the mock's ${describeKinds(m, mKinds)} is never checked`,
      };
      if (isStructured(m)) {
        result.gaps.push({ ...entry, closedBy: path });
      } else {
        result.notes.push(entry);
      }
    } else if (rNull) {
      const entry = {
        path,
        message: `both sides only ever send null here; ${at.decl ? `types.gen.ts declares ${at.where}` : `nothing is declared (${at.where})`}`,
      };
      if (declaresStructure(at.decl)) {
        result.gaps.push({ ...entry, closedBy: path });
      } else {
        result.notes.push(entry);
      }
    }

    if (r.kinds.has("object") && m.kinds.has("object")) compareObjects(path, r, m, at);
    if (r.kinds.has("array") && m.kinds.has("array")) compareArrays(path, r, m, at);
  };

  const compareObjects = (path: string, r: Shape, m: Shape, at: Position) => {
    const base = at.decl?.base;
    if (base?.kind === "map") {
      const values = (shape: Shape) => mergeAll([...shape.keys.values()].map((e) => e.shape));
      const rValues = values(r);
      const mValues = values(m);
      if (rValues.kinds.size && mValues.kinds.size) {
        walk(`${path}{}`, rValues, mValues, {
          decl: base.value,
          where: `${at.where} (a map's values)`,
        });
      }
      return;
    }
    result.compared.add(path);

    let candidates: Interface[];
    if (base?.kind === "interface") {
      const declared = declarations.interfaces.get(base.name);
      candidates = declared ? [declared] : [];
    } else {
      candidates = declarations.candidates(r.keys.keys());
      if (!candidates.length) candidates = declarations.candidates(m.keys.keys());
    }
    const owner = candidates.map((c) => c.name).join(" or ");

    const keys = new Set([...r.keys.keys(), ...m.keys.keys()]);
    for (const key of [...keys].sort()) {
      const childPath = `${path}.${key}`;
      if (ignore(childPath)) continue;
      const members = candidates
        .map((c) => ({ owner: c.name, member: c.members.get(key) }))
        .filter((x): x is { owner: string; member: NonNullable<typeof x.member> } => !!x.member);
      // Where several interfaces have exactly these members (a response and
      // a request body with the same keys), the null rule takes the most
      // permissive declaration; the message names it.
      const nullableOne = members.find((x) => x.member.type.nullable);
      const chosen = nullableOne ?? members[0];
      const optional = members.some((x) => x.member.optional);
      const position: Position = chosen
        ? { decl: chosen.member.type, where: declarations.describe(chosen.owner, chosen.member) }
        : {
            where: candidates.length
              ? `${owner} has no member "${key}"`
              : `no interface in types.gen.ts has exactly the keys ${[...r.keys.keys()].join(", ")}`,
          };

      const inReal = r.keys.get(key);
      const inMock = m.keys.get(key);
      if (inReal && inMock) {
        walk(childPath, inReal.shape, inMock.shape, position);
      } else if (inMock) {
        result.mismatches.push({
          path: childPath,
          message: `the mock sends the key "${key}" (${describeKinds(inMock.shape)}); the real server never does (it sends the keys ${[...r.keys.keys()].join(", ") || "none"})`,
        });
      } else if (inReal) {
        const entry = {
          path: childPath,
          message: `the real server sends the key "${key}" (${describeKinds(inReal.shape)}); the mock never does (it sends the keys ${[...m.keys.keys()].join(", ") || "none"})`,
        };
        if (optional) result.notes.push(entry);
        else result.mismatches.push(entry);
      }
    }
  };

  const compareArrays = (path: string, r: Shape, m: Shape, at: Position) => {
    const elementDecl = at.decl?.base.kind === "array" ? at.decl.base.element : undefined;
    const element: Position = {
      decl: elementDecl,
      where: elementDecl ? `${at.where} (its elements)` : at.where,
    };
    const childPath = `${path}[]`;
    if (r.element && m.element) {
      walk(childPath, r.element, m.element, element);
    } else if (m.element) {
      const entry = {
        path,
        message: `the real server only ever sent [] here, so the mock's elements (${describeKinds(m.element)}) are never checked`,
      };
      if (isStructured(m.element)) result.gaps.push({ ...entry, closedBy: childPath });
      else result.notes.push(entry);
    } else if (r.element) {
      result.notes.push({
        path,
        message: `the mock only ever sends [] here; the real server's elements (${describeKinds(r.element)}) are not compared`,
      });
    } else {
      const entry = {
        path,
        message: `both sides only ever send [] here, so the elements' shape is never compared${elementDecl ? ` (types.gen.ts declares ${at.where})` : ""}`,
      };
      if (declaresStructure(elementDecl)) result.gaps.push({ ...entry, closedBy: childPath });
      else result.notes.push(entry);
    }
  };

  walk("$", real, mock, { where: "the top of the body; its type is not looked up" });
  return result;
}

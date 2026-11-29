/**
 * What `web/src/api/types.gen.ts` (generated from the Go types) declares,
 * read with the TypeScript compiler API: for each interface, its members
 * (with `extends` flattened), whether each is optional, and its type with
 * `null` split off. The mock-truth check uses it for one thing only: to
 * decide whether a member may be null on one side and not on the other
 * (allowed only where the type says `| null`), and to know which members
 * are maps (`{ [field: string]: T }`), whose keys are data, not shape.
 */
import fs from "node:fs";
import path from "node:path";

import ts from "typescript";

import { WEB } from "../harness";

export const TYPES_FILE = path.join(WEB, "src", "api", "types.gen.ts");

/** A declared type with `null` taken out. */
export type DeclBase =
  | { kind: "string" | "number" | "boolean" | "date" | "unknown" }
  | { kind: "interface"; name: string }
  | { kind: "array"; element: Decl }
  | { kind: "map"; value: Decl };

export interface Decl {
  base: DeclBase;
  /** True when the declaration includes `| null`. */
  nullable: boolean;
}

export interface Member {
  name: string;
  optional: boolean;
  type: Decl;
}

export interface Interface {
  name: string;
  /** Every member, inherited ones included. */
  members: Map<string, Member>;
}

export interface Declarations {
  interfaces: Map<string, Interface>;
  /**
   * The interfaces an object with exactly these keys can be: every key is a
   * member and every required member is a key.
   */
  candidates(keys: Iterable<string>): Interface[];
  /** "Me.user: VUser | null", for messages. */
  describe(owner: string, member: Member): string;
}

/** Reads and indexes types.gen.ts. */
export function readDeclarations(file = TYPES_FILE): Declarations {
  const source = ts.createSourceFile(
    file,
    fs.readFileSync(file, "utf8"),
    ts.ScriptTarget.Latest,
    true,
  );

  const aliases = new Map<string, ts.TypeNode>();
  const raw = new Map<
    string,
    { extends: string[]; members: ts.PropertySignature[] }
  >();
  for (const statement of source.statements) {
    if (ts.isTypeAliasDeclaration(statement)) {
      aliases.set(statement.name.text, statement.type);
    } else if (ts.isInterfaceDeclaration(statement)) {
      const parents: string[] = [];
      for (const clause of statement.heritageClauses ?? []) {
        for (const type of clause.types) parents.push(type.expression.getText(source));
      }
      raw.set(statement.name.text, {
        extends: parents,
        members: statement.members.filter(ts.isPropertySignature),
      });
    }
  }

  const convert = (node: ts.TypeNode, seen: Set<string> = new Set()): Decl => {
    if (ts.isParenthesizedTypeNode(node)) return convert(node.type, seen);
    if (ts.isUnionTypeNode(node)) {
      const parts = node.types.filter(
        (part) =>
          !(ts.isLiteralTypeNode(part) && part.literal.kind === ts.SyntaxKind.NullKeyword),
      );
      const nullable = parts.length !== node.types.length;
      const converted = parts.map((part) => convert(part, seen));
      // A union of string literals (an enum) is a string; anything mixed is
      // not something the generator writes, and is reported as unknown.
      const kinds = new Set(converted.map((c) => c.base.kind));
      const base: DeclBase =
        converted.length === 1
          ? converted[0].base
          : kinds.size === 1 && (kinds.has("string") || kinds.has("number") || kinds.has("boolean"))
            ? converted[0].base
            : { kind: "unknown" };
      return {
        base,
        nullable: nullable || converted.some((c) => c.nullable),
      };
    }
    if (ts.isLiteralTypeNode(node)) {
      if (ts.isStringLiteral(node.literal)) return { base: { kind: "string" }, nullable: false };
      if (ts.isNumericLiteral(node.literal)) return { base: { kind: "number" }, nullable: false };
      if (
        node.literal.kind === ts.SyntaxKind.TrueKeyword ||
        node.literal.kind === ts.SyntaxKind.FalseKeyword
      ) {
        return { base: { kind: "boolean" }, nullable: false };
      }
      return { base: { kind: "unknown" }, nullable: true };
    }
    if (ts.isArrayTypeNode(node)) {
      return { base: { kind: "array", element: convert(node.elementType, seen) }, nullable: false };
    }
    if (ts.isTypeLiteralNode(node)) {
      const index = node.members.find(ts.isIndexSignatureDeclaration);
      if (index?.type && node.members.length === 1) {
        return { base: { kind: "map", value: convert(index.type, seen) }, nullable: false };
      }
      return { base: { kind: "unknown" }, nullable: false };
    }
    switch (node.kind) {
      case ts.SyntaxKind.StringKeyword:
        return { base: { kind: "string" }, nullable: false };
      case ts.SyntaxKind.NumberKeyword:
        return { base: { kind: "number" }, nullable: false };
      case ts.SyntaxKind.BooleanKeyword:
        return { base: { kind: "boolean" }, nullable: false };
    }
    if (ts.isTypeReferenceNode(node)) {
      const name = node.typeName.getText(source);
      if (name === "Date") return { base: { kind: "date" }, nullable: false };
      if (raw.has(name)) return { base: { kind: "interface", name }, nullable: false };
      const alias = aliases.get(name);
      if (alias && !seen.has(name)) return convert(alias, new Set([...seen, name]));
    }
    return { base: { kind: "unknown" }, nullable: false };
  };

  const interfaces = new Map<string, Interface>();
  const flatten = (name: string, stack: string[] = []): Map<string, Member> => {
    const entry = raw.get(name);
    if (!entry || stack.includes(name)) return new Map();
    const members = new Map<string, Member>();
    for (const parent of entry.extends) {
      for (const [key, member] of flatten(parent, [...stack, name])) members.set(key, member);
    }
    for (const signature of entry.members) {
      const key = ts.isStringLiteral(signature.name)
        ? signature.name.text
        : signature.name.getText(source);
      members.set(key, {
        name: key,
        optional: signature.questionToken !== undefined,
        type: signature.type ? convert(signature.type) : { base: { kind: "unknown" }, nullable: true },
      });
    }
    return members;
  };
  for (const name of raw.keys()) {
    interfaces.set(name, { name, members: flatten(name) });
  }

  const render = (decl: Decl): string => {
    const base = decl.base;
    const text =
      base.kind === "interface"
        ? base.name
        : base.kind === "array"
          ? `${render(base.element)}[]`
          : base.kind === "map"
            ? `{ [key: string]: ${render(base.value)} }`
            : base.kind;
    return decl.nullable ? `${text} | null` : text;
  };

  return {
    interfaces,
    candidates(keys) {
      const wanted = new Set(keys);
      return [...interfaces.values()].filter((candidate) => {
        for (const key of wanted) if (!candidate.members.has(key)) return false;
        for (const member of candidate.members.values()) {
          if (!member.optional && !wanted.has(member.name)) return false;
        }
        return true;
      });
    },
    describe(owner, member) {
      return `${owner}.${member.name}${member.optional ? "?" : ""}: ${render(member.type)}`;
    },
  };
}

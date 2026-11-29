package main

import (
	"bytes"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eswan18/haruspex/api/internal/ops"
)

const header = `/*
 * GENERATED FILE. Do not edit it by hand.
 *
 * Written by cmd/gentypes from the Go types in api/internal/ops/types_*.go,
 * which implement docs/rewrite/API.md section 3 (the contract decides every
 * disagreement). To change a type, change the Go struct, its tags or its doc
 * comment, and regenerate:
 *
 *     make types                        (from the repository root), or
 *     go run ./cmd/gentypes -o ../web/src/api/types.gen.ts   (from api/)
 *
 * ` + "`make types-check`" + ` (` + "`go run ./cmd/gentypes -check ../web/src/api/types.gen.ts`" + `)
 * fails, with a diff, when this file is stale. Never declare a request or
 * response type anywhere else in web/src.
 *
 * A timestamp is a ` + "`DateTime`" + `, which is a real ` + "`Date`" + `: these types describe
 * values as components receive them, not the raw JSON. On the wire it is an
 * RFC 3339 string (API.md §1.7); the client (./client.ts, via ./dates.ts)
 * revives every response by member name, and ` + "`JSON.stringify`" + ` writes a
 * ` + "`Date`" + ` back out as one. The generator refuses a DateTime member whose name
 * the revival rule would miss.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a ` + "`Date`" + ` everywhere in the
 * frontend: see ./dates.ts for the one place the conversion happens.
 */
export type DateTime = Date;
`

var (
	timeType = reflect.TypeFor[time.Time]()
	enumType = reflect.TypeFor[ops.Enum]()
	// optionalType is how ops.Optional[T] (and ops.VoidedFlag, which decodes
	// itself the same way) is recognised, whatever T is.
	optionalType = reflect.TypeFor[interface{ OptionalType() reflect.Type }]()
)

// The client turns a response member into a Date by its NAME (isDateKey in
// web/src/api/dates.ts): a name ending in one of dateSuffixes, or one of
// extraDateKeys. render refuses a DateTime member the rule would miss (the
// frontend would hold a string typed as a Date) and a string member the rule
// would catch (a value that happened to look like a timestamp would become a
// Date). TestDateRuleMatchesTheClient keeps these lists equal to dates.ts.
var (
	dateSuffixes  = []string{"_at", "_date"}
	extraDateKeys = []string{"as_of", "start"}
)

// isDateKey is dates.ts's isDateKey.
func isDateKey(name string) bool {
	for _, s := range dateSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return slices.Contains(extraDateKeys, name)
}

// render writes the declarations for types, grouped under their sections in
// the order given, each with the doc comment its Go declaration has (docs
// may be nil: no comments).
//
// How a Go type becomes TypeScript:
//
//	a string type with Values()      export type Name = "a" | "b";
//	a struct                          export interface Name { ... }
//	an embedded registered struct     export interface Name extends Embedded { ... }
//	string / bool / any number        string / boolean / number
//	time.Time                         DateTime
//	*T                                T | null
//	[]T                               T[]
//	map[string]T                      { [key: string]: T }
//	ops.Optional[T]                   T | null (it must be omitempty)
//	json tag with omitempty           member?: ...
//	json:"-" or unexported            left out
//	a json name that is not a plain   written quoted: "competition.member_added": ...
//	identifier
//
// The ts struct tag adjusts a member for the client, as a comma-separated
// list. Each word must change something; one that changes nothing is an
// error, so a tag never claims what the Go type already says.
//
//	nonnull     an ops.Optional is written T, not T | null: the contract's
//	            type has no null. internal/api's decodeBody reads this word
//	            too, but only when it is the WHOLE tag: then it refuses a
//	            null with the generic 400.
//	acceptnull  (with nonnull) changes nothing in the TypeScript. It says the
//	            server lets a null through to the operation, which answers it
//	            itself (E27 voided: "voided must be true or false"); being
//	            there, it keeps the tag from being a bare nonnull.
//	required    the member is written without "?" although the Go field is
//	            omitempty: the server lets it be absent only to answer the
//	            absence its own way (E16 text: a field error; E22 forecast:
//	            403), so a client must always send it.
//	nullable    adds | null: the contract lets a client send null for a
//	            member the Go type cannot hold as null (E27 outcomes, a slice:
//	            null is "not supplied").
//	key=NAME    names a map's index signature: { [NAME: string]: T }.
//
// A field whose type is a struct or enum must be registered itself; an
// unregistered one is an error, so no type reaches the frontend unnamed.
func render(types []ops.WireType, docs docSet) ([]byte, error) {
	names := map[reflect.Type]string{}
	for _, wt := range types {
		if other, dup := names[wt.Type]; dup {
			return nil, fmt.Errorf("%s is registered twice (as %s and %s)", wt.Type, other, wt.Name)
		}
		names[wt.Type] = wt.Name
	}
	g := generator{names: names, docs: docs}

	var buf bytes.Buffer
	buf.WriteString(header)
	section := ""
	seen := map[string]bool{}
	for _, wt := range types {
		if seen[wt.Name] {
			return nil, fmt.Errorf("two types are both named %s", wt.Name)
		}
		seen[wt.Name] = true
		if wt.Section != section {
			section = wt.Section
			buf.WriteString("\n" + sectionBanner(section) + "\n")
		}
		decl, err := g.declaration(wt)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", wt.Name, err)
		}
		buf.WriteString("\n" + decl)
	}
	return buf.Bytes(), nil
}

// lineWidth is the width the output is laid out for, as a formatter would.
const lineWidth = 80

// bannerWidth is a section banner's width, the hand-written file's.
const bannerWidth = 77

// sectionBanner is "// --- §3.3 Competitions and members ----…", padded with
// dashes to bannerWidth.
func sectionBanner(section string) string {
	s := "// --- §" + section + " "
	pad := max(bannerWidth-utf8.RuneCountInString(s), 3)
	return s + strings.Repeat("-", pad)
}

type generator struct {
	names map[reflect.Type]string
	docs  docSet
}

func (g generator) declaration(wt ops.WireType) (string, error) {
	t := wt.Type
	td := g.docs.of(t)
	renames := map[string]string{}
	if t.Name() != wt.Name {
		renames[t.Name()] = wt.Name
	}

	if t.Implements(enumType) {
		if t.Kind() != reflect.String {
			return "", fmt.Errorf("an enum must be a string type, not %s", t.Kind())
		}
		values := reflect.Zero(t).Interface().(ops.Enum).Values()
		if len(values) == 0 {
			return "", fmt.Errorf("enum has no values")
		}
		quoted := make([]string, len(values))
		for i, v := range values {
			quoted[i] = strconv.Quote(v)
		}
		head := "export type " + wt.Name + " ="
		decl := head + " " + strings.Join(quoted, " | ") + ";\n"
		if len(decl)-1 > lineWidth {
			decl = head + "\n  | " + strings.Join(quoted, "\n  | ") + ";\n"
		}
		return jsdoc(renameIdents(td.doc, renames), "") + decl, nil
	}
	if t.Kind() != reflect.Struct {
		return "", fmt.Errorf("only structs and string enums can be registered, not %s", t.Kind())
	}

	// A field's Go name means nothing to a TypeScript reader: in the doc
	// comments it becomes the member's name.
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if f.Anonymous || !f.IsExported() || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		renames[f.Name] = "`" + name + "`"
	}

	var extends []string
	var members []string
	for i := range t.NumField() {
		f := t.Field(i)
		tag, tagged := f.Tag.Lookup("json")
		if f.Anonymous && !tagged {
			// An embedded struct's members are flattened by encoding/json;
			// in TypeScript that is "extends".
			name, ok := g.names[f.Type]
			if !ok || f.Type.Kind() != reflect.Struct {
				return "", fmt.Errorf("embedded field %s is not a registered struct", f.Name)
			}
			extends = append(extends, name)
			continue
		}
		if !f.IsExported() || tag == "-" {
			continue
		}
		member, err := g.member(f, tag)
		if err != nil {
			return "", fmt.Errorf("field %s: %w", f.Name, err)
		}
		members = append(members, jsdoc(renameIdents(td.fields[f.Name], renames), "  ")+member)
	}

	head := "export interface " + wt.Name
	if len(extends) > 0 {
		head += " extends " + strings.Join(extends, ", ")
	}
	return jsdoc(renameIdents(td.doc, renames), "") + head + " {\n" + strings.Join(members, "") + "}\n", nil
}

// member is one line of an interface: `  name?: T;`.
func (g generator) member(f reflect.StructField, jsonTag string) (string, error) {
	name, options, _ := strings.Cut(jsonTag, ",")
	if name == "" {
		name = f.Name
	}
	omitempty := strings.Contains(","+options+",", ",omitempty,")
	opts, err := parseTS(f.Tag.Get("ts"))
	if err != nil {
		return "", err
	}

	ft := f.Type
	value := ft // the Go type of the member's value, seen through an Optional
	var ts string
	if ft.Implements(optionalType) {
		if !omitempty {
			return "", fmt.Errorf("an Optional must be tagged omitempty")
		}
		value = reflect.Zero(ft).Interface().(interface{ OptionalType() reflect.Type }).OptionalType()
		if ts, err = g.typeOf(value); err != nil {
			return "", err
		}
		if !opts.nonnull {
			ts += " | null"
		}
	} else {
		if opts.nonnull {
			return "", fmt.Errorf(`ts:"nonnull" is for an ops.Optional, not a %s (which is nullable only as a pointer)`, ft)
		}
		if ts, err = g.typeOf(ft); err != nil {
			return "", err
		}
	}
	if opts.nullable {
		if strings.HasSuffix(ts, " | null") {
			return "", fmt.Errorf(`ts:"nullable" on a member that is already nullable`)
		}
		ts += " | null"
	}
	if opts.required && !omitempty {
		return "", fmt.Errorf(`ts:"required" on a member that is already required (no omitempty)`)
	}
	if opts.key != "" {
		if ft.Kind() != reflect.Map {
			return "", fmt.Errorf(`ts:"key=%s" on a member that is not a map`, opts.key)
		}
		ts = strings.Replace(ts, "[key: string]", "["+opts.key+": string]", 1)
	}
	if err := checkDateName(name, value); err != nil {
		return "", err
	}

	mark := ""
	if omitempty && !opts.required {
		mark = "?"
	}
	return fmt.Sprintf("  %s%s: %s;\n", memberName(name), mark, ts), nil
}

// checkDateName refuses a member whose name and type disagree with the
// client's revival rule (see dateSuffixes).
func checkDateName(name string, value reflect.Type) error {
	base := value
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	switch {
	case base == timeType && !isDateKey(name):
		return fmt.Errorf("%q is a DateTime, but web/src/api/dates.ts revives a member into a Date only when its name ends in %s or is one of %s; rename it or extend that rule (and extraDateKeys here)",
			name, strings.Join(dateSuffixes, " or "), strings.Join(extraDateKeys, ", "))
	case base.Kind() == reflect.String && isDateKey(name):
		return fmt.Errorf("%q is a string, but its name is one web/src/api/dates.ts revives into a Date", name)
	case (base.Kind() == reflect.Slice || base.Kind() == reflect.Map) && containsTime(base.Elem()):
		return fmt.Errorf("%q holds DateTimes in a list or map, which web/src/api/dates.ts does not revive", name)
	}
	return nil
}

func containsTime(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	return t == timeType
}

// tsOptions is a parsed ts struct tag; render's comment says what each word
// does.
type tsOptions struct {
	nonnull, acceptnull, required, nullable bool
	key                                     string
}

func parseTS(tag string) (tsOptions, error) {
	var o tsOptions
	if tag == "" {
		return o, nil
	}
	for _, word := range strings.Split(tag, ",") {
		switch word = strings.TrimSpace(word); {
		case word == "nonnull":
			o.nonnull = true
		case word == "acceptnull":
			o.acceptnull = true
		case word == "required":
			o.required = true
		case word == "nullable":
			o.nullable = true
		case strings.HasPrefix(word, "key=") && len(word) > len("key="):
			o.key = strings.TrimPrefix(word, "key=")
		default:
			return o, fmt.Errorf("unknown ts tag word %q in %q", word, tag)
		}
	}
	if o.acceptnull && !o.nonnull {
		return o, fmt.Errorf(`ts:"acceptnull" means something only beside nonnull, in %q`, tag)
	}
	if o.nonnull && o.nullable {
		return o, fmt.Errorf(`ts tag %q is both nonnull and nullable`, tag)
	}
	return o, nil
}

var plainIdentifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// memberName is name as a TypeScript property name: bare when it is a plain
// identifier, else a string literal ("competition.member_added").
func memberName(name string) string {
	if plainIdentifier.MatchString(name) {
		return name
	}
	return strconv.Quote(name)
}

// typeOf is the TypeScript for a field's Go type.
func (g generator) typeOf(t reflect.Type) (string, error) {
	if name, ok := g.names[t]; ok {
		return name, nil
	}
	if t == timeType {
		return "DateTime", nil
	}
	switch t.Kind() {
	case reflect.String:
		if t.Implements(enumType) {
			return "", fmt.Errorf("enum %s is not registered", t)
		}
		return "string", nil
	case reflect.Bool:
		return "boolean", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.Pointer:
		inner, err := g.typeOf(t.Elem())
		if err != nil {
			return "", err
		}
		return inner + " | null", nil
	case reflect.Slice:
		inner, err := g.typeOf(t.Elem())
		if err != nil {
			return "", err
		}
		if strings.Contains(inner, " ") {
			inner = "(" + inner + ")"
		}
		return inner + "[]", nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return "", fmt.Errorf("map key must be a string, not %s", t.Key())
		}
		inner, err := g.typeOf(t.Elem())
		if err != nil {
			return "", err
		}
		return "{ [key: string]: " + inner + " }", nil
	case reflect.Struct:
		return "", fmt.Errorf("struct %s is not registered", t)
	}
	return "", fmt.Errorf("no TypeScript for %s", t)
}

var goIdentifier = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// renameIdents rewrites the Go names in a doc comment that a TypeScript
// reader never sees: a field's Go name becomes its member name in
// backticks, and the type's own name its TypeScript name where the two
// differ (Code is ErrorCode).
func renameIdents(text string, renames map[string]string) string {
	if text == "" || len(renames) == 0 {
		return text
	}
	return goIdentifier.ReplaceAllStringFunc(text, func(w string) string {
		if r, ok := renames[w]; ok {
			return r
		}
		return w
	})
}

// jsdoc writes text as a doc comment at the given indent: on one line when
// it is one short line, else as a block. "" writes nothing.
func jsdoc(text, indent string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\t", "    "))
	if text == "" {
		return ""
	}
	text = strings.ReplaceAll(text, "*/", `*\/`)
	lines := strings.Split(text, "\n")
	if len(lines) == 1 && len(indent)+len("/** ")+len(lines[0])+len(" */") <= lineWidth {
		return indent + "/** " + lines[0] + " */\n"
	}
	var b strings.Builder
	b.WriteString(indent + "/**\n")
	for _, l := range lines {
		if l = strings.TrimRight(l, " "); l == "" {
			b.WriteString(indent + " *\n")
		} else {
			b.WriteString(indent + " * " + l + "\n")
		}
	}
	b.WriteString(indent + " */\n")
	return b.String()
}

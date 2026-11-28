package main

import (
	"bytes"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

const header = `/*
 * GENERATED FILE. Do not edit.
 *
 * Written by ` + "`go run ./cmd/gentypes`" + ` (from api/) out of the Go types in
 * api/internal/ops/types_*.go, which implement docs/rewrite/API.md section 3.
 * To change a type, change the Go struct and regenerate; CI fails when this
 * file is stale. Never declare a request or response type anywhere else in
 * web/src.
 *
 * A timestamp is a DateTime, which is a real Date: these types describe
 * values as components receive them, not the raw JSON. On the wire it is an
 * RFC 3339 string (API.md section 1.7); the client revives every response.
 */

/**
 * A timestamp. An RFC 3339 string on the wire, a Date everywhere in the
 * frontend.
 */
export type DateTime = Date;
`

var (
	timeType = reflect.TypeFor[time.Time]()
	enumType = reflect.TypeFor[ops.Enum]()
	// optionalType is how ops.Optional[T] is recognised, whatever T is.
	optionalType = reflect.TypeFor[interface{ OptionalType() reflect.Type }]()
)

// render writes the declarations for types, grouped under their sections in
// the order given.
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
//	map[string]T                      { [key: string]: T }   (`ts:"key=field"`: [field: string])
//	ops.Optional[T]                   member?: T | null   (`ts:"nonnull"`: member?: T)
//	json tag with omitempty           member?: ...
//	json:"-" or unexported            left out
//
// A field whose type is a struct or enum must be registered itself; an
// unregistered one is an error, so no type reaches the frontend unnamed.
func render(types []ops.WireType) ([]byte, error) {
	names := map[reflect.Type]string{}
	for _, wt := range types {
		if other, dup := names[wt.Type]; dup {
			return nil, fmt.Errorf("%s is registered twice (as %s and %s)", wt.Type, other, wt.Name)
		}
		names[wt.Type] = wt.Name
	}
	g := generator{names: names}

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
			fmt.Fprintf(&buf, "\n// --- %s ---\n", section)
		}
		decl, err := g.declaration(wt)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", wt.Name, err)
		}
		buf.WriteString("\n" + decl)
	}
	return buf.Bytes(), nil
}

type generator struct {
	names map[reflect.Type]string
}

func (g generator) declaration(wt ops.WireType) (string, error) {
	t := wt.Type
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
		return fmt.Sprintf("export type %s = %s;\n", wt.Name, strings.Join(quoted, " | ")), nil
	}
	if t.Kind() != reflect.Struct {
		return "", fmt.Errorf("only structs and string enums can be registered, not %s", t.Kind())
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
		name, options, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		optional := strings.Contains(","+options+",", ",omitempty,")

		ft := f.Type
		var ts string
		var err error
		if ft.Implements(optionalType) {
			inner := reflect.Zero(ft).Interface().(interface{ OptionalType() reflect.Type }).OptionalType()
			if !optional {
				return "", fmt.Errorf("field %s is an Optional and must be tagged omitempty", f.Name)
			}
			if ts, err = g.typeOf(inner); err != nil {
				return "", fmt.Errorf("field %s: %w", f.Name, err)
			}
			if f.Tag.Get("ts") != "nonnull" {
				ts += " | null"
			}
		} else if ts, err = g.typeOf(ft); err != nil {
			return "", fmt.Errorf("field %s: %w", f.Name, err)
		}
		// `ts:"key=field"` names a map's index signature, which is all a
		// reader of the declaration sees of what the keys are.
		if key, ok := strings.CutPrefix(f.Tag.Get("ts"), "key="); ok {
			ts = strings.Replace(ts, "[key: string]", "["+key+": string]", 1)
		}
		mark := ""
		if optional {
			mark = "?"
		}
		members = append(members, fmt.Sprintf("  %s%s: %s;\n", name, mark, ts))
	}

	head := "export interface " + wt.Name
	if len(extends) > 0 {
		head += " extends " + strings.Join(extends, ", ")
	}
	return head + " {\n" + strings.Join(members, "") + "}\n", nil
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

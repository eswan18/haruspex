package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/eswan18/haruspex/api/internal/rules"
)

// The old tools declared their inputs and outputs as Zod 4 schemas, and the
// old SDK did two things with them that clients can see: it listed them as
// JSON Schema (z.toJSONSchema, draft 2020-12) in tools/list, and it validated
// every tools/call against them, answering a bad call with Zod's issue text.
//
// This file describes a schema once, as a small tree of the Zod types the
// old code used, and derives both from it: json() writes the JSON Schema the
// old SDK listed, member for member and in the same order, and check()
// produces the same issues, with the same messages and order, as Zod did.
// Only the parts of Zod the seven tools used are here.
//
// testdata/oldsdk holds the scripts that captured the old SDK's output; the
// golden file and the validation vectors in the tests came from them.

// jsonSchemaDialect is the $schema the old SDK put at the top of every
// listed schema.
const jsonSchemaDialect = "https://json-schema.org/draft/2020-12/schema"

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER: z.number().int()
// meant "a safe integer", and its listed bounds and error messages say so.
const maxSafeInteger = 9007199254740991

// isoDateTimePattern is the regular expression behind Zod 4's
// z.iso.datetime({ offset: true }): a calendar-valid date, "T", a time with
// seconds and optional fraction, and "Z" or a +hh:mm / -hh:mm offset. It is
// both listed (as "pattern") and enforced, as it was. RE2 reads it exactly
// as JavaScript did: \d is ASCII only and $ is the end of the input.
const isoDateTimePattern = `^(?:(?:\d\d[2468][048]|\d\d[13579][26]|\d\d0[48]|[02468][048]00|[13579][26]00)-02-29|\d{4}-(?:(?:0[13578]|1[02])-(?:0[1-9]|[12]\d|3[01])|(?:0[469]|11)-(?:0[1-9]|[12]\d|30)|(?:02)-(?:0[1-9]|1\d|2[0-8])))T(?:(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(?:Z|([+-](?:[01]\d|2[0-3]):[0-5]\d)))$`

var isoDateTime = regexp.MustCompile(isoDateTimePattern)

// object is a JSON object written with its members in the order given. Go
// maps sort their keys; the old SDK's output did not, and keeping its order
// makes the listed schemas byte-identical to the old ones.
type object []member

type member struct {
	key   string
	value any
}

// MarshalJSON writes the members in order, without escaping HTML
// characters (JavaScript's JSON.stringify did not).
func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := marshalJS(m.key)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		value, err := marshalJS(m.value)
		if err != nil {
			return nil, fmt.Errorf("schema member %q: %w", m.key, err)
		}
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// zType is one node of a schema: a Zod type the old code used.
type zType interface {
	// json is the JSON Schema for the node. output is true for an output
	// schema, where z.toJSONSchema closed every object
	// (additionalProperties: false); input schemas leave objects open,
	// since Zod stripped unknown keys rather than refusing them.
	json(output bool) object
	// check validates v, appending Zod's issues. v is a value as decoded by
	// decodeJS, or absent when present is false (JavaScript's undefined).
	// It reports whether the result is "aborted" in Zod's sense: some issue
	// was a type mismatch rather than a failed refinement. Only unions look
	// at it.
	check(v any, present bool, path []string, issues *[]issue) (aborted bool)
}

// issue is one Zod issue: where, and Zod's message.
type issue struct {
	path    []string
	message string
}

// formatIssues joins issues as the old SDK did: "path.to.field: message",
// separated by ", ", with no path prefix for an issue at the root.
func formatIssues(issues []issue) string {
	parts := make([]string, len(issues))
	for i, is := range issues {
		if len(is.path) == 0 {
			parts[i] = is.message
		} else {
			parts[i] = strings.Join(is.path, ".") + ": " + is.message
		}
	}
	return strings.Join(parts, ", ")
}

// receivedType is the name Zod 4 gave a value in "received ..." messages.
func receivedType(v any, present bool) string {
	if !present {
		return "undefined"
	}
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		switch {
		case math.IsInf(x, 1):
			return "Infinity"
		case math.IsInf(x, -1):
			return "-Infinity"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func withPath(path []string, more string) []string {
	out := make([]string, len(path), len(path)+1)
	copy(out, path)
	return append(out, more)
}

func invalidType(path []string, expected string, v any, present bool) issue {
	return issue{path: path, message: "Invalid input: expected " + expected + ", received " + receivedType(v, present)}
}

// zNumber is z.number(), optionally .int(), .min(n) and .max(n).
type zNumber struct {
	integer  bool
	min, max *float64
}

func zInt() zNumber     { return zNumber{integer: true} }
func zNumberT() zNumber { return zNumber{} }

// between adds .min(lo).max(hi).
func (n zNumber) between(lo, hi float64) zNumber {
	n.min, n.max = &lo, &hi
	return n
}

func (n zNumber) json(bool) object {
	if !n.integer {
		return object{{"type", "number"}}
	}
	// An explicit bound replaces the safe-integer one in the listing.
	lo, hi := float64(-maxSafeInteger), float64(maxSafeInteger)
	if n.min != nil {
		lo = *n.min
	}
	if n.max != nil {
		hi = *n.max
	}
	return object{{"type", "integer"}, {"minimum", jsNumber(lo)}, {"maximum", jsNumber(hi)}}
}

func (n zNumber) check(v any, present bool, path []string, issues *[]issue) bool {
	f, ok := v.(float64)
	if !present || !ok || math.IsInf(f, 0) || math.IsNaN(f) {
		*issues = append(*issues, invalidType(path, "number", v, present))
		return true
	}
	if n.integer {
		if f != math.Trunc(f) {
			*issues = append(*issues, issue{path, "Invalid input: expected int, received number"})
			return true
		}
		if f > maxSafeInteger {
			*issues = append(*issues, issue{path, "Too big: expected int to be <=" + strconv.Itoa(maxSafeInteger)})
		}
		if f < -maxSafeInteger {
			*issues = append(*issues, issue{path, "Too small: expected int to be >=-" + strconv.Itoa(maxSafeInteger)})
		}
	}
	if n.min != nil && f < *n.min {
		*issues = append(*issues, issue{path, "Too small: expected number to be >=" + jsNumberText(*n.min)})
	}
	if n.max != nil && f > *n.max {
		*issues = append(*issues, issue{path, "Too big: expected number to be <=" + jsNumberText(*n.max)})
	}
	return false
}

// zString is z.string(), optionally .min(n), or z.iso.datetime({offset: true}).
type zString struct {
	minLength int
	datetime  bool
}

func zStr() zString            { return zString{} }
func zStrMin(n int) zString    { return zString{minLength: n} }
func zDateTimeOffset() zString { return zString{datetime: true} }
func (s zString) json(bool) object {
	if s.datetime {
		return object{{"type", "string"}, {"format", "date-time"}, {"pattern", isoDateTimePattern}}
	}
	o := object{{"type", "string"}}
	if s.minLength > 0 {
		o = append(o, member{"minLength", s.minLength})
	}
	return o
}

func (s zString) check(v any, present bool, path []string, issues *[]issue) bool {
	str, ok := v.(string)
	if !present || !ok {
		*issues = append(*issues, invalidType(path, "string", v, present))
		return true
	}
	// Zod measured .length, in UTF-16 code units.
	if s.minLength > 0 && rules.TextLength(str) < s.minLength {
		*issues = append(*issues, issue{path, fmt.Sprintf("Too small: expected string to have >=%d characters", s.minLength)})
	}
	if s.datetime && !isoDateTime.MatchString(str) {
		*issues = append(*issues, issue{path, "Invalid ISO datetime"})
	}
	return false
}

// zBool is z.boolean().
type zBool struct{}

func (zBool) json(bool) object { return object{{"type", "boolean"}} }

func (zBool) check(v any, present bool, path []string, issues *[]issue) bool {
	if _, ok := v.(bool); !present || !ok {
		*issues = append(*issues, invalidType(path, "boolean", v, present))
		return true
	}
	return false
}

// zEnum is z.enum([...]) over strings.
type zEnum []string

func (e zEnum) json(bool) object {
	return object{{"type", "string"}, {"enum", []string(e)}}
}

func (e zEnum) check(v any, present bool, path []string, issues *[]issue) bool {
	if s, ok := v.(string); present && ok {
		for _, want := range e {
			if s == want {
				return false
			}
		}
	}
	quoted := make([]string, len(e))
	for i, value := range e {
		quoted[i] = `"` + value + `"`
	}
	*issues = append(*issues, issue{path, "Invalid option: expected one of " + strings.Join(quoted, "|")})
	return true
}

// zUnion is z.union([...]).
type zUnion []zType

func (u zUnion) json(output bool) object {
	options := make([]object, len(u))
	for i, t := range u {
		options[i] = t.json(output)
	}
	return object{{"anyOf", options}}
}

// check follows Zod 4's union: the first option that passes wins; failing
// that, if exactly one option failed only on refinements (a too-short
// string, an out-of-range integer) its issues are the answer; otherwise the
// whole value is "Invalid input".
func (u zUnion) check(v any, present bool, path []string, issues *[]issue) bool {
	type result struct {
		issues  []issue
		aborted bool
	}
	results := make([]result, len(u))
	for i, t := range u {
		var got []issue
		aborted := t.check(v, present, path, &got)
		if len(got) == 0 {
			return false
		}
		results[i] = result{got, aborted}
	}
	var nonAborted []result
	for _, r := range results {
		if !r.aborted {
			nonAborted = append(nonAborted, r)
		}
	}
	if len(nonAborted) == 1 {
		*issues = append(*issues, nonAborted[0].issues...)
		return false
	}
	*issues = append(*issues, issue{path, "Invalid input"})
	return true
}

// zArray is z.array(item).
type zArray struct{ item zType }

func (a zArray) json(output bool) object {
	return object{{"type", "array"}, {"items", a.item.json(output)}}
}

func (a zArray) check(v any, present bool, path []string, issues *[]issue) bool {
	items, ok := v.([]any)
	if !present || !ok {
		*issues = append(*issues, invalidType(path, "array", v, present))
		return true
	}
	aborted := false
	for i, item := range items {
		if a.item.check(item, true, withPath(path, strconv.Itoa(i)), issues) {
			aborted = true
		}
	}
	return aborted
}

// zNullable is .nullable(). z.toJSONSchema wrote a nullable primitive as a
// type list and anything else as anyOf with null.
type zNullable struct{ inner zType }

func (n zNullable) json(output bool) object {
	inner := n.inner.json(output)
	if len(inner) == 1 && inner[0].key == "type" {
		if t, ok := inner[0].value.(string); ok {
			return object{{"type", []string{t, "null"}}}
		}
	}
	return object{{"anyOf", []object{inner, {{"type", "null"}}}}}
}

func (n zNullable) check(v any, present bool, path []string, issues *[]issue) bool {
	if present && v == nil {
		return false
	}
	return n.inner.check(v, present, path, issues)
}

// field is one key of a z.object.
type field struct {
	name        string
	t           zType
	optional    bool
	description string // .describe(...)
}

// zObject is z.object({...}). Unknown keys are ignored, as Zod stripped
// them.
type zObject []field

func (o zObject) json(output bool) object {
	properties := object{}
	var required []string
	for _, f := range o {
		schema := f.t.json(output)
		if f.description != "" {
			// z.toJSONSchema put the description first.
			schema = append(object{{"description", f.description}}, schema...)
		}
		properties = append(properties, member{f.name, schema})
		if !f.optional {
			required = append(required, f.name)
		}
	}
	out := object{{"type", "object"}, {"properties", properties}}
	if len(required) > 0 {
		out = append(out, member{"required", required})
	}
	if output {
		out = append(out, member{"additionalProperties", false})
	}
	return out
}

func (o zObject) check(v any, present bool, path []string, issues *[]issue) bool {
	m, ok := v.(map[string]any)
	if !present || !ok {
		*issues = append(*issues, invalidType(path, "object", v, present))
		return true
	}
	aborted := false
	for _, f := range o {
		value, has := m[f.name]
		if !has && f.optional {
			continue
		}
		if f.t.check(value, has, withPath(path, f.name), issues) {
			aborted = true
		}
	}
	return aborted
}

// inputSchema is a tool's input schema as tools/list showed it: the SDK put
// "type" ahead of the dialect.
func inputSchema(o zObject) object {
	schema := o.json(false)
	return append(object{schema[0], {"$schema", jsonSchemaDialect}}, schema[1:]...)
}

// outputSchema is a tool's output schema as tools/list showed it.
func outputSchema(o zObject) object {
	return append(object{{"$schema", jsonSchemaDialect}}, o.json(true)...)
}

// decodeJS decodes JSON as JavaScript's JSON.parse would for these
// purposes: numbers become float64 by correct rounding (so 9007199254740993
// reads as 9007199254740992, and 1e400 as +Inf), later duplicate keys win,
// and objects become maps.
func decodeJS(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return numbersToFloat(v), nil
}

func numbersToFloat(v any) any {
	switch x := v.(type) {
	case json.Number:
		// ParseFloat returns ±Inf with a range error for an overflow, which
		// is what JSON.parse gives; the error itself is not interesting.
		f, _ := strconv.ParseFloat(string(x), 64)
		return f
	case []any:
		for i := range x {
			x[i] = numbersToFloat(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = numbersToFloat(x[k])
		}
	}
	return v
}

// jsNumber is a float that marshals as JavaScript would print it: an
// integral value without a fraction.
type jsNumber float64

func (n jsNumber) MarshalJSON() ([]byte, error) { return []byte(jsNumberText(float64(n))), nil }

func jsNumberText(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// marshalJS is json.Marshal without HTML escaping and without the trailing
// newline an Encoder adds: the bytes JSON.stringify produced, except that Go
// writes U+2028 and U+2029 as escapes (see jsonText).
func marshalJS(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

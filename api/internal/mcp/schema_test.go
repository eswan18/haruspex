package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// goldenTool is one tool of testdata/tools.golden.json: the tools/list
// entry the old server gave a site admin, captured from the old SDK running
// lib/mcp/server.ts's own Zod definitions (testdata/oldsdk/capture.mjs) and
// checked against those definitions by hand. The schemas are kept raw so
// their member order can be compared too.
type goldenTool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	Annotations  json.RawMessage `json:"annotations"`
	OutputSchema json.RawMessage `json:"outputSchema"`
}

func loadGolden(t *testing.T) []goldenTool {
	t.Helper()
	raw, err := os.ReadFile("testdata/tools.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Tools []goldenTool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	return golden.Tools
}

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func marshalCompact(t *testing.T, v any) string {
	t.Helper()
	raw, err := marshalJS(v)
	if err != nil {
		t.Fatal(err)
	}
	return compact(t, raw)
}

func decodeAny(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// knownAnnotationDifference is the one listed difference from the old
// tools/list: the Go SDK always writes idempotentHint, so the read tools,
// whose old annotations left it out, carry idempotentHint: false (the
// default meaning of leaving it out).
func knownAnnotationDifference(old map[string]any) map[string]any {
	if _, ok := old["idempotentHint"]; !ok {
		old["idempotentHint"] = false
	}
	return old
}

// The tools, their order, names, titles, descriptions and both schemas are
// the old server's byte for byte.
func TestToolDeclarationsMatchTheOldServer(t *testing.T) {
	golden := loadGolden(t)
	if len(golden) != len(toolDefs) {
		t.Fatalf("%d tools declared, the old admin list had %d", len(toolDefs), len(golden))
	}
	for i, want := range golden {
		d := toolDefs[i]
		t.Run(want.Name, func(t *testing.T) {
			if string(d.name) != want.Name {
				t.Fatalf("tool %d is %q, want %q (registration order)", i, d.name, want.Name)
			}
			if d.title != want.Title {
				t.Errorf("title = %q\nwant  %q", d.title, want.Title)
			}
			if d.description != want.Description {
				t.Errorf("description = %q\nwant        %q", d.description, want.Description)
			}
			if got, w := marshalCompact(t, inputSchema(d.input)), compact(t, want.InputSchema); got != w {
				t.Errorf("input schema:\n got %s\nwant %s", got, w)
			}
			if got, w := marshalCompact(t, outputSchema(d.output)), compact(t, want.OutputSchema); got != w {
				t.Errorf("output schema:\n got %s\nwant %s", got, w)
			}
			gotAnnotations := decodeAny(t, []byte(marshalCompact(t, d.annotations)))
			wantAnnotations := knownAnnotationDifference(decodeAny(t, want.Annotations).(map[string]any))
			if !reflect.DeepEqual(gotAnnotations, wantAnnotations) {
				t.Errorf("annotations = %v, want %v", gotAnnotations, wantAnnotations)
			}
			wantAdmin := want.Name == "list_suggested_props"
			if d.adminOnly != wantAdmin {
				t.Errorf("adminOnly = %v", d.adminOnly)
			}
			wantScope := "haruspex:read"
			if want.Name == "create_prop" || want.Name == "resolve_prop" {
				wantScope = "haruspex:write"
			}
			if d.scope != wantScope {
				t.Errorf("scope = %q, want %q", d.scope, wantScope)
			}
		})
	}
}

// zodVector is one line of testdata/zod_vectors.jsonl: arguments, and the
// text Zod produced for them in the old SDK (testdata/oldsdk/vectors.mjs),
// "" when they passed.
type zodVector struct {
	Tool  string `json:"tool"`
	Args  string `json:"args"`
	Error string `json:"error"`
}

// Every vector the old SDK's Zod validation produced is reproduced: the
// same issues, in the same order, in the same words.
func TestArgumentValidationMatchesZod(t *testing.T) {
	f, err := os.Open("testdata/zod_vectors.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	defs := map[string]toolDef{}
	for _, d := range toolDefs {
		defs[string(d.name)] = d
	}
	scanner := bufio.NewScanner(f)
	n := 0
	for scanner.Scan() {
		var v zodVector
		if err := json.Unmarshal(scanner.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		n++
		d, ok := defs[v.Tool]
		if !ok {
			t.Fatalf("unknown tool %q", v.Tool)
		}
		_, got := validateArguments(d, json.RawMessage(v.Args))
		if got != v.Error {
			t.Errorf("%s %s:\n got %q\nwant %q", v.Tool, v.Args, got, v.Error)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 100 {
		t.Fatalf("only %d vectors read", n)
	}
}

// Arguments the SDK passes as absent or null are an empty object, as the
// old SDK's "args ?? {}" made them; anything else that is not an object is
// Zod's root-level refusal (testdata/zod_vectors.jsonl has "[]" and "5").
func TestAbsentArgumentsAreAnEmptyObject(t *testing.T) {
	d := toolDefs[1] // list_categories
	for _, raw := range []string{"", "null"} {
		if args, problem := validateArguments(d, json.RawMessage(raw)); problem != "" || args == nil {
			t.Errorf("%q: args %v, problem %q", raw, args, problem)
		}
	}
	if _, problem := validateArguments(toolDefs[3], nil); problem != "prop_id: Invalid input: expected number, received undefined" {
		t.Errorf("get_prop with no arguments: %q", problem)
	}
}

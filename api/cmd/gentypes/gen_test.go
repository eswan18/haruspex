package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

type colour string

func (colour) Values() []string { return []string{"red", "blue"} }

type inner struct {
	ID int64 `json:"id"`
}

type sample struct {
	inner
	Name     string                  `json:"name"`
	When     time.Time               `json:"when"`
	Maybe    *time.Time              `json:"maybe"`
	Colour   colour                  `json:"colour"`
	Colours  []colour                `json:"colours"`
	Nullable []*string               `json:"nullable"`
	Fields   map[string][]string     `json:"fields,omitempty"`
	Patch    ops.Optional[time.Time] `json:"patch,omitempty"`
	Rename   ops.Optional[string]    `json:"rename,omitempty" ts:"nonnull"`
	Score    float64                 `json:"score"`
	Flag     bool                    `json:"flag,omitempty"`
	Hidden   string                  `json:"-"`
	private  int
}

func wire(section, name string, v any) ops.WireType {
	return ops.WireType{Section: section, Name: name, Type: reflect.TypeOf(v)}
}

func TestRender(t *testing.T) {
	_ = sample{}.private
	out, err := render([]ops.WireType{
		wire("1 Enums", "Colour", colour("")),
		wire("2 Shapes", "Inner", inner{}),
		wire("2 Shapes", "Sample", sample{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"export type DateTime = Date;\n",
		"\n// --- 1 Enums ---\n\nexport type Colour = \"red\" | \"blue\";\n",
		"\n// --- 2 Shapes ---\n\nexport interface Inner {\n  id: number;\n}\n",
		`export interface Sample extends Inner {
  name: string;
  when: DateTime;
  maybe: DateTime | null;
  colour: Colour;
  colours: Colour[];
  nullable: (string | null)[];
  fields?: { [key: string]: string[] };
  patch?: DateTime | null;
  rename?: string;
  score: number;
  flag?: boolean;
}
`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks:\n%s\n--- output ---\n%s", want, got)
		}
	}
	if strings.Contains(got, "Hidden") || strings.Contains(got, "private") {
		t.Errorf("a hidden field was written:\n%s", got)
	}
}

func TestRenderRefusesWhatItCannotName(t *testing.T) {
	type holder struct {
		In inner `json:"in"`
	}
	type badOptional struct {
		P ops.Optional[string] `json:"p"`
	}
	cases := map[string][]ops.WireType{
		"an unregistered struct field":  {wire("s", "Holder", holder{})},
		"an Optional without omitempty": {wire("s", "Bad", badOptional{})},
		"the same name twice":           {wire("s", "X", inner{}), wire("s", "X", holder{})},
		"the same type twice":           {wire("s", "A", inner{}), wire("s", "B", inner{})},
		"a bare number":                 {wire("s", "N", 7)},
	}
	for name, types := range cases {
		if _, err := render(types); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The real registry must always render: a type added to ops with a field the
// generator cannot express should fail here, not in the frontend build.
func TestRenderTheRegistry(t *testing.T) {
	out, err := render(ops.WireTypes())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`export type CompetitionRole = "admin" | "forecaster";`,
		"export interface CompetitionWithRole extends Competition {",
		"  forecasts_open_date?: DateTime | null;",
		"export interface Category {",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("registry output lacks %q", want)
		}
	}
}

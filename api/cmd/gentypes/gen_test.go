package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// colour is a test enum.
type colour string

func (colour) Values() []string { return []string{"red", "blue"} }

// longEnum is an enum too long for one line.
type longEnum string

func (longEnum) Values() []string {
	return []string{"first.value.here", "second.value.here", "third.value.here", "fourth.value"}
}

// inner is embedded in Sample.
type inner struct {
	ID int64 `json:"id"`
}

// sample has one field of each kind the generator knows. Name is a plain
// string and Maybe is not.
type sample struct {
	inner
	// Name is the name; Maybe is renamed here too.
	Name     string                  `json:"name"`
	When     time.Time               `json:"created_at"`
	Maybe    *time.Time              `json:"maybe_date"`
	Colour   colour                  `json:"colour"`
	Colours  []colour                `json:"colours"`
	Nullable []*string               `json:"nullable"`
	Fields   map[string][]string     `json:"fields,omitempty" ts:"key=field"`
	Patch    ops.Optional[time.Time] `json:"patch_date,omitempty"`
	Rename   ops.Optional[string]    `json:"rename,omitempty" ts:"nonnull"`
	Score    float64                 `json:"score"`
	Flag     bool                    `json:"flag,omitempty"`
	Hidden   string                  `json:"-"`
	private  int
}

// tagged exercises the ts words that change a request member for a client.
type tagged struct {
	Text     string                `json:"text,omitempty" ts:"required"`
	Value    ops.Optional[float64] `json:"value,omitempty" ts:"nonnull,required"`
	List     []int64               `json:"list,omitempty" ts:"nullable"`
	Lenient  ops.Optional[bool]    `json:"lenient,omitempty" ts:"nonnull,acceptnull"`
	Optional ops.Optional[string]  `json:"optional,omitempty"`
}

// dotted has member names that are not identifiers.
type dotted struct {
	MemberAdded bool   `json:"competition.member_added"`
	Dash        string `json:"with-dash"`
	Digit       int64  `json:"1st"`
	Plain       bool   `json:"plain_$name"`
}

func wire(section, name string, v any) ops.WireType {
	return ops.WireType{Section: section, Name: name, Type: reflect.TypeOf(v)}
}

// testDocs reads this package's own source, test files included, for the
// test types' comments.
func testDocs(t *testing.T) docSet {
	t.Helper()
	set := docSet{}
	if err := set.parseDir(".", reflect.TypeOf(sample{}).PkgPath(), "main", true); err != nil {
		t.Fatal(err)
	}
	return set
}

func renderOK(t *testing.T, docs docSet, types ...ops.WireType) string {
	t.Helper()
	out, err := render(types, docs)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func wantContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks:\n%s\n--- output ---\n%s", want, got)
		}
	}
}

func TestRender(t *testing.T) {
	_ = sample{}.private
	got := renderOK(t, testDocs(t),
		wire("1 Enums", "Colour", colour("")),
		wire("1 Enums", "LongEnum", longEnum("")),
		wire("2 Shapes", "Inner", inner{}),
		wire("2 Shapes", "Sample", sample{}),
	)
	wantContains(t, got,
		"export type DateTime = Date;\n",
		"\n"+sectionBanner("1 Enums")+"\n\n/** Colour is a test enum. */\nexport type Colour = \"red\" | \"blue\";\n",
		// A union too long for one line is broken as a formatter would.
		"export type LongEnum =\n  | \"first.value.here\"\n  | \"second.value.here\"\n  | \"third.value.here\"\n  | \"fourth.value\";\n",
		"\n"+sectionBanner("2 Shapes")+"\n\n/** Inner is embedded in Sample. */\nexport interface Inner {\n  id: number;\n}\n",
		// The Go names in the doc comments become TypeScript ones.
		"/**\n * Sample has one field of each kind the generator knows. `name` is a plain\n * string and `maybe_date` is not.\n */\n",
		`export interface Sample extends Inner {
  /** `+"`name`"+` is the name; `+"`maybe_date`"+` is renamed here too. */
  name: string;
  created_at: DateTime;
  maybe_date: DateTime | null;
  colour: Colour;
  colours: Colour[];
  nullable: (string | null)[];
  fields?: { [field: string]: string[] };
  patch_date?: DateTime | null;
  rename?: string;
  score: number;
  flag?: boolean;
}
`,
	)
	if strings.Contains(got, "Hidden") || strings.Contains(got, "private") {
		t.Errorf("a hidden field was written:\n%s", got)
	}
	for _, s := range []string{"1 Enums", "3.11 Notification preferences"} {
		b := sectionBanner(s)
		if !strings.HasPrefix(b, "// --- §"+s+" ---") || utf8.RuneCountInString(b) != bannerWidth {
			t.Errorf("banner %q is %d wide", b, utf8.RuneCountInString(b))
		}
	}
	// Without docs there are no comments, and the declarations are the same.
	bare := renderOK(t, nil, wire("2 Shapes", "Inner", inner{}))
	wantContains(t, bare, "\nexport interface Inner {\n  id: number;\n}\n")
	if strings.Contains(bare, "embedded") {
		t.Errorf("a comment was written without docs:\n%s", bare)
	}
}

// The bug this generator had: a member name that is not an identifier was
// written bare, which is not TypeScript.
func TestRenderQuotesMemberNamesThatAreNotIdentifiers(t *testing.T) {
	got := renderOK(t, nil, wire("1 S", "Dotted", dotted{}))
	wantContains(t, got, `export interface Dotted {
  "competition.member_added": boolean;
  "with-dash": string;
  "1st": number;
  plain_$name: boolean;
}
`)
	// And the registry's one such type, E44's.
	reg := renderOK(t, nil, ops.WireTypes()...)
	wantContains(t, reg, `export interface NotificationPreferences {
  "competition.member_added": boolean;
  "competition.prop_added": boolean;
  "admin.announcement": boolean;
}
`)
	if strings.Contains(reg, "\n  competition.") || strings.Contains(reg, "\n  admin.") {
		t.Errorf("a dotted member name was written bare")
	}
}

func TestRenderTSTagWords(t *testing.T) {
	got := renderOK(t, nil, wire("1 S", "Tagged", tagged{}))
	wantContains(t, got, `export interface Tagged {
  text: string;
  value: number;
  list?: number[] | null;
  lenient?: boolean;
  optional?: string | null;
}
`)
}

func TestRenderRefusesWhatItCannotName(t *testing.T) {
	type holder struct {
		In inner `json:"in"`
	}
	type badOptional struct {
		P ops.Optional[string] `json:"p"`
	}
	type unknownWord struct {
		P string `json:"p" ts:"optional"`
	}
	type requiredTwice struct {
		P string `json:"p" ts:"required"`
	}
	type nullableTwice struct {
		P *string `json:"p" ts:"nullable"`
	}
	type nullableOptional struct {
		P ops.Optional[string] `json:"p,omitempty" ts:"nullable"`
	}
	type nonnullPlain struct {
		P *string `json:"p" ts:"nonnull"`
	}
	type acceptnullAlone struct {
		P ops.Optional[string] `json:"p,omitempty" ts:"acceptnull"`
	}
	type keyNotMap struct {
		P string `json:"p" ts:"key=field"`
	}
	type dateMissed struct {
		P time.Time `json:"deadline"`
	}
	type datePointerMissed struct {
		P *time.Time `json:"when"`
	}
	type dateOptionalMissed struct {
		P ops.Optional[time.Time] `json:"until,omitempty"`
	}
	type stringCaught struct {
		P string `json:"format_date"`
	}
	type enumCaught struct {
		P colour `json:"colour_at"`
	}
	type dateList struct {
		P []time.Time `json:"dates"`
	}
	cases := map[string][]ops.WireType{
		"an unregistered struct field":           {wire("s", "Holder", holder{})},
		"an Optional without omitempty":          {wire("s", "Bad", badOptional{})},
		"the same name twice":                    {wire("s", "X", inner{}), wire("s", "X", holder{})},
		"the same type twice":                    {wire("s", "A", inner{}), wire("s", "B", inner{})},
		"a bare number":                          {wire("s", "N", 7)},
		"an unknown ts word":                     {wire("s", "U", unknownWord{})},
		"required on a required member":          {wire("s", "R", requiredTwice{})},
		"nullable on a pointer":                  {wire("s", "N", nullableTwice{})},
		"nullable on a nullable Optional":        {wire("s", "N", nullableOptional{})},
		"nonnull on a pointer":                   {wire("s", "N", nonnullPlain{})},
		"acceptnull without nonnull":             {wire("s", "A", acceptnullAlone{})},
		"key= on a string":                       {wire("s", "K", keyNotMap{})},
		"a DateTime the client would not revive": {wire("s", "D", dateMissed{})},
		"a nullable DateTime not revived":        {wire("s", "D", datePointerMissed{})},
		"an Optional DateTime not revived":       {wire("s", "D", dateOptionalMissed{})},
		"a string the client would revive":       {wire("s", "S", stringCaught{})},
		"an enum the client would revive":        {wire("c", "Colour", colour("")), wire("s", "E", enumCaught{})},
		"a list of DateTimes":                    {wire("s", "L", dateList{})},
	}
	for name, types := range cases {
		if _, err := render(types, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The real registry must always render, with its comments: a type added to
// ops with a field the generator cannot express should fail here, not in the
// frontend build.
func TestRenderTheRegistry(t *testing.T) {
	types := ops.WireTypes()
	docs, err := loadDocs(types)
	if err != nil {
		t.Fatal(err)
	}
	out := renderOK(t, docs, types...)
	wantContains(t, out,
		`export type CompetitionRole = "admin" | "forecaster";`,
		"export interface CompetitionWithRole extends Competition {",
		"  forecasts_open_date?: DateTime | null;",
		"export interface Category {",
		// A comment carried over from Go, with the type's TypeScript name.
		"/**\n * ErrorCode is one of the five error codes",
		"  /** `message` is shown to the user verbatim. */\n  message: string;\n",
		// The members types-diff.md listed, settled as API.md says.
		"export interface PropCreate {\n  text: string;\n",
		"export interface ForecastUpdate {\n  forecast: number;\n}\n",
		"  outcomes?: OptionOutcome[] | null;\n",
		"  voided?: boolean;\n",
		"  resolution?: boolean | null;\n",
		"  notes?: string | null;\n",
	)
	// Declaration order follows API.md section 3.1: ErrorResponse, then ErrorBody.
	if strings.Index(out, "interface ErrorResponse") > strings.Index(out, "interface ErrorBody") {
		t.Error("ErrorBody is declared before ErrorResponse")
	}
}

// The checked-in file is exactly what the registry generates (what
// `make types-check` checks, here too so that go test catches it).
func TestCommittedFileIsCurrent(t *testing.T) {
	path := filepath.Join("..", "..", "..", "web", "src", "api", "types.gen.ts")
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skipf("%s is not here (api checked out alone)", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run([]string{"-check", path}, &bytes.Buffer{}, &stderr); code != 0 {
		t.Fatalf("%s is stale (%d bytes); regenerate it with `make types`:\n%s", path, len(existing), stderr.String())
	}
}

func TestCheckMode(t *testing.T) {
	dir := t.TempDir()
	var generated bytes.Buffer
	if code := run(nil, &generated, os.Stderr); code != 0 {
		t.Fatalf("plain run exited %d", code)
	}

	fresh := filepath.Join(dir, "fresh.ts")
	if err := os.WriteFile(fresh, generated.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run([]string{"-check", fresh}, &bytes.Buffer{}, &stderr); code != 0 {
		t.Errorf("-check on a fresh file exited %d: %s", code, stderr.String())
	}

	stale := filepath.Join(dir, "stale.ts")
	edited := strings.Replace(generated.String(),
		"export interface ForecastUpdate {\n  forecast: number;", "export interface ForecastUpdate {\n  forecast?: number;", 1)
	if err := os.WriteFile(stale, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run([]string{"-check", stale}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Errorf("-check on a stale file exited %d, want 1", code)
	}
	wantContains(t, stderr.String(),
		"is stale",
		"--- "+stale+" (on disk)\n+++ "+stale+" (generated)\n@@ -",
		"\n-  forecast?: number;\n+  forecast: number;\n",
		"make types",
	)
	if got, _ := os.ReadFile(stale); string(got) != edited {
		t.Error("-check wrote to the file")
	}

	if code := run([]string{"-check", filepath.Join(dir, "missing.ts")}, &bytes.Buffer{}, &bytes.Buffer{}); code != 1 {
		t.Errorf("-check on a missing file exited %d, want 1", code)
	}
	if code := run([]string{"-o", fresh, "-check", fresh}, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Errorf("-o with -check exited %d, want 2", code)
	}
}

func TestUnifiedDiff(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
	b := "1\n2\n3\n4\nfive\n6\n7\n8\n9\n10\n11\n12\n13\n"
	want := `--- a
+++ b
@@ -2,7 +2,7 @@
 2
 3
 4
-5
+five
 6
 7
 8
@@ -10,3 +10,4 @@
 10
 11
 12
+13
`
	if got := unifiedDiff("a", "b", []byte(a), []byte(b)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := unifiedDiff("a", "b", []byte(a), []byte(a)); got != "" {
		t.Errorf("equal files: %q", got)
	}
	if got := unifiedDiff("a", "b", []byte("x\n"), []byte("x")); !strings.Contains(got, "final newline") {
		t.Errorf("newline only: %q", got)
	}
}

// The revival rule here is web/src/api/dates.ts's: the same suffixes and the
// same extra names. Read from the file, so that changing either side alone
// fails.
func TestDateRuleMatchesTheClient(t *testing.T) {
	path := filepath.Join("..", "..", "..", "web", "src", "api", "dates.ts")
	src, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skipf("%s is not here (api checked out alone)", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	quoted := regexp.MustCompile(`"([^"]+)"`)
	set := regexp.MustCompile(`(?s)EXTRA_DATE_KEYS[^=]*=\s*new Set\(\[(.*?)\]\)`).FindSubmatch(src)
	if set == nil {
		t.Fatalf("%s: no EXTRA_DATE_KEYS set", path)
	}
	var extra []string
	for _, m := range quoted.FindAllSubmatch(set[1], -1) {
		extra = append(extra, string(m[1]))
	}
	fn := regexp.MustCompile(`(?s)function isDateKey\(.*?\n}`).Find(src)
	if fn == nil {
		t.Fatalf("%s: no isDateKey", path)
	}
	var suffixes []string
	for _, m := range regexp.MustCompile(`endsWith\("([^"]+)"\)`).FindAllSubmatch(fn, -1) {
		suffixes = append(suffixes, string(m[1]))
	}
	sort.Strings(extra)
	sort.Strings(suffixes)
	wantExtra := slices.Sorted(slices.Values(extraDateKeys))
	wantSuffixes := slices.Sorted(slices.Values(dateSuffixes))
	if !slices.Equal(extra, wantExtra) || !slices.Equal(suffixes, wantSuffixes) {
		t.Errorf("dates.ts revives names ending in %v plus %v; gentypes expects %v plus %v", suffixes, extra, wantSuffixes, wantExtra)
	}
}

// Every DateTime member the registry declares is one the client revives, and
// no other member is: listed here so a reader can see which names are relied
// on. (render enforces the rule; this pins the list.)
func TestRegistryDateMembers(t *testing.T) {
	var dates, caughtOthers []string
	seen := map[string]bool{}
	for _, wt := range ops.WireTypes() {
		if wt.Type.Kind() != reflect.Struct {
			continue
		}
		for _, f := range reflect.VisibleFields(wt.Type) {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.Anonymous || !f.IsExported() || name == "" || name == "-" || seen[name] {
				continue
			}
			seen[name] = true
			v := f.Type
			if v.Implements(optionalType) {
				v = reflect.Zero(v).Interface().(interface{ OptionalType() reflect.Type }).OptionalType()
			}
			if v.Kind() == reflect.Pointer {
				v = v.Elem()
			}
			switch {
			case v == timeType:
				dates = append(dates, name)
			case isDateKey(name):
				caughtOthers = append(caughtOthers, name)
			}
		}
	}
	sort.Strings(dates)
	want := []string{
		"as_of", "competition_forecasts_close_date", "competition_forecasts_open_date", "created_at",
		"deactivated_at", "decided_at", "end_date", "forecast_created_at", "forecast_updated_at",
		"forecasts_close_date", "forecasts_due_date", "forecasts_open_date", "membership_created_at",
		"membership_updated_at", "prop_forecasts_due_date", "prop_resolution_due_date",
		"resolution_created_at", "resolution_due_date", "resolution_updated_at", "start", "updated_at",
	}
	if !slices.Equal(dates, want) {
		t.Errorf("DateTime members = %v\nwant %v", dates, want)
	}
	for _, d := range dates {
		if !isDateKey(d) {
			t.Errorf("%s is a DateTime the client does not revive", d)
		}
	}
	if len(caughtOthers) > 0 {
		t.Errorf("members the client would revive that are not DateTimes: %v", caughtOthers)
	}
}

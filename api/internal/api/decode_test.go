package api

import (
	"errors"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// decodeBody reads the ts tag as a list, through ops.ParseTSTag, with the
// meaning cmd/gentypes gives each word. These tests are internal because
// membersOf is what decides; the endpoint tests show the same answers
// through the handlers.

// What decodeBody must make of every field of the ops types that carries a
// ts tag: whether the member is required and whether it may be null. Every
// tagged field of every registered type must be listed, so a new tag is
// thought about here before it ships.
var taggedOpsMembers = map[string]struct{ required, nullable bool }{
	// ts:"nonnull" on an Optional: may be absent, null refused.
	"CompetitionUpdate.name": {false, false},
	"PropCreate.kind":        {false, false},
	"PropUpdate.text":        {false, false},
	"UserUpdate.name":        {false, false},
	// ts:"nonnull,required" on an Optional: absence is the operation's to
	// answer (E22), null refused.
	"ForecastUpdate.forecast": {false, false},
	// ts:"nonnull,acceptnull" on VoidedFlag: null reaches the operation.
	"ResolveRequest.voided": {false, true},
	// ts:"required" on an omitempty string: absence is E16's field error;
	// a string cannot be null.
	"PropCreate.text": {false, false},
	// ts:"nullable" on a slice: null is "not supplied".
	"ResolveRequest.outcomes": {false, true},
	// ts:"key=field" on a map.
	"ErrorBody.fields": {false, true},
	// ts:"required" on an omitempty pointer: absent and null both reach the
	// operation, which names the row ("Row N (prop P): missing option
	// probability").
	"BenchmarkInputOption.probability": {false, true},
}

func TestMembersOfEveryTaggedOpsMember(t *testing.T) {
	seen := map[string]bool{}
	for _, wt := range ops.WireTypes() {
		if wt.Type.Kind() != reflect.Struct {
			continue
		}
		members, err := membersOf(wt.Type)
		if err != nil {
			t.Errorf("%s: %v", wt.Name, err)
			continue
		}
		byName := map[string]member{}
		for _, m := range members {
			byName[m.name] = m
		}
		for i := range wt.Type.NumField() {
			f := wt.Type.Field(i)
			if f.Tag.Get("ts") == "" {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			key := wt.Type.Name() + "." + name
			seen[key] = true
			want, listed := taggedOpsMembers[key]
			if !listed {
				t.Errorf("%s (ts:%q) is not in taggedOpsMembers: add what decodeBody must do with it", key, f.Tag.Get("ts"))
				continue
			}
			got := byName[name]
			if got.required != want.required || got.nullable != want.nullable {
				t.Errorf("%s (ts:%q): required %v, nullable %v; want required %v, nullable %v",
					key, f.Tag.Get("ts"), got.required, got.nullable, want.required, want.nullable)
			}
		}
	}
	var stale []string
	for key := range taggedOpsMembers {
		if !seen[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("taggedOpsMembers lists members no registered type has a ts tag on: %v", stale)
	}
}

// multiWord has the words in every order and combination the vocabulary
// allows, on the types they suit.
type multiWord struct {
	Bare            ops.Optional[string] `json:"bare,omitempty" ts:"nonnull"`
	NonNullRequired ops.Optional[string] `json:"nonnull_required,omitempty" ts:"nonnull,required"`
	RequiredNonNull ops.Optional[string] `json:"required_nonnull,omitempty" ts:"required, nonnull"`
	Accept          ops.Optional[string] `json:"accept,omitempty" ts:"nonnull,acceptnull"`
	AcceptFirst     ops.Optional[string] `json:"accept_first,omitempty" ts:"acceptnull,nonnull,required"`
	Untagged        ops.Optional[string] `json:"untagged,omitempty"`
	NullableString  string               `json:"nullable_string,omitempty" ts:"nullable,required"`
	RequiredString  string               `json:"required_string,omitempty" ts:"required"`
	Plain           string               `json:"plain,omitempty"`
	List            []string             `json:"list,omitempty" ts:"nullable"`
	Must            int64                `json:"must"`
}

func TestDecodeBodyReadsTheTsTagAsAList(t *testing.T) {
	decode := func(body string) (multiWord, error) {
		var in multiWord
		err := decodeBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &in)
		return in, err
	}
	wantInvalid := func(t *testing.T, body string, err error) {
		t.Helper()
		var opErr *ops.Error
		if !errors.As(err, &opErr) || opErr.Code != ops.CodeValidation || opErr.Message != msgInvalidBody {
			t.Errorf("%s: err = %v, want the generic 400", body, err)
		}
	}

	for member, nullOK := range map[string]bool{
		"bare":             false,
		"nonnull_required": false,
		"required_nonnull": false,
		"accept":           true,
		"accept_first":     true,
		"untagged":         true,
		"nullable_string":  true,
		"required_string":  false,
		"plain":            false,
		"list":             true,
		"must":             false,
	} {
		body := `{"must":1,"` + member + `":null}`
		if member == "must" {
			body = `{"must":null}`
		}
		_, err := decode(body)
		if nullOK && err != nil {
			t.Errorf("%s: err = %v, want null let through", body, err)
		}
		if !nullOK {
			wantInvalid(t, body, err)
		}
	}

	t.Run("a null let through reaches the Optional as null", func(t *testing.T) {
		in, err := decode(`{"must":1,"accept":null,"accept_first":null}`)
		if err != nil || !in.Accept.Set || !in.Accept.Null || !in.AcceptFirst.Set || !in.AcceptFirst.Null {
			t.Errorf("err %v, in %+v", err, in)
		}
	})
	t.Run("required in the tag is not required by the decoder; no omitempty is", func(t *testing.T) {
		if _, err := decode(`{"must":1}`); err != nil {
			t.Errorf("err = %v", err)
		}
		_, err := decode(`{"bare":"x"}`)
		wantInvalid(t, `{"bare":"x"}`, err)
	})
	t.Run("a tag ops cannot parse is a server error, not a 400", func(t *testing.T) {
		var in struct {
			X ops.Optional[string] `json:"x,omitempty" ts:"nonnull,optional"`
		}
		err := decodeBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"x":"y"}`)), &in)
		var opErr *ops.Error
		if err == nil || errors.As(err, &opErr) {
			t.Errorf("err = %v, want a plain error (500)", err)
		}
	})
}

// nestedItem and nestedBody hold the rules below the top: a member of an
// object inside the body is required unless omitempty, and may be null only
// if its type includes null, exactly as at the top.
type nestedItem struct {
	ID       int64                `json:"id"`
	Value    float64              `json:"value"`
	Maybe    *float64             `json:"maybe"`
	Optional ops.Optional[string] `json:"optional,omitempty" ts:"nonnull"`
	Note     string               `json:"note,omitempty"`
	Inner    *nestedItem          `json:"inner,omitempty"`
}

type nestedBody struct {
	Items    []nestedItem  `json:"items"`
	Pointers []*nestedItem `json:"pointers,omitempty"`
	One      *nestedItem   `json:"one,omitempty"`
	Labels   []string      `json:"labels,omitempty"`
}

func TestDecodeBodyHoldsNestedObjectsToTheSameRules(t *testing.T) {
	decode := func(body string) error {
		var in nestedBody
		return decodeBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &in)
	}
	for _, body := range []string{
		`{"items":[]}`,
		`{"items":[{"id":1,"value":0,"maybe":null}]}`,
		`{"items":[{"id":1,"value":0.5,"maybe":0.5,"note":"x","inner":null}]}`,
		`{"items":[],"pointers":[null,{"id":1,"value":0,"maybe":null}]}`,
		`{"items":[],"one":{"id":1,"value":0,"maybe":1}}`,
		`{"items":[],"labels":["a",null]}`,
		`{"items":[{"id":1,"value":0,"maybe":null,"inner":{"id":2,"value":1,"maybe":null}}]}`,
	} {
		if err := decode(body); err != nil {
			t.Errorf("%s: err = %v, want it accepted", body, err)
		}
	}
	for _, body := range []string{
		`{"items":[{"id":1,"maybe":null}]}`,                           // value absent
		`{"items":[{"id":1,"value":null,"maybe":null}]}`,              // value null
		`{"items":[{"value":1,"maybe":null}]}`,                        // id absent
		`{"items":[{"id":1,"value":1}]}`,                              // maybe absent (required, nullable)
		`{"items":[null]}`,                                            // an element that cannot be null
		`{"items":[{"id":1,"value":1,"maybe":null,"optional":null}]}`, // nonnull Optional
		`{"items":[],"pointers":[{"id":1,"maybe":null}]}`,
		`{"items":[],"one":{"id":1}}`,
		`{"items":[{"id":1,"value":0,"maybe":null,"inner":{"id":2,"maybe":null}}]}`,
	} {
		err := decode(body)
		var opErr *ops.Error
		if !errors.As(err, &opErr) || opErr.Code != ops.CodeValidation || opErr.Message != msgInvalidBody {
			t.Errorf("%s: err = %v, want the generic 400", body, err)
		}
	}
}

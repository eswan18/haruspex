// Package httpx is the HTTP plumbing shared by every handler: JSON in and
// out, the error envelope and its status codes, the request id, panic
// recovery, request logging, the log line format, and the cross-site check.
// It knows nothing about any particular route.
package httpx

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"unicode"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// MaxBodyBytes is the largest request body DecodeJSON accepts. The biggest
// legitimate payload is an admin announcement's markdown; 1 MiB is far above
// it and far below anything that could hurt.
const MaxBodyBytes = 1 << 20

// Messages for malformed requests (API.md section 1.4). The contract gives
// no wording for an oversized body, so that one keeps its own message, with
// the same status and code as every other body failure.
const (
	msgBodyTooLarge = "Request body is too large"
	msgBodyInvalid  = "Invalid request body"
)

// Members is the set of top-level member names a JSON object body carried,
// in document order. No two of them are equal ignoring case: such a body is
// refused before any handler sees it (see DecodeJSONBody).
type Members []string

// Has reports whether the body carried a member called name, whatever its
// value: it is how a handler tells an absent member from an explicit null.
func (m Members) Has(name string) bool {
	for _, n := range m {
		if n == name {
			return true
		}
	}
	return false
}

// DecodeJSON reads the request body, which must be one JSON object, into
// dst. Unknown members are ignored (API.md section 1.4). A body that is not
// valid JSON, is not an object (including the literal null), has a member of
// the wrong JSON type, has anything after the object, or has member names
// the decoder would read differently from an exact-name reader (see
// DecodeJSONBody) is VALIDATION_ERROR "Invalid request body"; one over
// MaxBodyBytes is VALIDATION_ERROR with its own message. The returned error
// is an *ops.Error, ready for WriteError.
//
// Endpoints the contract says must look at member names use
// DecodeJSONMembers instead.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	_, _, err := DecodeJSONBody(w, r, dst)
	return err
}

// DecodeJSONMembers is DecodeJSON that also returns the names of the
// top-level members present, in document order. It exists for the few
// endpoints whose rules depend on which members were sent (API.md: the
// "raw member names" endpoints), where a member sent as null differs from one
// left out.
func DecodeJSONMembers(w http.ResponseWriter, r *http.Request, dst any) (Members, error) {
	_, members, err := DecodeJSONBody(w, r, dst)
	return members, err
}

// DecodeJSONBody is DecodeJSONMembers that also returns the body's bytes,
// for a caller that applies rules of its own to the raw member values
// (internal/api's decodeBody: required members and null).
//
// It is the one door every request body comes through, so it is also where
// the body is held to one reading of its member names. encoding/json matches
// a member to a struct field by exact name and, failing that, ignoring case,
// and when a name comes twice the later value wins; anything that looks at
// the raw members by exact name (decodeBody, the raw-member endpoints) could
// therefore check one value and have the decoder store another:
// {"name":"ok","NAME":null} passes a null check on "name" and decodes as
// null. So, in the body and in every object inside it that is decoded into a
// struct (prop options, probabilities, outcomes), these are refused with the
// generic 400 before anything is decoded:
//
//   - two member names that are equal ignoring case, exactly equal ones
//     included;
//   - a member name that matches one of the struct's fields only when case
//     is ignored ("Name" for name).
//
// Case is compared as encoding/json compares it (bytes.EqualFold: Unicode
// simple folding, so the long s folds with "s" and the Kelvin sign with
// "k"). Inside the body, an object decoded into a map is held only to
// unique keys, since there the keys are data. A member that matches no field
// stays what it was, ignored, unless its name repeats another's.
func DecodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) ([]byte, Members, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		return nil, nil, decodeError(err)
	}
	// Unmarshal accepts the literal null for a struct and leaves it alone, so
	// the object requirement is checked here, on the first byte.
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, ops.Validation(msgBodyInvalid).WithCause(errors.New("body is not a JSON object"))
	}
	members, err := checkObject(body, reflect.TypeOf(dst), true)
	if err != nil {
		return nil, nil, ops.Validation(msgBodyInvalid).WithCause(err)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return nil, nil, ops.Validation(msgBodyInvalid).WithCause(err)
	}
	return body, members, nil
}

// checkObject walks one JSON object, raw, whose destination is t, and
// returns its member names in order. It refuses what DecodeJSONBody's
// comment lists, at this level and, through checkValue, below it, and
// anything after the object. top is true for the request body itself, which
// is held to the case rule whatever it decodes into.
func checkObject(raw []byte, t reflect.Type, top bool) (Members, error) {
	t = decodedAs(t)
	asMap := t != nil && t.Kind() == reflect.Map
	var fields structFields
	if t != nil && t.Kind() == reflect.Struct {
		fields = fieldsOf(t)
	}
	foldCase := top || (t != nil && t.Kind() == reflect.Struct)

	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // the opening brace
		return nil, err
	}
	names := Members{}
	seen := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, errors.New("object member name is not a string")
		}
		key := name
		if foldCase {
			key = foldName(name)
		}
		if first, dup := seen[key]; dup {
			return nil, fmt.Errorf("member %q repeats member %q", name, first)
		}
		seen[key] = name
		names = append(names, name)

		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		var valueType reflect.Type
		switch {
		case asMap:
			valueType = t.Elem()
		case fields.exact != nil:
			if ft, ok := fields.exact[name]; ok {
				valueType = ft
			} else if field, ok := fields.folded[foldName(name)]; ok {
				return nil, fmt.Errorf("member %q matches the field %q only when case is ignored", name, field)
			}
		}
		if err := checkValue(value, valueType); err != nil {
			return nil, err
		}
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON value")
	}
	return names, nil
}

// checkValue applies checkObject to raw if it is an object decoded into a
// struct or map, and to each element if it is an array decoded into a slice
// or array. Anything else (a scalar, a value of the wrong JSON type, which
// the decoder refuses anyway, or a value whose type decodes itself) has no
// member names to check.
func checkValue(raw json.RawMessage, t reflect.Type) error {
	t = decodedAs(t)
	if t == nil {
		return nil
	}
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 {
		return nil
	}
	switch {
	case trimmed[0] == '{' && (t.Kind() == reflect.Struct || t.Kind() == reflect.Map):
		_, err := checkObject(trimmed, t, false)
		return err
	case trimmed[0] == '[' && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array):
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		if _, err := dec.Token(); err != nil { // the opening bracket
			return err
		}
		for dec.More() {
			var element json.RawMessage
			if err := dec.Decode(&element); err != nil {
				return err
			}
			if err := checkValue(element, t.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

var (
	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	// optionalType is ops.Optional[T] (and ops.VoidedFlag), which encoding/json
	// hands the raw value and which decodes it as T.
	optionalType = reflect.TypeFor[interface{ OptionalType() reflect.Type }]()
)

// decodedAs is the type whose shape decides how encoding/json reads a value
// destined for t: t without pointers, and an ops.Optional[T] as T. It is nil
// for a type that decodes itself (an Unmarshaler such as time.Time), whose
// insides are its own affair, and for nil.
func decodedAs(t reflect.Type) reflect.Type {
	for t != nil {
		switch {
		case t.Kind() == reflect.Pointer:
			t = t.Elem()
		case t.Implements(optionalType):
			t = reflect.Zero(t).Interface().(interface{ OptionalType() reflect.Type }).OptionalType()
		case t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType),
			t.Implements(textUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType):
			return nil
		default:
			return t
		}
	}
	return nil
}

// structFields are the member names encoding/json decodes into a struct:
// exact maps each name to its field's type, folded maps each name's
// foldName to the name.
type structFields struct {
	exact  map[string]reflect.Type
	folded map[string]string
}

var fieldsCache sync.Map // reflect.Type -> structFields

// fieldsOf lists the members of struct t as encoding/json sees them: an
// exported field under its json name (or its Go name), json:"-" left out,
// and the fields of an untagged embedded struct (or pointer to one)
// promoted, a shallower field winning over a deeper one of the same name.
func fieldsOf(t reflect.Type) structFields {
	if cached, ok := fieldsCache.Load(t); ok {
		return cached.(structFields)
	}
	f := structFields{exact: map[string]reflect.Type{}, folded: map[string]string{}}
	// Breadth first, so a name is first met at its shallowest depth.
	level := []reflect.Type{t}
	visited := map[reflect.Type]bool{}
	for len(level) > 0 {
		var next []reflect.Type
		for _, st := range level {
			if visited[st] {
				continue
			}
			visited[st] = true
			for i := range st.NumField() {
				field := st.Field(i)
				tag, tagged := field.Tag.Lookup("json")
				if tag == "-" {
					continue
				}
				name, _, _ := strings.Cut(tag, ",")
				if field.Anonymous {
					ft := field.Type
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if (!tagged || name == "") && ft.Kind() == reflect.Struct {
						next = append(next, ft)
						continue
					}
				}
				if !field.IsExported() {
					continue
				}
				if name == "" {
					name = field.Name
				}
				if _, taken := f.exact[name]; taken {
					continue
				}
				f.exact[name] = field.Type
				if _, taken := f.folded[foldName(name)]; !taken {
					f.folded[foldName(name)] = name
				}
			}
		}
		level = next
	}
	fieldsCache.Store(t, f)
	return f
}

// foldName is name in a form where two names are equal exactly when
// bytes.EqualFold says they are, which is how encoding/json matches a member
// to a field it does not match exactly: each rune becomes the smallest rune
// of its Unicode simple-folding orbit (so "a" and "A" become "A", and the
// long s and the Kelvin sign become "S" and "K").
func foldName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
		b.WriteRune(r)
	}
	return b.String()
}

func decodeError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return ops.Validation(msgBodyTooLarge).WithCause(err)
	}
	return ops.Validation(msgBodyInvalid).WithCause(err)
}

// WriteJSON writes v as the whole response body: success is the bare result
// object, with no envelope. With http.StatusNoContent it writes no body and
// v is ignored.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	// Encode first so an unencodable value becomes a 500, not a 200 with
	// half a body.
	body, err := json.Marshal(v)
	if err != nil {
		writeEnvelope(w, http.StatusInternalServerError, ops.Unknown(msgUnexpected))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

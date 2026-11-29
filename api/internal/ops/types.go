package ops

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// WireType is one type of the HTTP contract (API.md section 3): a request body, a
// response body, or an enum. cmd/gentypes turns the registry into
// web/src/api/types.gen.ts.
type WireType struct {
	// Section is the API.md section 3 heading the type belongs under.
	Section string
	// Name is the TypeScript name. It is the Go type's name unless the
	// registration said otherwise.
	Name string
	Type reflect.Type
}

var wireTypes []WireType

// registerTypes adds a domain's contract types to the registry. Each
// types_<domain>.go calls it once from init with a zero value of every type
// it declares, in the order they should be written out.
func registerTypes(section string, zeroValues ...any) {
	for _, v := range zeroValues {
		t := reflect.TypeOf(v)
		wireTypes = append(wireTypes, WireType{Section: section, Name: t.Name(), Type: t})
	}
}

// registerTypeAs registers one type under a TypeScript name that differs
// from its Go name.
func registerTypeAs(section, name string, zeroValue any) {
	wireTypes = append(wireTypes, WireType{Section: section, Name: name, Type: reflect.TypeOf(zeroValue)})
}

// WireTypes returns every registered contract type, ordered by API.md
// section number (3.2 before 3.10) and, within a section, in registration
// order. The order does not depend on which file's init ran first.
func WireTypes() []WireType {
	out := append([]WireType(nil), wireTypes...)
	sort.SliceStable(out, func(i, j int) bool {
		return slices.Compare(sectionNumber(out[i].Section), sectionNumber(out[j].Section)) < 0
	})
	return out
}

// sectionNumber reads the leading "3.10" of a section heading as [3 10].
func sectionNumber(section string) []int {
	number, _, _ := strings.Cut(section, " ")
	var parts []int
	for _, p := range strings.Split(number, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		parts = append(parts, n)
	}
	return parts
}

// Enum is implemented by the string types that are closed sets on the wire.
// The generator writes one as a union of string literals.
type Enum interface {
	// Values lists every member, in the order API.md gives them.
	Values() []string
}

// TSTag is a field's parsed `ts` struct tag, a comma-separated list of words
// that say what the Go type alone cannot: how cmd/gentypes declares the
// member to the client and, for two of the words, how internal/api's
// decodeBody treats a null. It is parsed here, once, so that the generator
// and the decoder cannot read the same tag two ways (they once did: the
// decoder compared the whole tag with "nonnull", so adding a second word
// would silently have let nulls through). The full meaning of each word, for
// the TypeScript, is on cmd/gentypes' render.
type TSTag struct {
	// NonNull (an ops.Optional only): the contract's type has no null, so
	// the TypeScript is T, not T | null, and decodeBody refuses a null with
	// the generic 400, unless AcceptNull is also set.
	NonNull bool
	// AcceptNull (only beside NonNull): the server deliberately lets a null
	// through to the operation, which answers it itself (E27 voided).
	AcceptNull bool
	// Required: the TypeScript has no "?" although the field is omitempty.
	// The decoder still lets the member be absent; the operation answers.
	Required bool
	// Nullable: the contract lets a client send null for a member the Go
	// type cannot hold as null; the TypeScript adds | null and decodeBody
	// lets the null through.
	Nullable bool
	// Key names a map's index signature: { [Key: string]: T }.
	Key string
}

// ParseTSTag reads a `ts` struct tag (the value of f.Tag.Get("ts")). An
// unknown word, an empty key=, acceptnull without nonnull, and nonnull
// beside nullable are errors. Whether a word suits the field's Go type
// (nonnull on an Optional, key= on a map, and so on) is the generator's
// check, since only it sees every registered field.
func ParseTSTag(tag string) (TSTag, error) {
	var t TSTag
	if strings.TrimSpace(tag) == "" {
		return t, nil
	}
	for _, word := range strings.Split(tag, ",") {
		switch word = strings.TrimSpace(word); {
		case word == "nonnull":
			t.NonNull = true
		case word == "acceptnull":
			t.AcceptNull = true
		case word == "required":
			t.Required = true
		case word == "nullable":
			t.Nullable = true
		case strings.HasPrefix(word, "key=") && len(word) > len("key="):
			t.Key = strings.TrimPrefix(word, "key=")
		default:
			return t, fmt.Errorf("unknown ts tag word %q in %q", word, tag)
		}
	}
	if t.AcceptNull && !t.NonNull {
		return t, fmt.Errorf(`ts:"acceptnull" means something only beside nonnull, in %q`, tag)
	}
	if t.NonNull && t.Nullable {
		return t, fmt.Errorf(`ts tag %q is both nonnull and nullable`, tag)
	}
	return t, nil
}

// RefusesNull reports whether a request decoder must refuse a null for an
// ops.Optional member with this tag: nonnull without acceptnull. (For a
// member that is not an Optional, null is decided by its Go type and the
// Nullable word.)
func (t TSTag) RefusesNull() bool { return t.NonNull && !t.AcceptNull }

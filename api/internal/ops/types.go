package ops

import (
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

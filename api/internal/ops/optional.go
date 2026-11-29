package ops

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/eswan18/haruspex/api/internal/store"
)

// Optional is a request member that tells "left out" from "sent as null"
// (API.md section 1.8). Use it ONLY where the contract says the two differ: PATCH
// bodies, and the handful of named members. Everywhere else an optional
// member is a pointer (or a plain value) with `omitempty`, and absent and
// null mean the same.
//
// The three states:
//
//	absent           Set false
//	"member": null   Set true, Null true
//	"member": value  Set true, Null false, Value holds it
//
// It works because encoding/json calls UnmarshalJSON for a member that is
// present, null included, and not at all for one that is absent. Tag the
// field `json:"name,omitempty"`: the type generator reads `omitempty` as
// "may be absent".
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// Some returns an Optional holding v, for callers that build inputs in Go
// (tests, MCP tools).
func Some[T any](v T) Optional[T] { return Optional[T]{Set: true, Value: v} }

// Null returns an Optional that was sent as an explicit null.
func Null[T any]() Optional[T] { return Optional[T]{Set: true, Null: true} }

// UnmarshalJSON records that the member was present, and its value.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Null = true
		var zero T
		o.Value = zero
		return nil
	}
	o.Null = false
	return json.Unmarshal(data, &o.Value)
}

// MarshalJSON writes the value, or null. An absent Optional also writes
// null, since a struct member cannot leave itself out; Optional is for
// requests, where that never matters.
func (o Optional[T]) MarshalJSON() ([]byte, error) {
	if !o.Set || o.Null {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// Ptr returns the value, or nil when absent or null. Use it where the two
// have collapsed to the same meaning.
func (o Optional[T]) Ptr() *T {
	if !o.Set || o.Null {
		return nil
	}
	v := o.Value
	return &v
}

// OptionalType reports T. The type generator uses it to see through the
// wrapper; it is not for operations.
func (o Optional[T]) OptionalType() reflect.Type { return reflect.TypeFor[T]() }

// column converts to the store's partial-write column: absent stays out of
// the statement, null writes NULL.
func (o Optional[T]) column() store.Column[T] {
	return store.Column[T]{Set: o.Set, Value: o.Ptr()}
}

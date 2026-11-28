package ops

import (
	"bytes"
	"reflect"
)

func init() {
	registerTypes("3.6 Resolutions", ResolveRequest{}, OptionOutcome{})
}

// ResolveRequest is the body of E27.
//
// Resolution and Outcomes are "supplied" when non-nil: null and absent are
// the same, and an empty outcomes array is supplied. Notes tells absent from
// null, which matters when overwriting. Voided is decoded by hand (see
// VoidedFlag).
type ResolveRequest struct {
	// Resolution is the answer of a yes/no prop.
	Resolution *bool `json:"resolution,omitempty"`
	// Outcomes are a choice prop's outcome per option.
	Outcomes []OptionOutcome `json:"outcomes,omitempty"`
	// Voided settles the prop with no outcome.
	Voided VoidedFlag       `json:"voided,omitempty"`
	Notes  Optional[string] `json:"notes,omitempty"`
	// Overwrite allows replacing an existing resolution or void.
	Overwrite bool `json:"overwrite,omitempty"`
}

// OptionOutcome is one option's outcome in a choice resolution.
type OptionOutcome struct {
	OptionID int64 `json:"option_id"`
	Outcome  bool  `json:"outcome"`
}

// VoidedFlag is E27's voided member: absent means false, true and false mean
// themselves, and any other JSON value, null included, is remembered as
// invalid so the operation can answer "voided must be true or false" where
// the decoder would otherwise answer with its generic message. This is the
// old code's one runtime type check.
type VoidedFlag struct {
	// Set is true when the member was present.
	Set bool
	// Invalid is true when it was present and not a JSON boolean.
	Invalid bool
	Value   bool
}

// Void is a VoidedFlag sent as true, for callers that build requests in Go.
var Void = VoidedFlag{Set: true, Value: true}

// UnmarshalJSON never fails: a non-boolean is recorded, not refused.
func (v *VoidedFlag) UnmarshalJSON(data []byte) error {
	*v = VoidedFlag{Set: true}
	switch string(bytes.TrimSpace(data)) {
	case "true":
		v.Value = true
	case "false":
	default:
		v.Invalid = true
	}
	return nil
}

// MarshalJSON writes the boolean (false when absent).
func (v VoidedFlag) MarshalJSON() ([]byte, error) {
	if v.Value {
		return []byte("true"), nil
	}
	return []byte("false"), nil
}

// OptionalType reports bool, so the body decoder lets a null through to the
// operation and the type generator writes the member as an optional boolean.
func (VoidedFlag) OptionalType() reflect.Type { return reflect.TypeFor[bool]() }

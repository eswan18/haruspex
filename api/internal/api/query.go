package api

import (
	"math"
	"net/http"
	"strconv"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// Query-parameter helpers, shared by every domain. Each answers a value of
// the wrong type, and a missing required one, with the generic 400 "Invalid
// request parameters" (API.md section 1.4), before any query runs. A
// parameter that may be given once and is given more than once is also
// refused: there is no right one to pick.

func invalidParameters() error { return ops.Validation(msgInvalidParameters) }

// parseID reads an id as pathID does: a plain base-10 integer in the int4
// range.
func parseID(raw string) (int64, bool) {
	if !plainInteger.MatchString(raw) {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id > math.MaxInt32 || id < math.MinInt32 {
		return 0, false
	}
	return id, true
}

// single returns the one value of a query parameter and whether it was
// given at all.
func single(r *http.Request, name string) (value string, present bool, err error) {
	values, present := r.URL.Query()[name]
	if !present {
		return "", false, nil
	}
	if len(values) != 1 {
		return "", true, invalidParameters()
	}
	return values[0], true, nil
}

// queryInt reads an optional integer parameter; nil when absent.
func queryInt(r *http.Request, name string) (*int64, error) {
	raw, present, err := single(r, name)
	if err != nil || !present {
		return nil, err
	}
	id, ok := parseID(raw)
	if !ok {
		return nil, invalidParameters()
	}
	return &id, nil
}

// queryIntRequired reads an integer parameter that must be given.
func queryIntRequired(r *http.Request, name string) (int64, error) {
	v, err := queryInt(r, name)
	if err != nil {
		return 0, err
	}
	if v == nil {
		return 0, invalidParameters()
	}
	return *v, nil
}

// queryPositiveInt reads an optional integer parameter that must be at
// least 1 and at most max; fallback when absent.
func queryPositiveInt(r *http.Request, name string, fallback, max int64) (int64, error) {
	v, err := queryInt(r, name)
	if err != nil {
		return 0, err
	}
	if v == nil {
		return fallback, nil
	}
	if *v < 1 || *v > max {
		return 0, invalidParameters()
	}
	return *v, nil
}

func parseNullableID(raw string) (ops.NullableID, bool) {
	if raw == "null" {
		return ops.NullID, true
	}
	id, ok := parseID(raw)
	return ops.ID(id), ok
}

// queryNullableInt reads an optional "int or the literal null" parameter;
// nil when absent.
func queryNullableInt(r *http.Request, name string) (*ops.NullableID, error) {
	raw, present, err := single(r, name)
	if err != nil || !present {
		return nil, err
	}
	id, ok := parseNullableID(raw)
	if !ok {
		return nil, invalidParameters()
	}
	return &id, nil
}

// queryNullableIntRequired is queryNullableInt for a parameter that must be
// given.
func queryNullableIntRequired(r *http.Request, name string) (ops.NullableID, error) {
	v, err := queryNullableInt(r, name)
	if err != nil {
		return ops.NullableID{}, err
	}
	if v == nil {
		return ops.NullableID{}, invalidParameters()
	}
	return *v, nil
}

// queryNullableInts reads a repeatable "int or null" parameter; empty when
// absent.
func queryNullableInts(r *http.Request, name string) ([]ops.NullableID, error) {
	var out []ops.NullableID
	for _, raw := range r.URL.Query()[name] {
		id, ok := parseNullableID(raw)
		if !ok {
			return nil, invalidParameters()
		}
		out = append(out, id)
	}
	return out, nil
}

// queryBool reads an optional true/false parameter; nil when absent.
func queryBool(r *http.Request, name string) (*bool, error) {
	raw, present, err := single(r, name)
	if err != nil || !present {
		return nil, err
	}
	switch raw {
	case "true":
		v := true
		return &v, nil
	case "false":
		v := false
		return &v, nil
	}
	return nil, invalidParameters()
}

// queryNullableBools reads a repeatable "true, false or null" parameter. The
// result is nil when the parameter is absent; a nil element stands for null.
func queryNullableBools(r *http.Request, name string) ([]*bool, error) {
	values, present := r.URL.Query()[name]
	if !present {
		return nil, nil
	}
	out := make([]*bool, 0, len(values))
	for _, raw := range values {
		switch raw {
		case "true", "false":
			v := raw == "true"
			out = append(out, &v)
		case "null":
			out = append(out, nil)
		default:
			return nil, invalidParameters()
		}
	}
	return out, nil
}

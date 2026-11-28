// Package httpx is the HTTP plumbing shared by every handler: JSON in and
// out, the error envelope and its status codes, the request id, panic
// recovery, request logging, the log line format, and the cross-site check.
// It knows nothing about any particular route.
package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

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
// in the order they first appear. A name that appears twice is listed once,
// at its first position, as JavaScript's Object.keys does.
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
// the wrong JSON type, or has anything after the object is VALIDATION_ERROR
// "Invalid request body"; one over MaxBodyBytes is VALIDATION_ERROR with its
// own message. The returned error is an *ops.Error, ready for WriteError.
//
// Endpoints the contract says must look at member names use
// DecodeJSONMembers instead.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	_, err := DecodeJSONMembers(w, r, dst)
	return err
}

// DecodeJSONMembers is DecodeJSON that also returns the names of the
// top-level members present, in document order. It exists for the few
// endpoints whose rules depend on which members were sent (API.md: the
// "raw member names" endpoints), where a member sent as null differs from one
// left out.
func DecodeJSONMembers(w http.ResponseWriter, r *http.Request, dst any) (Members, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		return nil, decodeError(err)
	}
	// Unmarshal accepts the literal null for a struct and leaves it alone, so
	// the object requirement is checked here, on the first byte.
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, ops.Validation(msgBodyInvalid).WithCause(errors.New("body is not a JSON object"))
	}
	members, err := memberNames(body)
	if err != nil {
		return nil, ops.Validation(msgBodyInvalid).WithCause(err)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return nil, ops.Validation(msgBodyInvalid).WithCause(err)
	}
	return members, nil
}

// memberNames walks the top level of a JSON object and returns its member
// names in order, each once. It also rejects anything after the object.
func memberNames(body []byte) (Members, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if _, err := dec.Token(); err != nil { // the opening brace
		return nil, err
	}
	names := Members{}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, errors.New("object member name is not a string")
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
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

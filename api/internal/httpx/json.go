// Package httpx is the HTTP plumbing shared by every handler: JSON in and
// out, the error envelope and its status codes, the request id, panic
// recovery, request logging, the log line format, and the cross-site check.
// It knows nothing about any particular route.
package httpx

import (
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

// Messages for malformed requests. They have no counterpart in the old app,
// whose server actions never saw a malformed body.
const (
	msgBodyTooLarge = "Request body is too large"
	msgBodyInvalid  = "Request body is not valid JSON for this endpoint"
)

// DecodeJSON reads the request body into dst. It refuses bodies over
// MaxBodyBytes, unknown fields (a misspelt field must not be silently
// ignored) and anything after the first JSON value. The returned error is an
// *ops.Error with code VALIDATION_ERROR, ready for WriteError.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	body := http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	// A second value, or trailing garbage, means the client sent something
	// other than what it thinks it sent.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return ops.Validation(msgBodyTooLarge).WithCause(err)
			}
		}
		return ops.Validation(msgBodyInvalid).WithCause(errors.New("unexpected data after the JSON value"))
	}
	return nil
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

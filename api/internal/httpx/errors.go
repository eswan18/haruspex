package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// msgUnexpected is sent for an error that is not an *ops.Error, and for a
// panic. The real error goes to the log only.
const msgUnexpected = "Something went wrong"

// msgMethodNotAllowed is the message of the JSON 405 (API.md section 1.4).
const msgMethodNotAllowed = "Method not allowed"

// msgNotFound is the body of the JSON 404 for an unknown API path.
const msgNotFound = "Not found"

type envelope struct {
	Error envelopeError `json:"error"`
}

type envelopeError struct {
	Code    ops.Code            `json:"code"`
	Message string              `json:"message"`
	Fields  map[string][]string `json:"fields,omitempty"`
}

type callerKey struct{}

// WithCaller records who is making the request. The authentication
// middleware calls it; a nil caller, or never calling it, means anonymous.
// It also tells LogRequests, when that is in the chain, so the request line
// can name the user.
func WithCaller(ctx context.Context, caller *ops.Caller) context.Context {
	if holder, ok := ctx.Value(callerHolderKey{}).(*callerHolder); ok {
		holder.caller.Store(caller)
	}
	return context.WithValue(ctx, callerKey{}, caller)
}

// CallerFrom returns the request's caller, or nil when anonymous. Every
// method of *ops.Caller is safe on nil.
func CallerFrom(ctx context.Context) *ops.Caller {
	caller, _ := ctx.Value(callerKey{}).(*ops.Caller)
	return caller
}

// StatusFor maps an error code to an HTTP status. UNAUTHORIZED means both
// "not signed in" and "not allowed"; the two are told apart by whether there
// is a caller: 401 without one (the frontend sends the reader to sign in),
// 403 with one (it shows the refusal screen).
func StatusFor(code ops.Code, hasCaller bool) int {
	switch code {
	case ops.CodeValidation:
		return http.StatusBadRequest
	case ops.CodeNotFound:
		return http.StatusNotFound
	case ops.CodeUnauthorized:
		if hasCaller {
			return http.StatusForbidden
		}
		return http.StatusUnauthorized
	default:
		// DATABASE_ERROR, UNKNOWN_ERROR, and any code that should not exist.
		return http.StatusInternalServerError
	}
}

// WriteError writes err as {"error":{"code","message","fields"}}. An
// *ops.Error supplies all three; anything else becomes UNKNOWN_ERROR with a
// fixed message, so internal detail never reaches the client. Server-side
// failures (5xx) are logged here with their cause; refusals are not, since
// the request log already carries the status.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var opErr *ops.Error
	if !errors.As(err, &opErr) {
		opErr = ops.Unknown(msgUnexpected).WithCause(err)
	}
	status := StatusFor(opErr.Code, !CallerFrom(r.Context()).Anonymous())
	if status >= http.StatusInternalServerError {
		attrs := []any{"error", err, "code", string(opErr.Code), "method", r.Method, "path", r.URL.Path,
			"requestId", RequestID(r.Context())}
		message := "Request failed"
		// A database call ended by a time limit says so (db.TimeoutOf).
		if limit, ok := db.TimeoutOf(err); ok {
			message = "Request failed: timed out (" + string(limit) + ")"
			attrs = append(attrs, "timeout", string(limit))
		}
		slog.ErrorContext(r.Context(), message, attrs...)
	}
	WriteEnvelope(w, status, opErr)
}

// WriteEnvelope writes opErr as the error envelope with exactly this status,
// for the refusals whose status is not the one StatusFor gives their code.
// Everything else goes through WriteError.
func WriteEnvelope(w http.ResponseWriter, status int, opErr *ops.Error) {
	body, err := json.Marshal(envelope{Error: envelopeError{Code: opErr.Code, Message: opErr.Message, Fields: opErr.Fields}})
	if err != nil {
		// Strings and string slices always encode; this is unreachable, and
		// still must not produce an empty 200.
		http.Error(w, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, http.StatusInternalServerError)
		return
	}
	// API.md: no /api/v1 response is cached. The authentication middleware
	// sets this for everything inside it; refusals issued before it (the
	// cross-site check, the router's own 404 and 405) pass through here.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// NotFound answers an unknown API path with the JSON 404. Unknown paths under
// the API prefixes must never fall through to the frontend's HTML.
func NotFound(w http.ResponseWriter, r *http.Request) {
	WriteEnvelope(w, http.StatusNotFound, ops.NotFound(msgNotFound))
}

// MethodNotAllowed answers a known path called with the wrong method: 405,
// the Allow header, and, as API.md section 1.4 words it, code
// VALIDATION_ERROR. allow is the header value, for example "GET, HEAD".
func MethodNotAllowed(w http.ResponseWriter, allow string) {
	if allow != "" {
		w.Header().Set("Allow", allow)
	}
	WriteEnvelope(w, http.StatusMethodNotAllowed, ops.Validation(msgMethodNotAllowed))
}

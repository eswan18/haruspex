// Package ops holds the application's operations: one function per row of the
// operations inventory, taking the caller and typed input and returning typed
// output or an *Error. It is the new lib/core; HTTP handlers and MCP tools are
// thin callers of it.
//
// This file and caller.go define only the shared vocabulary (the error type
// and who is acting). They import nothing from this module, so every other
// package can depend on them.
package ops

import (
	"errors"
	"fmt"
)

// Code is one of the five error codes the old application returned
// (lib/server-action-result.ts). There is deliberately no FORBIDDEN:
// CodeUnauthorized covers both "not signed in" and "signed in but not
// allowed", and the HTTP layer tells them apart by whether there is a caller.
type Code string

// The five codes, spelled exactly as they go on the wire.
const (
	CodeUnauthorized Code = "UNAUTHORIZED"
	CodeNotFound     Code = "NOT_FOUND"
	CodeValidation   Code = "VALIDATION_ERROR"
	CodeDatabase     Code = "DATABASE_ERROR"
	CodeUnknown      Code = "UNKNOWN_ERROR"
)

// Error is what an operation returns when it refuses or fails. Message is
// shown to users verbatim, so it is copied from the inventory, never invented
// from a lower-level error. Fields carries per-field validation messages
// (the old validationErrors) and is nil otherwise.
type Error struct {
	Code    Code
	Message string
	Fields  map[string][]string

	// cause is the underlying error, kept for logs and errors.Is/As. It is
	// never sent to the client: database errors can quote row contents.
	cause error
}

// Error implements error. It includes the cause, so it is for logs only; the
// client gets Message.
func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap exposes the cause to errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.cause }

// WithCause returns a copy of e that remembers the underlying error, for
// logging. The cause never reaches the client.
func (e *Error) WithCause(cause error) *Error {
	c := *e
	c.cause = cause
	return &c
}

// ErrAlreadyResolved is the cause of ResolveProp's refusal of a prop that
// already has a resolution or a void, when Overwrite was not asked for. A
// caller that answers that refusal in its own way tests for it with
// errors.Is, never by the message.
var ErrAlreadyResolved = errors.New("already resolved")

// Unauthorized builds an UNAUTHORIZED error. Use it both for "you must be
// logged in" and for "only admins can": the old app made no distinction.
func Unauthorized(message string) *Error {
	return &Error{Code: CodeUnauthorized, Message: message}
}

// NotFound builds a NOT_FOUND error.
func NotFound(message string) *Error {
	return &Error{Code: CodeNotFound, Message: message}
}

// Validation builds a VALIDATION_ERROR with no per-field detail.
func Validation(message string) *Error {
	return &Error{Code: CodeValidation, Message: message}
}

// ValidationFields builds a VALIDATION_ERROR carrying per-field messages.
func ValidationFields(message string, fields map[string][]string) *Error {
	return &Error{Code: CodeValidation, Message: message, Fields: fields}
}

// Database builds a DATABASE_ERROR. The message is the operation's generic
// "Failed to ..." string; attach the driver error with WithCause.
func Database(message string) *Error {
	return &Error{Code: CodeDatabase, Message: message}
}

// Unknown builds an UNKNOWN_ERROR. The old app returned it only for publish
// failures; the HTTP layer also uses it for errors that are not an *Error.
func Unknown(message string) *Error {
	return &Error{Code: CodeUnknown, Message: message}
}

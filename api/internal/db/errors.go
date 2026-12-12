package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// ViolationKind names the Postgres failures the application tells apart.
type ViolationKind int

const (
	// UniqueViolation is SQLSTATE 23505.
	UniqueViolation ViolationKind = iota + 1
	// ForeignKeyViolation is SQLSTATE 23503: either the referenced row does
	// not exist, or the row being deleted is still referenced (most foreign
	// keys here do not cascade).
	ForeignKeyViolation
	// CheckViolation is SQLSTATE 23514. Constraint says which.
	CheckViolation
	// RLSRefusal is SQLSTATE 42501: "new row violates row-level security
	// policy" on a refused INSERT or UPDATE, and also "permission denied"
	// for a missing grant. A policy hiding a row from UPDATE or DELETE is
	// NOT this: that silently affects zero rows.
	RLSRefusal
	// TriggerException is SQLSTATE P0001: a RAISE EXCEPTION in one of the
	// schema's triggers. Message is its text.
	TriggerException
)

// Violation is a classified Postgres error.
type Violation struct {
	Kind ViolationKind
	// Constraint is the violated constraint's name, when Postgres gives one
	// (unique, foreign-key and check violations).
	Constraint string
	// Message is Postgres's primary message; for TriggerException it is the
	// text the trigger raised.
	Message string
	// Table is the table involved, when Postgres says.
	Table string
}

// AsViolation classifies err. It reports false for nil, for errors that did
// not come from Postgres, and for SQLSTATEs the application does not
// distinguish. It sees through wrapping, including WithRLS's commit error.
func AsViolation(err error) (Violation, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return Violation{}, false
	}
	var kind ViolationKind
	switch pgErr.Code {
	case "23505":
		kind = UniqueViolation
	case "23503":
		kind = ForeignKeyViolation
	case "23514":
		kind = CheckViolation
	case "42501":
		kind = RLSRefusal
	case "P0001":
		kind = TriggerException
	default:
		return Violation{}, false
	}
	return Violation{
		Kind:       kind,
		Constraint: pgErr.ConstraintName,
		Message:    pgErr.Message,
		Table:      pgErr.TableName,
	}, true
}

func isKind(err error, kind ViolationKind) bool {
	v, ok := AsViolation(err)
	return ok && v.Kind == kind
}

// IsUniqueViolation reports whether err is a unique-constraint violation.
func IsUniqueViolation(err error) bool { return isKind(err, UniqueViolation) }

// IsForeignKeyViolation reports whether err is a foreign-key violation, in
// either direction (missing parent, or still-referenced row).
func IsForeignKeyViolation(err error) bool { return isKind(err, ForeignKeyViolation) }

// IsCheckViolation reports whether err is a CHECK violation, and which
// constraint. Several CHECKs are the only validation for some inputs.
func IsCheckViolation(err error) (constraint string, ok bool) {
	v, is := AsViolation(err)
	if !is || v.Kind != CheckViolation {
		return "", false
	}
	return v.Constraint, true
}

// IsRLSRefusal reports whether Postgres refused the statement for
// insufficient privilege: a row-level security WITH CHECK failure, or a
// missing grant. The old app surfaced both as a generic DATABASE_ERROR.
func IsRLSRefusal(err error) bool { return isKind(err, RLSRefusal) }

// IsTriggerException reports whether err was raised by a trigger's RAISE
// EXCEPTION, and returns the trigger's message.
func IsTriggerException(err error) (message string, ok bool) {
	v, is := AsViolation(err)
	if !is || v.Kind != TriggerException {
		return "", false
	}
	return v.Message, true
}

// Timeout names a limit that ended a database call. TimeoutOf reports which.
type Timeout string

const (
	// StatementTimeout is SQLSTATE 57014 raised by statement_timeout
	// (Limits.Statement): the statement ran too long and Postgres cancelled
	// it.
	StatementTimeout Timeout = "statement_timeout"
	// LockTimeout is SQLSTATE 55P03 (lock_not_available), raised by
	// lock_timeout (Limits.LockWait). Nothing here locks with NOWAIT, the
	// other source of 55P03.
	LockTimeout Timeout = "lock_timeout"
	// IdleInTransactionTimeout is SQLSTATE 25P03, raised by
	// idle_in_transaction_session_timeout (Limits.IdleInTransaction).
	// Postgres has ended the whole session.
	IdleInTransactionTimeout Timeout = "idle_in_transaction_session_timeout"
	// QueryCanceled is SQLSTATE 57014 for any other reason: an operator's
	// pg_cancel_backend, or a cancel request from a client.
	QueryCanceled Timeout = "query_canceled"
	// ContextDeadline is the caller's context running out (the server's
	// request deadline, or a background job's own): pgx gave up on the call.
	ContextDeadline Timeout = "context_deadline"
)

// TimeoutOf reports whether err is a database call ended by a time limit
// (or, QueryCanceled, cancelled by someone), and which. It sees through
// wrapping, including WithRLS's own. A context that was cancelled rather
// than timed out (a client that went away) is not a timeout.
//
// None of these is a Violation: an operation answers them with its generic
// DATABASE_ERROR, and this is only so the log can say plainly why.
func TimeoutOf(err error) (Timeout, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "57014":
			// The only way to tell a statement_timeout from another cancel
			// is the message; the server's own text, in English unless
			// lc_messages says otherwise, so anything else counts as a
			// plain cancel rather than a wrong guess.
			if pgErr.Message == "canceling statement due to statement timeout" {
				return StatementTimeout, true
			}
			return QueryCanceled, true
		case "55P03":
			return LockTimeout, true
		case "25P03":
			return IdleInTransactionTimeout, true
		}
		return "", false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ContextDeadline, true
	}
	return "", false
}

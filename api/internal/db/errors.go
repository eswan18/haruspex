package db

import (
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

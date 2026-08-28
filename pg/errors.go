package pg

import (
	"errors"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Error codes returned by this package.
var (
	ErrSerialization    = errs.New("pg.serialization_failure", "serialization failure, retry the transaction")
	ErrDeadlock         = errs.New("pg.deadlock_detected", "deadlock detected, retry the transaction")
	ErrUniqueViolation  = errs.New("pg.unique_violation", "unique constraint violated")
	ErrForeignKey       = errs.New("pg.foreign_key_violation", "foreign key constraint violated")
	ErrCheckViolation   = errs.New("pg.check_violation", "check constraint violated")
	ErrLockNotAvailable = errs.New("pg.lock_not_available", "lock not available")
	ErrNotFound         = errs.New("pg.not_found", "no rows")
)

// SQLSTATE codes used by gpf.
const (
	codeUniqueViolation      = "23505"
	codeForeignKeyViolation  = "23503"
	codeCheckViolation       = "23514"
	codeSerializationFailure = "40001"
	codeDeadlockDetected     = "40P01"
	codeLockNotAvailable     = "55P03"
)

// MapError converts Postgres errors to errs codes, keeping the original in the chain.
// Errors it does not recognize are returned unchanged. nil stays nil.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.Wrap(ErrNotFound.Code, ErrNotFound.Message, err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	var base *errs.Error
	switch pgErr.Code {
	case codeUniqueViolation:
		base = ErrUniqueViolation
	case codeForeignKeyViolation:
		base = ErrForeignKey
	case codeCheckViolation:
		base = ErrCheckViolation
	case codeSerializationFailure:
		base = ErrSerialization
	case codeDeadlockDetected:
		base = ErrDeadlock
	case codeLockNotAvailable:
		base = ErrLockNotAvailable
	default:
		return err
	}
	msg := base.Message
	if pgErr.ConstraintName != "" {
		msg += " (" + pgErr.ConstraintName + ")"
	}
	return errs.Wrap(base.Code, msg, err)
}

// IsRetryable reports whether the transaction that produced err can be retried as a whole.
func IsRetryable(err error) bool {
	if errors.Is(err, ErrSerialization) || errors.Is(err, ErrDeadlock) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == codeSerializationFailure || pgErr.Code == codeDeadlockDetected
	}
	return false
}

// Constraint returns the name of the violated constraint, or "".
func Constraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}

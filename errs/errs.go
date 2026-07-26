// Package errs provides typed errors with stable, machine-readable codes.
//
// Every goledger package returns *[Error] values whose [Code] has the form
// "<package>.<snake_case>", for example "ledger.insufficient_funds". Codes are
// part of the public API: they are never renamed or reused once released.
//
// Packages declare their codes as sentinels so callers match with errors.Is,
// which compares codes, not pointers. A sentinel refined with [Error.With] or
// wrapped with fmt.Errorf still matches.
package errs

import "errors"

// Code is a stable error identifier: "<package>.<snake_case>".
type Code string

// Error is the error type returned by every goledger package.
type Error struct {
	Code    Code
	Message string
	Err     error
}

// New returns an error with a code and a human message.
func New(code Code, msg string) *Error {
	return &Error{Code: code, Message: msg}
}

// Wrap returns an error with a code that wraps an underlying error.
func Wrap(code Code, msg string, err error) *Error {
	return &Error{Code: code, Message: msg, Err: err}
}

func (e *Error) Error() string {
	s := string(e.Code) + ": " + e.Message
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap returns the wrapped error.
func (e *Error) Unwrap() error { return e.Err }

// Is matches any *Error with the same code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// With returns a copy of e with a more specific message, keeping the code.
func (e *Error) With(msg string) *Error {
	return &Error{Code: e.Code, Message: msg, Err: e.Err}
}

// CodeOf returns the code of the first *Error in the chain, or "".
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

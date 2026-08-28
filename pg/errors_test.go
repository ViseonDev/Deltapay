package pg

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMapError(t *testing.T) {
	plain := errors.New("boom")
	tests := []struct {
		name      string
		in        error
		want      errs.Code
		retryable bool
	}{
		{"nil", nil, "", false},
		{"plain", plain, "", false},
		{"no rows", pgx.ErrNoRows, ErrNotFound.Code, false},
		{"unique", &pgconn.PgError{Code: "23505", ConstraintName: "gpf_x_key"}, ErrUniqueViolation.Code, false},
		{"foreign key", &pgconn.PgError{Code: "23503"}, ErrForeignKey.Code, false},
		{"check", &pgconn.PgError{Code: "23514"}, ErrCheckViolation.Code, false},
		{"serialization", &pgconn.PgError{Code: "40001"}, ErrSerialization.Code, true},
		{"deadlock", &pgconn.PgError{Code: "40P01"}, ErrDeadlock.Code, true},
		{"lock", &pgconn.PgError{Code: "55P03"}, ErrLockNotAvailable.Code, false},
		{"other", &pgconn.PgError{Code: "42601"}, "", false},
		{"wrapped", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "40001"}), ErrSerialization.Code, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MapError(tt.in)
			if errs.CodeOf(got) != tt.want {
				t.Fatalf("code = %q, want %q", errs.CodeOf(got), tt.want)
			}
			if tt.in != nil && !errors.Is(got, tt.in) {
				t.Fatal("original error must stay in the chain")
			}
			if IsRetryable(got) != tt.retryable || IsRetryable(tt.in) != tt.retryable {
				t.Fatalf("IsRetryable = %v, want %v", IsRetryable(got), tt.retryable)
			}
		})
	}
}

func TestConstraint(t *testing.T) {
	err := MapError(&pgconn.PgError{Code: "23505", ConstraintName: "gpf_accounts_pkey"})
	if Constraint(err) != "gpf_accounts_pkey" {
		t.Fatalf("Constraint = %q", Constraint(err))
	}
	if Constraint(errors.New("x")) != "" {
		t.Fatal("plain error has no constraint")
	}
}

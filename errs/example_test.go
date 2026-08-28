package errs_test

import (
	"errors"
	"fmt"

	"github.com/ViseonDev/GoPaymentFramework/errs"
)

var ErrInsufficientFunds = errs.New("ledger.insufficient_funds", "insufficient funds")

func Example() {
	err := fmt.Errorf("transfer t_42: %w", ErrInsufficientFunds.With("account acc_1 would go negative"))

	fmt.Println(errors.Is(err, ErrInsufficientFunds))
	fmt.Println(errs.CodeOf(err))
	// Output:
	// true
	// ledger.insufficient_funds
}

func ExampleWrap() {
	cause := errors.New("connection reset")
	err := errs.Wrap("outbox.publish_failed", "publish event", cause)
	fmt.Println(err)
	fmt.Println(errors.Is(err, cause))
	// Output:
	// outbox.publish_failed: publish event: connection reset
	// true
}

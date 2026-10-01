package statemachine_test

import (
	"fmt"

	"github.com/ViseonDev/GoPaymentFramework/money"
	"github.com/ViseonDev/GoPaymentFramework/statemachine"
)

func ExamplePayment() {
	p, _ := statemachine.NewPayment("pay_1", money.MustParse("80.00", money.EUR))
	_ = p.Apply(statemachine.PaymentEvent{Type: statemachine.EventAuthorize})

	// Ship part of the order, capture what was shipped, release the rest.
	_ = p.Apply(statemachine.PaymentEvent{Type: statemachine.EventCapture, Amount: money.MustParse("50.00", money.EUR)})
	fmt.Println(p.State, p.Remaining())
	_ = p.Apply(statemachine.PaymentEvent{Type: statemachine.EventVoid})
	fmt.Println(p.State, p.Captured)

	err := p.Apply(statemachine.PaymentEvent{Type: statemachine.EventRefund, Amount: money.MustParse("60.00", money.EUR)})
	fmt.Println(err)
	// Output:
	// partially_captured 30.00 EUR
	// captured 50.00 EUR
	// statemachine.amount_exceeded: refund of 60.00 EUR exceeds available 50.00 EUR
}

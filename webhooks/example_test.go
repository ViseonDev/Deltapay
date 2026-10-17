package webhooks_test

import (
	"fmt"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/webhooks"
)

func Example() {
	secret := []byte("whsec_example")
	body := []byte(`{"id":"evt_1","type":"payment.captured"}`)
	sent := time.Unix(1760000000, 0)

	header := webhooks.Sign(secret, sent, body)
	fmt.Println(header[:13])

	// The receiver accepts the request within the tolerance...
	fmt.Println(webhooks.Verify([][]byte{secret}, header, body, sent.Add(time.Minute), 5*time.Minute))
	// ...and rejects a tampered body.
	err := webhooks.Verify([][]byte{secret}, header, []byte(`{"id":"evt_2"}`), sent, 5*time.Minute)
	fmt.Println(err != nil)
	// Output:
	// t=1760000000,
	// <nil>
	// true
}

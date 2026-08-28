package money_test

import (
	"encoding/json"
	"fmt"

	"github.com/ViseonDev/GoPaymentFramework/money"
)

func Example() {
	price := money.New(10000, money.EUR)
	parts, _ := price.Split(3)
	fmt.Println(parts)
	// Output: [33.34 EUR 33.33 EUR 33.33 EUR]
}

func ExampleAmount_Add() {
	a := money.MustParse("10.50", money.EUR)
	b := money.MustParse("0.75", money.EUR)
	sum, _ := a.Add(b)
	fmt.Println(sum)

	_, err := a.Add(money.New(1, money.USD))
	fmt.Println(err)
	// Output:
	// 11.25 EUR
	// money.currency_mismatch: EUR vs USD
}

func ExampleAmount_Allocate() {
	// A 100.00 EUR payment: 97% to the merchant, 3% platform fee.
	parts, _ := money.New(10000, money.EUR).Allocate(97, 3)
	fmt.Println(parts[0], parts[1])
	// Output: 97.00 EUR 3.00 EUR
}

func ExampleParse() {
	a, _ := money.Parse("1.234", money.KWD)
	fmt.Println(a.Minor(), a)

	_, err := money.Parse("10.505", money.EUR)
	fmt.Println(err)
	// Output:
	// 1234 1.234 KWD
	// money.invalid_format: cannot parse "10.505" as EUR
}

func ExampleAmount_MarshalJSON() {
	b, _ := json.Marshal(money.New(1050, money.EUR))
	fmt.Println(string(b))
	// Output: {"value":1050,"currency":"EUR"}
}

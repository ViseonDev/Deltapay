package psp

import (
	"errors"
	"fmt"
	"testing"
)

func TestNewError(t *testing.T) {
	pe := &ProviderError{Provider: "stripe", HTTPStatus: 402, Code: "card_declined", DeclineCode: "do_not_honor", RequestID: "req_1"}
	err := fmt.Errorf("authorize: %w", NewError(ErrCardDeclined, pe))
	if !errors.Is(err, ErrCardDeclined) || errors.Is(err, ErrExpiredCard) {
		t.Fatal("code not matched")
	}
	if DetailOf(err) != pe {
		t.Fatal("detail lost")
	}
	want := "authorize: psp.card_declined: payment method declined: stripe 402 card_declined/do_not_honor (request req_1)"
	if err.Error() != want {
		t.Fatalf("got  %q\nwant %q", err.Error(), want)
	}
	if DetailOf(errors.New("x")) != nil {
		t.Fatal("detail from plain error")
	}
}

func TestClassification(t *testing.T) {
	cases := []struct {
		err                error
		retryable, decline bool
	}{
		{ErrRateLimited, true, false},
		{ErrUnavailable, true, false},
		{ErrTimeout, true, false},
		{ErrInsufficientFunds, false, true},
		{ErrAuthenticationNeeded, false, true},
		{ErrInvalidState, false, false},
		{ErrUnknown, false, false},
		{errors.New("plain"), false, false},
	}
	for _, c := range cases {
		wrapped := fmt.Errorf("op: %w", c.err)
		if Retryable(wrapped) != c.retryable || Declined(wrapped) != c.decline {
			t.Errorf("%v: retryable=%v declined=%v", c.err, Retryable(wrapped), Declined(wrapped))
		}
	}
}

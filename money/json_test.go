package money

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestJSON(t *testing.T) {
	b, err := json.Marshal(New(1050, EUR))
	if err != nil || string(b) != `{"value":1050,"currency":"EUR"}` {
		t.Fatalf("Marshal = %s, %v", b, err)
	}
	var a Amount
	if err := json.Unmarshal(b, &a); err != nil || a != New(1050, EUR) {
		t.Fatalf("Unmarshal = %v, %v", a, err)
	}
	if err := json.Unmarshal([]byte(`{"value":1,"currency":"ZZZ"}`), &a); !errors.Is(err, ErrUnknownCurrency) {
		t.Fatalf("unknown currency err = %v", err)
	}
}

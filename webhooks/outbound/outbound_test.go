package outbound

import (
	"errors"
	"testing"
)

func TestWants(t *testing.T) {
	e := Endpoint{Topics: []string{"payment.*", "refund.created"}}
	for topic, want := range map[string]bool{
		"payment.captured": true,
		"payment.":         true,
		"payments.x":       false,
		"refund.created":   true,
		"refund.failed":    false,
		"":                 false,
	} {
		if e.Wants(topic) != want {
			t.Errorf("Wants(%q) = %v", topic, !want)
		}
	}
	if !(Endpoint{Topics: []string{"*"}}).Wants("anything") {
		t.Error("* matches everything")
	}
}

func TestValidateURL(t *testing.T) {
	ok := []string{"https://hooks.example.com/deltapay", "https://example.com:8443/x?y=1"}
	bad := []string{"http://example.com", "ftp://example.com", "/relative", "https://user:pw@example.com",
		"https://example.com/#frag", "https://", "mailto:x@example.com"}
	for _, u := range ok {
		if err := ValidateURL(u, false); err != nil {
			t.Errorf("ValidateURL(%q) = %v", u, err)
		}
	}
	for _, u := range bad {
		if err := ValidateURL(u, false); !errors.Is(err, ErrInvalidEndpoint) {
			t.Errorf("ValidateURL(%q) = %v", u, err)
		}
	}
	if err := ValidateURL("http://localhost:8080/hook", true); err != nil {
		t.Errorf("allowHTTP: %v", err)
	}
}

func TestNewSecret(t *testing.T) {
	a, b := NewSecret(), NewSecret()
	if len(a) != 32 || string(a) == string(b) {
		t.Fatal("secrets must be 32 random bytes")
	}
}

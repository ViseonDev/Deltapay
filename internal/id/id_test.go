package id

import (
	"sort"
	"testing"
	"time"
)

func TestNew(t *testing.T) {
	t0 := time.Date(2026, 8, 10, 20, 0, 0, 0, time.UTC)
	s := New(t0)
	if !Valid(s) {
		t.Fatalf("invalid %q", s)
	}
	if s[14] != '7' {
		t.Fatalf("version nibble = %c", s[14])
	}
	if v := s[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("variant nibble = %c", v)
	}
	if New(t0) == s {
		t.Fatal("ids must be unique")
	}
}

func TestTimeOrdered(t *testing.T) {
	t0 := time.Date(2026, 8, 10, 20, 0, 0, 0, time.UTC)
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = New(t0.Add(time.Duration(i) * time.Millisecond))
	}
	if !sort.StringsAreSorted(ids) {
		t.Fatal("ids of later times must sort after earlier ones")
	}
}

func TestValid(t *testing.T) {
	for _, s := range []string{"", "not-a-uuid", "0198C1A2-7F3E-7B21-9C4D-5E6F70819A2B", "0198c1a2x7f3e-7b21-9c4d-5e6f70819a2b"} {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
}

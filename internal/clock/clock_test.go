package clock

import (
	"testing"
	"time"
)

func TestFake(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := NewFake(start)
	c.Advance(time.Hour)
	if !c.Now().Equal(start.Add(time.Hour)) {
		t.Fatalf("got %v", c.Now())
	}
}

func TestSystemIsUTC(t *testing.T) {
	if (System{}).Now().Location() != time.UTC {
		t.Fatal("system clock must be UTC")
	}
}

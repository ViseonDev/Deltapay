package backoff

import (
	"testing"
	"time"
)

func TestDelayBounds(t *testing.T) {
	p := Policy{Base: time.Second, Max: time.Minute}
	for attempt := 1; attempt <= 20; attempt++ {
		ceiling := min(time.Second<<(attempt-1), time.Minute)
		if attempt > 7 {
			ceiling = time.Minute
		}
		for range 50 {
			d := p.Delay(attempt)
			if d < ceiling/2 || d > ceiling {
				t.Fatalf("attempt %d: %v outside [%v, %v]", attempt, d, ceiling/2, ceiling)
			}
		}
	}
}

func TestDelayDeterministic(t *testing.T) {
	zero := Policy{Base: time.Second, Max: time.Hour, Rand: func() float64 { return 0 }}
	one := Policy{Base: time.Second, Max: time.Hour, Rand: func() float64 { return 0.999999 }}
	if zero.Delay(3) != 2*time.Second {
		t.Fatalf("min delay = %v", zero.Delay(3))
	}
	if d := one.Delay(3); d < 3999*time.Millisecond || d > 4*time.Second {
		t.Fatalf("max delay = %v", d)
	}
}

func TestZeroValue(t *testing.T) {
	var p Policy
	if d := p.Delay(0); d < 500*time.Millisecond || d > time.Second {
		t.Fatalf("zero value first delay = %v", d)
	}
	if d := p.Delay(1000); d > time.Hour {
		t.Fatalf("delay above cap: %v", d)
	}
}

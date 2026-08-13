// Package backoff computes retry delays: exponential growth with full jitter.
package backoff

import (
	"math/rand/v2"
	"time"
)

// Policy describes retry delays. The zero value is usable: 1s base, 1h cap.
type Policy struct {
	Base time.Duration // delay ceiling for the first retry
	Max  time.Duration // cap on the ceiling
	// Rand returns a float in [0, 1). Default math/rand/v2. Tests inject a fixed source.
	Rand func() float64
}

// Delay returns the wait before retry number attempt (1-based):
// a uniform value in [ceiling/2, ceiling] where ceiling = min(Max, Base * 2^(attempt-1)).
// Keeping half the ceiling avoids hammering a recovering endpoint with near-zero delays.
func (p Policy) Delay(attempt int) time.Duration {
	base, maxD := p.Base, p.Max
	if base <= 0 {
		base = time.Second
	}
	if maxD <= 0 {
		maxD = time.Hour
	}
	if attempt < 1 {
		attempt = 1
	}
	ceiling := base
	for i := 1; i < attempt && ceiling < maxD; i++ {
		ceiling *= 2
	}
	ceiling = min(ceiling, maxD)
	r := p.Rand
	if r == nil {
		r = rand.Float64
	}
	half := ceiling / 2
	return half + time.Duration(r()*float64(ceiling-half))
}

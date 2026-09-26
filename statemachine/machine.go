// Package statemachine provides a small finite state machine and the payment
// lifecycle built on it.
//
// A Machine is an immutable table of transitions. It answers one question,
// "from state S, what does event E lead to?", and rejects anything not in the
// table with statemachine.invalid_transition. Payment adds amount rules on top:
// captures never exceed the authorization, refunds never exceed captures.
package statemachine

import (
	"fmt"
	"slices"

	"github.com/ViseonDev/GoPaymentFramework/errs"
)

// Error codes returned by this package.
var (
	ErrInvalidTransition = errs.New("statemachine.invalid_transition", "transition not allowed")
	ErrInvalidDefinition = errs.New("statemachine.invalid_definition", "invalid state machine definition")
)

// Transition moves from any of From to To on Event.
type Transition[S, E comparable] struct {
	From  []S
	Event E
	To    S
}

// Machine is an immutable transition table. Safe for concurrent use.
type Machine[S, E comparable] struct {
	next   map[S]map[E]S
	states []S
}

// New builds a machine. Two transitions for the same (state, event) are an error.
func New[S, E comparable](ts ...Transition[S, E]) (*Machine[S, E], error) {
	m := &Machine[S, E]{next: map[S]map[E]S{}}
	seen := map[S]bool{}
	addState := func(s S) {
		if !seen[s] {
			seen[s] = true
			m.states = append(m.states, s)
		}
	}
	for _, t := range ts {
		if len(t.From) == 0 {
			return nil, ErrInvalidDefinition.With(fmt.Sprintf("transition on %v has no source state", t.Event))
		}
		for _, from := range t.From {
			addState(from)
			if m.next[from] == nil {
				m.next[from] = map[E]S{}
			}
			if prev, dup := m.next[from][t.Event]; dup {
				return nil, ErrInvalidDefinition.With(fmt.Sprintf("%v on %v leads to both %v and %v", from, t.Event, prev, t.To))
			}
			m.next[from][t.Event] = t.To
		}
		addState(t.To)
	}
	return m, nil
}

// MustNew is New that panics on an invalid definition. For package-level tables.
func MustNew[S, E comparable](ts ...Transition[S, E]) *Machine[S, E] {
	m, err := New(ts...)
	if err != nil {
		panic(err)
	}
	return m
}

// Next returns the state reached from `from` on e.
func (m *Machine[S, E]) Next(from S, e E) (S, error) {
	to, ok := m.next[from][e]
	if !ok {
		return from, ErrInvalidTransition.With(fmt.Sprintf("%v cannot handle %v", from, e))
	}
	return to, nil
}

// Can reports whether e is allowed in state from.
func (m *Machine[S, E]) Can(from S, e E) bool {
	_, ok := m.next[from][e]
	return ok
}

// Events returns the events allowed in state s, in definition order is not guaranteed.
func (m *Machine[S, E]) Events(s S) []E {
	out := make([]E, 0, len(m.next[s]))
	for e := range m.next[s] {
		out = append(out, e)
	}
	return out
}

// Terminal reports whether no event leaves s.
func (m *Machine[S, E]) Terminal(s S) bool { return len(m.next[s]) == 0 }

// States returns every state mentioned in the table.
func (m *Machine[S, E]) States() []S { return slices.Clone(m.states) }

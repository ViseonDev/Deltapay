package statemachine

import (
	"errors"
	"testing"
)

type light string
type signal string

func traffic(t *testing.T) *Machine[light, signal] {
	t.Helper()
	m, err := New(
		Transition[light, signal]{From: []light{"red"}, Event: "go", To: "green"},
		Transition[light, signal]{From: []light{"green"}, Event: "slow", To: "amber"},
		Transition[light, signal]{From: []light{"amber"}, Event: "stop", To: "red"},
		Transition[light, signal]{From: []light{"red", "green", "amber"}, Event: "break", To: "off"},
	)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestNext(t *testing.T) {
	m := traffic(t)
	tests := []struct {
		from light
		ev   signal
		to   light
		err  error
	}{
		{"red", "go", "green", nil},
		{"green", "slow", "amber", nil},
		{"amber", "break", "off", nil},
		{"red", "slow", "red", ErrInvalidTransition},
		{"off", "go", "off", ErrInvalidTransition},
		{"unknown", "go", "unknown", ErrInvalidTransition},
	}
	for _, tt := range tests {
		to, err := m.Next(tt.from, tt.ev)
		if to != tt.to || !errors.Is(err, tt.err) || (tt.err == nil) != (err == nil) {
			t.Errorf("Next(%s, %s) = %s, %v", tt.from, tt.ev, to, err)
		}
		if m.Can(tt.from, tt.ev) != (tt.err == nil) {
			t.Errorf("Can(%s, %s) disagrees with Next", tt.from, tt.ev)
		}
	}
}

func TestTerminalAndEvents(t *testing.T) {
	m := traffic(t)
	if !m.Terminal("off") || m.Terminal("red") {
		t.Fatal("terminal states wrong")
	}
	if len(m.Events("red")) != 2 || len(m.States()) != 4 {
		t.Fatalf("events = %v, states = %v", m.Events("red"), m.States())
	}
}

func TestInvalidDefinitions(t *testing.T) {
	_, err := New(
		Transition[light, signal]{From: []light{"red"}, Event: "go", To: "green"},
		Transition[light, signal]{From: []light{"red"}, Event: "go", To: "amber"},
	)
	if !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("ambiguous transition: err = %v", err)
	}
	if _, err := New(Transition[light, signal]{Event: "go", To: "green"}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("no source: err = %v", err)
	}
}

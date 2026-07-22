package errs

import (
	"errors"
	"fmt"
	"testing"
)

var errSample = New("sample.thing_failed", "thing failed")

func TestIsMatchesOnCode(t *testing.T) {
	err := errSample.With("thing failed for id 42")
	if !errors.Is(err, errSample) {
		t.Fatal("same code must match")
	}
	if errors.Is(err, New("sample.other", "x")) {
		t.Fatal("different code must not match")
	}
}

func TestIsThroughWrapping(t *testing.T) {
	err := fmt.Errorf("context: %w", errSample.With("detail"))
	if !errors.Is(err, errSample) {
		t.Fatal("must match through fmt wrapping")
	}
}

func TestCodeOf(t *testing.T) {
	cause := errors.New("io failure")
	err := fmt.Errorf("outer: %w", Wrap("sample.io", "read", cause))
	if got := CodeOf(err); got != "sample.io" {
		t.Fatalf("CodeOf = %q", got)
	}
	if !errors.Is(err, cause) {
		t.Fatal("must keep the underlying cause")
	}
	if CodeOf(errors.New("plain")) != "" {
		t.Fatal("plain error has no code")
	}
}

func TestErrorString(t *testing.T) {
	got := Wrap("sample.io", "read", errors.New("eof")).Error()
	if got != "sample.io: read: eof" {
		t.Fatalf("got %q", got)
	}
}

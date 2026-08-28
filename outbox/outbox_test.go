package outbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/internal/clock"
	"github.com/ViseonDev/GoPaymentFramework/pg"
)

type recordingStore struct {
	Store
	inserted []Event
}

func (s *recordingStore) Insert(_ context.Context, _ pg.DBTX, events []Event) error {
	s.inserted = append(s.inserted, events...)
	return nil
}

func TestEnqueueFillsIDAndTime(t *testing.T) {
	t0 := time.Date(2026, 8, 11, 20, 0, 0, 0, time.UTC)
	s := &recordingStore{}
	o := New(s, clock.NewFake(t0))
	events := []Event{
		{Topic: "transfer.completed", AggregateType: "transfer", AggregateID: "t_1", Payload: []byte(`{}`)},
		{Topic: "report.ready"},
	}
	if err := o.Enqueue(context.Background(), nil, events...); err != nil {
		t.Fatal(err)
	}
	if len(s.inserted) != 2 {
		t.Fatalf("inserted %d", len(s.inserted))
	}
	for _, e := range events {
		if e.ID == "" || !e.CreatedAt.Equal(t0) {
			t.Fatalf("event not filled: %+v", e)
		}
	}
	if events[0].ID == events[1].ID {
		t.Fatal("ids must differ")
	}
}

func TestEnqueueValidates(t *testing.T) {
	o := New(&recordingStore{}, nil)
	bad := []Event{
		{},
		{Topic: "x", AggregateType: "account"},
		{Topic: "x", AggregateID: "a_1"},
		{Topic: "x", ID: "not-a-uuid"},
	}
	for _, e := range bad {
		if err := o.Enqueue(context.Background(), nil, e); !errors.Is(err, ErrInvalidEvent) {
			t.Errorf("Enqueue(%+v) err = %v", e, err)
		}
	}
}

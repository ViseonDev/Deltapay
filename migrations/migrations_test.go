package migrations

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/ViseonDev/GoPaymentFramework/internal/pgtest"
)

func TestMain(m *testing.M) { pgtest.Main(m, nil) }

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		version int
		ok      bool
	}{
		{"0001_init.sql", 1, true},
		{"0042_ledger_entries.sql", 42, true},
		{"1_init.sql", 0, false},
		{"0001.sql", 0, false},
		{"0001_.sql", 0, false},
		{"0000_zero.sql", 0, false},
		{"abcd_x.sql", 0, false},
		{"0001_init.txt", 0, false},
	}
	for _, tt := range tests {
		m, err := parse(tt.name)
		if tt.ok != (err == nil) || (tt.ok && m.Version != tt.version) {
			t.Errorf("parse(%q) = %d, %v", tt.name, m.Version, err)
		}
		if !tt.ok && !errors.Is(err, ErrInvalidFile) {
			t.Errorf("parse(%q) err = %v", tt.name, err)
		}
	}
}

func TestAllSortedAndUnique(t *testing.T) {
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("no embedded migrations")
	}
	for i := range all {
		if all[i].Version != i+1 {
			t.Fatalf("versions must be contiguous from 1, got %d at %d", all[i].Version, i)
		}
	}
}

func TestUpIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	all, _ := All()

	applied, err := Apply(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != len(all) {
		t.Fatalf("applied %v, want %d migrations", applied, len(all))
	}
	again, err := Apply(ctx, db)
	if err != nil || len(again) != 0 {
		t.Fatalf("second run applied %v, %v", again, err)
	}
	got, err := Applied(ctx, db)
	if err != nil || !reflect.DeepEqual(got, applied) {
		t.Fatalf("Applied = %v, %v; want %v", got, err, applied)
	}
}

func TestConcurrentUp(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	var wg sync.WaitGroup
	errc := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errc <- Up(ctx, db)
		}()
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Fatal(err)
		}
	}
}

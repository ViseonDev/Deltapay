package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/ViseonDev/Deltapay/audit"
	"github.com/ViseonDev/Deltapay/internal/pgtest"
	"github.com/ViseonDev/Deltapay/migrations"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

func TestConcurrentAppendsKeepTheChain(t *testing.T) {
	ctx, db := context.Background(), pgtest.New(t)
	log := audit.New(New(), nil)
	var wg sync.WaitGroup
	errc := make(chan error, 40)
	for i := range 40 {
		wg.Go(func() {
			errc <- pg.WithTx(ctx, db, func(tx pgx.Tx) error {
				_, err := log.Append(ctx, tx, audit.Entry{Actor: fmt.Sprintf("worker:%d", i), Action: "test.append", Data: []byte(`{}`)})
				return err
			})
		})
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Fatal(err)
		}
	}
	rep, err := log.Verify(ctx, db)
	if err != nil || rep.Records != 40 {
		t.Fatalf("%+v, %v", rep, err)
	}
}

func TestRolledBackAppendLeavesNoGap(t *testing.T) {
	ctx, db := context.Background(), pgtest.New(t)
	log := audit.New(New(), nil)
	boom := errors.New("business change failed")
	_ = pg.WithTx(ctx, db, func(tx pgx.Tx) error {
		_, _ = log.Append(ctx, tx, audit.Entry{Actor: "a", Action: "x"})
		return boom
	})
	if _, err := log.Append(ctx, db, audit.Entry{Actor: "a", Action: "y"}); err != nil {
		t.Fatal(err)
	}
	if rep, err := log.Verify(ctx, db); err != nil || rep.Records != 1 {
		t.Fatalf("%+v, %v", rep, err)
	}
}

func TestTamperingInTheDatabaseIsDetected(t *testing.T) {
	ctx, db := context.Background(), pgtest.New(t)
	log := audit.New(New(), nil)
	for i := range 3 {
		if _, err := log.Append(ctx, db, audit.Entry{Actor: "a", Action: "x", Subject: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE dp_audit_log SET actor = 'b'`); err == nil {
		t.Fatal("update allowed")
	}
	// A superuser can bypass the trigger; the chain still catches it.
	if _, err := db.Exec(ctx, `ALTER TABLE dp_audit_log DISABLE TRIGGER dp_audit_log_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE dp_audit_log SET actor = 'b' WHERE seq = 2`); err != nil {
		t.Fatal(err)
	}
	rep, err := log.Verify(ctx, db)
	if !errors.Is(err, audit.ErrChainBroken) || rep.Records != 1 {
		t.Fatalf("%+v, %v", rep, err)
	}
}

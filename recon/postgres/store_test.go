package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/internal/id"
	"github.com/ViseonDev/Deltapay/internal/pgtest"
	"github.com/ViseonDev/Deltapay/migrations"
	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/recon"
)

func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }

var day = time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)

func eur(s string) money.Amount { return money.MustParse(s, money.EUR) }

func TestSaveAndRead(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	res := recon.Match(
		[]recon.Line{{Key: "a", Amount: eur("1.00"), Date: day, Type: "payment"}, {Key: "b", Amount: eur("2.00")}, {Key: "c", Amount: eur("3.00")}},
		[]recon.Line{{Key: "a", Amount: eur("1.00"), Date: day, Source: "r.csv:2"}, {Key: "b", Amount: eur("2.50"), Source: "r.csv:3"}, {Key: "z", Amount: money.MustParse("9", money.JPY)}},
		recon.Options{})
	run := recon.Run{ID: id.New(day), Source: "stripe", PeriodStart: day, PeriodEnd: day.Add(24 * time.Hour), CreatedAt: day}
	if err := s.SaveRun(ctx, db, run, res); err != nil {
		t.Fatal(err)
	}
	got, err := s.Run(ctx, db, run.ID)
	if err != nil || got.Source != "stripe" || !got.PeriodEnd.Equal(run.PeriodEnd) {
		t.Fatalf("%+v, %v", got, err)
	}
	want := map[recon.Status]int{recon.Matched: 1, recon.Mismatched: 1, recon.Missing: 1, recon.Unexpected: 1}
	for st, n := range want {
		if got.Counts[st] != n {
			t.Errorf("%s: %d", st, got.Counts[st])
		}
	}
	items, err := s.Items(ctx, db, run.ID, "", 0, 10)
	if err != nil || len(items) != len(res.Items) {
		t.Fatalf("%d items, %v", len(items), err)
	}
	for i, it := range items {
		orig := res.Items[i]
		if it.Seq != i+1 || it.Status != orig.Status || it.Detail != orig.Detail {
			t.Errorf("item %d: %+v", i, it)
		}
		for _, pair := range [][2]*recon.Line{{it.Expected, orig.Expected}, {it.Reported, orig.Reported}} {
			if (pair[0] == nil) != (pair[1] == nil) || (pair[0] != nil && *pair[0] != *pair[1]) {
				t.Errorf("item %d: %+v != %+v", i, pair[0], pair[1])
			}
		}
	}
	mism, _ := s.Items(ctx, db, run.ID, recon.Mismatched, 0, 10)
	if len(mism) != 1 || mism[0].Expected.Key != "b" {
		t.Fatalf("filter: %+v", mism)
	}
}

func TestRunNotFound(t *testing.T) {
	if _, err := New().Run(context.Background(), pgtest.New(t), id.New(day)); !errors.Is(err, recon.ErrRunNotFound) {
		t.Fatal(err)
	}
}

func TestLargeRunAndPaging(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	var lines []recon.Line
	for i := range 12000 {
		lines = append(lines, recon.Line{Key: fmt.Sprint(i), Amount: money.New(int64(i), money.EUR)})
	}
	run := recon.Run{ID: id.New(day), Source: "bank", PeriodStart: day, PeriodEnd: day, CreatedAt: day}
	if err := s.SaveRun(ctx, db, run, recon.Match(lines, lines, recon.Options{})); err != nil {
		t.Fatal(err)
	}
	after, total := 0, 0
	for {
		page, err := s.Items(ctx, db, run.ID, recon.Matched, after, 5000)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		total += len(page)
		after = page[len(page)-1].Seq
	}
	if total != 12000 {
		t.Fatalf("paged %d items", total)
	}
}

func TestAppendOnly(t *testing.T) {
	ctx, db, s := context.Background(), pgtest.New(t), New()
	run := recon.Run{ID: id.New(day), Source: "x", PeriodStart: day, PeriodEnd: day, CreatedAt: day}
	_ = s.SaveRun(ctx, db, run, recon.Match([]recon.Line{{Key: "a", Amount: eur("1")}}, nil, recon.Options{}))
	for _, q := range []string{`UPDATE dp_recon_items SET status = 'matched'`, `DELETE FROM dp_recon_runs`, `TRUNCATE dp_recon_items`} {
		if _, err := db.Exec(ctx, q); err == nil {
			t.Errorf("%s succeeded", q)
		}
	}
}

package recon

import (
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/money"
)

func eur(s string) money.Amount { return money.MustParse(s, money.EUR) }

var day = time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)

func TestMatch(t *testing.T) {
	expected := []Line{
		{Key: "p1", Amount: eur("10.00"), Date: day},
		{Key: "p2", Amount: eur("20.00"), Date: day},
		{Key: "p3", Amount: eur("30.00"), Date: day},
		{Key: "p4", Amount: eur("40.00"), Date: day},
		{Key: "p4", Amount: eur("40.00"), Date: day}, // our own duplicate
		{Key: "p6", Amount: eur("5.00"), Date: day},
	}
	reported := []Line{
		{Key: "p1", Amount: eur("10.00"), Date: day.Add(24 * time.Hour)},
		{Key: "p2", Amount: eur("19.99"), Date: day},
		{Key: "p4", Amount: eur("41.00"), Date: day},
		{Key: "p4", Amount: eur("40.00"), Date: day}, // exact one wins, the other is a duplicate
		{Key: "p5", Amount: eur("50.00"), Date: day},
		{Key: "p5", Amount: eur("50.00"), Date: day},
		{Key: "p6", Amount: eur("5.00"), Date: day.Add(72 * time.Hour)},
	}
	res := Match(expected, reported, Options{MaxDateSkew: 48 * time.Hour})
	want := map[Status]int{Matched: 2, Mismatched: 2, Missing: 1, Unexpected: 1, Duplicate: 3}
	for s, n := range want {
		if res.Count(s) != n {
			t.Errorf("%s: %d, want %d", s, res.Count(s), n)
		}
	}
	if res.Clean() {
		t.Error("Clean with mismatches")
	}
	if it := res.Items[1]; it.Status != Mismatched || it.Detail != "amount 20.00 EUR, reported 19.99 EUR" {
		t.Errorf("p2: %+v", it)
	}
	if it := res.Items[3]; it.Status != Matched || it.Reported != &reported[3] {
		t.Errorf("p4 should pair with the exact line: %+v", it)
	}
	last := res.Items[len(res.Items)-1]
	if last.Status != Duplicate || last.Reported.Key != "p5" {
		t.Errorf("order: %+v", last)
	}
}

func TestMatchCurrency(t *testing.T) {
	res := Match([]Line{{Key: "a", Amount: eur("1.00")}}, []Line{{Key: "a", Amount: money.MustParse("1.00", money.USD)}}, Options{})
	if res.Items[0].Status != Mismatched || res.Items[0].Detail != "currency EUR, reported USD" {
		t.Fatalf("%+v", res.Items[0])
	}
}

func TestMatchEmpty(t *testing.T) {
	if res := Match(nil, nil, Options{}); len(res.Items) != 0 || !res.Clean() {
		t.Fatal(res)
	}
}

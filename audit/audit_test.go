package audit

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/ViseonDev/Deltapay/internal/clock"
	"github.com/ViseonDev/Deltapay/pg"
)

// memStore is an in-memory Store for the pure tests.
type memStore struct{ recs []Record }

func (m *memStore) Head(context.Context, pg.DBTX) (int64, []byte, error) {
	if len(m.recs) == 0 {
		return 0, Genesis, nil
	}
	last := m.recs[len(m.recs)-1]
	return last.Seq, last.Hash, nil
}

func (m *memStore) Insert(_ context.Context, _ pg.DBTX, r Record) error {
	m.recs = append(m.recs, r)
	return nil
}

func (m *memStore) Range(_ context.Context, _ pg.DBTX, after int64, limit int) ([]Record, error) {
	var out []Record
	for _, r := range m.recs {
		if r.Seq > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func chain(t *testing.T, n int) (*Log, *memStore) {
	t.Helper()
	s := &memStore{}
	l := New(s, clock.NewFake(time.Date(2026, 11, 27, 20, 0, 0, 0, time.UTC)))
	for i := range n {
		if _, err := l.Append(context.Background(), nil, Entry{Actor: "user:1", Action: "ledger.post", Subject: "tx:" + string(rune('a'+i)), Data: []byte(`{"n":1}`)}); err != nil {
			t.Fatal(err)
		}
	}
	return l, s
}

func TestAppendAndVerify(t *testing.T) {
	l, s := chain(t, 5)
	if s.recs[0].Seq != 1 || string(s.recs[0].PrevHash) != string(Genesis) || string(s.recs[1].PrevHash) != string(s.recs[0].Hash) {
		t.Fatal("chain not linked")
	}
	rep, err := l.Verify(context.Background(), nil)
	if err != nil || rep.Records != 5 || len(rep.Head) != 64 {
		t.Fatalf("%+v, %v", rep, err)
	}
}

func TestTamperingIsDetected(t *testing.T) {
	cases := map[string]func(rs []Record) []Record{
		"edited data":   func(rs []Record) []Record { rs[2].Data = []byte(`{"n":2}`); return rs },
		"edited actor":  func(rs []Record) []Record { rs[1].Actor = "user:2"; return rs },
		"removed":       func(rs []Record) []Record { return append(rs[:2], rs[3:]...) },
		"swapped":       func(rs []Record) []Record { rs[1], rs[2] = rs[2], rs[1]; return rs },
		"rehashed one":  func(rs []Record) []Record { rs[2].Subject = "x"; rs[2].Hash = HashOf(rs[2]); return rs },
		"shifted field": func(rs []Record) []Record { rs[0].Action, rs[0].Subject = "ledger.postt", "x:a"; return rs },
	}
	for name, tamper := range cases {
		_, s := chain(t, 5)
		recs := tamper(append([]Record(nil), s.recs...))
		if err := Verify(recs, 0, Genesis); !errors.Is(err, ErrChainBroken) {
			t.Errorf("%s: not detected (%v)", name, err)
		}
	}
}

func TestAppendValidates(t *testing.T) {
	l, _ := chain(t, 0)
	if _, err := l.Append(context.Background(), nil, Entry{Action: "x"}); !errors.Is(err, ErrInvalidEntry) {
		t.Fatal(err)
	}
}

func TestHashKnownValue(t *testing.T) {
	// Pin the encoding: changing it would invalidate every stored log.
	r := Record{Seq: 1, ID: "0193", At: time.UnixMicro(1764273600000000), PrevHash: Genesis,
		Entry: Entry{Actor: "a", Action: "b", Subject: "c", Data: []byte("{}")}}
	const want = "0ed6550ee8ba6f8c384bde5d0878040a8ce5f139fa214cc616ca1314c794582f"
	if got := hex.EncodeToString(HashOf(r)); got != want {
		t.Fatalf("hash %s", got)
	}
}

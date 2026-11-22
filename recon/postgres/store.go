// Package postgres implements recon.Store on Postgres (dp_recon_runs, dp_recon_items).
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/ViseonDev/Deltapay/money"
	"github.com/ViseonDev/Deltapay/pg"
	"github.com/ViseonDev/Deltapay/recon"
	"github.com/jackc/pgx/v5"
)

// Store is a Postgres recon.Store.
type Store struct{}

var _ recon.Store = Store{}

// New returns a Store.
func New() Store { return Store{} }

const chunk = 5000

// side holds one side's columns for a batch of items, as nullable arrays.
type side struct {
	key, cur, typ, src []*string
	minor              []*int64
	date               []*time.Time
}

func (s *side) add(l *recon.Line) {
	if l == nil {
		s.key, s.cur, s.typ, s.src = append(s.key, nil), append(s.cur, nil), append(s.typ, nil), append(s.src, nil)
		s.minor, s.date = append(s.minor, nil), append(s.date, nil)
		return
	}
	str := func(v string) *string { return &v }
	minor := l.Amount.Minor()
	cur := l.Amount.Currency().Code()
	var date *time.Time
	if !l.Date.IsZero() {
		d := l.Date
		date = &d
	}
	s.key, s.cur, s.typ, s.src = append(s.key, str(l.Key)), append(s.cur, &cur), append(s.typ, str(l.Type)), append(s.src, str(l.Source))
	s.minor, s.date = append(s.minor, &minor), append(s.date, date)
}

// SaveRun implements recon.Store.
func (Store) SaveRun(ctx context.Context, tx pg.DBTX, run recon.Run, res recon.Result) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO dp_recon_runs (id, source, period_start, period_end, created_at, matched, mismatched, missing, unexpected, duplicate)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		run.ID, run.Source, run.PeriodStart, run.PeriodEnd, run.CreatedAt,
		res.Count(recon.Matched), res.Count(recon.Mismatched), res.Count(recon.Missing),
		res.Count(recon.Unexpected), res.Count(recon.Duplicate)); err != nil {
		return pg.MapError(err)
	}
	for start := 0; start < len(res.Items); start += chunk {
		items := res.Items[start:min(start+chunk, len(res.Items))]
		seqs := make([]int32, len(items))
		statuses := make([]string, len(items))
		details := make([]string, len(items))
		var e, r side
		for i, it := range items {
			seqs[i] = int32(start + i + 1)
			statuses[i], details[i] = string(it.Status), it.Detail
			e.add(it.Expected)
			r.add(it.Reported)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO dp_recon_items (run_id, seq, status, detail,
				exp_key, exp_minor, exp_currency, exp_date, exp_type, exp_source,
				rep_key, rep_minor, rep_currency, rep_date, rep_type, rep_source)
			SELECT $1, u.* FROM unnest($2::int[], $3::text[], $4::text[],
				$5::text[], $6::bigint[], $7::text[], $8::timestamptz[], $9::text[], $10::text[],
				$11::text[], $12::bigint[], $13::text[], $14::timestamptz[], $15::text[], $16::text[]) AS u`,
			run.ID, seqs, statuses, details,
			e.key, e.minor, e.cur, e.date, e.typ, e.src,
			r.key, r.minor, r.cur, r.date, r.typ, r.src); err != nil {
			return pg.MapError(err)
		}
	}
	return nil
}

// Run implements recon.Store.
func (Store) Run(ctx context.Context, db pg.DBTX, id string) (recon.Run, error) {
	var r recon.Run
	var m, mm, miss, unexp, dup int
	err := db.QueryRow(ctx, `
		SELECT id::text, source, period_start, period_end, created_at, matched, mismatched, missing, unexpected, duplicate
		FROM dp_recon_runs WHERE id::text = $1`, id).
		Scan(&r.ID, &r.Source, &r.PeriodStart, &r.PeriodEnd, &r.CreatedAt, &m, &mm, &miss, &unexp, &dup)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, recon.ErrRunNotFound.With("run " + id + " not found")
	}
	if err != nil {
		return r, pg.MapError(err)
	}
	r.PeriodStart, r.PeriodEnd, r.CreatedAt = r.PeriodStart.UTC(), r.PeriodEnd.UTC(), r.CreatedAt.UTC()
	r.Counts = map[recon.Status]int{recon.Matched: m, recon.Mismatched: mm, recon.Missing: miss, recon.Unexpected: unexp, recon.Duplicate: dup}
	return r, nil
}

// Items implements recon.Store.
func (Store) Items(ctx context.Context, db pg.DBTX, runID string, status recon.Status, after, limit int) ([]recon.StoredItem, error) {
	rows, err := db.Query(ctx, `
		SELECT seq, status, detail,
			exp_key, exp_minor, exp_currency, exp_date, exp_type, exp_source,
			rep_key, rep_minor, rep_currency, rep_date, rep_type, rep_source
		FROM dp_recon_items
		WHERE run_id::text = $1 AND ($2 = '' OR status = $2) AND seq > $3
		ORDER BY seq LIMIT $4`, runID, string(status), after, limit)
	if err != nil {
		return nil, pg.MapError(err)
	}
	defer rows.Close()
	var out []recon.StoredItem
	for rows.Next() {
		var it recon.StoredItem
		var st string
		var e, r scanSide
		if err := rows.Scan(&it.Seq, &st, &it.Detail,
			&e.key, &e.minor, &e.cur, &e.date, &e.typ, &e.src,
			&r.key, &r.minor, &r.cur, &r.date, &r.typ, &r.src); err != nil {
			return nil, err
		}
		it.Status = recon.Status(st)
		if it.Expected, err = e.line(); err != nil {
			return nil, err
		}
		if it.Reported, err = r.line(); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, pg.MapError(rows.Err())
}

type scanSide struct {
	key, cur, typ, src *string
	minor              *int64
	date               *time.Time
}

func (s scanSide) line() (*recon.Line, error) {
	if s.key == nil {
		return nil, nil
	}
	c, err := money.ParseCurrency(*s.cur)
	if err != nil {
		return nil, err
	}
	l := &recon.Line{Key: *s.key, Amount: money.New(*s.minor, c), Type: *s.typ, Source: *s.src}
	if s.date != nil {
		l.Date = s.date.UTC()
	}
	return l, nil
}

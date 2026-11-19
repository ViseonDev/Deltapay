package recon

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ViseonDev/Deltapay/errs"
	"github.com/ViseonDev/Deltapay/money"
)

// Error codes returned by this package.
var (
	ErrInvalidReport = errs.New("recon.invalid_report", "invalid report file")
	ErrInvalidConfig = errs.New("recon.invalid_config", "invalid reconciliation config")
)

// CSVConfig describes a report layout. Columns are found by header name,
// so reordered or extra columns are fine.
type CSVConfig struct {
	Comma rune // default ','

	KeyColumn      string // required
	AmountColumn   string // required
	CurrencyColumn string // or set Currency for single-currency reports
	DateColumn     string // optional
	TypeColumn     string // optional

	Currency     money.Currency
	AmountMinor  bool   // integers in minor units ("1050") rather than decimals ("10.50")
	DecimalComma bool   // "1.234,56" rather than "1,234.56"
	DateLayout   string // default time.DateOnly; a layout without zone uses Location
	Location     *time.Location

	// Skip drops rows such as payouts or headers repeated mid-file. It sees
	// the row by column name.
	Skip     func(row map[string]string) bool
	MaxLines int // data rows, default 1,000,000
	Name     string
}

// ParseCSV reads a report. Errors name the line at fault.
func ParseCSV(r io.Reader, cfg CSVConfig) ([]Line, error) {
	if cfg.KeyColumn == "" || cfg.AmountColumn == "" {
		return nil, ErrInvalidConfig.With("KeyColumn and AmountColumn are required")
	}
	if cfg.CurrencyColumn == "" && cfg.Currency.IsZero() {
		return nil, ErrInvalidConfig.With("set CurrencyColumn or Currency")
	}
	if cfg.DateLayout == "" {
		cfg.DateLayout = time.DateOnly
	}
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	if cfg.MaxLines <= 0 {
		cfg.MaxLines = 1_000_000
	}
	cr := csv.NewReader(r)
	if cfg.Comma != 0 {
		cr.Comma = cfg.Comma
	}
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	header, err := cr.Read()
	if err != nil {
		return nil, wrapCSV(cfg, 1, err)
	}
	cols := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		if _, dup := cols[h]; !dup {
			cols[h] = i
		}
	}
	for _, c := range []string{cfg.KeyColumn, cfg.AmountColumn, cfg.CurrencyColumn, cfg.DateColumn, cfg.TypeColumn} {
		if _, ok := cols[c]; c != "" && !ok {
			return nil, ErrInvalidReport.With(fmt.Sprintf("%s: missing column %q", name(cfg), c))
		}
	}

	var out []Line
	for n := 1; ; n++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			line := 0
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				line = pe.StartLine
			}
			return nil, wrapCSV(cfg, line, err)
		}
		lineNo, _ := cr.FieldPos(0) // encoding/csv skips blank lines: ask it where we are
		if n > cfg.MaxLines {
			return nil, ErrInvalidReport.With(fmt.Sprintf("%s: more than %d rows", name(cfg), cfg.MaxLines))
		}
		get := func(col string) string {
			if col == "" {
				return ""
			}
			if i := cols[col]; i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		if cfg.Skip != nil {
			row := make(map[string]string, len(cols))
			for c := range cols {
				row[c] = get(c)
			}
			if cfg.Skip(row) {
				continue
			}
		}
		l, err := parseRow(cfg, get)
		if err != nil {
			return nil, ErrInvalidReport.With(fmt.Sprintf("%s:%d: %s", name(cfg), lineNo, err))
		}
		l.Source = fmt.Sprintf("%s:%d", name(cfg), lineNo)
		out = append(out, l)
	}
}

func parseRow(cfg CSVConfig, get func(string) string) (Line, error) {
	l := Line{Key: get(cfg.KeyColumn), Type: get(cfg.TypeColumn)}
	if l.Key == "" {
		return l, errors.New("empty key")
	}
	cur := cfg.Currency
	if cfg.CurrencyColumn != "" {
		c, err := money.ParseCurrency(get(cfg.CurrencyColumn))
		if err != nil {
			return l, fmt.Errorf("currency %q", get(cfg.CurrencyColumn))
		}
		cur = c
	}
	amt, err := parseAmount(get(cfg.AmountColumn), cur, cfg)
	if err != nil {
		return l, err
	}
	l.Amount = amt
	if cfg.DateColumn != "" {
		d, err := time.ParseInLocation(cfg.DateLayout, get(cfg.DateColumn), cfg.Location)
		if err != nil {
			return l, fmt.Errorf("date %q does not match %q", get(cfg.DateColumn), cfg.DateLayout)
		}
		l.Date = d.UTC()
	}
	return l, nil
}

func parseAmount(s string, cur money.Currency, cfg CSVConfig) (money.Amount, error) {
	raw := s
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\u00a0", "")
	// accounting style negatives, e.g. (12.30)
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = "-" + s[1:len(s)-1]
	}
	if cfg.AmountMinor {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return money.Amount{}, fmt.Errorf("amount %q is not an integer", raw)
		}
		return money.New(n, cur), nil
	}
	if cfg.DecimalComma {
		s = strings.ReplaceAll(s, ".", "")
		s = strings.Replace(s, ",", ".", 1)
	} else {
		s = strings.ReplaceAll(s, ",", "")
	}
	a, err := money.Parse(s, cur)
	if err != nil {
		return money.Amount{}, fmt.Errorf("amount %q is not a %s amount", raw, cur)
	}
	return a, nil
}

func wrapCSV(cfg CSVConfig, line int, err error) error {
	return errs.Wrap(ErrInvalidReport.Code, fmt.Sprintf("%s:%d: cannot read CSV", name(cfg), line), err)
}

func name(cfg CSVConfig) string {
	if cfg.Name == "" {
		return "report"
	}
	return cfg.Name
}

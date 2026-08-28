// Package migrations embeds the SQL schema used by gpf's Postgres stores.
//
// Two ways to use it:
//
//  1. Call [Up] at startup. It applies pending files in order inside one
//     transaction, guarded by an advisory lock, and records versions in
//     gpf_schema_migrations.
//  2. Copy the files from [FS] into your own migration tool (goose, atlas, ...).
//
// Files are forward-only and never edited after a release.
package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/ViseonDev/GoPaymentFramework/errs"
	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
)

//go:embed sql/*.sql
var files embed.FS

// Error codes returned by this package.
var (
	ErrInvalidFile = errs.New("migrations.invalid_file", "invalid migration file")
	ErrFailed      = errs.New("migrations.failed", "migration failed")
)

// lockKey is the advisory lock that serializes concurrent Up calls ("gpf_migr").
const lockKey int64 = 0x6770665f6d696772

// Migration is one embedded SQL file.
type Migration struct {
	Version int
	Name    string // file name, e.g. "0001_schema_migrations.sql"
	SQL     string
}

// FS returns the embedded SQL files, under "sql/".
func FS() fs.FS { return files }

// All returns every embedded migration sorted by version.
func All() ([]Migration, error) {
	entries, err := fs.ReadDir(files, "sql")
	if err != nil {
		return nil, err
	}
	out := make([]Migration, 0, len(entries))
	seen := map[int]string{}
	for _, e := range entries {
		m, err := parse(e.Name())
		if err != nil {
			return nil, err
		}
		if prev, dup := seen[m.Version]; dup {
			return nil, ErrInvalidFile.With("version " + strconv.Itoa(m.Version) + " used by " + prev + " and " + m.Name)
		}
		seen[m.Version] = m.Name
		b, err := fs.ReadFile(files, path.Join("sql", e.Name()))
		if err != nil {
			return nil, err
		}
		m.SQL = string(b)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Up applies every pending migration in one transaction and returns the versions applied.
func Up(ctx context.Context, db pg.Beginner) error {
	_, err := Apply(ctx, db)
	return err
}

// Apply is Up that also reports which versions were applied.
func Apply(ctx context.Context, db pg.Beginner) ([]int, error) {
	all, err := All()
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS gpf_schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return nil, err
	}
	done, err := appliedVersions(ctx, tx)
	if err != nil {
		return nil, err
	}

	var applied []int
	for _, m := range all {
		if done[m.Version] {
			continue
		}
		if _, err := tx.Exec(ctx, m.SQL); err != nil {
			return nil, errs.Wrap(ErrFailed.Code, "apply "+m.Name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO gpf_schema_migrations (version, name) VALUES ($1, $2)`,
			m.Version, m.Name); err != nil {
			return nil, err
		}
		applied = append(applied, m.Version)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return applied, nil
}

// Applied returns the versions recorded in gpf_schema_migrations.
func Applied(ctx context.Context, db pg.DBTX) ([]int, error) {
	rows, err := db.Query(ctx, `SELECT version FROM gpf_schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

func appliedVersions(ctx context.Context, tx pgx.Tx) (map[int]bool, error) {
	vs, err := Applied(ctx, tx)
	if err != nil {
		return nil, err
	}
	m := make(map[int]bool, len(vs))
	for _, v := range vs {
		m[v] = true
	}
	return m, nil
}

// parse reads "0001_name.sql".
func parse(name string) (Migration, error) {
	base, ok := strings.CutSuffix(name, ".sql")
	num, rest, found := strings.Cut(base, "_")
	if !ok || !found || rest == "" || len(num) != 4 {
		return Migration{}, ErrInvalidFile.With(fmt.Sprintf("%q: want NNNN_name.sql", name))
	}
	v, err := strconv.Atoi(num)
	if err != nil || v <= 0 {
		return Migration{}, ErrInvalidFile.With(fmt.Sprintf("%q: bad version", name))
	}
	return Migration{Version: v, Name: name}, nil
}

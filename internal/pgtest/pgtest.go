// Package pgtest gives tests a real Postgres database.
//
// One server is started per test binary (testcontainers, or the server in
// GPF_TEST_DATABASE_URL). Setup runs once on a template database; each
// call to New clones that template into a fresh database, so tests are isolated
// and can run in parallel.
//
//	func TestMain(m *testing.M) { pgtest.Main(m, migrations.Up) }
//
//	func TestX(t *testing.T) {
//		db := pgtest.New(t)
//		...
//	}
//
// The server handle is package state: this is test-only infrastructure.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ViseonDev/GoPaymentFramework/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// EnvURL names the variable that points tests at an existing server.
// The role needs CREATEDB.
const EnvURL = "GPF_TEST_DATABASE_URL"

// Image is the Postgres image used when no server URL is given.
const Image = "postgres:17-alpine"

// SetupFunc prepares the template database, typically migrations.Up.
type SetupFunc func(ctx context.Context, db pg.Beginner) error

// Exec returns a SetupFunc that runs sql in one transaction.
func Exec(sql string) SetupFunc {
	return func(ctx context.Context, db pg.Beginner) error {
		tx, err := db.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
}

type server struct {
	adminURL string // connection to the maintenance database
	template string
	err      error

	mu sync.Mutex // CREATE DATABASE ... TEMPLATE needs exclusive use of the template
}

var srv *server

// Main starts the server, prepares the template with setup (may be nil),
// runs the tests and exits.
func Main(m *testing.M, setup SetupFunc) {
	ctx := context.Background()
	srv = &server{}
	stop, err := srv.start(ctx, setup)
	if err != nil {
		srv.err = err
	}
	code := m.Run()
	if stop != nil {
		stop()
	}
	os.Exit(code)
}

// New returns a pool connected to a fresh database cloned from the template.
// The database is dropped when the test ends. Without Docker or a server URL the
// test is skipped, unless CI is set, where it fails.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	if srv == nil {
		t.Fatal("pgtest: call pgtest.Main from TestMain")
	}
	if srv.err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("pgtest: %v", srv.err)
		}
		t.Skipf("pgtest: no Postgres available: %v", srv.err)
	}
	ctx := context.Background()
	name := "gpf_t_" + randomSuffix()

	srv.mu.Lock()
	err := exec(ctx, srv.adminURL, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, srv.template))
	srv.mu.Unlock()
	if err != nil {
		t.Fatalf("pgtest: create database: %v", err)
	}

	pool, err := pgxpool.New(ctx, withDatabase(srv.adminURL, name))
	if err != nil {
		t.Fatalf("pgtest: connect: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		_ = exec(context.Background(), srv.adminURL, fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", name))
	})
	return pool
}

// URL returns a connection string for a fresh database, for code that opens its own connections.
func URL(t testing.TB) string {
	t.Helper()
	pool := New(t)
	return pool.Config().ConnString()
}

func (s *server) start(ctx context.Context, setup SetupFunc) (func(), error) {
	var stopContainer func()
	if u := os.Getenv(EnvURL); u != "" {
		s.adminURL = u
	} else {
		c, err := tcpg.Run(ctx, Image,
			tcpg.WithDatabase("postgres"),
			tcpg.WithUsername("postgres"),
			tcpg.WithPassword("postgres"),
			testcontainers.WithCmd("postgres", "-c", "fsync=off", "-c", "synchronous_commit=off",
				"-c", "full_page_writes=off", "-c", "max_connections=300"),
			testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(60*time.Second)),
		)
		if err != nil {
			return nil, fmt.Errorf("start container: %w", err)
		}
		stopContainer = func() { _ = c.Terminate(context.Background()) }
		if s.adminURL, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
			stopContainer()
			return nil, err
		}
	}

	s.template = "gpf_tpl_" + randomSuffix()
	if err := exec(ctx, s.adminURL, "CREATE DATABASE "+s.template); err != nil {
		return stopContainer, fmt.Errorf("create template: %w", err)
	}
	cleanup := func() {
		_ = exec(context.Background(), s.adminURL, "DROP DATABASE IF EXISTS "+s.template+" WITH (FORCE)")
		if stopContainer != nil {
			stopContainer()
		}
	}
	if setup != nil {
		pool, err := pgxpool.New(ctx, withDatabase(s.adminURL, s.template))
		if err != nil {
			return cleanup, err
		}
		err = setup(ctx, pool)
		pool.Close() // the template must have no open connections before cloning
		if err != nil {
			return cleanup, fmt.Errorf("setup: %w", err)
		}
	}
	return cleanup, nil
}

func exec(ctx context.Context, connURL, sql string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, connURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

func withDatabase(connURL, db string) string {
	u, err := url.Parse(connURL)
	if err != nil {
		return connURL
	}
	u.Path = "/" + db
	return u.String()
}

func randomSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

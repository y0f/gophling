//go:build integration

package testutil

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // Register database/sql support for goose migrations.
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/y0f/gophling/v2/internal/platform/database"
	"github.com/y0f/gophling/v2/migrations"
)

const templateDB = "forge_template"

var (
	startOnce sync.Once
	baseDSN   string
	startErr  error
)

// startAttempts bounds container startup: Docker Desktop can fail a start
// transiently when several test binaries start containers at once.
const (
	startAttempts  = 3
	startupTimeout = 120 * time.Second
	// startBudget covers every attempt, its backoff, and creating and
	// migrating the template, so a retry never runs out of time.
	startBudget = startAttempts*(startupTimeout+30*time.Second) + time.Minute
)

// start launches one Postgres container per test binary and migrates a
// template database. It runs on its own context: the first test to need the
// database must not cut startup short with its own deadline.
func start() {
	ctx, cancel := context.WithTimeout(context.Background(), startBudget)
	defer cancel()
	var container *postgres.PostgresContainer
	var err error
	for attempt := 1; ; attempt++ {
		container, err = runPostgres(ctx)
		if err == nil {
			break
		}
		_ = testcontainers.TerminateContainer(container)
		if attempt == startAttempts || ctx.Err() != nil {
			startErr = fmt.Errorf("start postgres container (failed %d of %d attempts): %w", attempt, startAttempts, err)
			return
		}
		backoff := time.Duration(attempt) * 2 * time.Second
		log.Printf("testutil: start postgres container, attempt %d of %d failed: %v; retrying in %s", attempt, startAttempts, err, backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
		}
	}
	baseDSN, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		startErr = fmt.Errorf("connection string: %w", err)
		return
	}
	admin, err := sql.Open("pgx", baseDSN)
	if err != nil {
		startErr = err
		return
	}
	defer func() { _ = admin.Close() }()
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+templateDB); err != nil {
		startErr = fmt.Errorf("create template database: %w", err)
		return
	}
	startErr = migrateDatabase(ctx, baseDSN, templateDB)
}

func runPostgres(ctx context.Context) (*postgres.PostgresContainer, error) {
	// Copied from compose.yaml, which Dependabot bumps;
	// TestPostgresImageMatchesAcrossFiles fails while they differ.
	return postgres.Run(ctx, "postgres:18-alpine@sha256:123b17998ccaf47e53b502e8c6a1e79afd8f579c6f3eec83c563da026f957395",
		postgres.WithDatabase("postgres"),
		postgres.WithUsername("forge"),
		postgres.WithPassword("forge"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(startupTimeout),
		),
	)
}

func migrateDatabase(ctx context.Context, dsn, name string) error {
	dsn, err := databaseURL(dsn, name)
	if err != nil {
		return err
	}
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	provider, err := newProvider(conn)
	if errors.Is(err, goose.ErrNoMigrations) {
		return nil // A project without resources has no migrations yet.
	}
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate test database: %w", err)
	}
	return nil
}

// newProvider reads the embedded migrations. A separate provider avoids
// goose's package-global mutable configuration, so external databases can be
// migrated concurrently by parallel tests.
func newProvider(conn *sql.DB) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
}

// NewDB returns an isolated migrated database, dropped when the test ends.
// FORGE_TEST_DATABASE_URL selects an existing server, with a dedicated user
// that has CREATEDB, instead of Docker. Each external database is migrated on
// its own so no shared template is left behind.
func NewDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn, external := serverDSN(t)
	template := templateDB
	if external {
		template = ""
	}
	name := createDatabase(ctx, t, dsn, template)
	if external {
		if err := migrateDatabase(ctx, dsn, name); err != nil {
			t.Fatal(err)
		}
	}
	return connect(ctx, t, dsn, name)
}

// NewDBAtVersion returns an isolated database migrated up to and including
// version, dropped when the test ends, and a function that applies the
// remaining migrations. Insert rows between the two to test how a migration
// treats existing data.
func NewDBAtVersion(t *testing.T, version int64) (pool *pgxpool.Pool, migrateRest func(*testing.T)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn, _ := serverDSN(t)
	name := createDatabase(ctx, t, dsn, "")
	testDSN, err := databaseURL(dsn, name)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("pgx", testDSN)
	if err != nil {
		t.Fatal("open migration connection: invalid database configuration")
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := newProvider(conn)
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if err := migrateTo(ctx, provider, version); err != nil {
		t.Fatal(err)
	}
	pool = connect(ctx, t, dsn, name)
	return pool, func(t *testing.T) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if _, err := provider.Up(ctx); err != nil {
			t.Fatalf("migrate test database past version %d: %v", version, err)
		}
	}
}

// migrateTo applies the migrations up to and including version, which must be
// one of the migrations and must leave at least one pending: goose would
// otherwise apply everything and the test would prove nothing.
func migrateTo(ctx context.Context, provider *goose.Provider, version int64) error {
	known := false
	for _, source := range provider.ListSources() {
		known = known || source.Version == version
	}
	if !known {
		return fmt.Errorf("migration version %d does not exist; pass the version before the migration under test", version)
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		return fmt.Errorf("migrate test database to version %d: %w", version, err)
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("check pending migrations: %w", err)
	}
	if !pending {
		return fmt.Errorf("no migrations remain after version %d; pass the version before the migration under test", version)
	}
	return nil
}

// serverDSN returns the admin URL of the test server, starting the shared
// container unless FORGE_TEST_DATABASE_URL selects an external one.
func serverDSN(t *testing.T) (dsn string, external bool) {
	t.Helper()
	dsn = os.Getenv("FORGE_TEST_DATABASE_URL")
	if dsn != "" {
		if _, err := databaseURL(dsn, "postgres"); err != nil {
			t.Fatalf("FORGE_TEST_DATABASE_URL: %v", err)
		}
		return dsn, true
	}
	startOnce.Do(start)
	if startErr != nil {
		t.Fatalf("postgres setup: %v", startErr)
	}
	return baseDSN, false
}

// createDatabase creates a uniquely named database, from template when it is
// not empty, and drops it when the test ends.
func createDatabase(ctx context.Context, t *testing.T, dsn, template string) string {
	t.Helper()
	name := "forge_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("open test admin connection: invalid database configuration")
	}
	defer func() { _ = admin.Close() }()
	statement := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize() //#nosec G202 -- generated UUID identifier, quoted by pgx
	if template != "" {
		statement += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	if _, err := admin.ExecContext(ctx, statement); err != nil {
		t.Fatalf("create isolated test database (check connectivity and CREATEDB permission): %v", err)
	}
	// Registered before any pool, so it runs after the pools have closed.
	t.Cleanup(func() {
		cleanup, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Error("open cleanup connection: invalid database configuration")
			return
		}
		defer func() { _ = cleanup.Close() }()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if _, err := cleanup.ExecContext(cleanupCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop isolated test database %s: %v", name, err)
		}
	})
	return name
}

func connect(ctx context.Context, t *testing.T, dsn, name string) *pgxpool.Pool {
	t.Helper()
	testDSN, err := databaseURL(dsn, name)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.NewPool(ctx, database.Config{URL: testDSN})
	if err != nil {
		t.Fatalf("connect to isolated test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

//go:build integration

package testutil

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestExternalPostgresIsolationAndCleanup(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("FORGE_TEST_DATABASE_URL")
	if dsn == "" {
		startOnce.Do(start)
		if startErr != nil {
			t.Fatal(startErr)
		}
		dsn = baseDSN
		t.Setenv("FORGE_TEST_DATABASE_URL", dsn)
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var names []string
	t.Run("isolated databases", func(t *testing.T) {
		first, second := NewDB(t), NewDB(t)
		var firstName, secondName string
		if err := first.QueryRow(ctx, "SELECT current_database()").Scan(&firstName); err != nil {
			t.Fatal(err)
		}
		if err := second.QueryRow(ctx, "SELECT current_database()").Scan(&secondName); err != nil {
			t.Fatal(err)
		}
		names = []string{firstName, secondName}
		if firstName == secondName {
			t.Fatal("tests shared a database")
		}
		if _, err := first.Exec(ctx, "CREATE TABLE isolation_probe (id integer)"); err != nil {
			t.Fatal(err)
		}
		var exists bool
		if err := second.QueryRow(ctx, "SELECT to_regclass('public.isolation_probe') IS NOT NULL").Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatal("one test's schema leaked into another")
		}
	})
	for _, name := range names {
		var count int
		if err := admin.QueryRowContext(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", name).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("test database %s was not removed", name)
		}
	}
}

func TestMigrateToRejectsVersionsThatTestNothing(t *testing.T) {
	ctx := context.Background()
	dsn, _ := serverDSN(t)
	open := func(t *testing.T) *goose.Provider {
		t.Helper()
		testDSN, err := databaseURL(dsn, createDatabase(ctx, t, dsn, ""))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := sql.Open("pgx", testDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		provider, err := newProvider(conn)
		if errors.Is(err, goose.ErrNoMigrations) {
			t.Skip("the project has no migrations")
		}
		if err != nil {
			t.Fatal(err)
		}
		return provider
	}
	sources := open(t).ListSources()
	last := sources[len(sources)-1].Version

	if err := migrateTo(ctx, open(t), last+1000); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unknown version: err = %v, want one saying it does not exist", err)
	}
	if err := migrateTo(ctx, open(t), last); err == nil || !strings.Contains(err.Error(), "no migrations remain") {
		t.Errorf("last version: err = %v, want one saying no migrations remain", err)
	}
	if len(sources) > 1 {
		if err := migrateTo(ctx, open(t), sources[len(sources)-2].Version); err != nil {
			t.Errorf("version before the last: %v", err)
		}
	}
}

package main

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/y0f/gophling/v2/migrations"
)

func TestMigrateIgnoresUnrelatedConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"production without auth", map[string]string{"FORGE_ENV": "production"}},
		{"admin enabled without token", map[string]string{"FORGE_ADMIN_ENABLED": "true"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FORGE_DB_URL", "postgres://x:y@127.0.0.1:1/db")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := run([]string{"status"})
			if err != nil && !strings.Contains(err.Error(), "run \"status\"") {
				t.Fatalf("migrate failed on non-database config before connecting: %v", err)
			}
		})
	}
}

func TestParseCommand(t *testing.T) {
	for args, want := range map[string]string{"": "up", "up": "up", "down": "down", "status": "status", "version": "version"} {
		got, err := parseCommand(strings.Fields(args))
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", args, got, err, want)
		}
	}
	for _, args := range []string{"down 3", "up-to 5", "redo", "up extra", "status -v", "UP"} {
		if _, err := parseCommand(strings.Fields(args)); err == nil || !strings.Contains(err.Error(), "usage: migrate") {
			t.Errorf("%q: got %v, want a usage error", args, err)
		}
	}
}

func TestMigrateRejectsArgumentsBeforeReadingConfig(t *testing.T) {
	t.Setenv("FORGE_DB_URL", "")
	if err := run([]string{"down", "3"}); err == nil || !strings.Contains(err.Error(), "usage: migrate") {
		t.Fatalf("got %v, want a usage error", err)
	}
}

func TestMigrateRequiresDatabaseURL(t *testing.T) {
	for _, value := range []string{"unset", ""} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("FORGE_DB_URL", "")
			if value == "unset" {
				_ = os.Unsetenv("FORGE_DB_URL")
			}
			err := run([]string{"status"})
			if err == nil || err.Error() != "FORGE_DB_URL is required" {
				t.Fatalf("err = %v, want FORGE_DB_URL is required", err)
			}
		})
	}
}

// A server that accepts but never answers must not hang the job:
// FORGE_DB_CONNECT_TIMEOUT bounds the connection attempt.
func TestMigrateAppliesConnectTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		var conns []net.Conn
		for {
			conn, err := listener.Accept()
			if err != nil {
				for _, c := range conns {
					_ = c.Close()
				}
				return
			}
			conns = append(conns, conn)
		}
	}()
	t.Setenv("FORGE_DB_URL", "postgres://x:y@"+listener.Addr().String()+"/db?sslmode=disable")
	t.Setenv("FORGE_DB_CONNECT_TIMEOUT", "200ms")

	done := make(chan error, 1)
	go func() { done <- run([]string{"status"}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("migrate succeeded against a silent server")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("migrate still waiting on a silent server; FORGE_DB_CONNECT_TIMEOUT was not applied")
	}
}

// identPart is bare, or double-quoted with "" as an escaped quote.
const identPart = `(?:"(?:[^"]|"")+"|\w+)`

const ident = identPart + `(?:\.` + identPart + `)?`

var (
	// goose matches its annotations case-insensitively.
	noTxRe        = regexp.MustCompile(`(?mi)^--\s*\+goose NO TRANSACTION\s*$`)
	identPartRe   = regexp.MustCompile(identPart)
	sqlCommentRe  = regexp.MustCompile(`--[^\n]*`)
	createTableRe = regexp.MustCompile(`(?i)\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(` + ident + `)`)
	createIndexRe = regexp.MustCompile(`(?i)\bCREATE\s+(?:UNIQUE\s+)?INDEX\s+(CONCURRENTLY\s+)?(?:(?:IF\s+NOT\s+EXISTS\s+)?(` + ident + `)\s*)??\bON\s+(?:ONLY\s+)?(` + ident + `)`)
	dropIndexRe   = regexp.MustCompile(`(?i)\bDROP\s+INDEX\s+(CONCURRENTLY\s+)?(?:IF\s+EXISTS\s+)?(` + ident + `)`)
)

// normIdent folds an identifier the way Postgres does: bare parts to lower
// case, quoted parts kept as written without their quotes.
func normIdent(s string) string {
	parts := identPartRe.FindAllString(s, -1)
	for i, p := range parts {
		if strings.HasPrefix(p, `"`) {
			parts[i] = strings.ReplaceAll(p[1:len(p)-1], `""`, `"`)
		} else {
			parts[i] = strings.ToLower(p)
		}
	}
	return strings.Join(parts, ".")
}

// releasedMigrations already ran on deployed databases and cannot change. They
// are keyed by full file name, so a later migration with the same suffix is
// still checked.
var releasedMigrations = map[string]bool{
	"00001_widgets.sql":     true,
	"00002_outbox.sql":      true,
	"00003_idempotency.sql": true,
}

func TestReleasedMigrationsMatchFullNames(t *testing.T) {
	for name := range releasedMigrations {
		if _, err := fs.Stat(migrations.FS, name); err != nil {
			t.Errorf("released migration %s does not exist: %v", name, err)
		}
	}
	for _, name := range []string{"00007_outbox.sql", "00008_widgets.sql", "outbox.sql"} {
		if releasedMigrations[name] {
			t.Errorf("%s is exempt from the concurrent index check", name)
		}
	}
}

// A plain CREATE INDEX blocks writes for the whole build and a plain DROP INDEX
// queues every query behind it, so indexes on existing tables must change
// concurrently, which goose only runs outside a transaction.
func TestMigrationsBuildIndexesOnExistingTablesConcurrently(t *testing.T) {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if releasedMigrations[name] {
			continue
		}
		src, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range blockingIndexChanges(string(src)) {
			t.Errorf("%s: %s", name, problem)
		}
	}
}

// blockingIndexChanges ignores tables the migration creates itself: nothing uses them yet.
func blockingIndexChanges(src string) []string {
	noTx := noTxRe.MatchString(src)
	sql := sqlCommentRe.ReplaceAllString(src, "")
	created := map[string]bool{}
	for _, m := range createTableRe.FindAllStringSubmatch(sql, -1) {
		created[normIdent(m[1])] = true
	}
	var problems []string
	ownIndexes := map[string]bool{}
	for _, m := range createIndexRe.FindAllStringSubmatch(sql, -1) {
		if created[normIdent(m[3])] {
			ownIndexes[normIdent(m[2])] = true
			continue
		}
		if m[1] == "" || !noTx {
			problems = append(problems, fmt.Sprintf("index on existing table %s must use CREATE INDEX CONCURRENTLY under -- +goose NO TRANSACTION", m[3]))
		}
	}
	for _, m := range dropIndexRe.FindAllStringSubmatch(sql, -1) {
		if ownIndexes[normIdent(m[2])] {
			continue
		}
		if m[1] == "" || !noTx {
			problems = append(problems, fmt.Sprintf("index %s must be dropped with DROP INDEX CONCURRENTLY under -- +goose NO TRANSACTION", m[2]))
		}
	}
	return problems
}

func TestBlockingIndexChanges(t *testing.T) {
	const noTx = "-- +goose NO TRANSACTION\n"
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"concurrent build and drop", noTx + "-- +goose Up\nDROP INDEX CONCURRENTLY IF EXISTS w_idx;\nCREATE INDEX CONCURRENTLY w_idx ON widgets (name);\n", 0},
		{"plain named build", "-- +goose Up\nCREATE INDEX w_idx ON widgets (name);\n", 1},
		{"plain unnamed build", noTx + "-- +goose Up\nCREATE INDEX ON widgets (name);\n", 1},
		{"concurrent unnamed build", noTx + "-- +goose Up\nCREATE UNIQUE INDEX CONCURRENTLY ON widgets (name);\n", 0},
		{"plain drop", noTx + "-- +goose Up\nDROP INDEX IF EXISTS w_idx;\n", 1},
		{"concurrent drop inside a transaction", "-- +goose Up\nDROP INDEX CONCURRENTLY w_idx;\n", 1},
		{"plain drop in down", noTx + "-- +goose Up\nSELECT 1;\n-- +goose Down\nDROP INDEX w_idx;\n", 1},
		{"own table", "-- +goose Up\nCREATE TABLE t (id INT);\nCREATE INDEX t_idx ON t (id);\nCREATE INDEX ON t (id);\n-- +goose Down\nDROP INDEX t_idx;\nDROP TABLE t;\n", 0},
		{"commented out", "-- +goose Up\n-- CREATE INDEX ON widgets (name); DROP INDEX w_idx;\nSELECT 1;\n", 0},
		{"quoted named build", "-- +goose Up\nCREATE INDEX \"w_idx\" ON \"widgets\" (name);\n", 1},
		{"quoted unnamed build", noTx + "-- +goose Up\nCREATE INDEX ON \"widgets\" (name);\n", 1},
		{"quoted schema-qualified unnamed build", "-- +goose Up\nCREATE INDEX ON public.\"widgets\"(name);\n", 1},
		{"quoted concurrent build", noTx + "-- +goose Up\nCREATE INDEX CONCURRENTLY \"w_idx\" ON \"widgets\" (name);\n", 0},
		{"quoted plain drop", noTx + "-- +goose Up\nDROP INDEX \"w_idx\";\n", 1},
		{"quoted concurrent drop", noTx + "-- +goose Up\nDROP INDEX CONCURRENTLY IF EXISTS \"w_idx\";\n", 0},
		{"quoted own table", "-- +goose Up\nCREATE TABLE \"T\" (id INT);\nCREATE INDEX \"T_idx\" ON \"T\" (id);\nCREATE INDEX ON \"T\" (id);\n-- +goose Down\nDROP INDEX \"T_idx\";\n", 0},
		{"bare name is not the quoted own table", "-- +goose Up\nCREATE TABLE \"T\" (id INT);\nCREATE INDEX ON T (id);\n", 1},
		{"annotation inside a comment", "-- +goose Up\n-- not -- +goose NO TRANSACTION\nCREATE INDEX CONCURRENTLY w_idx ON widgets (name);\n", 1},
		{"annotation with trailing text", "-- +goose NO TRANSACTION please\n-- +goose Up\nDROP INDEX CONCURRENTLY w_idx;\n", 1},
		{"annotation without space", "--+goose NO TRANSACTION\n-- +goose Up\nDROP INDEX CONCURRENTLY w_idx;\n", 0},
		{"lower-case annotation", "-- +goose no transaction\n-- +goose Up\nDROP INDEX CONCURRENTLY w_idx;\n", 0},
		{"quoted own table with a dot", "-- +goose Up\nCREATE TABLE \"a.b\" (id INT);\nCREATE INDEX ON \"a.b\" (id);\n", 0},
		{"quoted name with a dot is not schema-qualified", "-- +goose Up\nCREATE TABLE b (id INT);\nCREATE INDEX ON \"a.b\" (id);\n", 1},
		{"escaped quote in own table", "-- +goose Up\nCREATE TABLE \"a\"\"b\" (id INT);\nCREATE INDEX ON \"a\"\"b\" (id);\n", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := blockingIndexChanges(tc.src); len(got) != tc.want {
				t.Errorf("got %d problems %q, want %d", len(got), got, tc.want)
			}
		})
	}
}

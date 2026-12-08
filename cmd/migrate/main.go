// Command migrate applies database migrations as an explicit deploy step.
// Migrations are never run automatically at service startup.
//
// Usage:
//
//	migrate [up]      # apply all pending migrations
//	migrate down      # roll back the most recent migration
//	migrate status    # show applied and pending migrations
//	migrate version   # print the current schema version
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/caarlos0/env/v11"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/y0f/gophling/v2/internal/config"
	"github.com/y0f/gophling/v2/migrations"
)

const usage = "usage: migrate [up|down|status|version]"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatalf("migrate: %v", err)
	}
}

func parseCommand(args []string) (string, error) {
	switch {
	case len(args) == 0:
		return "up", nil
	case len(args) > 1:
		return "", fmt.Errorf("unexpected arguments %q; %s", args[1:], usage)
	}
	switch args[0] {
	case "up", "down", "status", "version":
		return args[0], nil
	}
	return "", fmt.Errorf("unknown command %q; %s", args[0], usage)
}

func run(args []string) error {
	command, err := parseCommand(args)
	if err != nil {
		return err
	}
	// Only the database settings are read, so a migration job needs no API secrets.
	var dbCfg config.DatabaseConfig
	if err := env.ParseWithOptions(&dbCfg, env.Options{Prefix: "FORGE_DB_"}); err != nil {
		return fmt.Errorf("parse environment: %w", err)
	}
	// The config defaults the URL to the development database; without this check
	// a job deployed without the variable would quietly migrate localhost.
	if os.Getenv("FORGE_DB_URL") == "" {
		return errors.New("FORGE_DB_URL is required")
	}

	db, err := sql.Open("pgx", dbCfg.URL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := goose.RunContext(context.Background(), command, db, "."); err != nil {
		return fmt.Errorf("run %q: %w", command, err)
	}
	return nil
}

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

const (
	// defaultDBConnectTimeout bounds initial PostgreSQL pool connection and ping on startup.
	defaultDBConnectTimeout = 20 * time.Second

	// defaultMigrationTimeout decouples schema migrations (lock retries, concurrent index builds,
	// batched backfills) from the 20s bootCtx cliff (TON-281). Override via TON618_MIGRATION_TIMEOUT.
	defaultMigrationTimeout = 5 * time.Minute

	// defaultReloadReadyTimeout bounds how long a hot-reloading parent waits for its spawned child
	// to run migrations and signal READY (fits inside deploy/lighthouse/remote.sh's 90s handoff poll).
	// Override via TON618_RELOAD_READY_TIMEOUT.
	defaultReloadReadyTimeout = 75 * time.Second
)

func parsePositiveDurationEnv(getenv func(string) string, key string, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(getenv(key)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

func migrationTimeout(getenv func(string) string) time.Duration {
	return parsePositiveDurationEnv(getenv, "TON618_MIGRATION_TIMEOUT", defaultMigrationTimeout)
}

func reloadReadyTimeout(getenv func(string) string) time.Duration {
	return parsePositiveDurationEnv(getenv, "TON618_RELOAD_READY_TIMEOUT", defaultReloadReadyTimeout)
}

func migrationOptionsFromEnv(getenv func(string) string, logger *log.Logger) db.MigrateOptions {
	opts := db.DefaultMigrateOptions()
	opts.LockTimeout = parsePositiveDurationEnv(getenv, "TON618_MIGRATION_LOCK_TIMEOUT", db.DefaultMigrationLockTimeout)
	if logger != nil {
		opts.Logf = logger.Printf
	}
	return opts
}

// openAndMigrateDB opens the PostgreSQL pool with a short connect timeout, then runs schema
// migrations under their own generous migration timeout so heavy backfills or lock retries
// neither abort at 20s nor starve subsequent startup steps (TON-281). mayUse, when set, decides
// before anything is written whether this process may use the database.
func openAndMigrateDB(dsn string, mayUse func(context.Context, *db.DB) error, logger *log.Logger) (*db.DB, error) {
	openCtx, cancelOpen := context.WithTimeout(context.Background(), defaultDBConnectTimeout)
	store, err := db.Open(openCtx, dsn)
	cancelOpen()
	if err != nil {
		return nil, fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}
	if mayUse != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := mayUse(ctx, store)
		cancel()
		if err != nil {
			store.Close()
			return nil, err
		}
	}

	migTimeout := migrationTimeout(os.Getenv)
	migOpts := migrationOptionsFromEnv(os.Getenv, logger)
	migCtx, cancelMig := context.WithTimeout(context.Background(), migTimeout)
	err = store.MigrateWithOptions(migCtx, migOpts)
	cancelMig()
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("failed to apply database migrations (timeout=%s, lock_timeout=%s): %w", migTimeout, migOpts.LockTimeout, err)
	}
	return store, nil
}

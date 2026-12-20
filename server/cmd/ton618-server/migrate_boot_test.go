package main

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

func TestMigrationBootTimeouts(t *testing.T) {
	emptyEnv := func(string) string { return "" }
	if got := migrationTimeout(emptyEnv); got != 5*time.Minute {
		t.Fatalf("default migrationTimeout = %s, want 5m", got)
	}
	if got := reloadReadyTimeout(emptyEnv); got != 75*time.Second {
		t.Fatalf("default reloadReadyTimeout = %s, want 75s", got)
	}
	if got := migrationOptionsFromEnv(emptyEnv, nil).LockTimeout; got != db.DefaultMigrationLockTimeout {
		t.Fatalf("default LockTimeout = %s, want %s", got, db.DefaultMigrationLockTimeout)
	}

	custom := map[string]string{
		"TON618_MIGRATION_TIMEOUT":      "12m",
		"TON618_RELOAD_READY_TIMEOUT":   "2m",
		"TON618_MIGRATION_LOCK_TIMEOUT": "8s",
	}
	getenv := func(k string) string { return custom[k] }
	if got := migrationTimeout(getenv); got != 12*time.Minute {
		t.Fatalf("custom migrationTimeout = %s, want 12m", got)
	}
	if got := reloadReadyTimeout(getenv); got != 2*time.Minute {
		t.Fatalf("custom reloadReadyTimeout = %s, want 2m", got)
	}
	if got := migrationOptionsFromEnv(getenv, nil).LockTimeout; got != 8*time.Second {
		t.Fatalf("custom LockTimeout = %s, want 8s", got)
	}

	// Invalid or non-positive durations fall back to safe defaults.
	invalid := map[string]string{
		"TON618_MIGRATION_TIMEOUT":      "-5s",
		"TON618_RELOAD_READY_TIMEOUT":   "0s",
		"TON618_MIGRATION_LOCK_TIMEOUT": "not-a-duration",
	}
	badEnv := func(k string) string { return invalid[k] }
	if got := migrationTimeout(badEnv); got != defaultMigrationTimeout {
		t.Fatalf("invalid migrationTimeout = %s, want %s", got, defaultMigrationTimeout)
	}
	if got := reloadReadyTimeout(badEnv); got != defaultReloadReadyTimeout {
		t.Fatalf("invalid reloadReadyTimeout = %s, want %s", got, defaultReloadReadyTimeout)
	}
	if got := migrationOptionsFromEnv(badEnv, nil).LockTimeout; got != db.DefaultMigrationLockTimeout {
		t.Fatalf("invalid LockTimeout = %s, want %s", got, db.DefaultMigrationLockTimeout)
	}
}

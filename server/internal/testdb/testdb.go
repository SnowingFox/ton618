// Package testdb hands Go tests their database (TON-193). It reads only TON618_TEST_DATABASE_URL:
// unset means the test is skipped, and a DSN that is not a test database (the live `ton618`
// database, config.DefaultDatabaseURL, any name without "test") fails the test. Tests never read
// DATABASE_URL, which on a developer's machine is the live local server's database.
//
//	TON618_TEST_DATABASE_URL=postgres://ton618:ton618@127.0.0.1:5438/ton618_test_x?sslmode=disable go test ./...
//
// `make test` / `make test-go` create and drop a throwaway database for you.
package testdb

import (
	"os"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// DSN returns the test database URL, skipping the test when TON618_TEST_DATABASE_URL is unset
// and failing it when the URL is not a test database.
func DSN(t testing.TB) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv(config.TestDatabaseEnv))
	if dsn == "" {
		t.Skip(config.TestDatabaseEnv + " not set (tests never use DATABASE_URL or the live database)")
		return ""
	}
	if err := config.CheckTestDatabaseURL(dsn); err != nil {
		t.Fatalf("%s: %v", config.TestDatabaseEnv, err)
		return ""
	}
	return dsn
}

// TelemetryDSN returns the telemetry database derived from the test database
// (<test db>_telemetry), with the same skip and refusal rules.
func TelemetryDSN(t testing.TB) string {
	t.Helper()
	main := DSN(t)
	if main == "" {
		return ""
	}
	dsn := config.DeriveTelemetryDSN(main)
	if err := config.CheckTestDatabaseURL(dsn); err != nil {
		t.Fatalf("telemetry test database: %v", err)
		return ""
	}
	return dsn
}

package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// TON-193: inside a test binary db.Open refuses the live database before it connects, whatever
// helper called it. The short timeout would surface a connection attempt as a different error.
func TestOpenRefusesLiveDatabaseInTests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, dsn := range []string{
		config.DefaultDatabaseURL,
		"postgres://ton618:ton618@127.0.0.1:1/galaxia?sslmode=disable",
		"postgres://ton618:ton618@127.0.0.1:1/ton618_dev?sslmode=disable",
	} {
		store, err := db.Open(ctx, dsn)
		if store != nil {
			store.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "refusing to open a non-test database") {
			t.Fatalf("db.Open(%q) = %v, want the test-database refusal", dsn, err)
		}
		if _, err := db.CreateDatabaseIfMissing(ctx, dsn); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Fatalf("CreateDatabaseIfMissing(%q) = %v, want the test-database refusal", dsn, err)
		}
	}
}

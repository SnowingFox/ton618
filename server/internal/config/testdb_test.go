package config_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// TON-193: tests refuse any database that is not a test database, so a run without
// TON618_TEST_DATABASE_URL (or with it pointed at the live server) can never migrate or write the
// owner's live local data.
func TestCheckTestDatabaseURL(t *testing.T) {
	for _, tc := range []struct {
		name, dsn, wantErr string
	}{
		{"empty", "  ", "is empty"},
		{"default url", config.DefaultDatabaseURL, "DefaultDatabaseURL"},
		{"default url without query", strings.TrimSuffix(config.DefaultDatabaseURL, "?sslmode=disable"), "DefaultDatabaseURL"},
		{"live name on another host", "postgres://u:p@db.example:5432/galaxia?sslmode=disable", `live "galaxia"`},
		{"live name, keyword dsn", "host=127.0.0.1 port=5438 user=galaxia dbname=galaxia sslmode=disable", `live "galaxia"`},
		{"live name, dbname query", "postgres://u:p@127.0.0.1:5438/?dbname=galaxia", `live "galaxia"`},
		{"no database name", "postgres://u:p@127.0.0.1:5438", "names no database"},
		{"dev database", "postgres://u:p@127.0.0.1:5438/ton618_dev?sslmode=disable", "not a test database"},
		{"telemetry of live", config.DeriveTelemetryDSN(config.DefaultDatabaseURL), "not a test database"},
		{"test database", "postgres://u:p@127.0.0.1:5438/ton618_test_x?sslmode=disable", ""},
		{"test database, keyword dsn", "host=127.0.0.1 dbname=ton618_test_kw", ""},
		{"test database, dbname query", "postgres://u:p@127.0.0.1:5438/?dbname=ton618_test_q", ""},
		{"test telemetry", config.DeriveTelemetryDSN("postgres://u:p@127.0.0.1:5438/ton618_test_x?sslmode=disable"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := config.CheckTestDatabaseURL(tc.dsn)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckTestDatabaseURL(%q) = %v, want ok", tc.dsn, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CheckTestDatabaseURL(%q) = %v, want error containing %q", tc.dsn, err, tc.wantErr)
			}
		})
	}
}

package config_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func devAuthCfg() config.Config {
	return config.Config{
		Addr:        "127.0.0.1:8628",
		DatabaseURL: "postgres://ton618:ton618@127.0.0.1:5438/ton618_dev?sslmode=disable",
		AuthMode:    "jwt",
		DevAuth:     true,
	}
}

func TestDevAuthStartupGuard(t *testing.T) {
	if err := devAuthCfg().DevAuthError(); err != nil {
		t.Fatalf("loopback jwt dev config should be allowed: %v", err)
	}
	if !devAuthCfg().DevAuthEnabled() {
		t.Fatal("DevAuthEnabled should be true for a valid dev config")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
		want   string
	}{
		{"production env", func(c *config.Config) { c.Env = "production" }, "GALAXIA_ENV=production"},
		{"local auth mode", func(c *config.Config) { c.AuthMode = "local" }, "GALAXIA_AUTH_MODE=local"},
		{"empty auth mode", func(c *config.Config) { c.AuthMode = "" }, "GALAXIA_AUTH_MODE"},
		{"wildcard bind", func(c *config.Config) { c.Addr = "0.0.0.0:8628" }, "GALAXIA_ADDR"},
		{"all interfaces", func(c *config.Config) { c.Addr = ":8628" }, "GALAXIA_ADDR"},
		{"ipv6 wildcard", func(c *config.Config) { c.Addr = "[::]:8628" }, "GALAXIA_ADDR"},
		{"lan bind", func(c *config.Config) { c.Addr = "192.168.1.20:8628" }, "GALAXIA_ADDR"},
		{"public url", func(c *config.Config) { c.PublicURL = "https://ton618.ai-skills.sh" }, "GALAXIA_PUBLIC_URL"},
		{"public url lan", func(c *config.Config) { c.PublicURL = "http://10.0.0.5:8628" }, "GALAXIA_PUBLIC_URL"},
		{"live database", func(c *config.Config) {
			c.DatabaseURL = "postgres://ton618:ton618@127.0.0.1:5438/ton618?sslmode=disable"
		}, `live "galaxia" database`},
		{"live database keyword dsn", func(c *config.Config) {
			c.DatabaseURL = "host=127.0.0.1 port=5438 user=galaxia dbname=galaxia"
		}, `live "galaxia" database`},
		{"no database name", func(c *config.Config) { c.DatabaseURL = "postgres://127.0.0.1:5438" }, "database name"},
	} {
		cfg := devAuthCfg()
		tc.mutate(&cfg)
		err := cfg.DevAuthError()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: DevAuthError() = %v, want it to mention %q", tc.name, err, tc.want)
		}
		if cfg.DevAuthEnabled() {
			t.Fatalf("%s: DevAuthEnabled() must be false for a refused config", tc.name)
		}
	}

	// Allowed loopback variants.
	for _, addr := range []string{"localhost:8628", "[::1]:8628", "127.0.0.2:18628"} {
		cfg := devAuthCfg()
		cfg.Addr = addr
		cfg.PublicURL = "http://localhost:5178"
		if err := cfg.DevAuthError(); err != nil {
			t.Fatalf("addr %s: %v", addr, err)
		}
	}

	// Off unless asked for, even when everything else is fine.
	cfg := devAuthCfg()
	cfg.DevAuth = false
	if cfg.DevAuthEnabled() {
		t.Fatal("DevAuthEnabled must be false without GALAXIA_DEV_AUTH")
	}
}

func TestDevAuthLoadFromEnv(t *testing.T) {
	t.Setenv("GALAXIA_DEV_AUTH", "1")
	t.Setenv("GALAXIA_AUTH_MODE", "jwt")
	t.Setenv("GALAXIA_ADDR", "127.0.0.1:8628")
	t.Setenv("GALAXIA_ENV", "")
	t.Setenv("GALAXIA_PUBLIC_URL", "")
	t.Setenv("DATABASE_URL", "postgres://ton618:ton618@127.0.0.1:5438/ton618_dev?sslmode=disable")
	if !config.Load().DevAuthEnabled() {
		t.Fatalf("env-configured dev auth should be enabled: %v", config.Load().DevAuthError())
	}
	t.Setenv("DATABASE_URL", "")
	if config.Load().DevAuthEnabled() {
		t.Fatal("the default DATABASE_URL is the live galaxia database; dev auth must refuse it")
	}
	t.Setenv("GALAXIA_DEV_AUTH", "")
	t.Setenv("DATABASE_URL", "postgres://ton618:ton618@127.0.0.1:5438/ton618_dev?sslmode=disable")
	if config.Load().DevAuthEnabled() {
		t.Fatal("dev auth must be off by default")
	}
}

func TestDatabaseNameAndMockEmail(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://u:p@h:5438/ton618?sslmode=disable": "galaxia",
		"postgres://u:p@h:5438/ton618_dev":             "ton618_dev",
		"postgresql://h/x?dbname=galaxia":               "galaxia",
		"host=h dbname='galaxia_wt_auth' user=u":        "galaxia_wt_auth",
		"":                                             "",
	} {
		if got := config.DatabaseName(dsn); got != want {
			t.Fatalf("DatabaseName(%q) = %q, want %q", dsn, got, want)
		}
	}
	for email, want := range map[string]bool{
		"alice@mock.galaxia.test":    true,
		" Bob@MOCK.TON618.TEST ":    true,
		"x@sub.mock.galaxia.test":    true,
		"alice@galaxia.test":         false,
		"alice@mock.galaxia.test.io": false,
		"alice@example.com":         false,
	} {
		if got := config.IsMockEmail(email); got != want {
			t.Fatalf("IsMockEmail(%q) = %v, want %v", email, got, want)
		}
	}
}

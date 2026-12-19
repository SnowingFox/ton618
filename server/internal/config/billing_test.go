package config_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// TON-106: GALAXIA_BILLING_INSTANT_TOPUP grants credits without payment, so it only runs on a
// loopback, non-production server and is ignored (fail closed) everywhere else.
func TestBillingInstantTopUpGuard(t *testing.T) {
	local := config.Config{BillingInstantTopUp: true, Addr: "127.0.0.1:8618", AuthMode: "jwt"}
	if !local.BillingInstantTopUpEnabled() {
		t.Fatalf("loopback dev server: %v", local.BillingInstantTopUpError())
	}
	if off := (config.Config{Addr: "127.0.0.1:8618"}); off.BillingInstantTopUpEnabled() {
		t.Fatal("flag unset must be off")
	}
	for name, mutate := range map[string]func(*config.Config){
		"production env":      func(c *config.Config) { c.Env = "production" },
		"prod env":            func(c *config.Config) { c.Env = "PROD" },
		"public URL":          func(c *config.Config) { c.PublicURL = "https://ton618.ai-skills.sh" },
		"wildcard listener":   func(c *config.Config) { c.Addr = "0.0.0.0:8000" },
		"empty host listener": func(c *config.Config) { c.Addr = ":8000" },
		"lan listener":        func(c *config.Config) { c.Addr = "10.0.0.5:8000" },
	} {
		c := local
		mutate(&c)
		if c.BillingInstantTopUpEnabled() {
			t.Errorf("%s: instant top-up must be refused", name)
		}
		if c.BillingInstantTopUpError() == nil {
			t.Errorf("%s: no refusal reason", name)
		}
	}
	loopbackPublic := local
	loopbackPublic.PublicURL = "http://localhost:5178"
	if !loopbackPublic.BillingInstantTopUpEnabled() {
		t.Fatalf("loopback public URL: %v", loopbackPublic.BillingInstantTopUpError())
	}
}

func TestBillingInstantTopUpFromEnv(t *testing.T) {
	t.Setenv("GALAXIA_BILLING_INSTANT_TOPUP", "1")
	t.Setenv("GALAXIA_ENV", "production")
	t.Setenv("GALAXIA_PUBLIC_URL", "")
	t.Setenv("GALAXIA_ADDR", "127.0.0.1:8000")
	c := config.Load()
	if !c.BillingInstantTopUp || c.BillingInstantTopUpEnabled() {
		t.Fatalf("production env: flag read %v, enabled %v", c.BillingInstantTopUp, c.BillingInstantTopUpEnabled())
	}
}

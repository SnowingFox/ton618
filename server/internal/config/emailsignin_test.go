package config_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestEmailSignIn(t *testing.T) {
	devLog := config.EmailConfig{Provider: "dev_log"}
	resend := config.EmailConfig{Provider: "resend", ResendKey: "re_x"}
	smtp := config.EmailConfig{Provider: "smtp", SMTPHost: "smtp.example.com"}
	cf := config.EmailConfig{Provider: "cf_email", CFAccountID: "a", CFAPIToken: "t"}
	brokenCF := config.EmailConfig{Provider: "cf_email"} // NewMailer falls back to dev_log
	local := config.Config{Addr: "127.0.0.1:8618", AuthMode: "local"}
	localJWT := config.Config{Addr: "127.0.0.1:8618", AuthMode: "jwt"}
	prod := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", Env: "production", PublicURL: "https://ton618.ai-skills.sh"}
	tunnel := config.Config{Addr: "127.0.0.1:8000", AuthMode: "jwt", PublicURL: "https://galaxia.example.com"}
	lan := config.Config{Addr: "0.0.0.0:8618", AuthMode: "local"}

	with := func(c config.Config, e config.EmailConfig, mode string) config.Config {
		e.SignIn = mode
		c.Email = e
		return c
	}
	for _, tc := range []struct {
		name string
		cfg  config.Config
		want bool
	}{
		// auto (the default, also for an empty or unknown value)
		{"auto: local server with dev_log (make server)", with(local, devLog, ""), true},
		{"auto: local jwt with dev_log (make dev-auth)", with(localJWT, devLog, "auto"), false},
		{"auto: prod with dev_log", with(prod, devLog, "auto"), false},
		{"auto: tunnel with dev_log", with(tunnel, devLog, "auto"), false},
		{"auto: LAN with dev_log", with(lan, devLog, "garbage"), false},
		{"auto: prod with resend", with(prod, resend, "auto"), true},
		{"auto: prod with smtp", with(prod, smtp, ""), true},
		{"auto: prod with cf_email", with(prod, cf, ""), true},
		{"auto: prod with cf_email missing its token", with(prod, brokenCF, ""), false},
		// off
		{"off: local dev_log", with(local, devLog, "off"), false},
		{"off: prod resend", with(prod, resend, "off"), false},
		{"off: alias false", with(prod, resend, "false"), false},
		// on
		{"on: local jwt with dev_log", with(localJWT, devLog, "on"), true},
		{"on: prod with dev_log is still refused", with(prod, devLog, "on"), false},
		{"on: tunnel with dev_log is still refused", with(tunnel, devLog, "on"), false},
		{"on: prod with resend", with(prod, resend, "on"), true},
	} {
		got, reason := tc.cfg.EmailSignIn()
		if got != tc.want || reason == "" {
			t.Errorf("%s: EmailSignIn() = %v (%s), want %v", tc.name, got, reason, tc.want)
		}
	}
}

func TestInternetFacing(t *testing.T) {
	for _, tc := range []struct {
		cfg  config.Config
		want bool
	}{
		{config.Config{Addr: "127.0.0.1:8618"}, false},
		{config.Config{Addr: "[::1]:8618", PublicURL: "http://localhost:5178"}, false},
		{config.Config{}, false},
		{config.Config{Addr: "0.0.0.0:8618"}, true},
		{config.Config{Addr: ":8618"}, true},
		{config.Config{Addr: "127.0.0.1:8000", PublicURL: "https://ton618.ai-skills.sh"}, true},
		{config.Config{Addr: "127.0.0.1:8618", Env: "production"}, true},
	} {
		if got := tc.cfg.InternetFacing(); got != tc.want {
			t.Errorf("%+v: InternetFacing() = %v, want %v", tc.cfg, got, tc.want)
		}
	}
}

func TestLoadEmailSignIn(t *testing.T) {
	for _, k := range []string{"GALAXIA_EMAIL_PROVIDER", "GALAXIA_RESEND_API_KEY", "RESEND_API_KEY", "GALAXIA_SMTP_HOST",
		"GALAXIA_CF_EMAIL_ACCOUNT_ID", "CLOUDFLARE_ACCOUNT_ID", "GALAXIA_CF_EMAIL_API_TOKEN", "CF_EMAIL_API_TOKEN", "GALAXIA_PUBLIC_URL", "GALAXIA_ENV"} {
		t.Setenv(k, "")
	}
	t.Setenv("GALAXIA_ADDR", "127.0.0.1:8618")
	t.Setenv("GALAXIA_AUTH_MODE", "local")
	t.Setenv("GALAXIA_EMAIL_SIGNIN", "")
	cfg := config.Load()
	if cfg.Email.SignIn != config.EmailSignInAuto || cfg.Email.Provider != "dev_log" || !cfg.Email.LogContent {
		t.Fatalf("local defaults: %+v", cfg.Email)
	}
	if on, _ := cfg.EmailSignIn(); !on {
		t.Fatal("a local server keeps email sign-in through dev_log")
	}

	// The Lighthouse shape: jwt, production, loopback listener behind a public URL.
	t.Setenv("GALAXIA_ADDR", "127.0.0.1:8000")
	t.Setenv("GALAXIA_AUTH_MODE", "jwt")
	t.Setenv("GALAXIA_ENV", "production")
	t.Setenv("GALAXIA_PUBLIC_URL", "https://ton618.ai-skills.sh")
	cfg = config.Load()
	if on, _ := cfg.EmailSignIn(); on {
		t.Fatal("prod with dev_log must not offer email sign-in")
	}
	if cfg.Email.LogContent {
		t.Fatal("dev_log must not log message content on an internet-facing server")
	}
	t.Setenv("GALAXIA_EMAIL_SIGNIN", " OFF ")
	if cfg = config.Load(); cfg.Email.SignIn != config.EmailSignInOff {
		t.Fatalf("GALAXIA_EMAIL_SIGNIN=OFF: %q", cfg.Email.SignIn)
	}
}

package main

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestPrepareSSOAuthFailClosedStartup(t *testing.T) {
	// Unconfigured SSO passes cleanly.
	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)
	if err := prepareSSOAuth(config.Config{}, logger); err != nil {
		t.Fatalf("unconfigured SSO must pass startup: %v", err)
	}

	// Valid SSO passes and logs sanitized status (never ClientSecret).
	validEnv := map[string]string{
		"TON618_SSO_CLIENT_ID":     "cid",
		"TON618_SSO_CLIENT_SECRET": "top-secret-do-not-log",
		"TON618_SSO_ISSUER":        "https://sso.example.com",
		"TON618_SSO_ALLOWLIST":     "alice@example.com,@example.com",
	}
	validCfg := config.Config{SSO: config.LoadSSOConfig(func(k string) string { return validEnv[k] }, "production")}
	if err := prepareSSOAuth(validCfg, logger); err != nil {
		t.Fatalf("valid SSO failed startup: %v", err)
	}
	if strings.Contains(buf.String(), "top-secret-do-not-log") {
		t.Fatalf("startup log leaked secret: %s", buf.String())
	}

	// Malformed allowlists (including ", ," and wildcard domain and allowlist-only) MUST fail startup!
	badEnvs := map[string]map[string]string{
		"empty_commas": {
			"TON618_SSO_CLIENT_ID":     "cid",
			"TON618_SSO_CLIENT_SECRET": "top-secret-do-not-log",
			"TON618_SSO_ISSUER":        "https://sso.example.com",
			"TON618_SSO_ALLOWLIST":     " , , ",
		},
		"wildcard_domain": {
			"TON618_SSO_CLIENT_ID":     "cid",
			"TON618_SSO_CLIENT_SECRET": "top-secret-do-not-log",
			"TON618_SSO_ISSUER":        "https://sso.example.com",
			"TON618_SSO_ALLOWLIST":     "@*.example.com",
		},
		"allowlist_only_invalid": {
			"TON618_SSO_ALLOWLIST": "@example.com/path",
		},
		"missing_secret": {
			"TON618_SSO_CLIENT_ID": "cid",
			"TON618_SSO_ISSUER":    "https://sso.example.com",
		},
	}
	for name, env := range badEnvs {
		t.Run(name, func(t *testing.T) {
			cfg := config.Config{SSO: config.LoadSSOConfig(func(k string) string { return env[k] }, "production")}
			err := prepareSSOAuth(cfg, logger)
			if err == nil {
				t.Fatalf("%s: expected fail-closed startup error, got nil", name)
			}
			if strings.Contains(err.Error(), "top-secret-do-not-log") {
				t.Fatalf("%s: startup error leaked secret: %v", name, err)
			}
		})
	}
}

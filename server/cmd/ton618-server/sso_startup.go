package main

import (
	"fmt"
	"log"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// prepareSSOAuth validates generic SSO configuration at startup and fails closed on any
// malformed or partial TON618_SSO_* setting (including invalid TON618_SSO_ALLOWLIST), never
// logging ClientSecret (M-5).
func prepareSSOAuth(cfg config.Config, logger *log.Logger) error {
	if err := cfg.SSO.Validate(); err != nil {
		return fmt.Errorf("invalid SSO configuration: %w", err)
	}
	if cfg.SSO.Enabled() && logger != nil {
		logger.Printf("sso sign-in: on (name=%q, pkce=%v, discovery=%v, allowlist=%d)",
			cfg.SSO.DisplayName(), cfg.SSO.PKCE, cfg.SSO.Issuer != "", len(cfg.SSO.Allowlist))
	}
	return nil
}

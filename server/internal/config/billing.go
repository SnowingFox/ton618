package config

import (
	"errors"
	"strings"
)

// BillingInstantTopUpEnabled reports whether self-serve checkout may grant credits and plans
// without a payment (GALAXIA_BILLING_INSTANT_TOPUP=1 and BillingInstantTopUpError finds
// nothing wrong). Stripe, when configured, always wins over it.
func (c Config) BillingInstantTopUpEnabled() bool {
	return c.BillingInstantTopUp && c.BillingInstantTopUpError() == nil
}

// BillingInstantTopUpError explains why GALAXIA_BILLING_INSTANT_TOPUP must be ignored for this
// configuration (nil when it may run). Instant top-ups hand out credits that pay for Official
// model calls and cloud machines without any payment, so they only run on a developer's own
// server that nobody else can reach: never with GALAXIA_ENV=production, a GALAXIA_ADDR that
// binds beyond loopback, or a GALAXIA_PUBLIC_URL with a non-loopback host (InternetFacing).
func (c Config) BillingInstantTopUpError() error {
	if !c.InternetFacing() {
		return nil
	}
	var problems []string
	switch strings.ToLower(strings.TrimSpace(c.Env)) {
	case "production", "prod":
		problems = append(problems, "GALAXIA_ENV=production")
	}
	addr := strings.TrimSpace(c.Addr)
	if addr == "" {
		addr = DefaultAddr
	}
	if !loopbackListenAddr(addr) {
		problems = append(problems, "GALAXIA_ADDR="+addr+" does not bind a loopback address")
	}
	if pub := strings.TrimSpace(c.PublicURL); pub != "" && !loopbackURL(pub) {
		problems = append(problems, "GALAXIA_PUBLIC_URL="+pub+" is not a loopback URL")
	}
	if len(problems) == 0 {
		problems = append(problems, "the server is internet-facing")
	}
	return errors.New(strings.Join(problems, "; "))
}

// BillingOperatorUserID is the operator's user id (GALAXIA_OFFICIAL_OWNER_USER_ID): the only
// signed-in user who may grant credits or plans by hand or allow overdraft in jwt mode. Empty
// means nobody may.
func (c Config) BillingOperatorUserID() string {
	return strings.TrimSpace(c.OfficialGateway.OwnerUserID)
}

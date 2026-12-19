package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// LiveDatabaseName is the database of the everyday local server (`make server`, :8618).
// Developer mock sign-in never runs against it, so mock users and sessions cannot land in the
// data the live server reads.
const LiveDatabaseName = "ton618"

// MockEmailDomain is the reserved domain of every developer mock user (`.test` is reserved by
// RFC 2606, so no real mailbox can exist there). Real sign-in flows refuse it.
const MockEmailDomain = "mock.galaxia.test"

// IsMockEmail reports whether email belongs to the reserved mock domain.
func IsMockEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	return strings.HasSuffix(e, "@"+MockEmailDomain) || strings.HasSuffix(e, "."+MockEmailDomain)
}

// DevAuthEnabled reports whether developer mock sign-in is on: GALAXIA_DEV_AUTH is set and
// DevAuthError finds nothing wrong. Every consumer (the API router, the session resolver)
// asks this, so a refused configuration is off everywhere.
func (c Config) DevAuthEnabled() bool {
	return c.DevAuth && c.DevAuthError() == nil
}

// DevAuthError explains why GALAXIA_DEV_AUTH must be refused for this configuration (nil
// when it may run). Mock sign-in hands out sessions without any credential, so it only runs on
// a developer's own computer against a throwaway database:
//   - GALAXIA_ENV is not production;
//   - GALAXIA_AUTH_MODE is jwt (sign-in is required; local mode has no users to mock);
//   - GALAXIA_ADDR binds a loopback address (127.0.0.0/8, ::1, localhost), never a wildcard
//     or LAN interface;
//   - GALAXIA_PUBLIC_URL, when set, names a loopback host;
//   - the DATABASE_URL database is not the live `ton618` database (make dev-mock uses
//     ton618_dev).
func (c Config) DevAuthError() error {
	var problems []string
	switch strings.ToLower(strings.TrimSpace(c.Env)) {
	case "production", "prod":
		problems = append(problems, "GALAXIA_ENV=production")
	}
	if c.AuthMode != "jwt" {
		mode := c.AuthMode
		if strings.TrimSpace(mode) == "" {
			mode = DefaultAuthMode
		}
		problems = append(problems, fmt.Sprintf("GALAXIA_AUTH_MODE=%s (dev auth needs jwt)", mode))
	}
	if !loopbackListenAddr(c.Addr) {
		problems = append(problems, fmt.Sprintf("GALAXIA_ADDR=%q does not bind a loopback address", c.Addr))
	}
	if pub := strings.TrimSpace(c.PublicURL); pub != "" && !loopbackURL(pub) {
		problems = append(problems, fmt.Sprintf("GALAXIA_PUBLIC_URL=%q is not a loopback URL", pub))
	}
	switch name := DatabaseName(c.DatabaseURL); name {
	case "":
		problems = append(problems, "the DATABASE_URL database name could not be determined")
	case LiveDatabaseName:
		problems = append(problems, fmt.Sprintf("DATABASE_URL points at the live %q database (use ton618_dev)", LiveDatabaseName))
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

// DatabaseName returns the database name of a postgres URL (postgres://…/name?…) or keyword
// DSN (dbname=name …); "" when it names none.
func DatabaseName(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return ""
	}
	if strings.Contains(dsn, "://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return ""
		}
		if v := strings.TrimSpace(u.Query().Get("dbname")); v != "" {
			return v
		}
		return strings.TrimPrefix(u.Path, "/")
	}
	for _, field := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(field, "="); ok && strings.EqualFold(k, "dbname") {
			return strings.Trim(v, `'"`)
		}
	}
	return ""
}

func loopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackListenAddr: "" and 0.0.0.0 / :: (every interface) are refused.
func loopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	return loopbackHost(host)
}

func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return loopbackHost(u.Hostname())
}

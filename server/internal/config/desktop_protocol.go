package config

import (
	"fmt"
	"regexp"
	"strings"
)

// DefaultDesktopProtocol is the default custom URL scheme for Desktop sign-in handoffs.
const DefaultDesktopProtocol = "ton618"

// desktopProtocolRE matches RFC 3986 URI schemes up to 64 characters, lowercased.
var desktopProtocolRE = regexp.MustCompile(`^[a-z][a-z0-9+.-]{0,63}$`)

// forbiddenDesktopProtocols blocks web, script, local-file, and browser-internal URI schemes
// so TON618_DESKTOP_PROTOCOL can never redirect sign-in callbacks to an unsafe scheme.
var forbiddenDesktopProtocols = map[string]struct{}{
	"about":            {},
	"blob":             {},
	"chrome":           {},
	"chrome-extension": {},
	"data":             {},
	"devtools":         {},
	"file":             {},
	"ftp":              {},
	"ftps":             {},
	"http":             {},
	"https":            {},
	"javascript":       {},
	"mailto":           {},
	"tel":              {},
	"vbscript":         {},
	"view-source":      {},
	"ws":               {},
	"wss":              {},
}

// ValidateDesktopProtocol normalizes and validates TON618_DESKTOP_PROTOCOL.
// Empty input resolves to DefaultDesktopProtocol ("ton618").
func ValidateDesktopProtocol(raw string) (string, error) {
	scheme := strings.ToLower(strings.TrimSpace(raw))
	if scheme == "" {
		return DefaultDesktopProtocol, nil
	}
	if !desktopProtocolRE.MatchString(scheme) {
		return "", fmt.Errorf("TON618_DESKTOP_PROTOCOL %q is not a valid URI scheme (must match ^[a-z][a-z0-9+.-]{0,63}$)", raw)
	}
	if _, blocked := forbiddenDesktopProtocols[scheme]; blocked {
		return "", fmt.Errorf("TON618_DESKTOP_PROTOCOL %q is not allowed as a desktop callback scheme", scheme)
	}
	return scheme, nil
}

// DesktopProtocolError returns a non-nil error when TON618_DESKTOP_PROTOCOL is set to an
// invalid or disallowed URI scheme.
func (c Config) DesktopProtocolError() error {
	_, err := ValidateDesktopProtocol(c.DesktopProtocol)
	return err
}

// EffectiveDesktopProtocol returns the validated desktop URL scheme, falling back to
// DefaultDesktopProtocol if DesktopProtocol is unset or invalid.
func (c Config) EffectiveDesktopProtocol() string {
	scheme, err := ValidateDesktopProtocol(c.DesktopProtocol)
	if err != nil {
		return DefaultDesktopProtocol
	}
	return scheme
}

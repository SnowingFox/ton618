package githost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/netguard"
)

// Specific blocked-host reasons (all wrap ErrBlockedHost so callers checking ErrBlockedHost keep
// working while UI/probe responses only recommend TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS when an
// allowlist entry can actually permit the destination).
var (
	ErrBlockedRedirect         = fmt.Errorf("%w: redirect refused", ErrBlockedHost)
	ErrBlockedPermanentAddress = fmt.Errorf("%w: loopback, link-local, or metadata address is permanently blocked", ErrBlockedHost)
	ErrBlockedPrivateAddress   = fmt.Errorf("%w: private network address requires operator allowlist", ErrBlockedHost)
)

// DialPolicy controls which network destinations server-side HTTP calls to self-hosted git hosts
// may reach. By default every request goes through netguard (public internet only), blocking
// loopback, RFC1918 private networks, CGNAT and cloud metadata endpoints (SSRF defense).
//
// Self-hosted enterprise deployments whose GitLab-compatible host lives on a private network can
// explicitly allowlist specific hostnames via AllowPrivateHosts (TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS).
// Even for allowlisted hosts, loopback (127.0.0.0/8, ::1), unspecified (0.0.0.0/8, ::), and
// link-local / cloud metadata (169.254.0.0/16, fe80::/10) addresses remain unconditionally blocked.
type DialPolicy struct {
	// AllowPrivateHosts lists exact normalized hostnames ("git.example.org") or leading-dot
	// domain suffixes (".scm.example.net") permitted to resolve to RFC1918 / ULA / CGNAT addresses.
	AllowPrivateHosts []string
	// AllowAllForTests disables network guards; used only by in-process httptest unit tests.
	AllowAllForTests bool
}

// ParseAllowPrivateHosts parses a comma-separated list of allowed private git hosts.
func ParseAllowPrivateHosts(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if h, _, err := net.SplitHostPort(p); err == nil {
			p = h
		}
		out = append(out, p)
	}
	return out
}

// AllowsPrivateHost reports whether host is explicitly allowlisted to connect to private addresses.
func (p DialPolicy) AllowsPrivateHost(host string) bool {
	if p.AllowAllForTests {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if hp, _, err := net.SplitHostPort(h); err == nil {
		h = hp
	}
	if h == "" {
		return false
	}
	for _, rule := range p.AllowPrivateHosts {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "" {
			continue
		}
		if strings.HasPrefix(rule, ".") {
			if strings.HasSuffix(h, rule) && len(h) > len(rule) {
				return true
			}
			continue
		}
		if h == rule {
			return true
		}
	}
	return false
}

// AllowsProbePort enforces an explicit destination port policy for server-side HTTPS probes:
// standard HTTPS port 443 is always allowed; alternate HTTPS ports (8443, 4443, 9443) are allowed
// only for explicitly allowlisted private hosts; arbitrary service ports (e.g. 22, 6379) are refused.
func (p DialPolicy) AllowsProbePort(hostWithPort string) bool {
	if p.AllowAllForTests {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(hostWithPort))
	_, port, err := net.SplitHostPort(h)
	if err != nil || port == "" || port == "443" {
		return true
	}
	if !p.AllowsPrivateHost(h) {
		return false
	}
	switch port {
	case "8443", "4443", "9443":
		return true
	default:
		return false
	}
}

// ClassifyBlockedError distinguishes allowlist-eligible private-network addresses (RFC1918, ULA,
// CGNAT) from permanently prohibited addresses (loopback, link-local/metadata, unspecified) and
// refused redirects.
func ClassifyBlockedError(err error) (reason string, allowlistEligible bool) {
	switch {
	case errors.Is(err, ErrBlockedRedirect):
		return "redirect", false
	case errors.Is(err, ErrBlockedPermanentAddress):
		return "permanent", false
	case errors.Is(err, ErrBlockedPrivateAddress):
		return "private", true
	case errors.Is(err, netguard.ErrBlockedAddress):
		if addr, ok := extractBlockedAddr(err.Error()); ok && isAllowedPrivateOrPublic(addr) {
			return "private", true
		}
		return "permanent", false
	case errors.Is(err, ErrBlockedHost):
		return "policy", false
	default:
		return "", false
	}
}

// extractBlockedAddr parses the "(ip)" or "(ip:port)" suffix netguard appends to ErrBlockedAddress.
func extractBlockedAddr(msg string) (netip.Addr, bool) {
	open := strings.LastIndexByte(msg, '(')
	closeIdx := strings.LastIndexByte(msg, ')')
	if open < 0 || closeIdx <= open+1 {
		return netip.Addr{}, false
	}
	raw := strings.TrimSpace(msg[open+1 : closeIdx])
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr, true
}

// NewTransport returns the appropriate http.Transport for targetHost under p.
// Callers should reuse long-lived transports rather than calling this per request.
func (p DialPolicy) NewTransport(targetHost string) *http.Transport {
	switch {
	case p.AllowAllForTests:
		return http.DefaultTransport.(*http.Transport).Clone()
	case p.AllowsPrivateHost(targetHost):
		return newPrivateAllowedTransport()
	default:
		return netguard.NewTransport()
	}
}

// NewHTTPClient returns an http.Client enforcing p for calls to targetHost using transport
// (or a freshly built transport when nil). Redirects that downgrade from HTTPS to HTTP, change
// hosts, or pivot to a different port are refused so credentials are never leaked or re-routed.
func (p DialPolicy) NewHTTPClient(targetHost string, timeout time.Duration) *http.Client {
	return p.NewHTTPClientWithTransport(targetHost, timeout, p.NewTransport(targetHost))
}

// NewHTTPClientWithTransport builds a lightweight per-host http.Client sharing a long-lived transport.
func (p DialPolicy) NewHTTPClientWithTransport(targetHost string, timeout time.Duration, tr *http.Transport) *http.Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if tr == nil {
		tr = p.NewTransport(targetHost)
	}
	wantHostPort := canonicalHostPort(targetHost)
	allowHTTP := p.AllowAllForTests
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: too many redirects", ErrBlockedRedirect)
			}
			if !allowHTTP && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("%w: redirect scheme downgrade to %s refused", ErrBlockedRedirect, req.URL.Scheme)
			}
			if canonicalHostPort(req.URL.Host) != wantHostPort {
				return fmt.Errorf("%w: cross-host redirect to %s refused", ErrBlockedRedirect, req.URL.Host)
			}
			return nil
		},
	}
}

// canonicalHostPort normalizes "host" / "host:port" for redirect comparison, equating ":443"
// with an omitted port while preserving every other port explicitly.
func canonicalHostPort(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if h, port, err := net.SplitHostPort(s); err == nil {
		if port == "" || port == "443" {
			return h
		}
		return h + ":" + port
	}
	return s
}

// newPrivateAllowedTransport allows RFC1918/ULA/CGNAT addresses for an operator-allowlisted
// self-hosted git host, while still refusing loopback, link-local (cloud metadata 169.254.169.254),
// multicast and unspecified addresses.
func newPrivateAllowedTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	d := &net.Dialer{
		Timeout:   20 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w (%s)", ErrBlockedPermanentAddress, address)
			}
			addr, err := netip.ParseAddr(host)
			if err != nil || !isAllowedPrivateOrPublic(addr) {
				return fmt.Errorf("%w (%s)", ErrBlockedPermanentAddress, host)
			}
			return nil
		},
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return d.DialContext(ctx, network, addr)
	}
	return t
}

func isAllowedPrivateOrPublic(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() {
		return false
	}
	if netguard.IsPublic(addr) || addr.IsPrivate() {
		return true
	}
	// Also permit RFC 6598 CGNAT (100.64.0.0/10) commonly used inside enterprise VPCs.
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	return cgnat.Contains(addr)
}

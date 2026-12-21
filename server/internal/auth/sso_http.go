package auth

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/netguard"
)

var (
	awsIPv6Metadata = netip.MustParseAddr("fd00:ec2::254")
	rfc1918Prefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
	}
	ulaPrefix       = netip.MustParsePrefix("fc00::/7")
	ssoNat64Prefix  = netip.MustParsePrefix("64:ff9b::/96")
	ssoNat64LocPref = netip.MustParsePrefix("64:ff9b:1::/48")
	sso6to4Prefix   = netip.MustParsePrefix("2002::/16")
)

// allowSSOIP decides whether a resolved IP address may be dialed for server-to-server SSO calls.
// By default (allowPrivate == false), only globally routable public IPs pass (netguard.IsPublic).
// When allowPrivate == true (TON618_SSO_ALLOW_PRIVATE_NETWORK=true), RFC1918 and IPv6 ULA VPC
// addresses are also allowed while loopback, link-local / cloud metadata (including 169.254.169.254
// and fd00:ec2::254), unspecified, multicast, CGNAT, and reserved ranges remain unconditionally blocked.
func allowSSOIP(addr netip.Addr, allowPrivate bool) bool {
	if !allowPrivate {
		return netguard.IsPublic(addr)
	}
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.Is6() {
		b := addr.As16()
		switch {
		case ssoNat64Prefix.Contains(addr) || ssoNat64LocPref.Contains(addr):
			return allowSSOIP(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), allowPrivate)
		case sso6to4Prefix.Contains(addr):
			return allowSSOIP(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), allowPrivate)
		}
	}
	if addr.IsLoopback() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() ||
		addr == awsIPv6Metadata {
		return false
	}
	if netguard.IsPublic(addr) {
		return true
	}
	for _, p := range rfc1918Prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return ulaPrefix.Contains(addr)
}

func ssoDialControl(allowPrivate bool) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("%w (%s)", netguard.ErrBlockedAddress, address)
		}
		addr, err := netip.ParseAddr(host)
		if err != nil || !allowSSOIP(addr, allowPrivate) {
			return fmt.Errorf("%w (%s)", netguard.ErrBlockedAddress, host)
		}
		return nil
	}
}

func newSSOTransport(allowPrivate bool) *http.Transport {
	if !allowPrivate {
		return netguard.NewTransport()
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	d := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   ssoDialControl(true),
	}
	t.DialContext = d.DialContext
	return t
}

func (s *SSOOAuth) defaultTransport() http.RoundTripper {
	s.transportOnce.Do(func() {
		s.transport = newSSOTransport(s.Config.AllowPrivateNetwork)
	})
	return s.transport
}

// httpClient returns an HTTP client for server-to-server SSO requests (discovery, JWKS, token,
// userinfo). Redirects are unconditionally disabled so client_secret, access_token, or discovery
// traffic can never be bounced to another origin or internal host.
func (s *SSOOAuth) httpClient(timeout time.Duration) *http.Client {
	transport := s.defaultTransport()
	if s.Client != nil {
		if s.Client.Transport != nil {
			transport = s.Client.Transport
		}
		if s.Client.Timeout > 0 {
			timeout = s.Client.Timeout
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("sso upstream redirects are not allowed")
		},
	}
}

// validateDiscoveredEndpoint enforces syntax/scheme checks AND pins discovery-derived URLs to
// the configured Issuer origin (or an explicitly configured TON618_SSO_ALLOWED_ORIGINS entry).
func (s *SSOOAuth) validateDiscoveredEndpoint(name, raw, issuer string) error {
	if err := config.ValidateSSOEndpointURL(raw, true, s.Config.Production); err != nil {
		return fmt.Errorf("sso invalid discovered %s: %w", name, err)
	}
	epOrigin, err := config.CanonicalOrigin(raw)
	if err != nil {
		return fmt.Errorf("sso invalid discovered %s origin: %w", name, err)
	}
	issuerOrigin, err := config.CanonicalOrigin(issuer)
	if err != nil {
		return fmt.Errorf("sso invalid issuer origin: %w", err)
	}
	if epOrigin == issuerOrigin {
		return nil
	}
	for _, allowed := range s.Config.AllowedOrigins {
		if allowedOrigin, err := config.CanonicalOrigin(strings.TrimSpace(allowed)); err == nil && epOrigin == allowedOrigin {
			return nil
		}
	}
	return fmt.Errorf("sso discovered %s origin %q is not pinned to issuer origin %q", name, epOrigin, issuerOrigin)
}

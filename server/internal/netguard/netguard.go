// Package netguard keeps server-side HTTP calls to user-supplied URLs (provider checks, BYOK
// model routes) on the public internet. A multi-tenant server must not let a member reach its
// loopback services, the private network it runs in, or the cloud metadata endpoint
// (TON-20). The check runs in the dialer on the address actually connected to, after DNS
// resolution, so DNS rebinding and redirects to internal hosts are caught as well.
package netguard

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlockedAddress is returned (wrapped) when a connection would go to a non-public address.
var ErrBlockedAddress = errors.New("private, loopback and link-local addresses can't be reached from this server")

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this" network
		"100.64.0.0/10",   // carrier-grade NAT (also used by some cloud internal networks)
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"240.0.0.0/4",     // reserved, broadcast
		"::/96",           // IPv4-compatible (deprecated), :: and ::1
		"100::/64",        // discard
		"2001::/32",       // Teredo (embeds an obfuscated IPv4 address)
		"2001:db8::/32",   // documentation
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var (
	nat64Prefix      = netip.MustParsePrefix("64:ff9b::/96")
	nat64LocalPrefix = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFourPrefix  = netip.MustParsePrefix("2002::/16")
)

// IsPublic reports whether addr is a globally routable unicast address. Loopback, private
// (RFC 1918, fc00::/7), link-local (including 169.254.169.254 metadata), multicast,
// unspecified, CGNAT and reserved ranges are not; IPv6 forms that embed an IPv4 address
// (mapped, NAT64, 6to4) are judged by that IPv4 address.
func IsPublic(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.Is6() {
		b := addr.As16()
		switch {
		case nat64Prefix.Contains(addr) || nat64LocalPrefix.Contains(addr):
			return IsPublic(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
		case sixToFourPrefix.Contains(addr):
			return IsPublic(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
		}
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// control runs right before each connect with the resolved ip:port.
func control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w (%s)", ErrBlockedAddress, address)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !IsPublic(addr) {
		return fmt.Errorf("%w (%s)", ErrBlockedAddress, host)
	}
	return nil
}

// NewDialer returns a dialer that only connects to public addresses (for raw TCP: SSH hosts).
func NewDialer() *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: control}
}

// NewTransport returns an HTTP transport that only connects to public addresses. It never
// uses an environment proxy: the check must see the real destination.
func NewTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	t.DialContext = d.DialContext
	return t
}

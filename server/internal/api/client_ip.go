package api

import (
	"net"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// clientIP is the client address of r for rate limits: the TCP peer (auth.PeerAddr, captured
// before chi's RealIP rewrites RemoteAddr from client-controlled X-Forwarded-For / X-Real-IP
// headers, which would let a caller pick a fresh "IP" per request). When TrustCFConnectingIP
// (TON618_TRUST_CF_CONNECTING_IP) is explicitly enabled (e.g. behind a local cloudflared tunnel)
// and the peer is loopback, CF-Connecting-IP names the real client. Otherwise (direct traffic,
// nginx, Caddy, Docker proxies) CF-Connecting-IP is ignored so callers cannot spoof it to bypass
// IP rate limits (TON-269).
func (s *Server) clientIP(r *http.Request) string {
	return resolveClientIP(r, s != nil && s.cfg.TrustCFConnectingIP)
}

func resolveClientIP(r *http.Request, trustCF bool) string {
	addr := auth.PeerAddr(r)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if trustCF {
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
			if cf := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); cf != nil {
				return "cf:" + cf.String()
			}
		}
	}
	return host
}

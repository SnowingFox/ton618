package gateway

import (
	"net/http"
	"strings"
)

// copyRequestHeaders forwards client headers except hop-by-hop, credentials, forwarding and
// encoding headers (the transport negotiates compression and decodes it, so usage parsing
// always sees plain bytes).
func copyRequestHeaders(dst, src http.Header) {
	for k, vs := range src {
		switch strings.ToLower(k) {
		case "authorization", "x-api-key", "cookie", "accept-encoding", "traceparent", "tracestate",
			"x-forwarded-for", "x-forwarded-host", "x-forwarded-proto", "x-real-ip", "true-client-ip", "forwarded",
			strings.ToLower(RequestIDHeader):
			continue
		}
		if isHopByHop(k) {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
}

func skipResponseHeader(k string) bool {
	if isHopByHop(k) {
		return true
	}
	switch strings.ToLower(k) {
	case "set-cookie", "content-encoding":
		return true
	}
	return false
}

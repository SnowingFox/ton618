package api

import (
	"log"
	"net/http"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/netguard"
)

var (
	publicTransportOnce sync.Once
	publicTransportRT   *http.Transport
)

// publicTransport is a shared HTTP transport that only connects to public addresses
// (netguard). Used for server-side calls to member-supplied URLs in jwt mode.
func (s *Server) publicTransport() http.RoundTripper {
	publicTransportOnce.Do(func() { publicTransportRT = netguard.NewTransport() })
	return publicTransportRT
}

// logInternalError records the details of a 500 server-side; responses carry a generic
// message so schema, constraint and driver details never reach clients (TON-108 D13).
func logInternalError(r *http.Request, code string, err error) {
	if r != nil {
		log.Printf("api: %s %s %s: %v", code, r.Method, r.URL.Path, err)
		return
	}
	log.Printf("api: %s: %v", code, err)
}

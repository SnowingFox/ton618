package api

import (
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/errkind"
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

// logInternalError records a 500: the kind of the error and the handler it happened in. Responses carry a
// generic message, so schema, constraint and driver details never reach clients (TON-108 D13).
func logInternalError(code string, err error) {
	where := "?"
	pcs := make([]uintptr, 12)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)]) // 3: whoever asked for the response
	for f, more := frames.Next(); ; f, more = frames.Next() {
		where = fmt.Sprintf("%s:%d", filepath.Base(f.File), f.Line)
		if !more || filepath.Base(f.File) != "router.go" {
			break
		}
	}
	log.Printf("api: %s at %s: %s", code, where, errkind.Of(err))
}

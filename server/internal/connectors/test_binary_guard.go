package connectors

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

// A test never talks to Lark or GitHub: in a test binary the real clients refuse, so a test that forgets
// its stand-in fails instead of connecting (TON-395). db.Open does the same for a database.

var errRealServiceInTest = errors.New("refusing to contact a real service from a test binary: the test must set a stand-in")

// refusedStream is the default Lark stream in a test binary.
type refusedStream struct{}

func (refusedStream) Start(context.Context) error { return errRealServiceInTest }

// outgoingHTTP is the default HTTP client for requests to Lark. In a test binary it only reaches servers on
// this computer, such as httptest.
func outgoingHTTP(timeout time.Duration) *http.Client {
	c := &http.Client{Timeout: timeout}
	if testing.Testing() {
		c.Transport = thisComputerOnly{}
	}
	return c
}

type thisComputerOnly struct{}

func (thisComputerOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w (%s)", errRealServiceInTest, host)
	}
	return http.DefaultTransport.RoundTrip(r)
}

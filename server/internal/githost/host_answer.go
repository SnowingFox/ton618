package githost

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/netguard"
)

// What the answer of a host to git's first question means (Registry.Ask).

// outOfReach: this server may not reach the host, or can't find it.
func outOfReach(err error) bool {
	var dns *net.DNSError
	return errors.Is(err, ErrBlockedHost) || errors.Is(err, netguard.ErrBlockedAddress) || errors.As(err, &dns) && dns.IsNotFound
}

// publicOnHost asks a host, without credentials, whether it lets anyone read ref. An error means
// the host didn't answer; one this server may not reach or can't find has nothing public for it.
func publicOnHost(ctx context.Context, ask asker, ref RepoRef) (bool, error) {
	if ask == nil {
		return false, nil
	}
	err := ask(ctx, ref, "", "")
	var refused *APIError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &refused) && !TemporaryStatus(refused.StatusCode), outOfReach(err):
		return false, nil
	}
	return false, err
}

// TemporaryStatus: an answer that says "later", not "no".
func TemporaryStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

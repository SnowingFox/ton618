package sandbox

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// A page that is loaded again, or connects again after a break, must not start a sandbox (TON-583). Our row can say running while
// the provider has paused it already, and then the provider's Connect would wake it. Such a connection only attaches.

// ErrAsleep: the sandbox sleeps, or nobody can say that it runs, and only a click may wake it.
var ErrAsleep = fmt.Errorf("%w: the sandbox sleeps", db.ErrConflict)

// Attacher is implemented by drivers that can tell how to reach a sandbox without ever waking it.
type Attacher interface {
	Attach(ctx context.Context, meta CallMeta, ref string) (Conn, Info, error)
}

type attachOnly struct{}

// AttachOnly makes every connection under ctx one that wakes nothing.
func AttachOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, attachOnly{}, true)
}

func onlyAttaches(ctx context.Context) bool { return ctx.Value(attachOnly{}) != nil }

// attach returns how to reach r. enough says whether what we have is all that is needed, so that a sandbox that surely runs
// isn't asked about.
func (s *Service) attach(ctx context.Context, r db.CloudSandboxRow, e *svcEntry, have Conn, enough func(Conn) bool) (Conn, error) {
	if enough(have) && r.ExpiresAt != nil && s.now().Before(*r.ExpiresAt) {
		return have, nil
	}
	a, ok := e.driver.(Attacher)
	if !ok {
		return Conn{}, ErrAsleep
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, info, err := a.Attach(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	if err != nil {
		return Conn{}, err
	}
	c.Ref, c.Domain = firstNonEmpty(c.Ref, have.Ref, r.ProviderRef), firstNonEmpty(c.Domain, have.Domain)
	c.AccessToken, c.TrafficAccessToken = firstNonEmpty(c.AccessToken, have.AccessToken), firstNonEmpty(c.TrafficAccessToken, have.TrafficAccessToken)
	if info.State != ProviderRunning || !enough(c) {
		return Conn{}, ErrAsleep
	}
	s.setConn(r.ID, c)
	return c, nil
}

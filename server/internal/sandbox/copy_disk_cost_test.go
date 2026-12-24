package sandbox_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The server that made a copy is gone, and the provider has paused the sandbox by its own timer. Nobody pays for the hours
// that it slept before the copy.
func TestACopyThatWasCutCostsOnlyItsOwnTime(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', paused_at = NOW() - INTERVAL '5 hours', last_running_at = NOW() - INTERVAL '6 hours', run_seconds = 0 WHERE id = $1`, r.ID)
	c.during = func(context.Context) error {
		if _, _, err := e.drivers[r.ServiceID].Pause(ctx, sandbox.CallMeta{}, r.ProviderRef); err != nil {
			t.Error(err)
		}
		e.expireOperation(r.ID)
		e.svc.Reconcile(ctx)
		return nil
	}
	e.svc.CopyDisks(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.RunSeconds > 60 {
		t.Errorf("sandbox %s, %d seconds were counted", got.State, got.RunSeconds)
	}
}

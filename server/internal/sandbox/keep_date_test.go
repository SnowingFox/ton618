package sandbox_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A wake that the provider refuses without a clear answer (503: its host is low on disk) is no use and no new pause.
// The provider goes on counting from the old one, so the date must not move.
func TestAFailedWakeDoesNotMoveTheDate(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction, c.CircuitAfter = sandbox.OnTimeoutPause, 100 }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r, d := e.use(st), e.drivers[st.Row.ServiceID]
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE cloud_sandboxes SET keep_until = NOW() + INTERVAL '20 minutes', expires_at = NOW() + INTERVAL '20 minutes', paused_at = NOW() - INTERVAL '40 minutes' WHERE id = $1`, r.ID)
	date := *e.get(r.ID).KeepUntil
	for try := range 3 {
		if try == 2 { // an older server wrote no date
			e.sql(`UPDATE cloud_sandboxes SET keep_until = NULL, paused_at = $2::timestamptz - INTERVAL '1 hour' WHERE id = $1`, r.ID, date)
		}
		d.FailNext("connect", &sandbox.ProviderError{Op: "resume", Status: 503, Kind: sandbox.ErrRetryable})
		if _, err := e.ensure(); err == nil {
			t.Fatal("the wake worked")
		}
		e.svc.Reconcile(ctx)
		if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || !got.KeepUntil.Equal(date) {
			t.Fatalf("sandbox %s, kept until %s, want %s", got.State, got.KeepUntil.Format(time.RFC3339), date.Format(time.RFC3339))
		}
	}
}

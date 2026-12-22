package automations_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
)

// The session that holds the scheduler's lock must end soon after its computer is lost: until then
// no other server starts on the database (refuseSecondServer in cmd/ton618-server).
func TestLeaderSessionNoticesALostComputer(t *testing.T) {
	f := newFixture(t)
	var socket bool
	if err := f.store.Pool().QueryRow(context.Background(), `SELECT inet_server_addr() IS NULL`).Scan(&socket); err != nil {
		t.Fatal(err)
	}
	if socket {
		t.Skip("the test database is reached over a file socket, where Postgres has no keepalive settings (they always read 0)")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	f.svc.Start(ctx)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	var leader int32
	wait("a leader", func() bool {
		leader, _ = f.store.AdvisoryLockHolder(context.Background(), automations.LeaderLockID)
		return leader != 0 && f.svc.IsLeader()
	})

	// A session's settings can only be read on the session itself: stop, and find it in the pool.
	stop()
	var got string
	wait("the leader's session in the pool", func() bool {
		for _, conn := range f.store.Pool().AcquireAllIdle(context.Background()) {
			if conn.Conn().PgConn().PID() == uint32(leader) {
				if err := conn.QueryRow(context.Background(), `SELECT concat_ws(' ', current_setting('tcp_keepalives_idle'),
					current_setting('tcp_keepalives_interval'), current_setting('tcp_keepalives_count'))`).Scan(&got); err != nil {
					t.Error(err)
				}
			}
			conn.Release()
		}
		return got != ""
	})
	if got != "30 10 3" {
		t.Fatalf("keepalive idle, interval and count are %q, want 30 10 3", got)
	}
}

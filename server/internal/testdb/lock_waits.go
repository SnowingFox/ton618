package testdb

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NeverWaitsFor runs do and fails the test when a connection of pool waits meanwhile for a lock that holder has. How long do takes
// says nothing about that: a busy computer is slow too. Give do a context that ends: one that waits on a connection which was not
// open yet is only noticed by that.
func NeverWaitsFor(t testing.TB, pool *pgxpool.Pool, holder pgx.Tx, do func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watch, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Release()
	// Other tests use the same database, so only the connections of this pool count. Two are open before, for do to take: with watch
	// and holder these are all that a pool has on a computer with four processors.
	const ready = 2
	conns := make([]*pgxpool.Conn, 0, ready)
	for range ready {
		c, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	conns = append(conns, pool.AcquireAllIdle(ctx)...)
	pids := make([]int32, 0, len(conns))
	for _, c := range conns {
		pids = append(pids, int32(c.Conn().PgConn().PID()))
		c.Release()
	}
	var waited atomic.Bool
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			var now bool
			err := watch.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($1::int[]) pid WHERE $2::int = ANY(pg_blocking_pids(pid)))`,
				pids, int32(holder.Conn().PgConn().PID())).Scan(&now)
			if err != nil {
				stopped <- err
				return
			}
			if now {
				waited.Store(true)
			}
			select {
			case <-stop:
				stopped <- nil
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	do()
	close(stop)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if waited.Load() {
		t.Error("it waited for a lock that somebody else holds")
	}
}

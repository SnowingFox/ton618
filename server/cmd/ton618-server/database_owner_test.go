package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const migrationLock int64 = 618000618 // internal/db/migrate.go

const refusal = "another ton618-server is using this database"

// migrated is the rig's database as a server leaves it.
func (r *serverRig) migrated() *db.DB {
	r.t.Helper()
	store := r.store()
	if err := store.Migrate(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	return store
}

// hold keeps a session lock on a connection of its own until the returned function is called.
func (r *serverRig) hold(store *db.DB, id int64) (conn *pgxpool.Conn, free func()) {
	r.t.Helper()
	conn, err := store.Pool().Acquire(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := conn.Exec(context.Background(), `SELECT pg_advisory_lock($1)`, id); err != nil {
		r.t.Fatal(err)
	}
	freed := false
	free = func() {
		if !freed {
			freed = true
			_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock_all()`)
			conn.Release()
		}
	}
	r.t.Cleanup(free)
	return conn, free
}

func (r *serverRig) owners(store *db.DB) []int32 {
	r.t.Helper()
	holding, _, err := store.LockSessions(context.Background(), ownerLockID)
	if err != nil {
		r.t.Fatal(err)
	}
	return holding
}

// refused starts one more server and expects that it gives up and leaves a running turn alone.
func (r *serverRig) refused(store *db.DB) {
	r.t.Helper()
	turn := r.runningTurn(store)
	code, out := r.start(freeAddr(r.t), r.dsn).ends()
	if code == 0 || !strings.Contains(out, refusal) {
		r.t.Fatalf("exit %d:\n%s", code, out)
	}
	r.wantTurn(store, turn, protocol.TurnStatusRunning)
}

func (p *serverProcess) reload() (successor string) {
	p.t.Helper()
	old := healthPID(p.addr)
	pid, err := strconv.Atoi(old)
	if err != nil {
		p.t.Fatalf("nobody serves: %v", err)
	}
	if err := syscall.Kill(pid, syscall.SIGUSR2); err != nil {
		p.t.Fatal(err)
	}
	waitFor(p.t, "the successor", func() bool { successor = healthPID(p.addr); return successor != "" && successor != old })
	next, _ := strconv.Atoi(successor)
	p.t.Cleanup(func() { _ = syscall.Kill(next, syscall.SIGKILL) })
	return successor
}

func TestSecondServerNeverEndsTheTurnsOfALiveOne(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	first := r.start(freeAddr(t), r.dsn)
	first.serves()
	addresses := filepath.Join(r.home, ".ton618", "machine-addr.json")
	before, err := os.ReadFile(addresses)
	if err != nil {
		t.Fatal(err)
	}
	r.refused(r.store())
	if after, err := os.ReadFile(addresses); err != nil || !bytes.Equal(before, after) {
		t.Errorf("machine addresses changed (%v):\n%s\n%s", err, before, after)
	}
}

// Two servers start at the same moment. Both used to pass a check that only looked.
func TestOnlyOneOfTwoColdStartsGoesOn(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	store := r.migrated()
	_, free := r.hold(store, migrationLock)
	a, b := r.start(freeAddr(t), r.dsn), r.start(freeAddr(t), r.dsn)
	var winner, loser *serverProcess
	select {
	case <-a.done:
		winner, loser = b, a
	case <-b.done:
		winner, loser = a, b
	case <-time.After(30 * time.Second):
		t.Fatal("both servers wait to migrate")
	}
	if code, out := loser.ends(); code == 0 || !strings.Contains(out, refusal) {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	free()
	winner.serves()
	if n := len(r.owners(store)); n != 1 {
		t.Fatalf("%d sessions own the database", n)
	}
}

// A server from before the owner's lock asks nobody. It may come up while a new one starts.
func TestOlderServerThatComesUpDuringAStartKeepsItsTurns(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	store := r.migrated()
	_, free := r.hold(store, migrationLock)
	p := r.start(freeAddr(t), r.dsn)
	waitFor(t, "the claim", func() bool { return len(r.owners(store)) == 1 })
	time.Sleep(2 * defaultOwnerTiming.settle) // past the claim, waiting to migrate
	r.hold(store, schedulerLockID)
	turn := r.runningTurn(store)
	free()
	if code, out := p.ends(); code == 0 || !strings.Contains(out, refusal) {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	r.wantTurn(store, turn, protocol.TurnStatusRunning)
}

func TestReloadsKeepTheDatabaseOwned(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	p := r.start(freeAddr(t), r.dsn)
	p.serves()
	store := r.store()

	// Nobody owns it for a moment? A cold start that tries all the time would find out.
	gaps, stop, stopped := 0, make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				if holding, _, err := store.LockSessions(context.Background(), ownerLockID); err == nil && len(holding) == 0 {
					gaps++
				}
			}
		}
	}()
	var last string
	for range 3 {
		last = p.reload()
	}
	close(stop)
	<-stopped
	if gaps != 0 {
		t.Errorf("the database had no owner in %d looks", gaps)
	}
	waitFor(t, "the old processes to give the database up", func() bool { return len(r.owners(store)) == 1 })
	r.refused(store)

	// Killed without a goodbye: the next server starts and ends what was left over.
	turn := r.runningTurn(store)
	pid, _ := strconv.Atoi(last)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	r.start(freeAddr(t), r.dsn).serves()
	r.wantTurn(store, turn, protocol.TurnStatusCancelled)
}

// The successor claims the database and is then stopped because it does not get ready in time.
func TestReloadThatFailsHalfWayKeepsTheDatabaseOwned(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	p := r.startWith([]string{"TON618_RELOAD_READY_TIMEOUT=3s"}, freeAddr(t), r.dsn)
	p.serves()
	store := r.store()
	_, free := r.hold(store, migrationLock)
	before := healthPID(p.addr)
	if err := p.cmd.Process.Signal(syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the successor's claim", func() bool { return len(r.owners(store)) == 2 })
	waitFor(t, "the reload to fail", func() bool { return strings.Contains(p.output(), "hot reload failed") })
	waitFor(t, "the successor's claim to end", func() bool { return len(r.owners(store)) == 1 })
	free()
	if now := healthPID(p.addr); now != before {
		t.Fatalf("pid %s serves, want %s", now, before)
	}
	r.refused(store)
	p.reload() // and the next one works
}

// A restart of the database ends every connection, and with them the claim. A server that starts
// just then must not take the turns of the one that is claiming again.
func TestDatabaseRestartKeepsTheOwner(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	p := r.start(freeAddr(t), r.dsn)
	p.serves()
	store := r.store()
	turn := r.runningTurn(store)
	second := r.start(freeAddr(t), r.dsn)
	for range 5 {
		if _, err := store.Pool().Exec(context.Background(), `SELECT pg_terminate_backend(l.pid) FROM pg_locks l
			WHERE l.locktype = 'advisory' AND l.pid <> pg_backend_pid() AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())`); err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
	}
	if code, _ := second.ends(); code == 0 {
		t.Fatal("the second server ended without an error")
	}
	r.wantTurn(store, turn, protocol.TurnStatusRunning)
	waitFor(t, "the server to own the database again", func() bool { return len(r.owners(store)) == 1 })
	if healthPID(p.addr) == "" {
		t.Fatal("the first server does not serve any more")
	}
	r.refused(store)
}

func quickTiming() ownerTiming {
	return ownerTiming{patience: 600 * time.Millisecond, settle: 100 * time.Millisecond, takeover: 2 * time.Second, retry: 20 * time.Millisecond}
}

// A connection that says nothing for long is no sign of a dead server.
func TestQuietOlderServerIsAlive(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	store := r.migrated()
	r.runningTurn(store)
	_, free := r.hold(store, schedulerLockID)
	time.Sleep(time.Second)
	logger := log.New(io.Discard, "", 0)
	if _, err := claimDatabase(context.Background(), store, false, quickTiming(), logger); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("err = %v", err)
	}
	if n := len(r.owners(store)); n != 0 {
		t.Fatalf("a refused server kept %d locks", n)
	}
	free()
	owner, err := claimDatabase(context.Background(), store, false, quickTiming(), logger)
	if err != nil {
		t.Fatal(err)
	}
	owner.release()
	waitFor(t, "the lock to be free", func() bool { return len(r.owners(store)) == 0 })
}

// An older server is without the scheduler's lock for some seconds after a reload or a restart of
// the database.
func TestOlderServerWithoutItsLockForAMomentKeepsItsTurns(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	store := r.migrated()
	r.runningTurn(store)
	claimed := make(chan error, 1)
	go func() {
		_, err := claimDatabase(context.Background(), store, false, quickTiming(), log.New(io.Discard, "", 0))
		claimed <- err
	}()
	time.Sleep(time.Second)
	r.hold(store, schedulerLockID)
	if err := <-claimed; err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("err = %v", err)
	}
}

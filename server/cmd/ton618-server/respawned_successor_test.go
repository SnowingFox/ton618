package main

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// respawn starts a server the way a draining one does after its successor crashed (shutdown.go).
func (r *serverRig) respawn(addr string) (*hotreload.Child, error) {
	r.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	child, err := hotreload.SpawnChild(exe, nil, ln, nil, "", map[string]string{
		respawnedEnv: "1", runServerMainEnv: "1", "HOME": r.home, "TMPDIR": r.dir, hotreload.EnvHotReloadDir: r.dir,
		"TON618_ADDR": addr, "TON618_LOCAL_TRUST": "loopback", "TON618_EMBEDDED_LOCAL_NODE": "false", "DATABASE_URL": r.dsn,
	}, 45*time.Second)
	if err == nil {
		r.t.Cleanup(func() { _ = syscall.Kill(child.PID, syscall.SIGKILL) })
	}
	return child, err
}

// It has an inherited listener like the successor in a reload, but nobody serves beside it.
func TestRespawnedSuccessorClaimsLikeAColdStart(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	live := r.start(freeAddr(t), r.dsn)
	live.serves()
	store := r.store()
	turn := r.runningTurn(store)
	if _, err := r.respawn(freeAddr(t)); err == nil || !strings.Contains(err.Error(), "exited before") {
		t.Fatalf("it started next to a live server: %v", err)
	}
	r.wantTurn(store, turn, protocol.TurnStatusRunning)

	if err := live.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-live.done
	addr := freeAddr(t)
	if _, err := r.respawn(addr); err != nil {
		t.Fatal(err)
	}
	r.wantTurn(store, turn, protocol.TurnStatusCancelled)

	// Its own reload is an ordinary one again: the next process does not wait for it to stop.
	next := &serverProcess{t: t, addr: addr}
	next.reload()
	waitFor(t, "the old process to give the database up", func() bool { return len(r.owners(store)) == 1 })
}

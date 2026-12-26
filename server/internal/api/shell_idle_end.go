package api

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A shell of a sandbox ends by itself when nobody has been in it for the grace time. The people in it can be on different
// servers (a visitor, or its opener after a new server took over), so every connection is in the database as well, and a
// server asks there before it ends a shell that only looks empty from here.

const (
	shellSeenEvery = 15 * time.Second
	// A connection that nobody took out counts this long: its server stopped, or can't reach the database.
	shellSeenFor = 2 * time.Minute
)

// enterShell says in the database that somebody is in the shell, until leave is called. Without that another server could end
// it under them, so on an error they must not get in.
func (s *Server) enterShell(sandboxID string, pid uint32) (leave func(), err error) {
	id := uuid.NewString()
	write := func(do func(ctx context.Context) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return do(ctx)
	}
	for try := range 3 {
		time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		if err = write(func(ctx context.Context) error { return s.db.EnterCloudShell(ctx, id, sandboxID, pid) }); err == nil {
			break
		}
	}
	if err != nil {
		log.Printf("cloud: sandbox=%s: a connection to its shell: %s", sandboxID, errkind.Of(err))
		return nil, err
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(shellSeenEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				_ = write(func(ctx context.Context) error { return s.db.SeeCloudShellConnection(ctx, id) }) // the next one is soon
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-stopped
		_ = write(func(ctx context.Context) error { return s.db.LeaveCloudShell(ctx, id) }) // else it counts for shellSeenFor
	}), nil
}

// shellEnded writes that a shell has ended, once: every server with somebody in it sees that, and one that waits for somebody
// to come back must not write it again.
func (s *Server) shellEnded(rec *shellSessionRecord, exitCode *int, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if first, err := s.db.EndCloudShell(ctx, rec.sandboxID, rec.pid); first || err != nil {
		s.recordShellClosed(rec, exitCode, reason)
	}
}

type shellIdle int

const (
	shellEnds  shellIdle = iota // nobody is in it anywhere
	shellWaits                  // somebody is in it on another server or can still come back, or that is not known
	shellGone                   // another server ends it, or its sandbox doesn't run any more
)

// shellIdleNow is what to do with a shell that nobody on this server has been in for the grace time, and when to ask again.
func (s *Server) shellIdleNow(sandboxID string, pid uint32, grace time.Duration) (answer shellIdle, again time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	switch {
	case errors.Is(err, db.ErrNotFound) || err == nil && (row.State.Terminal() || row.State == protocol.CloudSandboxPaused):
		return shellGone, 0 // never wake it to end a shell
	case err != nil || row.State != protocol.CloudSandboxRunning:
		return shellWaits, grace // it is on its way to sleep, which can fail
	}
	inUse, wait, claimed, err := s.db.ClaimIdleCloudShell(ctx, sandboxID, pid, shellSeenFor, grace)
	switch {
	case err != nil || inUse:
		return shellWaits, grace
	case wait > 0:
		return shellWaits, wait
	case claimed:
		return shellEnds, 0
	}
	return shellGone, 0
}

// detach takes one connection of this server out of a shell. When it was the last one here and nobody comes back within the
// grace time, idle decides (nil = it ends); onEnd gets the shell that ended.
func (t *shellSessionTracker) detach(sandboxID string, pid uint32, gen uint64, grace time.Duration, idle func() (shellIdle, time.Duration), onEnd func(*shellSessionRecord)) {
	if sandboxID == "" || pid == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.closed || (gen != 0 && rec.gen != gen) {
		return
	}
	if rec.editorSubs > 0 {
		rec.editorSubs--
	}
	if rec.editorSubs > 0 {
		return
	}
	if grace <= 0 {
		grace = defaultShellDetachGrace
	}
	t.waitIdleLocked(rec, grace, idle, onEnd)
}

func (t *shellSessionTracker) waitIdleLocked(rec *shellSessionRecord, wait time.Duration, idle func() (shellIdle, time.Duration), onEnd func(*shellSessionRecord)) {
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
	}
	rec.idleWait++
	turn := rec.idleWait
	rec.closeTimer = time.AfterFunc(wait, func() {
		answer, again := shellEnds, time.Duration(0)
		if idle != nil {
			answer, again = idle()
		}
		t.mu.Lock()
		cur, _ := t.findLocked(rec.sandboxID, rec.pid)
		if cur != rec || rec.closed || rec.editorSubs > 0 || rec.idleWait != turn { // somebody came, also if they have left again
			t.mu.Unlock()
			return
		}
		if answer == shellWaits {
			t.waitIdleLocked(rec, max(again, 20*time.Millisecond), idle, onEnd)
			t.mu.Unlock()
			return
		}
		ended := t.removeLocked(rec)
		t.mu.Unlock()
		if answer == shellGone {
			return
		}
		if ended.terminate != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			ended.terminate(ctx)
			cancel()
		}
		if onEnd != nil {
			onEnd(ended)
		}
	})
}

// removeLocked closes rec and returns how it was at the end.
func (t *shellSessionTracker) removeLocked(rec *shellSessionRecord) *shellSessionRecord {
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
		rec.closeTimer = nil
	}
	rec.closed = true
	cur := t.byBox[rec.sandboxID]
	for i, r := range cur {
		if r == rec {
			cur = append(cur[:i], cur[i+1:]...)
			break
		}
	}
	if len(cur) == 0 {
		delete(t.byBox, rec.sandboxID)
	} else {
		t.byBox[rec.sandboxID] = cur
	}
	cp := *rec
	return &cp
}

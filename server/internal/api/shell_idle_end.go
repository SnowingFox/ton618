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
	shellSeenFor   = 3 * shellSeenEvery
)

// enterShell says that somebody is in the shell, until leave is called.
func (s *Server) enterShell(sandboxID string, pid uint32) (leave func()) {
	id := uuid.NewString()
	see := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.db.SeeCloudShellConnection(ctx, id, sandboxID, pid); err != nil {
			log.Printf("cloud: sandbox=%s: a connection to its shell: %s", sandboxID, errkind.Of(err))
		}
	}
	see()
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
				see()
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-stopped
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.db.LeaveCloudShellConnection(ctx, id) // if that fails, the row counts for shellSeenFor
	})
}

type shellIdle int

const (
	shellEnds  shellIdle = iota // nobody is in it anywhere
	shellWaits                  // somebody is in it on another server, or that is not known
	shellGone                   // another server ends it, or its sandbox doesn't run any more
)

// shellIdleNow is what to do with a shell that nobody on this server has been in for the grace time.
func (s *Server) shellIdleNow(sandboxID string, pid uint32, grace time.Duration) shellIdle {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	switch {
	case errors.Is(err, db.ErrNotFound) || err == nil && (row.State.Terminal() || row.State == protocol.CloudSandboxPaused):
		return shellGone // never wake it to end a shell
	case err != nil || row.State != protocol.CloudSandboxRunning:
		return shellWaits // it is on its way to sleep, which can fail
	}
	// Whoever left another server has the grace time to come back as well. A little less, or the leave of the last one here,
	// which is just as long ago, would count too.
	inUse, claimed, err := s.db.ClaimIdleCloudShell(ctx, sandboxID, pid, shellSeenFor, grace*9/10)
	switch {
	case err != nil || inUse:
		return shellWaits
	case claimed:
		return shellEnds
	}
	return shellGone
}

// detach takes one connection of this server out of a shell. When it was the last one here and nobody comes back within the
// grace time, idle decides (nil = it ends); onEnd gets the shell that ended.
func (t *shellSessionTracker) detach(sandboxID string, pid uint32, gen uint64, grace time.Duration, idle func() shellIdle, onEnd func(*shellSessionRecord)) {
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

func (t *shellSessionTracker) waitIdleLocked(rec *shellSessionRecord, grace time.Duration, idle func() shellIdle, onEnd func(*shellSessionRecord)) {
	if rec.closeTimer != nil {
		rec.closeTimer.Stop()
	}
	rec.idleWait++
	wait := rec.idleWait
	rec.closeTimer = time.AfterFunc(grace, func() {
		answer := shellEnds
		if idle != nil {
			answer = idle()
		}
		t.mu.Lock()
		cur, _ := t.findLocked(rec.sandboxID, rec.pid)
		if cur != rec || rec.closed || rec.editorSubs > 0 || rec.idleWait != wait { // somebody came, also if they have left again
			t.mu.Unlock()
			return
		}
		if answer == shellWaits {
			t.waitIdleLocked(rec, grace, idle, onEnd)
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

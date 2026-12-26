package api

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Everybody who may write in a sandbox can join its shells, by pid or tag. A shell on a computer can't be joined: it is kept
// per thread and person (deviceShellKey).

// shellVisit is somebody in a shell that another person opened. Its event is written.
type shellVisit struct {
	connections int // 0 = left a moment ago
	left        *time.Timer
}

// lookup is who opened a shell that this server knows, and whether userID is in it, or left it within the grace time.
func (t *shellSessionTracker) lookup(sandboxID string, pid uint32, userID string) (openedBy string, visiting, known bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.closed {
		return "", false, false
	}
	return rec.actorID, rec.visits[userID] != nil, true
}

func (t *shellSessionTracker) arrive(sandboxID string, pid uint32, gen uint64, userID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.gen != gen {
		return // it has just ended
	}
	v := rec.visits[userID]
	if v == nil {
		v = &shellVisit{}
		if rec.visits == nil {
			rec.visits = map[string]*shellVisit{}
		}
		rec.visits[userID] = v
	}
	if v.left != nil {
		v.left.Stop()
		v.left = nil
	}
	v.connections++
}

func (t *shellSessionTracker) leave(sandboxID string, pid uint32, gen uint64, userID string, grace time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.gen != gen || rec.visits[userID] == nil {
		return
	}
	v := rec.visits[userID]
	if v.connections--; v.connections > 0 {
		return
	}
	if grace <= 0 {
		grace = defaultShellDetachGrace
	}
	v.left = time.AfterFunc(grace, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if v.connections == 0 && rec.visits[userID] == v {
			delete(rec.visits, userID)
		}
	})
}

// joinShell returns who opened a running shell ("" = nobody knows). When that isn't userID, it has written that they join it,
// once per visit. It changes nothing else.
func (s *Server) joinShell(ctx context.Context, sandboxID string, pid uint32, userID string) (openedBy string, err error) {
	openedBy, visiting, known := s.shellSessions.lookup(sandboxID, pid, userID)
	if !known { // another server opened it, or this one before it started again
		if openedBy, err = s.db.CloudShellOpenedBy(ctx, sandboxID, pid); err != nil && !errors.Is(err, db.ErrNotFound) {
			return "", err
		}
	}
	if openedBy == userID || visiting {
		return openedBy, nil
	}
	return openedBy, s.recordShellJoined(ctx, sandboxID, pid, userID, openedBy)
}

// recordShellJoined writes that userID joined a shell of openedBy ("" = not known).
func (s *Server) recordShellJoined(ctx context.Context, sandboxID string, pid uint32, userID, openedBy string) error {
	data := map[string]any{}
	if pid != 0 {
		data["pid"] = pid
	}
	if openedBy != "" {
		data["opened_by"] = openedBy
		if u, err := s.db.GetUser(ctx, openedBy); err == nil && u.Name != "" {
			data["opened_by_name"] = u.Name
		}
	}
	return s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
		SandboxID: sandboxID,
		Type:      protocol.CloudEventShellJoined,
		ActorKind: protocol.CloudActorUser,
		ActorID:   userID,
		RequestID: sandbox.NewRequestID(),
		Data:      data,
	})
}

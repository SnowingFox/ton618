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

// shellVisit is somebody in a shell that another person opened.
type shellVisit struct {
	connections int // 0 = left a moment ago
	recorded    bool
	left        *time.Timer
}

// visit counts a connection of userID to the shell and reports whether its event is still to be written. It isn't for another
// connection of theirs, nor for one that comes back within the grace time.
func (t *shellSessionTracker) visit(sandboxID string, pid uint32, gen uint64, userID string) (record bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.findLocked(sandboxID, pid)
	if rec == nil || rec.gen != gen {
		return true // it has just ended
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
	return !v.recorded
}

func (t *shellSessionTracker) visitRecorded(sandboxID string, pid uint32, gen uint64, userID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if rec, _ := t.findLocked(sandboxID, pid); rec != nil && rec.gen == gen && rec.visits[userID] != nil {
		rec.visits[userID].recorded = true
	}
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

// shellOpener is who opened a shell that this server doesn't know: another server did, or this one before it started again.
// "" = nobody knows.
func (s *Server) shellOpener(ctx context.Context, sandboxID string, pid uint32) (string, error) {
	userID, err := s.db.CloudShellOpenedBy(ctx, sandboxID, pid)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	return userID, err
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

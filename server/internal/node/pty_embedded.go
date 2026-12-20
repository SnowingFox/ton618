package node

import (
	"context"
	"errors"
	"sync"
)

// embeddedPTYTracker enforces a per-node session cap (matching MaxDaemonPTYSessions) on
// EmbeddedLocalNode and tracks all live local PTY sessions so server shutdown and hot-reload
// drain close them promptly without leaving orphan shell process groups behind.
type embeddedPTYTracker struct {
	mu          sync.Mutex
	maxSessions int
	nextID      uint64
	sessions    map[uint64]PTYSession
	closed      bool
}

func (t *embeddedPTYTracker) capLocked() int {
	if t.maxSessions > 0 {
		return t.maxSessions
	}
	return MaxDaemonPTYSessions
}

func (t *embeddedPTYTracker) setMax(n int) {
	t.mu.Lock()
	t.maxSessions = n
	t.mu.Unlock()
}

func (t *embeddedPTYTracker) activeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.sessions)
}

func (t *embeddedPTYTracker) release(id uint64) {
	t.mu.Lock()
	delete(t.sessions, id)
	t.mu.Unlock()
}

func (t *embeddedPTYTracker) start(ctx context.Context, spec PTYSpec, homeDirOverride string) (PTYSession, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, errors.New("local node is shutting down")
	}
	if t.sessions == nil {
		t.sessions = make(map[uint64]PTYSession)
	}
	if len(t.sessions) >= t.capLocked() {
		t.mu.Unlock()
		return nil, ErrPTYSessionCap
	}
	t.nextID++
	id := t.nextID
	t.sessions[id] = nil // atomically reserve slot before spawning process
	t.mu.Unlock()

	if spec.HomeDirOverride == "" && homeDirOverride != "" {
		spec.HomeDirOverride = homeDirOverride
	}
	userOnDone := spec.OnDone
	spec.OnDone = func() {
		t.release(id)
		if userOnDone != nil {
			userOnDone()
		}
	}

	sess, err := StartLocalPTY(ctx, spec)
	if err != nil {
		t.release(id)
		return nil, err
	}

	t.mu.Lock()
	if t.closed {
		delete(t.sessions, id)
		t.mu.Unlock()
		_ = sess.Close()
		return nil, errors.New("local node is shutting down")
	}
	// Only record the handle if the reservation wasn't already cleared by an immediate exit.
	if _, reserved := t.sessions[id]; reserved {
		t.sessions[id] = sess
	}
	t.mu.Unlock()

	return sess, nil
}

func (t *embeddedPTYTracker) closeAll(markClosed bool) {
	t.mu.Lock()
	if markClosed {
		t.closed = true
	}
	list := make([]PTYSession, 0, len(t.sessions))
	for id, sess := range t.sessions {
		if sess != nil {
			list = append(list, sess)
		}
		delete(t.sessions, id)
	}
	t.mu.Unlock()

	for _, sess := range list {
		_ = sess.Close()
	}
}

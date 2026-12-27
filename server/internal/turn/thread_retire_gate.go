package turn

import (
	"strings"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// isRetiringLocked reports whether threadID or its parent thread currently holds a Drive retirement
// / captain-transition exclusion lock. Caller MUST hold c.mu (read or write).
func (c *Coordinator) isRetiringLocked(threadID, parentThreadID string) bool {
	if len(c.retiring) == 0 {
		return false
	}
	if c.retiring[threadID] > 0 {
		return true
	}
	if parentThreadID != "" && c.retiring[parentThreadID] > 0 {
		return true
	}
	return false
}

// isRetiring is isRetiringLocked for a caller without c.mu.
func (c *Coordinator) isRetiring(thread protocol.Thread) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isRetiringLocked(thread.ID, strings.TrimSpace(thread.ParentThreadID))
}

// AcquireThreadIdle atomically verifies under c.mu that neither threadID nor any of its side
// threads has an active in-process turn (or peer-draining turn or concurrent retirement) and marks
// threadID as retiring so no new turn or rewind on threadID or its side threads can start until the
// returned release function is invoked (YM-253-1).
func (c *Coordinator) AcquireThreadIdle(threadID string) (func(), bool) {
	if c == nil {
		return func() {}, true
	}
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return func() {}, true
	}

	c.mu.Lock()
	if c.retiring[threadID] > 0 {
		c.mu.Unlock()
		return nil, false
	}
	for _, m := range c.active {
		if m != nil && (m.threadID == threadID || m.parentThreadID == threadID) {
			c.mu.Unlock()
			return nil, false
		}
	}
	if c.retiring == nil {
		c.retiring = make(map[string]int)
	}
	c.retiring[threadID] = 1
	c.mu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			c.mu.Lock()
			delete(c.retiring, threadID)
			c.mu.Unlock()
		})
	}

	if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		release()
		return nil, false
	}
	return release, true
}

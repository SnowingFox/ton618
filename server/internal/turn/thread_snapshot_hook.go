package turn

import "github.com/SnowingFox/ton618/server/internal/protocol"

// SetOnThreadSnapshot registers a callback run after every thread status snapshot the
// coordinator broadcasts (turn start/finish/cancel/fail, approvals, questions, plans, rewind).
// The API server uses it to keep a Workstream's tracking issue status in step (TON-342). The
// callback must not block: it runs on the turn path.
func (c *Coordinator) SetOnThreadSnapshot(fn func(thread protocol.Thread)) {
	c.cfgMu.Lock()
	c.onThreadSnapshot = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) notifyThreadSnapshot(thread protocol.Thread) {
	c.cfgMu.RLock()
	fn := c.onThreadSnapshot
	c.cfgMu.RUnlock()
	if fn != nil {
		fn(thread)
	}
}

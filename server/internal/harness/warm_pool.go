package harness

import (
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DefaultWarmIdleTTL is the idle lifetime of pooled warm child processes.
const DefaultWarmIdleTTL = 5 * time.Minute

// WarmSessionKey uniquely identifies a pooled persistent harness child session.
type WarmSessionKey struct {
	Harness   protocol.HarnessID
	SessionID string
	TargetID  string
}

// WarmSession represents an idle persistent child process (e.g. codex app-server or opencode acp).
type WarmSession struct {
	Key        WarmSessionKey
	Process    *target.StreamProcess
	Handle     any
	AliveFn    func() bool
	CloseFn    func() error
	LastUsedAt time.Time
}

// Alive reports whether the underlying process/transport is still usable.
func (s *WarmSession) Alive() bool {
	if s == nil {
		return false
	}
	if s.AliveFn != nil {
		return s.AliveFn()
	}
	return s.Process != nil
}

// Close shuts down the warm session and underlying process cleanly.
func (s *WarmSession) Close() error {
	if s == nil {
		return nil
	}
	if s.CloseFn != nil {
		return s.CloseFn()
	}
	if s.Process != nil {
		return s.Process.Cancel()
	}
	return nil
}

// WarmSessionPool is a thread-safe cache of idle persistent harness sessions with TTL reaping.
type WarmSessionPool struct {
	mu      sync.Mutex
	entries map[WarmSessionKey]*WarmSession
	idleTTL time.Duration
	stopCh  chan struct{}
	doneCh  chan struct{}
	closed  bool
}

// NewWarmSessionPool creates a WarmSessionPool and starts its background idle-TTL reaper.
func NewWarmSessionPool(idleTTL time.Duration) *WarmSessionPool {
	if idleTTL <= 0 {
		idleTTL = DefaultWarmIdleTTL
	}
	p := &WarmSessionPool{
		entries: make(map[WarmSessionKey]*WarmSession),
		idleTTL: idleTTL,
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	go p.reapLoop()
	return p
}

func (p *WarmSessionPool) reapLoop() {
	defer close(p.doneCh)
	interval := p.idleTTL / 2
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < 20*time.Millisecond {
		interval = 20 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.reapExpired()
		}
	}
}

func (p *WarmSessionPool) reapExpired() {
	now := time.Now()
	var evicted []*WarmSession

	p.mu.Lock()
	for k, s := range p.entries {
		if now.Sub(s.LastUsedAt) >= p.idleTTL || !s.Alive() {
			delete(p.entries, k)
			evicted = append(evicted, s)
		}
	}
	p.mu.Unlock()

	for _, s := range evicted {
		_ = s.Close()
	}
}

// Acquire removes and returns an idle warm session matching key if alive and unexpired.
func (p *WarmSessionPool) Acquire(key WarmSessionKey) (*WarmSession, bool) {
	if p == nil || key.SessionID == "" {
		return nil, false
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, false
	}
	s, ok := p.entries[key]
	if ok {
		delete(p.entries, key)
	}
	p.mu.Unlock()

	if !ok {
		return nil, false
	}
	if time.Since(s.LastUsedAt) >= p.idleTTL || !s.Alive() {
		_ = s.Close()
		return nil, false
	}
	return s, true
}

// Release returns an alive session back into the pool (or closes it if the pool is closed/unusable).
func (p *WarmSessionPool) Release(s *WarmSession) {
	if s == nil {
		return
	}
	if p == nil || s.Key.SessionID == "" || !s.Alive() {
		_ = s.Close()
		return
	}

	var replaced *WarmSession
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = s.Close()
		return
	}
	if prev, ok := p.entries[s.Key]; ok && prev != s {
		replaced = prev
	}
	s.LastUsedAt = time.Now()
	p.entries[s.Key] = s
	p.mu.Unlock()

	if replaced != nil {
		_ = replaced.Close()
	}
}

// Evict removes and closes a specific pooled session if present.
func (p *WarmSessionPool) Evict(key WarmSessionKey) {
	if p == nil {
		return
	}
	p.mu.Lock()
	s, ok := p.entries[key]
	if ok {
		delete(p.entries, key)
	}
	p.mu.Unlock()

	if ok && s != nil {
		_ = s.Close()
	}
}

// EvictTarget evicts and closes all pooled sessions bound to targetID.
func (p *WarmSessionPool) EvictTarget(targetID string) {
	if p == nil || targetID == "" {
		return
	}
	var evicted []*WarmSession
	p.mu.Lock()
	for k, s := range p.entries {
		if k.TargetID == targetID {
			delete(p.entries, k)
			evicted = append(evicted, s)
		}
	}
	p.mu.Unlock()

	for _, s := range evicted {
		_ = s.Close()
	}
}

// HasAlive reports whether an unexpired, alive warm session exists for key without removing it.
func (p *WarmSessionPool) HasAlive(key WarmSessionKey) bool {
	if p == nil || key.SessionID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	s, ok := p.entries[key]
	if !ok || s == nil {
		return false
	}
	return time.Since(s.LastUsedAt) < p.idleTTL && s.Alive()
}

// Len returns the number of currently pooled idle sessions.
func (p *WarmSessionPool) Len() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// CloseAll stops the background reaper and closes every pooled session cleanly.
func (p *WarmSessionPool) CloseAll() {
	if p == nil {
		return
	}

	var evicted []*WarmSession
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.stopCh)
	for k, s := range p.entries {
		delete(p.entries, k)
		evicted = append(evicted, s)
	}
	p.mu.Unlock()

	<-p.doneCh
	for _, s := range evicted {
		_ = s.Close()
	}
}

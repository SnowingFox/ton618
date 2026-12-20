package target

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// CloseSSHConnections drops pooled idle connections (after a host's key or address changes, or it
// is removed). Running sessions finish on their own connection.
func CloseSSHConnections() { defaultSSHPool.closeIdle(true) }

// sshMaxSessionsPerConn stays under OpenSSH's default MaxSessions (10).
const sshMaxSessionsPerConn = 8

const sshIdleTimeout = 5 * time.Minute

type sshConn struct {
	client      *ssh.Client
	active      int
	maxSessions int
	lastUsed    time.Time
	dead        bool
}

type sshPool struct {
	mu    sync.Mutex
	conns map[string][]*sshConn
	once  sync.Once
}

var defaultSSHPool = &sshPool{conns: map[string][]*sshConn{}}

func (p *sshPool) session(ctx context.Context, key string, dial func(context.Context) (*ssh.Client, error)) (*ssh.Session, func(), error) {
	p.once.Do(func() { go p.reaper() })

	tried := make(map[*sshConn]bool)
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if c := p.acquireExisting(key, tried); c != nil {
			sess, err := c.client.NewSession()
			if err == nil {
				return sess, p.sessionReleaser(sess, c), nil
			}
			tried[c] = true
			var openErr *ssh.OpenChannelError
			if errors.As(err, &openErr) {
				// The SSH transport is still healthy; the host refused another channel
				// (e.g. OpenSSH MaxSessions). Decrement active, cap this connection's
				// capacity while keeping active turns alive, and fall through to another
				// pooled connection or a fresh dial.
				p.releaseAndCap(c)
				continue
			}
			// True transport / EOF / disconnect error: release slot, drop dead client,
			// and try another connection or dial a fresh one.
			p.release(c)
			p.markDead(key, c)
			continue
		}

		// No existing connection had capacity: dial a fresh client and open its first session
		// before sharing it in the pool so a failed initial session never impacts other callers.
		client, err := dial(ctx)
		if err != nil {
			return nil, nil, err
		}
		sess, err := client.NewSession()
		if err != nil {
			_ = client.Close()
			return nil, nil, fmt.Errorf("%w: %v", ErrSSHUnreachable, err)
		}
		c := &sshConn{
			client:      client,
			active:      1,
			maxSessions: sshMaxSessionsPerConn,
			lastUsed:    time.Now(),
		}
		p.mu.Lock()
		if p.conns == nil {
			p.conns = make(map[string][]*sshConn)
		}
		p.conns[key] = append(p.conns[key], c)
		p.mu.Unlock()
		go func() {
			_ = client.Wait()
			p.markDead(key, c)
		}()
		return sess, p.sessionReleaser(sess, c), nil
	}
}

func (p *sshPool) sessionReleaser(sess *ssh.Session, c *sshConn) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = sess.Close()
			p.release(c)
		})
	}
}

func (p *sshPool) acquireExisting(key string, tried map[*sshConn]bool) *sshConn {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns[key] {
		if c.dead || tried[c] {
			continue
		}
		limit := c.maxSessions
		if limit <= 0 {
			limit = sshMaxSessionsPerConn
		}
		if c.active < limit {
			c.active++
			c.lastUsed = time.Now()
			return c
		}
	}
	return nil
}

func (p *sshPool) release(c *sshConn) {
	p.mu.Lock()
	if c.active > 0 {
		c.active--
	}
	c.lastUsed = time.Now()
	p.mu.Unlock()
}

// releaseAndCap decrements active after a channel-open refusal and lowers c.maxSessions to the
// current active count (when > 0) so future callers stop overflowing OpenSSH MaxSessions on c
// without closing c or interrupting its active turns.
func (p *sshPool) releaseAndCap(c *sshConn) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.active > 0 {
		c.active--
	}
	c.lastUsed = time.Now()
	if c.active > 0 && (c.maxSessions <= 0 || c.active < c.maxSessions) {
		c.maxSessions = c.active
	}
	return c.active
}

func (p *sshPool) markDead(key string, c *sshConn) {
	p.mu.Lock()
	c.dead = true
	if list, ok := p.conns[key]; ok {
		kept := list[:0]
		for _, x := range list {
			if x != c {
				kept = append(kept, x)
			}
		}
		if len(kept) == 0 {
			delete(p.conns, key)
		} else {
			p.conns[key] = kept
		}
	}
	p.mu.Unlock()
	_ = c.client.Close()
}

func (p *sshPool) closeIdle(all bool) {
	var closing []*sshConn
	p.mu.Lock()
	for key, list := range p.conns {
		kept := list[:0]
		for _, c := range list {
			if c.active == 0 && (all || time.Since(c.lastUsed) > sshIdleTimeout) {
				c.dead = true
				closing = append(closing, c)
				continue
			}
			kept = append(kept, c)
		}
		if len(kept) == 0 {
			delete(p.conns, key)
		} else {
			p.conns[key] = kept
		}
	}
	p.mu.Unlock()
	for _, c := range closing {
		_ = c.client.Close()
	}
}

func (p *sshPool) reaper() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for range t.C {
		p.closeIdle(false)
		p.keepalive()
	}
}

// keepalive pings busy connections so a dead peer is noticed and dropped.
func (p *sshPool) keepalive() {
	p.mu.Lock()
	var busy []*sshConn
	for _, list := range p.conns {
		for _, c := range list {
			if c.active > 0 {
				busy = append(busy, c)
			}
		}
	}
	p.mu.Unlock()
	for _, c := range busy {
		c := c
		go func() {
			done := make(chan error, 1)
			go func() {
				_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			timer := time.NewTimer(15 * time.Second)
			defer timer.Stop()
			select {
			case err := <-done:
				if err != nil {
					_ = c.client.Close()
				}
			case <-timer.C:
				_ = c.client.Close()
			}
		}()
	}
}

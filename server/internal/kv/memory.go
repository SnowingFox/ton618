package kv

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

const memCounterSweepInterval = time.Minute

// Memory is an in-process Store.
type Memory struct {
	mu               sync.Mutex
	locks            map[string]memLock
	counters         map[string]memCounter
	lastCounterSweep time.Time
	counterSweeps    int // observed in unit tests to verify time-based sweep cadence
	queues           map[string][][]byte
	qcond            *sync.Cond
	subs             map[string]map[chan []byte]struct{}
	values           map[string]memValue
	closed           bool
	nowFn            func() time.Time // optional clock override for tests
}

func (m *Memory) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

type memLock struct {
	token   string
	expires time.Time
}

type memCounter struct {
	n       int64
	expires time.Time
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	m := &Memory{
		locks:    map[string]memLock{},
		counters: map[string]memCounter{},
		queues:   map[string][][]byte{},
		subs:     map[string]map[chan []byte]struct{}{},
	}
	m.qcond = sync.NewCond(&m.mu)
	return m
}

func newToken() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *Memory) TryLock(_ context.Context, key string, ttl time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if l, ok := m.locks[key]; ok && now.Before(l.expires) {
		return "", ErrLockHeld
	}
	tok := newToken()
	m.locks[key] = memLock{token: tok, expires: now.Add(ttl)}
	return tok, nil
}

func (m *Memory) Extend(_ context.Context, key, token string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[key]
	if !ok || l.token != token || time.Now().After(l.expires) {
		return ErrLockHeld
	}
	l.expires = time.Now().Add(ttl)
	m.locks[key] = l
	return nil
}

func (m *Memory) Unlock(_ context.Context, key, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.locks[key]; ok && l.token == token {
		delete(m.locks, key)
	}
	return nil
}

func (m *Memory) Incr(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if m.counters == nil {
		m.counters = map[string]memCounter{}
	}
	if m.lastCounterSweep.IsZero() {
		m.lastCounterSweep = now
	} else if len(m.counters) > 0 && now.Sub(m.lastCounterSweep) >= memCounterSweepInterval {
		for k, entry := range m.counters {
			if !entry.expires.IsZero() && now.After(entry.expires) {
				delete(m.counters, k)
			}
		}
		m.lastCounterSweep = now
		m.counterSweeps++
	}
	c := m.counters[key]
	if c.expires.IsZero() || now.After(c.expires) {
		c = memCounter{expires: now.Add(window)}
	}
	c.n++
	m.counters[key] = c
	return c.n, nil
}

func (m *Memory) Enqueue(_ context.Context, queue string, payload []byte) error {
	m.mu.Lock()
	m.queues[queue] = append(m.queues[queue], append([]byte(nil), payload...))
	m.mu.Unlock()
	m.qcond.Broadcast()
	return nil
}

func (m *Memory) Dequeue(ctx context.Context, queue string, wait time.Duration) ([]byte, error) {
	deadline := time.Now().Add(wait)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case <-stop:
			return
		}
		m.qcond.Broadcast()
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	for {
		if q := m.queues[queue]; len(q) > 0 {
			item := q[0]
			m.queues[queue] = q[1:]
			return item, nil
		}
		if m.closed || ctx.Err() != nil || time.Now().After(deadline) {
			return nil, ctx.Err()
		}
		m.qcond.Wait()
	}
}

func (m *Memory) Publish(_ context.Context, channel string, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs[channel] {
		select {
		case ch <- append([]byte(nil), payload...):
		default:
		}
	}
	return nil
}

func (m *Memory) Subscribe(_ context.Context, channel string) (<-chan []byte, func(), error) {
	ch := make(chan []byte, 64)
	m.mu.Lock()
	if m.subs[channel] == nil {
		m.subs[channel] = map[chan []byte]struct{}{}
	}
	m.subs[channel][ch] = struct{}{}
	m.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs[channel], ch)
			m.mu.Unlock()
			close(ch)
		})
	}, nil
}

func (m *Memory) Kind() string               { return "memory" }
func (m *Memory) Ping(context.Context) error { return nil }
func (m *Memory) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.qcond.Broadcast()
	return nil
}

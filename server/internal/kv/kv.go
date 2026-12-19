// Package kv is a tiny coordination store: distributed locks, counters (rate limits),
// a work queue and pub/sub. Redis when GALAXIA_REDIS_URL is set; an in-process memory store
// otherwise (desktop, tests, single-instance). Nothing durable lives here — Postgres is the
// source of truth.
package kv

import (
	"context"
	"errors"
	"time"
)

// ErrLockHeld means another holder owns the lock.
var ErrLockHeld = errors.New("kv: lock held")

// Store is the coordination interface.
type Store interface {
	// TryLock acquires key for ttl. The returned token must be passed to Unlock/Extend.
	TryLock(ctx context.Context, key string, ttl time.Duration) (token string, err error)
	Extend(ctx context.Context, key, token string, ttl time.Duration) error
	Unlock(ctx context.Context, key, token string) error
	// Incr increments key in a fixed window and returns the new count (rate limiting).
	Incr(ctx context.Context, key string, window time.Duration) (int64, error)
	// Enqueue pushes a payload onto a named FIFO queue; Dequeue blocks up to wait.
	Enqueue(ctx context.Context, queue string, payload []byte) error
	Dequeue(ctx context.Context, queue string, wait time.Duration) ([]byte, error)
	// Publish/Subscribe broadcast across server instances.
	Publish(ctx context.Context, channel string, payload []byte) error
	Subscribe(ctx context.Context, channel string) (<-chan []byte, func(), error)
	// Kind returns "redis" or "memory" for diagnostics.
	Kind() string
	Ping(ctx context.Context) error
	Close() error
}

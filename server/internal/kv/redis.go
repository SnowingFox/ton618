package kv

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis is a Store backed by Redis.
type Redis struct {
	c *redis.Client
}

// NewRedis connects to url (redis://host:port/db).
func NewRedis(ctx context.Context, url string) (*Redis, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	c := redis.NewClient(opt)
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Redis{c: c}, nil
}

// Open returns a Redis store when url is set and reachable, otherwise a Memory store.
// The returned warning is non-empty when Redis was requested but unavailable.
func Open(ctx context.Context, url string) (Store, string) {
	if url == "" {
		return NewMemory(), ""
	}
	r, err := NewRedis(ctx, url)
	if err != nil {
		return NewMemory(), "redis unavailable, using in-memory kv: " + err.Error()
	}
	return r, ""
}

const prefix = "galaxia:"

var unlockScript = redis.NewScript(`if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("del", KEYS[1]) else return 0 end`)
var extendScript = redis.NewScript(`if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("pexpire", KEYS[1], ARGV[2]) else return 0 end`)

func (r *Redis) TryLock(ctx context.Context, key string, ttl time.Duration) (string, error) {
	tok := newToken()
	ok, err := r.c.SetNX(ctx, prefix+"lock:"+key, tok, ttl).Result()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrLockHeld
	}
	return tok, nil
}

func (r *Redis) Extend(ctx context.Context, key, token string, ttl time.Duration) error {
	n, err := extendScript.Run(ctx, r.c, []string{prefix + "lock:" + key}, token, ttl.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLockHeld
	}
	return nil
}

func (r *Redis) Unlock(ctx context.Context, key, token string) error {
	return unlockScript.Run(ctx, r.c, []string{prefix + "lock:" + key}, token).Err()
}

func (r *Redis) Incr(ctx context.Context, key string, window time.Duration) (int64, error) {
	k := prefix + "ctr:" + key
	pipe := r.c.TxPipeline()
	incr := pipe.Incr(ctx, k)
	pipe.ExpireNX(ctx, k, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

func (r *Redis) Enqueue(ctx context.Context, queue string, payload []byte) error {
	return r.c.LPush(ctx, prefix+"q:"+queue, payload).Err()
}

func (r *Redis) Dequeue(ctx context.Context, queue string, wait time.Duration) ([]byte, error) {
	res, err := r.c.BRPop(ctx, wait, prefix+"q:"+queue).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(res) < 2 {
		return nil, nil
	}
	return []byte(res[1]), nil
}

func (r *Redis) Publish(ctx context.Context, channel string, payload []byte) error {
	return r.c.Publish(ctx, prefix+"ps:"+channel, payload).Err()
}

func (r *Redis) Subscribe(ctx context.Context, channel string) (<-chan []byte, func(), error) {
	ps := r.c.Subscribe(ctx, prefix+"ps:"+channel)
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, nil, err
	}
	out := make(chan []byte, 64)
	go func() {
		defer close(out)
		for msg := range ps.Channel() {
			select {
			case out <- []byte(msg.Payload):
			default:
			}
		}
	}()
	return out, func() { _ = ps.Close() }, nil
}

func (r *Redis) Kind() string                   { return "redis" }
func (r *Redis) Ping(ctx context.Context) error { return r.c.Ping(ctx).Err() }
func (r *Redis) Close() error                   { return r.c.Close() }

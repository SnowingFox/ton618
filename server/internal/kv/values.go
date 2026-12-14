package kv

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// ValueStore is an optional Store capability: short-lived opaque values with a TTL (turn
// tokens shared across server instances). Both Memory and Redis implement it; callers type-
// assert (`if vs, ok := store.(kv.ValueStore)`), so test fakes of Store need not.
type ValueStore interface {
	SetValue(ctx context.Context, key string, val []byte, ttl time.Duration) error
	// GetValue returns ok=false when the key is missing or expired.
	GetValue(ctx context.Context, key string) (val []byte, ok bool, err error)
	DeleteValue(ctx context.Context, key string) error
}

type memValue struct {
	val     []byte
	expires time.Time
}

func (m *Memory) SetValue(_ context.Context, key string, val []byte, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]memValue{}
	}
	now := time.Now()
	for k, v := range m.values {
		if now.After(v.expires) {
			delete(m.values, k)
		}
	}
	m.values[key] = memValue{val: append([]byte(nil), val...), expires: now.Add(ttl)}
	return nil
}

func (m *Memory) GetValue(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	if !ok || time.Now().After(v.expires) {
		return nil, false, nil
	}
	return append([]byte(nil), v.val...), true, nil
}

func (m *Memory) DeleteValue(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}

func (r *Redis) SetValue(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	return r.c.Set(ctx, prefix+"val:"+key, val, ttl).Err()
}

func (r *Redis) GetValue(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := r.c.Get(ctx, prefix+"val:"+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

func (r *Redis) DeleteValue(ctx context.Context, key string) error {
	return r.c.Del(ctx, prefix+"val:"+key).Err()
}

// ValueTaker is an optional ValueStore capability: read and delete a value in one step, so
// single-use flow state (OAuth states, one-time codes) can't be redeemed twice concurrently.
type ValueTaker interface {
	TakeValue(ctx context.Context, key string) (val []byte, ok bool, err error)
}

func (m *Memory) TakeValue(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	delete(m.values, key)
	if !ok || time.Now().After(v.expires) {
		return nil, false, nil
	}
	return v.val, true, nil
}

func (r *Redis) TakeValue(ctx context.Context, key string) ([]byte, bool, error) {
	var get *redis.StringCmd
	_, err := r.c.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		get = pipe.Get(ctx, prefix+"val:"+key)
		pipe.Del(ctx, prefix+"val:"+key)
		return nil
	})
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	b, err := get.Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

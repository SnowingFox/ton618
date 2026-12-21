package kv

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	_ Store      = (*Memory)(nil)
	_ ValueStore = (*Memory)(nil)
	_ ValueTaker = (*Memory)(nil)
	_ Store      = (*Redis)(nil)
	_ ValueStore = (*Redis)(nil)
	_ ValueTaker = (*Redis)(nil)
)

func recv(t *testing.T, ch <-chan []byte) []byte {
	t.Helper()
	select {
	case got, ok := <-ch:
		if !ok {
			t.Fatal("channel closed before message arrived")
		}
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for message")
		return nil
	}
}

func TestMemoryBasics(t *testing.T) {
	m := NewMemory()
	if m.Kind() != "memory" {
		t.Fatalf("Kind() = %q, want memory", m.Kind())
	}
	if err := m.Ping(context.Background()); err != nil {
		t.Fatalf("Ping() = %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
}

func TestMemoryTryLockExtendAndUnlock(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	tok, err := m.TryLock(ctx, "job", 400*time.Millisecond)
	if err != nil {
		t.Fatalf("TryLock() = %v", err)
	}
	if len(tok) != 24 {
		t.Fatalf("token length = %d, want 24", len(tok))
	}
	if _, err := hex.DecodeString(tok); err != nil {
		t.Fatalf("token %q is not hex: %v", tok, err)
	}

	if _, err := m.TryLock(ctx, "job", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("second TryLock() err = %v, want ErrLockHeld", err)
	}

	if err := m.Extend(ctx, "job", "wrong-token", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Extend() with wrong token = %v, want ErrLockHeld", err)
	}

	if err := m.Unlock(ctx, "job", "wrong-token"); err != nil {
		t.Fatalf("Unlock() with wrong token = %v, want nil", err)
	}
	if _, err := m.TryLock(ctx, "job", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("lock released by wrong-token Unlock: err = %v", err)
	}

	time.Sleep(60 * time.Millisecond)
	if err := m.Extend(ctx, "job", tok, 2*time.Second); err != nil {
		t.Fatalf("Extend() with owner token = %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	if _, err := m.TryLock(ctx, "job", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("lock expired despite Extend: err = %v", err)
	}

	if err := m.Unlock(ctx, "job", tok); err != nil {
		t.Fatalf("Unlock() = %v", err)
	}
	tok2, err := m.TryLock(ctx, "job", time.Second)
	if err != nil {
		t.Fatalf("TryLock() after Unlock = %v", err)
	}
	if tok2 == tok {
		t.Fatal("reacquired lock reused the previous token")
	}
}

func TestMemoryLockExpiryAndMissingKey(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	if err := m.Extend(ctx, "missing", "tok", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Extend() on missing key = %v, want ErrLockHeld", err)
	}
	if err := m.Unlock(ctx, "missing", "tok"); err != nil {
		t.Fatalf("Unlock() on missing key = %v, want nil", err)
	}

	if _, err := m.TryLock(ctx, "short", 40*time.Millisecond); err != nil {
		t.Fatalf("TryLock() = %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := m.Extend(ctx, "short", "any", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Extend() on expired lock = %v, want ErrLockHeld", err)
	}
	if _, err := m.TryLock(ctx, "short", time.Second); err != nil {
		t.Fatalf("TryLock() after expiry = %v", err)
	}
}

func TestMemoryLocksArePerKey(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	tokA, err := m.TryLock(ctx, "a", time.Second)
	if err != nil {
		t.Fatalf("TryLock(a) = %v", err)
	}
	tokB, err := m.TryLock(ctx, "b", time.Second)
	if err != nil {
		t.Fatalf("TryLock(b) = %v", err)
	}
	if tokA == tokB {
		t.Fatal("different keys received the same token")
	}
	if err := m.Unlock(ctx, "a", tokA); err != nil {
		t.Fatalf("Unlock(a) = %v", err)
	}
	if _, err := m.TryLock(ctx, "b", time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("Unlock(a) released b: err = %v", err)
	}
}

func TestMemoryIncrFixedWindow(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	for want := int64(1); want <= 3; want++ {
		got, err := m.Incr(ctx, "limit", 200*time.Millisecond)
		if err != nil {
			t.Fatalf("Incr() = %v", err)
		}
		if got != want {
			t.Fatalf("Incr() = %d, want %d", got, want)
		}
	}

	got, err := m.Incr(ctx, "other", 200*time.Millisecond)
	if err != nil || got != 1 {
		t.Fatalf("Incr(other) = %d, %v; want 1, nil", got, err)
	}

	time.Sleep(100 * time.Millisecond)
	if got, err = m.Incr(ctx, "limit", 200*time.Millisecond); err != nil || got != 4 {
		t.Fatalf("Incr() inside window = %d, %v; want 4, nil", got, err)
	}

	short := NewMemory()
	if got, err = short.Incr(ctx, "limit", 40*time.Millisecond); err != nil || got != 1 {
		t.Fatalf("Incr(short) = %d, %v; want 1, nil", got, err)
	}
	time.Sleep(80 * time.Millisecond)
	if got, err = short.Incr(ctx, "limit", 40*time.Millisecond); err != nil || got != 1 {
		t.Fatalf("Incr(short) after window = %d, %v; want 1, nil", got, err)
	}
}

func TestMemoryQueueFIFOAndPayloadCopy(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	payload := []byte("first")
	if err := m.Enqueue(ctx, "work", payload); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	payload[0] = 'X'
	if err := m.Enqueue(ctx, "work", []byte("second")); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	if err := m.Enqueue(ctx, "other", []byte("elsewhere")); err != nil {
		t.Fatalf("Enqueue(other) = %v", err)
	}

	for _, want := range []string{"first", "second"} {
		got, err := m.Dequeue(ctx, "work", 0)
		if err != nil {
			t.Fatalf("Dequeue() = %v", err)
		}
		if string(got) != want {
			t.Fatalf("Dequeue() = %q, want %q", got, want)
		}
	}

	if got, err := m.Dequeue(ctx, "other", 0); err != nil || string(got) != "elsewhere" {
		t.Fatalf("Dequeue(other) = %q, %v; want elsewhere, nil", got, err)
	}

	if got, err := m.Dequeue(ctx, "work", 20*time.Millisecond); err != nil || got != nil {
		t.Fatalf("Dequeue() on empty queue = %q, %v; want nil, nil", got, err)
	}
}

func TestMemoryDequeueWaitsForEnqueue(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	type result struct {
		payload []byte
		err     error
	}
	done := make(chan result, 1)
	go func() {
		payload, err := m.Dequeue(ctx, "work", 2*time.Second)
		done <- result{payload: payload, err: err}
	}()

	time.Sleep(30 * time.Millisecond)
	if err := m.Enqueue(ctx, "work", []byte("wake")); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Dequeue() = %v", r.err)
		}
		if string(r.payload) != "wake" {
			t.Fatalf("Dequeue() = %q, want wake", r.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Dequeue() did not wake after Enqueue()")
	}
}

func TestMemoryDequeueStopsOnContextAndClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	m := NewMemory()

	start := time.Now()
	got, err := m.Dequeue(ctx, "work", 5*time.Second)
	if !errors.Is(err, context.DeadlineExceeded) || got != nil {
		t.Fatalf("Dequeue() with expired ctx = %q, %v; want nil, DeadlineExceeded", got, err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Dequeue() ignored ctx deadline: took %v", elapsed)
	}

	closed := NewMemory()
	if err := closed.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	start = time.Now()
	got, err = closed.Dequeue(context.Background(), "work", 5*time.Second)
	if err != nil || got != nil {
		t.Fatalf("Dequeue() on closed store = %q, %v; want nil, nil", got, err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Dequeue() did not wake on Close(): took %v", elapsed)
	}
}

func TestMemoryPublishSubscribe(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	if err := m.Publish(ctx, "empty", []byte("nobody")); err != nil {
		t.Fatalf("Publish() with no subscribers = %v", err)
	}

	chA, cancelA, err := m.Subscribe(ctx, "events")
	if err != nil {
		t.Fatalf("Subscribe() = %v", err)
	}
	defer cancelA()
	chB, cancelB, err := m.Subscribe(ctx, "events")
	if err != nil {
		t.Fatalf("Subscribe() second = %v", err)
	}
	defer cancelB()
	chOther, cancelOther, err := m.Subscribe(ctx, "other")
	if err != nil {
		t.Fatalf("Subscribe(other) = %v", err)
	}
	defer cancelOther()

	payload := []byte("hello")
	if err := m.Publish(ctx, "events", payload); err != nil {
		t.Fatalf("Publish() = %v", err)
	}
	payload[0] = 'X'
	for name, ch := range map[string]<-chan []byte{"A": chA, "B": chB} {
		if got := recv(t, ch); string(got) != "hello" {
			t.Fatalf("subscriber %s got %q, want hello", name, got)
		}
	}
	select {
	case got := <-chOther:
		t.Fatalf("subscriber on other channel got %q", got)
	default:
	}

	cancelA()
	cancelA()
	if _, ok := <-chA; ok {
		t.Fatal("channel still open after cancel")
	}
	if err := m.Publish(ctx, "events", []byte("after")); err != nil {
		t.Fatalf("Publish() after cancel = %v", err)
	}
	if got := recv(t, chB); string(got) != "after" {
		t.Fatalf("subscriber B got %q, want after", got)
	}
}

func TestMemoryPublishDropsWhenSubscriberIsFull(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	ch, cancel, err := m.Subscribe(ctx, "burst")
	if err != nil {
		t.Fatalf("Subscribe() = %v", err)
	}
	defer cancel()

	for i := 0; i < 100; i++ {
		if err := m.Publish(ctx, "burst", []byte("msg")); err != nil {
			t.Fatalf("Publish(%d) = %v", i, err)
		}
	}
	for i := 0; i < 64; i++ {
		if got := recv(t, ch); string(got) != "msg" {
			t.Fatalf("message %d = %q, want msg", i, got)
		}
	}
	select {
	case got := <-ch:
		t.Fatalf("received beyond buffer capacity: %q", got)
	default:
	}
}

func TestMemoryValues(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	if _, ok, err := m.GetValue(ctx, "missing"); err != nil || ok {
		t.Fatalf("GetValue(missing) = ok=%v err=%v; want false, nil", ok, err)
	}
	if err := m.DeleteValue(ctx, "missing"); err != nil {
		t.Fatalf("DeleteValue(missing) = %v", err)
	}
	if _, ok, err := m.TakeValue(ctx, "missing"); err != nil || ok {
		t.Fatalf("TakeValue(missing) = ok=%v err=%v; want false, nil", ok, err)
	}

	val := []byte("secret")
	if err := m.SetValue(ctx, "k", val, time.Minute); err != nil {
		t.Fatalf("SetValue() = %v", err)
	}
	val[0] = 'X'
	got, ok, err := m.GetValue(ctx, "k")
	if err != nil || !ok || string(got) != "secret" {
		t.Fatalf("GetValue() = %q, %v, %v; want secret, true, nil", got, ok, err)
	}
	got[0] = 'Y'
	got, ok, err = m.GetValue(ctx, "k")
	if err != nil || !ok || string(got) != "secret" {
		t.Fatalf("GetValue() after mutating result = %q, %v, %v; want secret, true, nil", got, ok, err)
	}

	if err := m.SetValue(ctx, "k", []byte("updated"), time.Minute); err != nil {
		t.Fatalf("SetValue(overwrite) = %v", err)
	}
	if got, ok, err = m.GetValue(ctx, "k"); err != nil || !ok || string(got) != "updated" {
		t.Fatalf("GetValue(overwritten) = %q, %v, %v", got, ok, err)
	}

	if err := m.DeleteValue(ctx, "k"); err != nil {
		t.Fatalf("DeleteValue() = %v", err)
	}
	if _, ok, err = m.GetValue(ctx, "k"); err != nil || ok {
		t.Fatalf("GetValue() after delete = ok=%v err=%v; want false, nil", ok, err)
	}
}

func TestMemoryValueTTLAndTake(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	if err := m.SetValue(ctx, "ttl", []byte("v"), 40*time.Millisecond); err != nil {
		t.Fatalf("SetValue() = %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, ok, err := m.GetValue(ctx, "ttl"); err != nil || ok {
		t.Fatalf("GetValue() after expiry = ok=%v err=%v; want false, nil", ok, err)
	}

	if err := m.SetValue(ctx, "once", []byte("token"), time.Minute); err != nil {
		t.Fatalf("SetValue() = %v", err)
	}
	if got, ok, err := m.TakeValue(ctx, "once"); err != nil || !ok || string(got) != "token" {
		t.Fatalf("TakeValue() = %q, %v, %v; want token, true, nil", got, ok, err)
	}
	if got, ok, err := m.TakeValue(ctx, "once"); err != nil || ok || got != nil {
		t.Fatalf("second TakeValue() = %q, %v, %v; want nil, false, nil", got, ok, err)
	}
	if _, ok, err := m.GetValue(ctx, "once"); err != nil || ok {
		t.Fatalf("GetValue() after TakeValue = ok=%v err=%v; want false, nil", ok, err)
	}

	if err := m.SetValue(ctx, "expired-take", []byte("gone"), 30*time.Millisecond); err != nil {
		t.Fatalf("SetValue() = %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if got, ok, err := m.TakeValue(ctx, "expired-take"); err != nil || ok || got != nil {
		t.Fatalf("TakeValue() on expired value = %q, %v, %v; want nil, false, nil", got, ok, err)
	}
}

func TestOpenFallsBackToMemory(t *testing.T) {
	ctx := context.Background()

	store, warning := Open(ctx, "")
	if store.Kind() != "memory" || warning != "" {
		t.Fatalf("Open(empty) = %q, %q; want memory, empty warning", store.Kind(), warning)
	}

	store, warning = Open(ctx, "http://127.0.0.1:6379/0")
	if store.Kind() != "memory" {
		t.Fatalf("Open(bad scheme) kind = %q, want memory", store.Kind())
	}
	if !strings.HasPrefix(warning, "redis unavailable, using in-memory kv: ") || !strings.Contains(warning, "parse redis url") {
		t.Fatalf("Open(bad scheme) warning = %q", warning)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	store, warning = Open(ctxTimeout, "redis://127.0.0.1:1/0")
	if store.Kind() != "memory" {
		t.Fatalf("Open(unreachable) kind = %q, want memory", store.Kind())
	}
	if !strings.HasPrefix(warning, "redis unavailable, using in-memory kv: ") || !strings.Contains(warning, "ping redis") {
		t.Fatalf("Open(unreachable) warning = %q", warning)
	}
}

func TestNewRedisErrors(t *testing.T) {
	ctx := context.Background()

	if r, err := NewRedis(ctx, "http://127.0.0.1:6379/0"); err == nil || r != nil {
		t.Fatalf("NewRedis(bad scheme) = %v, %v; want nil, error", r, err)
	} else if !strings.Contains(err.Error(), "parse redis url") {
		t.Fatalf("NewRedis(bad scheme) err = %v, want parse redis url", err)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if r, err := NewRedis(ctxTimeout, "redis://127.0.0.1:1/0"); err == nil || r != nil {
		t.Fatalf("NewRedis(unreachable) = %v, %v; want nil, error", r, err)
	} else if !strings.Contains(err.Error(), "ping redis") {
		t.Fatalf("NewRedis(unreachable) err = %v, want ping redis", err)
	}
}

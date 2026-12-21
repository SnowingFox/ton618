package kv

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestMemoryIncrEvictsExpiredCountersAcrossWindows(t *testing.T) {
	m := NewMemory()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	m.nowFn = func() time.Time { return now }
	ctx := context.Background()

	// Spray 600 distinct IP keys in window 0.
	for i := 0; i < 600; i++ {
		n, err := m.Incr(ctx, fmt.Sprintf("ratelimit:sso:login:ip:198.51.100.%d:0", i), time.Minute)
		if err != nil || n != 1 {
			t.Fatalf("incr %d: n=%d err=%v", i, n, err)
		}
	}
	if len(m.counters) != 600 {
		t.Fatalf("expected 600 active counters, got %d", len(m.counters))
	}

	// L-11: Steady live set above 512 with sub-minute increments MUST NOT scan the full map on every Incr!
	for i := 0; i < 100; i++ {
		now = now.Add(100 * time.Microsecond)
		n, err := m.Incr(ctx, "ratelimit:sso:login:ip:198.51.100.0:0", time.Minute)
		if err != nil || n != int64(i+2) {
			t.Fatalf("steady incr %d: n=%d err=%v", i, n, err)
		}
	}
	m.mu.Lock()
	sweepsBeforeExpiry := m.counterSweeps
	m.mu.Unlock()
	if sweepsBeforeExpiry != 0 {
		t.Fatalf("steady live set >= 512 triggered %d premature full-map sweeps, want 0", sweepsBeforeExpiry)
	}

	// Advance past window 0 expiry and increment keys in window 1: expired window-0 keys must be evicted in 1 sweep.
	now = now.Add(2 * time.Minute)
	n1, err := m.Incr(ctx, "ratelimit:sso:login:ip:203.0.113.1:2", time.Minute)
	if err != nil || n1 != 1 {
		t.Fatalf("active window incr 1: n=%d err=%v", n1, err)
	}
	n2, err := m.Incr(ctx, "ratelimit:sso:login:ip:203.0.113.1:2", time.Minute)
	if err != nil || n2 != 2 {
		t.Fatalf("active window incr 2: n=%d err=%v", n2, err)
	}

	m.mu.Lock()
	remaining := len(m.counters)
	m.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("expired counters were not evicted: remaining=%d, want 1", remaining)
	}

	// Advance across 50 windows with distinct keys: map must never accumulate old windows.
	for w := 3; w < 53; w++ {
		now = now.Add(2 * time.Minute)
		if _, err := m.Incr(ctx, fmt.Sprintf("ratelimit:sso:cb:ip:198.51.100.9:%d", w), time.Minute); err != nil {
			t.Fatalf("window %d: %v", w, err)
		}
	}
	m.mu.Lock()
	finalLen := len(m.counters)
	m.mu.Unlock()
	if finalLen > 2 {
		t.Fatalf("counters leaked across windows: len=%d", finalLen)
	}
}

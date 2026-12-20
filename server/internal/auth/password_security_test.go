package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func withArgonKeyHook(t *testing.T, fn func(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte) {
	t.Helper()
	argonKeyMu.Lock()
	orig := argonKeyFunc
	argonKeyFunc = fn
	argonKeyMu.Unlock()
	t.Cleanup(func() {
		argonKeyMu.Lock()
		argonKeyFunc = orig
		argonKeyMu.Unlock()
	})
}

// TestArgon2ConcurrencyBounded (TON-269):
// Concurrent VerifyPasswordContext / HashPasswordContext calls must never exceed ArgonMaxConcurrency
// simultaneous Argon2id evaluations, and callers waiting on a full semaphore must abort promptly
// when their context cancels or times out.
func TestArgon2ConcurrencyBounded(t *testing.T) {
	var active, peak atomic.Int32
	withArgonKeyHook(t, func(_, _ []byte, _, _ uint32, _ uint8, keyLen uint32) []byte {
		cur := active.Add(1)
		defer active.Add(-1)
		for {
			old := peak.Load()
			if cur <= old || peak.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		return make([]byte, keyLen)
	})

	const workers = 20
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if i%4 == 0 {
				if _, err := HashPasswordContext(context.Background(), "bounded-concurrency-pass"); err != nil {
					t.Errorf("HashPasswordContext %d: %v", i, err)
				}
				return
			}
			if _, err := VerifyPasswordContext(context.Background(), dummyHash, "some-password"); err != nil {
				t.Errorf("VerifyPasswordContext %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if got := int(peak.Load()); got > ArgonMaxConcurrency {
		t.Fatalf("SECURITY VIOLATION: peak concurrent Argon2id calls = %d, exceeds ArgonMaxConcurrency (%d)", got, ArgonMaxConcurrency)
	}
	if got := int(peak.Load()); got != ArgonMaxConcurrency {
		t.Fatalf("expected semaphore to reach full utilization (%d), got peak %d", ArgonMaxConcurrency, got)
	}

	// Fill every semaphore slot and verify a waiting caller respects context deadline immediately.
	entered := make(chan struct{}, ArgonMaxConcurrency)
	release := make(chan struct{})
	withArgonKeyHook(t, func(_, _ []byte, _, _ uint32, _ uint8, keyLen uint32) []byte {
		entered <- struct{}{}
		<-release
		return make([]byte, keyLen)
	})
	var holdWG sync.WaitGroup
	for i := 0; i < ArgonMaxConcurrency; i++ {
		holdWG.Add(1)
		go func() {
			defer holdWG.Done()
			_, _ = VerifyPasswordContext(context.Background(), dummyHash, "hold-slot")
		}()
	}
	for i := 0; i < ArgonMaxConcurrency; i++ {
		<-entered
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := VerifyPasswordContext(waitCtx, dummyHash, "queued-caller"); !errors.Is(err, context.DeadlineExceeded) {
		close(release)
		holdWG.Wait()
		t.Fatalf("waiting caller on full semaphore: got %v, want context.DeadlineExceeded", err)
	}
	close(release)
	holdWG.Wait()
}

// TestPasswordLockoutDualKeyedAndAtomic (TON-269):
// 1. Splitting failed attempts across username and email for the same account MUST still trigger
//    lockout at PasswordLockoutThreshold (keyed on acct.UserID as well as login).
// 2. Concurrent failed attempts must increment atomically without lost updates under -race.
// 3. A raw login string shaped like "user:<id>" must NOT collide with acct.UserID lock keys.
// 4. Successful sign-in clears failure counters so subsequent legitimate typos start from 0.
func TestPasswordLockoutDualKeyedAndAtomic(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, nil)

	// 1. Split attempts across username ("alice") and email ("alice@example.com").
	half := PasswordLockoutThreshold / 2
	for i := 0; i < half; i++ {
		if _, err := svc.Authenticate(ctx, "alice", "wrong-password", "198.51.100.10"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("username attempt %d: %v", i, err)
		}
	}
	for i := half; i < PasswordLockoutThreshold; i++ {
		if _, err := svc.Authenticate(ctx, "alice@example.com", "wrong-password", "198.51.100.11"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("email attempt %d: %v", i, err)
		}
	}
	// Now BOTH username and email logins — plus ChangePassword — MUST be locked out.
	if _, err := svc.Authenticate(ctx, "alice", "alice-password-1", "198.51.100.12"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("SECURITY VIOLATION: username login bypassed split lockout: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "alice@example.com", "alice-password-1", "198.51.100.13"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("SECURITY VIOLATION: email login bypassed split lockout: %v", err)
	}
	if err := svc.ChangePassword(ctx, "u-alice", "alice-password-1", "new-alice-password"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("SECURITY VIOLATION: ChangePassword bypassed user lockout: %v", err)
	}

	// 2. Namespace separation: locking raw login "user:u-bob" must NOT lock real user "bob" (u-bob).
	for i := 0; i < PasswordLockoutThreshold; i++ {
		_, _ = svc.Authenticate(ctx, "user:u-bob", "wrong-password", "198.51.100.20")
	}
	if id, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.21"); err != nil || id != "u-bob" {
		t.Fatalf("login namespace collided with user lock key: id=%q err=%v", id, err)
	}

	// 3. Clearing failures on success: 4 failures + 1 success + 4 failures must NOT lock out bob.
	for i := 0; i < half; i++ {
		_, _ = svc.Authenticate(ctx, "bob", "wrong-before-reset", "198.51.100.22")
	}
	if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.22"); err != nil {
		t.Fatalf("bob login before threshold: %v", err)
	}
	for i := 0; i < half; i++ {
		if _, err := svc.Authenticate(ctx, "bob", "wrong-after-reset", "198.51.100.23"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d after clearFailures: %v", i, err)
		}
	}
	if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.23"); err != nil {
		t.Fatalf("bob should not be locked after only %d post-reset failures: %v", half, err)
	}

	// 4. Concurrent failed attempts against bob must atomically reach lockout without lost updates.
	const workers = PasswordLockoutThreshold + 4
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _ = svc.Authenticate(ctx, "bob", "wrong-concurrent", "198.51.100."+string(rune('0'+i%10)))
		}(i)
	}
	close(start)
	wg.Wait()
	if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.99"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("SECURITY VIOLATION: concurrent failures lost updates; bob not locked: %v", err)
	}
}

// TestChangePasswordOversizedCurrentRejected (TON-269):
// ChangePassword and VerifyPasswordContext must reject passwords longer than PasswordMaxLength
// without ever invoking Argon2id, and repeated oversized attempts must still trip lockout.
func TestChangePasswordOversizedCurrentRejected(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, nil)

	var argonCalls atomic.Int32
	withArgonKeyHook(t, func(_, _ []byte, _, _ uint32, _ uint8, keyLen uint32) []byte {
		argonCalls.Add(1)
		return make([]byte, keyLen)
	})

	huge := strings.Repeat("a", PasswordMaxLength+1)
	if ok, err := VerifyPasswordContext(ctx, dummyHash, huge); ok || err != nil {
		t.Fatalf("VerifyPasswordContext(huge): ok=%v err=%v", ok, err)
	}
	for i := 0; i < PasswordLockoutThreshold; i++ {
		if err := svc.ChangePassword(ctx, "u-bob", huge, "new-bob-password-1"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("oversized current attempt %d: got %v, want ErrBadCredentials", i, err)
		}
	}
	if n := argonCalls.Load(); n != 0 {
		t.Fatalf("SECURITY VIOLATION: Argon2id was invoked %d times for oversized passwords", n)
	}
	if err := svc.ChangePassword(ctx, "u-bob", "bob-password-12", "new-bob-password-1"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("expected lockout after %d oversized current attempts, got %v", PasswordLockoutThreshold, err)
	}
}

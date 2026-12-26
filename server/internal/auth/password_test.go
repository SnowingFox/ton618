package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

func TestHashPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") || strings.Contains(h, "correct horse") {
		t.Fatalf("unexpected hash format: %s", h)
	}
	if ok, err := VerifyPassword(h, "correct horse battery"); err != nil || !ok {
		t.Fatalf("right password: ok=%v err=%v", ok, err)
	}
	if ok, _ := VerifyPassword(h, "correct horse batterY"); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse battery")
	if h2 == h {
		t.Fatal("same salt twice")
	}
	for _, bad := range []string{"", "$argon2i$v=19$m=1,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=99999999,t=3,p=2$c2FsdHNhbHQ$" + strings.Repeat("A", 43)} {
		if ok, err := VerifyPassword(bad, "x"); ok || err == nil {
			t.Fatalf("malformed hash %q: ok=%v err=%v", bad, ok, err)
		}
	}
	if _, err := HashPassword("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short password: %v", err)
	}
}

func TestNormalizeUsernameAndGeneratePassword(t *testing.T) {
	if u, err := NormalizeUsername("  Galaxia1 "); err != nil || u != "galaxia1" {
		t.Fatalf("got %q %v", u, err)
	}
	for _, bad := range []string{"", "a", "has space", "x@y", strings.Repeat("a", 65)} {
		if _, err := NormalizeUsername(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	pw, err := GeneratePassword(20)
	if err != nil || len(pw) != 20 || strings.ContainsAny(pw, "0O1lI") {
		t.Fatalf("generated %q %v", pw, err)
	}
}

type fakePasswordStore struct {
	accts map[string]db.PasswordAccount // by username
}

func (f *fakePasswordStore) GetPasswordAccountByLogin(_ context.Context, login string) (db.PasswordAccount, error) {
	for _, a := range f.accts {
		if strings.EqualFold(a.Username, login) || (a.Email != "" && strings.EqualFold(a.Email, login)) {
			return a, nil
		}
	}
	return db.PasswordAccount{}, db.ErrNotFound
}

func (f *fakePasswordStore) GetPasswordAccount(_ context.Context, userID string) (db.PasswordAccount, error) {
	for _, a := range f.accts {
		if a.UserID == userID {
			return a, nil
		}
	}
	return db.PasswordAccount{}, db.ErrNotFound
}

func (f *fakePasswordStore) SetPasswordHash(_ context.Context, userID, hash string) error {
	for k, a := range f.accts {
		if a.UserID == userID {
			a.PasswordHash = hash
			f.accts[k] = a
			return nil
		}
	}
	return db.ErrNotFound
}

func newFakePasswordService(t *testing.T, allowlist []string) (*PasswordService, *fakePasswordStore) {
	t.Helper()
	hash := func(pw string) string {
		h, err := HashPassword(pw)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	now := time.Now()
	store := &fakePasswordStore{accts: map[string]db.PasswordAccount{
		"alice":   {UserID: "u-alice", Username: "alice", Email: "alice@example.com", PasswordHash: hash("alice-password-1")},
		"bob":     {UserID: "u-bob", Username: "bob", PasswordHash: hash("bob-password-12")},
		"retired": {UserID: "u-retired", Username: "retired", PasswordHash: hash("retired-pass-1"), DisabledAt: &now},
	}}
	mem := kv.NewMemory()
	return NewPasswordService(store, mem, mem, allowlist, time.Now), store
}

func TestPasswordServiceAuthenticate(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, nil)
	if id, err := svc.Authenticate(ctx, "alice", "alice-password-1", "198.51.100.1"); err != nil || id != "u-alice" {
		t.Fatalf("username sign-in: %q %v", id, err)
	}
	if id, err := svc.Authenticate(ctx, "ALICE@example.com", "alice-password-1", "198.51.100.1"); err != nil || id != "u-alice" {
		t.Fatalf("email sign-in: %q %v", id, err)
	}
	// Wrong password, unknown user and disabled account give the same error.
	for _, tc := range [][2]string{{"alice", "wrong-password"}, {"nobody", "alice-password-1"}, {"retired", "retired-pass-1"}, {"", "x"}, {"alice", ""}} {
		if _, err := svc.Authenticate(ctx, tc[0], tc[1], "198.51.100.1"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("%v: want ErrBadCredentials, got %v", tc, err)
		}
	}
}

func TestPasswordServiceAllowlist(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, []string{"Bob"})
	if _, err := svc.Authenticate(ctx, "alice", "alice-password-1", "198.51.100.2"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("alice outside the allowlist: %v", err)
	}
	if id, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.2"); err != nil || id != "u-bob" {
		t.Fatalf("bob on the allowlist: %q %v", id, err)
	}
}

func TestPasswordServiceLockout(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, nil)
	for i := 0; i < PasswordLockoutThreshold; i++ {
		if _, err := svc.Authenticate(ctx, "alice", "wrong-password", "198.51.100.3"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// Locked: even the right password is refused.
	if _, err := svc.Authenticate(ctx, "alice", "alice-password-1", "198.51.100.3"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("after %d failures: %v", PasswordLockoutThreshold, err)
	}
	// Other accounts are unaffected.
	if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.4"); err != nil {
		t.Fatalf("bob: %v", err)
	}
	// Unknown logins lock too (no difference between existing and missing accounts).
	for i := 0; i < PasswordLockoutThreshold; i++ {
		_, _ = svc.Authenticate(ctx, "ghost", "whatever-pass", "198.51.100.5")
	}
	if _, err := svc.Authenticate(ctx, "ghost", "whatever-pass", "198.51.100.5"); !errors.Is(err, ErrPasswordLockedOut) {
		t.Fatalf("ghost: %v", err)
	}
}

func TestPasswordServiceIPLimit(t *testing.T) {
	// Attempts are counted in fixed windows of PasswordLockoutWindow. The test's own clock starts at
	// the beginning of one and stands still, so the run never crosses into the next.
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		svc, _ := newFakePasswordService(t, nil)
		for i := 0; i < PasswordIPLimit; i++ {
			_, _ = svc.Authenticate(ctx, "user"+strings.Repeat("x", i%5)+string(rune('a'+i%26)), "nope-nope-nope", "203.0.113.50")
		}
		if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "203.0.113.50"); !errors.Is(err, ErrPasswordLockedOut) {
			t.Fatalf("over the per-address limit: %v", err)
		}
		if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "203.0.113.51"); err != nil {
			t.Fatalf("another address: %v", err)
		}
		time.Sleep(PasswordLockoutWindow)
		if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "203.0.113.50"); err != nil {
			t.Fatalf("the same address in the next window: %v", err)
		}
	})
}

func TestPasswordServiceChangePassword(t *testing.T) {
	ctx := context.Background()
	svc, _ := newFakePasswordService(t, nil)
	if err := svc.ChangePassword(ctx, "u-bob", "wrong-current", "new-bob-password"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("wrong current: %v", err)
	}
	if err := svc.ChangePassword(ctx, "u-bob", "bob-password-12", "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short new: %v", err)
	}
	if err := svc.ChangePassword(ctx, "u-bob", "bob-password-12", "new-bob-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, "bob", "bob-password-12", "198.51.100.9"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("old password still works: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "bob", "new-bob-password", "198.51.100.9"); err != nil {
		t.Fatalf("new password: %v", err)
	}
}

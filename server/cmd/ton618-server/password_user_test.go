package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

func TestPasswordUserCommand(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DatabaseURL: dsn, PasswordSignIn: true}
	name := "cli" + uuid.NewString()[:8]
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := runPasswordUserCommand(args, cfg, strings.NewReader(stdin), &out, &errb)
		return code, out.String(), errb.String()
	}

	code, out, stderr := run("", "create", "--username", strings.ToUpper(name))
	if code != 0 || !strings.Contains(out, "password: ") {
		t.Fatalf("create: %d %q %q", code, out, stderr)
	}
	generated := strings.TrimSpace(out[strings.Index(out, "password: ")+len("password: "):])
	acct, err := store.GetPasswordAccountByLogin(ctx, name)
	if err != nil || acct.Username != name {
		t.Fatalf("account: %+v %v", acct, err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, acct.UserID) })
	if ok, _ := auth.VerifyPassword(acct.PasswordHash, generated); !ok {
		t.Fatal("generated password does not verify")
	}
	if code, _, _ := run("", "create", "--username", name); code == 0 {
		t.Fatal("duplicate create succeeded")
	}
	if code, out, _ := run("typed-password-123\n", "reset", "--username", name, "--password-stdin"); code != 0 || strings.Contains(out, "typed-password") {
		t.Fatalf("reset: %d %q", code, out)
	}
	acct, _ = store.GetPasswordAccountByLogin(ctx, name)
	if ok, _ := auth.VerifyPassword(acct.PasswordHash, "typed-password-123"); !ok {
		t.Fatal("reset password does not verify")
	}
	if code, _, _ := run("short\n", "reset", "--username", name, "--password-stdin"); code == 0 {
		t.Fatal("short password accepted")
	}
	if code, _, _ := run("", "disable", "--username", name); code != 0 {
		t.Fatal("disable failed")
	}
	if acct, _ = store.GetPasswordAccountByLogin(ctx, name); acct.DisabledAt == nil {
		t.Fatal("not disabled")
	}
	if code, out, _ := run("", "list"); code != 0 || !strings.Contains(out, name) || !strings.Contains(out, "disabled") {
		t.Fatalf("list: %q", out)
	}
	if code, _, _ := run("", "enable", "--username", name); code != 0 {
		t.Fatal("enable failed")
	}
	// TON-269: disabling an account must also revoke all of its active sessions (matching reset).
	userRow, err := store.GetUser(ctx, acct.UserID)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	tokHash := auth.HashSecret("ton_ss_disable_test_" + uuid.NewString())
	if _, err := store.CreateSession(ctx, db.SessionRow{
		WorkspaceID: userRow.WorkspaceID,
		UserID:      acct.UserID,
		ClientKind:  "web",
		TokenHash:   tokHash,
		ExpiresAt:   time.Now().UTC().Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if code, _, stderr := run("", "disable", "--username", name); code != 0 {
		t.Fatalf("disable with active session failed: %d %q", code, stderr)
	}
	sessAfter, err := store.GetSessionByTokenHash(ctx, tokHash)
	if err != nil {
		t.Fatalf("get session after disable: %v", err)
	}
	if sessAfter.RevokedAt == nil {
		t.Fatal("SECURITY VIOLATION: password-user disable left active session unrevoked")
	}
	if code, _, _ := run("", "reset", "--username", "missing"+name); code == 0 {
		t.Fatal("reset of a missing account succeeded")
	}
}

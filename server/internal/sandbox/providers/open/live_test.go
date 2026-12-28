package open_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/open"
)

// TestLiveProvider is the conformance check of a real provider: TON618_OPEN_PROVIDER_URL and TON618_OPEN_PROVIDER_KEY. It makes
// one sandbox and leaves it, because only a stored permit deletes one: the caller removes what has the printed scope.
func TestLiveProvider(t *testing.T) {
	address, key := os.Getenv("TON618_OPEN_PROVIDER_URL"), os.Getenv("TON618_OPEN_PROVIDER_KEY")
	if address == "" || key == "" {
		t.Skip("TON618_OPEN_PROVIDER_URL and TON618_OPEN_PROVIDER_KEY are not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	d, err := open.New(open.Config{URL: address, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	res := d.Check(ctx, meta)
	c := d.Capabilities()
	if !res.OK || !c.Pause || !c.KeepsPaused {
		t.Fatalf("check: %s, %+v (ton618 needs pause and keepsPaused)", res.Error, c)
	}
	scope := "live-" + uuid.NewString()[:8]
	t.Logf("scope %s, capabilities %+v", scope, c)
	sp := sandbox.CreateSpec{Key: scope, Size: sandbox.Size{VCPU: 1, MemoryMB: 512, DiskMB: 1024}, Timeout: 5 * time.Minute, Hostname: "cloud", Metadata: map[string]string{"ton618.scope": scope}}
	conn, _, _, err := d.Create(ctx, meta, sp)
	if err != nil {
		t.Fatal(err)
	}
	if again, _, _, err := d.Create(ctx, meta, sp); err != nil || again.Ref != conn.Ref {
		t.Fatalf("the same Idempotency-Key made another sandbox: %s and %s, %v", conn.Ref, again.Ref, err)
	}
	if c.Images {
		wrong := sp
		wrong.Key, wrong.Image = scope+"-image", "registry.invalid/ton618/none:1"
		if _, _, _, err := d.Create(ctx, meta, wrong); !errors.Is(err, sandbox.ErrImage) {
			t.Errorf("an image that nobody can get has the code \"image\", or it counts against the whole provider: %v", err)
		}
	}
	run := func(user, script string, env map[string]string) sandbox.ExecResult {
		t.Helper()
		out, err := d.Exec(ctx, meta, conn, sandbox.ExecSpec{Cmd: []string{"/bin/bash", "-c", script}, User: user, Env: env, Cwd: "/", Timeout: 30 * time.Second})
		if err != nil {
			t.Fatalf("exec %q: %v", script, err)
		}
		return out
	}
	if out := run("root", `id -u; echo "$SECRET"; echo oops >&2; exit 7`, map[string]string{"SECRET": "a b$c"}); out.ExitCode != 7 || out.Stdout != "0\na b$c\n" || strings.TrimSpace(out.Stderr) != "oops" {
		t.Fatalf("exec as root: %+v", out)
	}
	if out := run("", "id -u", nil); strings.TrimSpace(out.Stdout) != "1000" {
		t.Fatalf("the sandbox user is not 1000: %+v", out)
	}
	if err := d.WriteFile(ctx, meta, conn, "/opt/ton618/bin/f", []byte("a\x00b"), "root"); err != nil && !errors.Is(err, sandbox.ErrUnsupported) {
		t.Fatalf("write a file: %v", err)
	} else if err == nil {
		if out := run("root", "stat -c '%s %u' /opt/ton618/bin/f", nil); out.Stdout != "3 0\n" {
			t.Fatalf("the file: %+v", out)
		}
	}
	run("root", "mkdir -p /workspace && echo kept > /workspace/f && echo kept > /opt/f && sync", nil)
	if _, err := d.Exec(ctx, meta, conn, sandbox.ExecSpec{Cmd: []string{"/bin/sleep", "300"}, Background: true, Cwd: "/"}); err != nil {
		t.Fatalf("exec in the background: %v", err)
	}
	if _, err := d.SetTimeout(ctx, meta, conn.Ref, 10*time.Minute); err != nil {
		t.Fatalf("renew: %v", err)
	}
	snap := sandbox.SnapshotRef{}
	if c.Snapshots {
		if snap, _, err = d.CreateSnapshot(ctx, meta, conn, sandbox.SnapshotSpec{Name: scope}); err != nil {
			t.Fatalf("snapshot: %v", err)
		}
		if again, _, err := d.CreateSnapshot(ctx, meta, conn, sandbox.SnapshotSpec{Name: scope}); err != nil || again.Ref != snap.Ref {
			t.Fatalf("the same Idempotency-Key made another snapshot: %s and %s, %v", snap.Ref, again.Ref, err)
		}
	}
	for range 2 { // the second pause finds it paused
		if _, _, err := d.Pause(ctx, meta, conn.Ref); err != nil {
			t.Fatalf("pause: %v", err)
		}
	}
	if _, err := d.SetTimeout(ctx, meta, conn.Ref, time.Minute); err == nil {
		t.Error("renew of a paused sandbox worked: it must not wake one")
	}
	if all, err := d.List(ctx, meta, scope); err != nil || len(all) != 1 || all[0].State != sandbox.ProviderPaused {
		t.Fatalf("list: %+v, %v", all, err)
	}
	if _, _, _, err := d.Connect(ctx, meta, conn.Ref, 5*time.Minute); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if out := run("root", "cat /workspace/f /opt/f", nil); out.Stdout != "kept\nkept\n" {
		t.Fatalf("files after a pause: %+v", out)
	}
	if info, err := d.Info(ctx, meta, "0123456789abcdef01234567"); err != nil || info.State != sandbox.ProviderGone {
		t.Fatalf("one that never was: %+v, %v", info, err)
	}
	if !c.Snapshots {
		return
	}
	sp.Key, sp.FromSnapshot = scope+"-2", snap.Ref
	if conn, _, _, err = d.Create(ctx, meta, sp); err != nil {
		t.Fatalf("create from the snapshot: %v", err)
	}
	if out := run("root", "cat /workspace/f", nil); out.Stdout != "kept\n" {
		t.Fatalf("files from the snapshot: %+v", out)
	}
}
